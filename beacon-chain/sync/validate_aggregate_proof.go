package sync

import (
	"context"
	"fmt"
	"slices"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/blockchain"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/blocks"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/feed"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/feed/operation"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/signing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/config/features"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/crypto/bls"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	"github.com/OffchainLabs/prysm/v7/monitoring/tracing"
	"github.com/OffchainLabs/prysm/v7/monitoring/tracing/trace"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	prysmTime "github.com/OffchainLabs/prysm/v7/time"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	pubsub "github.com/libp2p/go-libp2p-pubsub"
	"github.com/libp2p/go-libp2p/core/peer"
	"github.com/pkg/errors"
)

// validateAggregateAndProof verifies the aggregated signature and the selection proof is valid before forwarding to the
// network and downstream services.
func (s *Service) validateAggregateAndProof(ctx context.Context, pid peer.ID, msg *pubsub.Message) (pubsub.ValidationResult, error) {
	receivedTime := prysmTime.Now()
	if pid == s.cfg.p2p.PeerID() {
		return pubsub.ValidationAccept, nil
	}

	ctx, span := trace.StartSpan(ctx, "sync.validateAggregateAndProof")
	defer span.End()

	// To process the following it requires the recent blocks to be present in the database, so we'll skip
	// validating or processing aggregated attestations until fully synced.
	if s.cfg.initialSync.Syncing() {
		return pubsub.ValidationIgnore, nil
	}

	raw, err := s.decodePubsubMessage(msg)
	if err != nil {
		tracing.AnnotateError(span, err)
		return pubsub.ValidationReject, err
	}
	m, ok := raw.(ethpb.SignedAggregateAttAndProof)
	if !ok {
		return pubsub.ValidationReject, errors.Errorf("invalid message type: %T", raw)
	}
	if m.AggregateAttestationAndProof() == nil {
		return pubsub.ValidationReject, errNilMessage
	}

	aggregate := m.AggregateAttestationAndProof().AggregateVal()
	if err := helpers.ValidateNilAttestation(aggregate); err != nil {
		return pubsub.ValidationReject, err
	}
	data := aggregate.GetData()
	// Do not process slot 0 aggregates.
	if data.Slot == 0 {
		return pubsub.ValidationIgnore, nil
	}

	// Broadcast the aggregated attestation on a feed to notify other services in the beacon node
	// of a received aggregated attestation.
	s.cfg.attestationNotifier.OperationFeed().Send(&feed.Event{
		Type: operation.AggregatedAttReceived,
		Data: &operation.AggregatedAttReceivedData{
			Attestation: m.AggregateAttestationAndProof(),
		},
	})

	if err := helpers.ValidateSlotTargetEpoch(data); err != nil {
		return pubsub.ValidationReject, err
	}

	// Attestation's slot is within ATTESTATION_PROPAGATION_SLOT_RANGE and early attestation
	// processing tolerance.
	if err := helpers.ValidateAttestationTime(
		data.Slot,
		s.cfg.clock.GenesisTime(),
		earlyAttestationProcessingTolerance,
	); err != nil {
		tracing.AnnotateError(span, err)
		return pubsub.ValidationIgnore, err
	}

	// Verify this is the first aggregate received from the aggregator with index and slot.
	if s.hasSeenAggregatorIndexEpoch(data.Target.Epoch, m.AggregateAttestationAndProof().GetAggregatorIndex()) {
		return pubsub.ValidationIgnore, nil
	}
	// Check that the block being voted on isn't invalid.
	if s.hasBadBlock(bytesutil.ToBytes32(data.BeaconBlockRoot)) ||
		s.hasBadBlock(bytesutil.ToBytes32(data.Target.Root)) {
		attBadBlockCount.Inc()
		return pubsub.ValidationReject, errors.New("bad block referenced in attestation data")
	}

	if features.Get().EnableExperimentalAttestationPool {
		// It is possible that some aggregate in the pool already covers all bits
		// of this aggregate, in which case we can ignore it.
		isRedundant, err := s.cfg.attestationCache.AggregateIsRedundant(aggregate)
		if err != nil {
			tracing.AnnotateError(span, err)
			return pubsub.ValidationIgnore, err
		}
		if isRedundant {
			return pubsub.ValidationIgnore, nil
		}
	} else {
		// Verify aggregate attestation has not already been seen via aggregate gossip, within a block, or through the creation locally.
		seen, err := s.cfg.attPool.HasAggregatedAttestation(aggregate)
		if err != nil {
			tracing.AnnotateError(span, err)
			return pubsub.ValidationIgnore, err
		}
		if seen {
			return pubsub.ValidationIgnore, nil
		}
	}

	// Verify the block being voted on is in the beacon chain.
	// If not, store this attestation in the map of pending attestations.
	if blockRoot := bytesutil.ToBytes32(data.BeaconBlockRoot); !s.hasBlockAndState(ctx, blockRoot) {
		verified := false
		if s.shouldVerifyForUnknownBlock(blockRoot, data.Target) {
			res, err := s.validateAggregatedAttWithTargetState(ctx, m)
			if res == pubsub.ValidationReject {
				return res, err
			}
			verified = res == pubsub.ValidationAccept
		}
		s.savePendingAggregate(pid, m)
		s.requestBlockForPendingAtt(pid, blockRoot, verified)
		return pubsub.ValidationIgnore, nil
	}

	validationRes, err := s.validateAggregatedAtt(ctx, m)
	if validationRes != pubsub.ValidationAccept {
		return validationRes, err
	}

	if first := s.setAggregatorIndexEpochSeen(data.Target.Epoch, m.AggregateAttestationAndProof().GetAggregatorIndex()); !first {
		return pubsub.ValidationIgnore, nil
	}

	msg.ValidatorData = m

	aggregateAttestationVerificationGossipSummary.Observe(float64(prysmTime.Since(receivedTime).Milliseconds()))

	return pubsub.ValidationAccept, nil
}

