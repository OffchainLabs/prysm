package sync

import (
	"context"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/feed"
	opfeed "github.com/OffchainLabs/prysm/v7/beacon-chain/core/feed/operation"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/transition"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/p2p"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/verification"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	"github.com/OffchainLabs/prysm/v7/monitoring/tracing/trace"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	pubsub "github.com/libp2p/go-libp2p-pubsub"
	"github.com/libp2p/go-libp2p/core/peer"
	"github.com/pkg/errors"
	"google.golang.org/protobuf/proto"
)

// validateExecutionPayloadBidGossip validates execution payload bids on gossip.
// The following validations MUST pass before forwarding the signed_execution_payload_bid
// on the network, assuming the alias bid = signed_execution_payload_bid.message:
func (s *Service) validateExecutionPayloadBidGossip(ctx context.Context, pid peer.ID, msg *pubsub.Message) (pubsub.ValidationResult, error) {
	if pid == s.cfg.p2p.PeerID() {
		return pubsub.ValidationAccept, nil
	}
	if s.cfg.initialSync.Syncing() {
		return pubsub.ValidationIgnore, nil
	}

	_, span := trace.StartSpan(ctx, "sync.validateExecutionPayloadBidGossip")
	defer span.End()

	if msg.Topic == nil {
		return pubsub.ValidationReject, p2p.ErrInvalidTopic
	}

	m, err := s.decodePubsubMessage(msg)
	if err != nil {
		return pubsub.ValidationReject, err
	}

	signedBid, ok := m.(*ethpb.SignedExecutionPayloadBid)
	if !ok {
		return pubsub.ValidationReject, errWrongMessage
	}
	b, err := blocks.WrappedROSignedExecutionPayloadBid(signedBid)
	if err != nil {
		return pubsub.ValidationIgnore, err
	}
	v := s.newExecutionPayloadBidVerifier(b, verification.GossipExecutionPayloadBidRequirements)
	bid := b.Bid()

	// [IGNORE] local policy: this builder is blacklisted by the circuit breaker.
	if s.builderCircuitBreaker.Blacklisted(bid.BuilderIndex(), slots.ToEpoch(bid.Slot())) {
		return pubsub.ValidationIgnore, nil
	}
	// [IGNORE] this bid is the highest value bid seen for the tuple (bid.slot, bid.parent_block_hash, bid.parent_block_root).
	if !s.isHighestExecutionPayloadBid(bid) {
		return pubsub.ValidationIgnore, nil
	}
	// [IGNORE] bid.slot is the current slot or the next slot.
	if err := v.VerifyCurrentOrNextSlot(); err != nil {
		return pubsub.ValidationIgnore, err
	}
	// [IGNORE] the bid is received after the payload attestation deadline of the previous slot.
	if err := v.VerifyAfterPayloadAttestationDue(); err != nil {
		return pubsub.ValidationIgnore, err
	}
	// [REJECT] bid.execution_payment is zero.
	if err := v.VerifyExecutionPaymentZero(); err != nil {
		return pubsub.ValidationReject, err
	}
	// [REJECT] bid.block_hash != bid.parent_block_hash.
	if bid.BlockHash() == bid.ParentBlockHash() {
		return pubsub.ValidationReject, errors.New("bid block hash equals parent block hash")
	}
	// [REJECT] len(bid.blob_kzg_commitments) <= get_blob_parameters(compute_epoch_at_slot(bid.slot)).max_blobs_per_block.
	if err := v.VerifyBlobKzgCommitmentsLimit(); err != nil {
		return pubsub.ValidationReject, err
	}
	// [IGNORE] bid.parent_block_root is a known beacon block.
	parentBlockRoot := bid.ParentBlockRoot()
	parentSlot, err := s.cfg.chain.RecentBlockSlot(parentBlockRoot)
	if err != nil {
		return pubsub.ValidationIgnore, err
	}
	// [REJECT] bid.slot is greater than the slot of the block with root bid.parent_block_root.
	if err := v.VerifyBidSlotHigherThanParent(parentSlot); err != nil {
		return pubsub.ValidationReject, err
	}
	// [IGNORE] the parent block has been imported.
	st := transition.NextSlotStateReadOnly(parentBlockRoot[:], bid.Slot())
	if st == nil || st.Slot() != bid.Slot() {
		return pubsub.ValidationIgnore, nil
	}
	// [IGNORE] bid.slot is within the parent's proposer lookahead.
	if slots.ToEpoch(bid.Slot()) > slots.ToEpoch(parentSlot)+params.BeaconConfig().MinSeedLookahead {
		return pubsub.ValidationIgnore, errors.New("bid slot is past the parent's proposer lookahead")
	}
	// [IGNORE] matching SignedProposerPreferences seen, keyed on the proposer
	// dep root anchored to bid.parent_block_root.
	dependentRoot, err := s.proposerDependentRoot(parentBlockRoot, bid.Slot())
	if err != nil {
		return pubsub.ValidationIgnore, err
	}
	pref, ok := s.proposerPreferencesCache.Get(dependentRoot, bid.Slot())
	if !ok {
		return pubsub.ValidationIgnore, nil
	}
	// [IGNORE] bid.fee_recipient matches the fee_recipient from the proposer's SignedProposerPreferences associated with bid.slot.
	// Preferences are not checked for equivocations, so a mismatch is not provably the builder's fault.
	if err := v.VerifyFeeRecipientMatches(pref.FeeRecipient[:]); err != nil {
		return pubsub.ValidationIgnore, err
	}
	// [IGNORE] bid.parent_block_hash is the block hash of a known execution payload in fork choice
	// and bid.gas_limit is compatible with parent_gas_limit and the proposer's target.
	if err := v.VerifyParentBlockHash(s.cfg.chain.HasPayloadBlockHash); err != nil {
		return pubsub.ValidationIgnore, err
	}
	parentGasLimit, err := s.cfg.chain.GasLimit(parentBlockRoot, bid.ParentBlockHash())
	if err != nil {
		return pubsub.ValidationIgnore, err
	}
	if err := v.VerifyGasLimitTargetCompatible(parentGasLimit, pref.TargetGasLimit); err != nil {
		return pubsub.ValidationIgnore, err
	}
	// [IGNORE] the bid is compatible with the current head branch, i.e. is_bid_compatible_with_head(store, bid) returns True.
	if err := v.VerifyBidCompatibleWithHead(s.cfg.chain.IsBidCompatibleWithHead); err != nil {
		return pubsub.ValidationIgnore, err
	}
	// [REJECT] bid.prev_randao == get_randao_mix(parent_state, get_current_epoch(parent_state)).
	if err := v.VerifyPrevRandao(st); err != nil {
		return pubsub.ValidationReject, err
	}
	// [REJECT] the builder version is PAYLOAD_BUILDER_VERSION.
	if err := v.VerifyBuilderVersion(st); err != nil {
		return pubsub.ValidationReject, err
	}
	// [REJECT] bid.builder_index is a valid/active builder index.
	if err := v.VerifyBuilderActive(st); err != nil {
		return pubsub.ValidationReject, err
	}
	// [IGNORE] the builder has not reached its bid limit for the tuple (bid.slot, bid.parent_block_hash, bid.parent_block_root).
	bidLimit, err := st.BuilderBidLimit(bid.BuilderIndex())
	if err != nil {
		return pubsub.ValidationIgnore, err
	}
	bidKey := executionPayloadBidTupleKey(bid)
	if s.executionPayloadBidCount(bidKey) >= bidLimit {
		return pubsub.ValidationIgnore, nil
	}
	// [IGNORE] bid.value is less or equal than the builder's excess balance.
	if err := v.VerifyBuilderCanCoverBid(st); err != nil {
		return pubsub.ValidationIgnore, err
	}
	// [IGNORE] the parent's payload does not try to exit the builder.
	if err := v.VerifyBuilderNotExiting(st, func(root [32]byte) ([]*enginev1.BuilderExitRequest, error) {
		envelope, err := s.cfg.beaconDB.ExecutionPayloadEnvelope(ctx, root)
		if err != nil {
			return nil, err
		}
		if envelope == nil || envelope.Message == nil {
			return nil, nil
		}
		return envelope.Message.ExecutionRequests.GetBuilderExits(), nil
	}); err != nil {
		return pubsub.ValidationIgnore, err
	}
	// [REJECT] the bid signature is valid. Checked last, as in the spec, so a bid
	// that fails a transient [IGNORE] check is not counted and can be re-validated.
	if err := v.VerifySignature(st); err != nil {
		return pubsub.ValidationReject, err
	}
	if !s.acceptExecutionPayloadBid(signedBid, bidKey, bidLimit) {
		return pubsub.ValidationIgnore, nil
	}
	msg.ValidatorData = signedBid
	return pubsub.ValidationAccept, nil
}

