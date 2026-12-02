package sync

import (
	"context"
	"fmt"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/feed"
	opfeed "github.com/OffchainLabs/prysm/v7/beacon-chain/core/feed/operation"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/transition"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/p2p"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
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

	signedBid, b, err := wrapGossipExecutionPayloadBid(m)
	if errors.Is(err, errWrongMessage) {
		return pubsub.ValidationReject, err
	}
	if err != nil {
		return pubsub.ValidationIgnore, err
	}
	v := s.newExecutionPayloadBidVerifier(b, verification.GossipExecutionPayloadBidRequirements)
	bid := b.Bid()

	// [REJECT] bid.block_hash != bid.parent_block_hash.
	if bid.BlockHash() == bid.ParentBlockHash() {
		return pubsub.ValidationReject, errors.New("bid block hash equals parent block hash")
	}

	// [IGNORE] local policy: this builder is blacklisted by the circuit breaker.
	if s.builderCircuitBreaker.Blacklisted(bid.BuilderIndex(), slots.ToEpoch(bid.Slot())) {
		return pubsub.ValidationIgnore, nil
	}

	// [IGNORE] this is the first signed bid seen with a valid signature from the given builder for the tuple (bid.slot, bid.parent_block_hash, bid.parent_block_root).
	// Cache is populated only after VerifySignature below; a hit here implies a valid-sig bid was already seen.
	tupleKey := executionPayloadBidTupleKey(bid)
	if s.hasSeenExecutionPayloadBid(tupleKey) {
		return pubsub.ValidationIgnore, nil
	}

	// [IGNORE] bid.slot is the current slot or the next slot.
	if err := v.VerifyCurrentOrNextSlot(); err != nil {
		return pubsub.ValidationIgnore, err
	}
	parentBlockRoot := bid.ParentBlockRoot()
	st := transition.NextSlotStateReadOnly(parentBlockRoot[:], bid.Slot())
	if st == nil || st.Slot() != bid.Slot() {
		return pubsub.ValidationIgnore, nil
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
	// [REJECT] bid.builder_index is a valid/active builder index.
	if err := v.VerifyBuilderActive(st); err != nil {
		return pubsub.ValidationReject, err
	}
	// [REJECT] the builder version is PAYLOAD_BUILDER_VERSION.
	if err := v.VerifyBuilderVersion(st); err != nil {
		return pubsub.ValidationReject, err
	}
	// [REJECT] bid.execution_payment is zero.
	if err := v.VerifyExecutionPaymentZero(); err != nil {
		return pubsub.ValidationReject, err
	}
	// [IGNORE] bid.fee_recipient matches the fee_recipient from the proposer's SignedProposerPreferences associated with bid.slot.
	// Preferences are not checked for equivocations, so a mismatch is not provably the builder's fault.
	if err := v.VerifyFeeRecipientMatches(pref.FeeRecipient[:]); err != nil {
		return pubsub.ValidationIgnore, err
	}
	// [REJECT] len(bid.blob_kzg_commitments) <= get_blob_parameters(compute_epoch_at_slot(bid.slot)).max_blobs_per_block.
	if err := v.VerifyBlobKzgCommitmentsLimit(); err != nil {
		return pubsub.ValidationReject, err
	}
	// [REJECT] bid.prev_randao == get_randao_mix(parent_state, get_current_epoch(parent_state)).
	if err := v.VerifyPrevRandao(st); err != nil {
		return pubsub.ValidationReject, err
	}
	// [IGNORE] the bid's inclusion list bits are inclusive of the timely inclusion lists of bid.slot - 1 (Heze).
	inclusive, err := s.isInclusionListBitsInclusive(ctx, st, bid)
	if err != nil {
		return pubsub.ValidationIgnore, err
	}
	if !inclusive {
		return pubsub.ValidationIgnore, errors.New("bid inclusion list bits are not inclusive")
	}
	if err := v.VerifySignature(st); err != nil {
		return pubsub.ValidationReject, err
	}
	s.setSeenExecutionPayloadBid(bid.Slot(), tupleKey)
	// [IGNORE] this bid is the highest value bid seen for the tuple (bid.slot, bid.parent_block_hash, bid.parent_block_root).
	if !s.isHighestExecutionPayloadBid(bid) {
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
		if envelope == nil || envelope.IsNil() {
			return nil, nil
		}
		env, err := envelope.Envelope()
		if err != nil {
			return nil, err
		}
		return env.ExecutionRequests().GetBuilderExits(), nil
	}); err != nil {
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
	// [REJECT] bid.slot is greater than the slot of the block with root bid.parent_block_root.
	parentSlot, err := s.cfg.chain.RecentBlockSlot(parentBlockRoot)
	if err != nil {
		return pubsub.ValidationIgnore, err
	}
	if err := v.VerifyBidSlotHigherThanParent(parentSlot); err != nil {
		return pubsub.ValidationReject, err
	}
	msg.ValidatorData = signedBid
	return pubsub.ValidationAccept, nil
}

func (s *Service) executionPayloadBidSubscriber(_ context.Context, msg proto.Message) error {
	var (
		b    interfaces.ROSignedExecutionPayloadBid
		data any
		err  error
	)

	switch signedBid := msg.(type) {
	case *ethpb.SignedExecutionPayloadBid:
		if signedBid.Message == nil {
			return errNilMessage
		}
		b, err = blocks.WrappedROSignedExecutionPayloadBid(signedBid)
		data = &opfeed.ExecutionPayloadBidReceivedData{Bid: signedBid}
	case *ethpb.SignedExecutionPayloadBidHeze:
		if signedBid.Message == nil {
			return errNilMessage
		}
		b, err = blocks.WrappedROSignedExecutionPayloadBidHeze(signedBid)
		data = &opfeed.ExecutionPayloadBidHezeReceivedData{Bid: signedBid}
	default:
		return errWrongMessage
	}
	if err != nil {
		return fmt.Errorf("wrapping signed execution payload bid: %w", err)
	}
	s.highestExecutionPayloadBidCache.SetIfHigher(b)
	s.cfg.operationNotifier.OperationFeed().Send(&feed.Event{
		Type: opfeed.ExecutionPayloadBidReceived,
		Data: data,
	})
	return nil
}

// isInclusionListBitsInclusive runs is_inclusion_list_bits_inclusive for the inclusion lists of bid.slot - 1. It is true before Heze.
func (s *Service) isInclusionListBitsInclusive(ctx context.Context, st state.ReadOnlyBeaconState, bid interfaces.ROExecutionPayloadBid) (bool, error) {
	if bid.Slot() == 0 || slots.ToEpoch(bid.Slot()-1) < params.BeaconConfig().HezeForkEpoch {
		return true, nil
	}
	ilSlot := bid.Slot() - 1
	committee, err := helpers.InclusionListCommittee(ctx, st, ilSlot)
	if err != nil {
		return false, errors.Wrap(err, "inclusion list committee")
	}
	dependentRoot, err := s.proposerDependentRoot(bid.ParentBlockRoot(), ilSlot)
	if err != nil {
		return false, err
	}
	return s.cfg.chain.InclusionListStore().IsBitsInclusive(committee, ilSlot, dependentRoot, bid.InclusionListBits(), true), nil
}

func executionPayloadBidTupleKey(bid interfaces.ROExecutionPayloadBid) string {
	parentHash := bid.ParentBlockHash()
	parentRoot := bid.ParentBlockRoot()
	b := append(bytesutil.Bytes32(uint64(bid.Slot())), bytesutil.Bytes32(uint64(bid.BuilderIndex()))...)
	b = append(b, parentHash[:]...)
	return string(append(b, parentRoot[:]...))
}

func (s *Service) hasSeenExecutionPayloadBid(key string) bool {
	_, seen := s.seenExecutionPayloadBidCache.Get(key)
	return seen
}

func (s *Service) setSeenExecutionPayloadBid(slot primitives.Slot, key string) {
	s.seenExecutionPayloadBidCache.Add(slot, key, true)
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
	return bid.Value() > cached.Bid().Value()
}

// wrapGossipExecutionPayloadBid wraps a decoded bid.
func wrapGossipExecutionPayloadBid(m any) (proto.Message, interfaces.ROSignedExecutionPayloadBid, error) {
	hezeEpoch := params.BeaconConfig().HezeForkEpoch
	switch signedBid := m.(type) {
	case *ethpb.SignedExecutionPayloadBid:
		if signedBid.Message != nil && slots.ToEpoch(signedBid.Message.Slot) >= hezeEpoch {
			return nil, nil, errors.Wrap(errWrongMessage, "Gloas bid for a slot at or after the Heze fork")
		}
		b, err := blocks.WrappedROSignedExecutionPayloadBid(signedBid)
		return signedBid, b, err
	case *ethpb.SignedExecutionPayloadBidHeze:
		if signedBid.Message != nil && slots.ToEpoch(signedBid.Message.Slot) < hezeEpoch {
			return nil, nil, errors.Wrap(errWrongMessage, "Heze bid for a slot before the Heze fork")
		}
		b, err := blocks.WrappedROSignedExecutionPayloadBidHeze(signedBid)
		return signedBid, b, err
	default:
		return nil, nil, errWrongMessage
	}
}