// validateAggregatedAtt runs all the aggregate checks, including the signatures. The attested block must be known.
func (s *Service) validateAggregatedAtt(ctx context.Context, signed ethpb.SignedAggregateAttAndProof) (pubsub.ValidationResult, error) {
	ctx, span := trace.StartSpan(ctx, "sync.validateAggregatedAtt")
	defer span.End()

	set, result, err := s.validateAggregatedAttExceptSignatures(ctx, signed)
	if result != pubsub.ValidationAccept {
		return result, fmt.Errorf("validate aggregated att except signatures: %w", err)
	}

	result, err = s.validateWithBatchVerifier(ctx, "aggregate", set)
	if err != nil {
		return result, fmt.Errorf("validate with batch verifier: %w", err)
	}

	return result, nil
}

// validateAggregatedAttExceptSignatures runs all the aggregate checks except the signatures. The attested block must be known.
// If the result is accept, it returns the signatures left to verify.
func (s *Service) validateAggregatedAttExceptSignatures(ctx context.Context, signed ethpb.SignedAggregateAttAndProof) (*bls.SignatureBatch, pubsub.ValidationResult, error) {
	ctx, span := trace.StartSpan(ctx, "sync.validateAggregatedAttExceptSignatures")
	defer span.End()

	aggregate := signed.AggregateAttestationAndProof().AggregateVal()
	data := aggregate.GetData()

	// Verify attestation target root is consistent with the head root.
	// This verification is not in the spec, however we guard against it as it opens us up
	// to weird edge cases during verification. The attestation technically could be used to add value to a block,
	// but it's invalid in the spirit of the protocol. Here we choose safety over profit.
	if err := s.cfg.chain.VerifyLmdFfgConsistency(ctx, aggregate); err != nil {
		tracing.AnnotateError(span, err)
		attBadLmdConsistencyCount.Inc()
		return nil, pubsub.ValidationReject, fmt.Errorf("verify lmd ffg consistency: %w", err)
	}

	// Verify current finalized checkpoint is an ancestor of the block defined by the attestation's beacon block root.
	if !s.cfg.chain.InForkchoice(bytesutil.ToBytes32(data.BeaconBlockRoot)) {
		tracing.AnnotateError(span, blockchain.ErrNotDescendantOfFinalized)
		return nil, pubsub.ValidationIgnore, fmt.Errorf("block root %#x: %w", data.BeaconBlockRoot, blockchain.ErrNotDescendantOfFinalized)
	}

	if result, err := s.validateGloasCommitteeIndexForKnownBlock(ctx, aggregate); result != pubsub.ValidationAccept {
		tracing.AnnotateError(span, err)
		return nil, result, fmt.Errorf("validate gloas committee index for known block: %w", err)
	}

	set, result, err := s.validateAggregatedAttWithTargetStateExceptSignatures(ctx, signed)
	if result != pubsub.ValidationAccept {
		return nil, result, fmt.Errorf("validate aggregated att with target state except signatures: %w", err)
	}

	return set, result, nil
}