func (s *Service) executionPayloadBidSubscriber(_ context.Context, msg proto.Message) error {
	signedBid, ok := msg.(*ethpb.SignedExecutionPayloadBid)
	if !ok {
		return errWrongMessage
	}
	if signedBid.Message == nil {
		return errNilMessage
	}
	s.cfg.operationNotifier.OperationFeed().Send(&feed.Event{
		Type: opfeed.ExecutionPayloadBidReceived,
		Data: &opfeed.ExecutionPayloadBidReceivedData{Bid: signedBid},
	})
	return nil
}

func executionPayloadBidTupleKey(bid interfaces.ROExecutionPayloadBid) string {
	parentHash := bid.ParentBlockHash()
	parentRoot := bid.ParentBlockRoot()
	b := append(bytesutil.Bytes32(uint64(bid.Slot())), bytesutil.Bytes32(uint64(bid.BuilderIndex()))...)
	b = append(b, parentHash[:]...)
	return string(append(b, parentRoot[:]...))
}

func (s *Service) executionPayloadBidCount(key string) uint64 {
	count, ok := s.executionPayloadBidCounts.Get(key)
	if !ok {
		return 0
	}
	return count.(uint64)
}

// The count and best bid are checked again under the lock, because the early checks run without it.
func (s *Service) acceptExecutionPayloadBid(signedBid *ethpb.SignedExecutionPayloadBid, key string, limit uint64) bool {
	s.executionPayloadBidCountLock.Lock()
	defer s.executionPayloadBidCountLock.Unlock()
	count := s.executionPayloadBidCount(key)
	if count >= limit || !s.highestExecutionPayloadBidCache.SetIfHigher(signedBid) {
		return false
	}
	s.executionPayloadBidCounts.Add(signedBid.Message.Slot, key, count+1)
	return true
}

// proposerDependentRoot returns the post-Fulu spec's proposer dep root for
// epoch(slot), anchored to parentBlockRoot's chain. DependentRootForEpoch maps
// the genesis-era underflow (epoch < 2) to the origin block root.
func (s *Service) proposerDependentRoot(parentBlockRoot [32]byte, slot primitives.Slot) ([32]byte, error) {
	previousEpoch := slots.ToEpoch(slot)
	if previousEpoch > 0 {
		previousEpoch = previousEpoch.Sub(1)
	}
	depRoot, err := s.cfg.chain.DependentRootForEpoch(parentBlockRoot, previousEpoch)
	if err != nil {
		return [32]byte{}, errors.Wrap(err, "dependent root for epoch")
	}
	return depRoot, nil
}

func (s *Service) isHighestExecutionPayloadBid(bid interfaces.ROExecutionPayloadBid) bool {
	cached, ok := s.highestExecutionPayloadBidCache.Get(bid.Slot(), bid.ParentBlockHash(), bid.ParentBlockRoot())
	if !ok {
		return true
	}
	return bid.Value() > cached.Message.Value
}