// validateAggregatedAttWithTargetState runs the aggregate checks that only depend on the target checkpoint state,
// including all signatures. It does not require the attested block to be known.
func (s *Service) validateAggregatedAttWithTargetState(ctx context.Context, signed ethpb.SignedAggregateAttAndProof) (pubsub.ValidationResult, error) {
	ctx, span := trace.StartSpan(ctx, "sync.validateAggregatedAttWithTargetState")
	defer span.End()

	set, result, err := s.validateAggregatedAttWithTargetStateExceptSignatures(ctx, signed)
	if result != pubsub.ValidationAccept {
		return result, fmt.Errorf("validate aggregated att with target state except signatures: %w", err)
	}

	result, err = s.validateWithBatchVerifier(ctx, "aggregate", set)
	if err != nil {
		return result, fmt.Errorf("validate with batch verifier: %w", err)
	}

	return result, nil
}

// validateAggregatedAttWithTargetStateExceptSignatures runs the aggregate checks that only depend on the target checkpoint state,
// except the signatures. If the result is accept, it returns the signatures left to verify.
func (s *Service) validateAggregatedAttWithTargetStateExceptSignatures(ctx context.Context, signed ethpb.SignedAggregateAttAndProof) (*bls.SignatureBatch, pubsub.ValidationResult, error) {
	ctx, span := trace.StartSpan(ctx, "sync.validateAggregatedAttWithTargetStateExceptSignatures")
	defer span.End()

	aggregateAndProof := signed.AggregateAttestationAndProof()
	aggregatorIndex := aggregateAndProof.GetAggregatorIndex()
	aggregate := aggregateAndProof.AggregateVal()
	data := aggregate.GetData()

	bs, err := s.cfg.chain.AttestationTargetState(ctx, data.Target)
	if err != nil {
		tracing.AnnotateError(span, err)
		return nil, pubsub.ValidationIgnore, fmt.Errorf("attestation target state: %w", err)
	}

	committeeIndex, _, result, err := s.validateCommitteeIndexAndCount(ctx, aggregate, bs)
	if result != pubsub.ValidationAccept {
		wrappedErr := errors.Wrapf(err, "could not validate committee index")
		tracing.AnnotateError(span, wrappedErr)
		return nil, result, wrappedErr
	}

	committee, err := helpers.BeaconCommitteeFromState(ctx, bs, aggregate.GetData().Slot, committeeIndex)
	if err != nil {
		tracing.AnnotateError(span, err)
		return nil, pubsub.ValidationIgnore, fmt.Errorf("beacon committee from state: %w", err)
	}

	// Verify number of aggregation bits matches the committee size.
	if err = helpers.VerifyBitfieldLength(aggregate.GetAggregationBits(), uint64(len(committee))); err != nil {
		tracing.AnnotateError(span, err)
		return nil, pubsub.ValidationReject, fmt.Errorf("verify bitfield length: %w", err)
	}

	// Verify validator index is within the beacon committee.
	result, err = s.validateIndexInCommittee(ctx, aggregate, aggregatorIndex, committee)
	if result != pubsub.ValidationAccept {
		wrappedErr := errors.Wrapf(err, "could not validate index in committee")
		tracing.AnnotateError(span, wrappedErr)
		return nil, result, wrappedErr
	}

	// Verify selection proof reflects to the right validator.
	selectionSigSet, err := validateSelectionIndex(
		ctx,
		bs,
		data.Slot,
		committee,
		aggregatorIndex,
		aggregateAndProof.GetSelectionProof(),
	)
	if err != nil {
		wrappedErr := errors.Wrapf(err, "could not validate selection for validator %d", aggregateAndProof.GetAggregatorIndex())
		tracing.AnnotateError(span, wrappedErr)
		attBadSelectionProofCount.Inc()
		return nil, pubsub.ValidationReject, wrappedErr
	}

	// Verify selection signature, aggregator signature and attestation signature are valid.
	// We use batch verify here to save compute.
	aggregatorSigSet, err := aggSigSet(bs, signed)
	if err != nil {
		wrappedErr := errors.Wrapf(err, "could not get aggregator sig set %d", aggregatorIndex)
		tracing.AnnotateError(span, wrappedErr)
		return nil, pubsub.ValidationIgnore, wrappedErr
	}
	attSigSet, err := blocks.AttestationSignatureBatch(ctx, bs, []ethpb.Att{aggregate})
	if err != nil {
		wrappedErr := errors.Wrapf(err, "could not verify aggregator signature %d", aggregatorIndex)
		tracing.AnnotateError(span, wrappedErr)
		return nil, pubsub.ValidationIgnore, wrappedErr
	}
	set := bls.NewSet()
	set.Join(selectionSigSet).Join(aggregatorSigSet).Join(attSigSet)

	return set, pubsub.ValidationAccept, nil
}

// Returns true if the node has received aggregate for the aggregator with index and target epoch.
func (s *Service) hasSeenAggregatorIndexEpoch(epoch primitives.Epoch, aggregatorIndex primitives.ValidatorIndex) bool {
	b := append(bytesutil.Bytes32(uint64(epoch)), bytesutil.Bytes32(uint64(aggregatorIndex))...)

	s.seenAggregatedAttestationLock.RLock()
	defer s.seenAggregatedAttestationLock.RUnlock()

	_, seen := s.seenAggregatedAttestationCache.Get(string(b))
	return seen
}

// Set aggregate's aggregator index target epoch as seen.
// Returns true if this is the first time seeing this aggregator index and epoch.
func (s *Service) setAggregatorIndexEpochSeen(epoch primitives.Epoch, aggregatorIndex primitives.ValidatorIndex) bool {
	b := append(bytesutil.Bytes32(uint64(epoch)), bytesutil.Bytes32(uint64(aggregatorIndex))...)

	s.seenAggregatedAttestationLock.Lock()
	defer s.seenAggregatedAttestationLock.Unlock()

	_, seen := s.seenAggregatedAttestationCache.Get(string(b))
	if seen {
		return false
	}
	s.seenAggregatedAttestationCache.Add(string(b), true)
	return true
}

// This validates the bitfield is correct and aggregator's index in state is within the beacon committee.
// It implements the following checks from the consensus spec:
//   - [REJECT] The committee index is within the expected range -- i.e. `aggregate.data.index < get_committee_count_per_slot(state, aggregate.data.target.epoch)`.
//   - [REJECT] The number of aggregation bits matches the committee size --
//     i.e. len(aggregate.aggregation_bits) == len(get_beacon_committee(state, aggregate.data.slot, aggregate.data.index)).
//   - [REJECT] The aggregate attestation has participants -- that is, len(get_attesting_indices(state, aggregate.data, aggregate.aggregation_bits)) >= 1.
//   - [REJECT] The aggregator's validator index is within the committee --
//     i.e. `aggregate_and_proof.aggregator_index in get_beacon_committee(state, aggregate.data.slot, aggregate.data.index)`.
func (s *Service) validateIndexInCommittee(ctx context.Context, a ethpb.Att, validatorIndex primitives.ValidatorIndex, committee []primitives.ValidatorIndex) (pubsub.ValidationResult, error) {
	_, span := trace.StartSpan(ctx, "sync.validateIndexInCommittee")
	defer span.End()

	if a.GetAggregationBits().Count() == 0 {
		return pubsub.ValidationReject, errors.New("no attesting indices")
	}

	var withinCommittee bool
	if slices.Contains(committee, validatorIndex) {
		withinCommittee = true
	}
	if !withinCommittee {
		return pubsub.ValidationReject, fmt.Errorf("validator index %d is not within the committee: %v",
			validatorIndex, committee)
	}
	return pubsub.ValidationAccept, nil
}

// This validates selection proof by validating it's from the correct validator index of the slot.
// It does not verify the selection proof, it returns the signature set of selection proof which can be used for batch verify.
func validateSelectionIndex(
	ctx context.Context,
	bs state.ReadOnlyBeaconState,
	slot primitives.Slot,
	committee []primitives.ValidatorIndex,
	validatorIndex primitives.ValidatorIndex,
	proof []byte,
) (*bls.SignatureBatch, error) {
	_, span := trace.StartSpan(ctx, "sync.validateSelectionIndex")
	defer span.End()

	aggregator, err := helpers.IsAggregator(uint64(len(committee)), proof)
	if err != nil {
		return nil, err
	}
	if !aggregator {
		return nil, fmt.Errorf("validator is not an aggregator for slot %d", slot)
	}

	domain := params.BeaconConfig().DomainSelectionProof
	epoch := slots.ToEpoch(slot)

	v, err := bs.ValidatorAtIndexReadOnly(validatorIndex)
	if err != nil {
		return nil, err
	}
	pk := v.PublicKey()
	publicKey, err := bls.PublicKeyFromBytes(pk[:])
	if err != nil {
		return nil, err
	}

	d, err := signing.Domain(bs.Fork(), epoch, domain, bs.GenesisValidatorsRoot())
	if err != nil {
		return nil, err
	}
	sszUint := primitives.SSZUint64(slot)
	root, err := signing.ComputeSigningRoot(&sszUint, d)
	if err != nil {
		return nil, err
	}
	return &bls.SignatureBatch{
		Signatures:   [][]byte{proof},
		PublicKeys:   []bls.PublicKey{publicKey},
		Messages:     [][32]byte{root},
		Descriptions: []string{signing.SelectionProof},
	}, nil
}

// This returns aggregator signature set which can be used to batch verify.
func aggSigSet(s state.ReadOnlyBeaconState, a ethpb.SignedAggregateAttAndProof) (*bls.SignatureBatch, error) {
	aggregateAndProof := a.AggregateAttestationAndProof()

	v, err := s.ValidatorAtIndexReadOnly(aggregateAndProof.GetAggregatorIndex())
	if err != nil {
		return nil, err
	}
	pk := v.PublicKey()
	publicKey, err := bls.PublicKeyFromBytes(pk[:])
	if err != nil {
		return nil, err
	}

	epoch := slots.ToEpoch(aggregateAndProof.AggregateVal().GetData().Slot)
	d, err := signing.Domain(s.Fork(), epoch, params.BeaconConfig().DomainAggregateAndProof, s.GenesisValidatorsRoot())
	if err != nil {
		return nil, err
	}
	root, err := signing.ComputeSigningRoot(aggregateAndProof, d)
	if err != nil {
		return nil, err
	}
	return &bls.SignatureBatch{
		Signatures:   [][]byte{a.GetSignature()},
		PublicKeys:   []bls.PublicKey{publicKey},
		Messages:     [][32]byte{root},
		Descriptions: []string{signing.AggregatorSignature},
	}, nil
}
