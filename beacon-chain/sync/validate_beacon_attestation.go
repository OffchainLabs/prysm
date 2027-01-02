package sync

import (
	"context"
	"encoding/binary"
	"fmt"
	"reflect"
	"slices"
	"time"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/blockchain"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/blocks"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/feed"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/feed/operation"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/izar"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/p2p"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/slasher/types"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	"github.com/OffchainLabs/prysm/v7/monitoring/tracing"
	"github.com/OffchainLabs/prysm/v7/monitoring/tracing/trace"
	eth "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1/attestation"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	pubsub "github.com/libp2p/go-libp2p-pubsub"
	"github.com/libp2p/go-libp2p/core/peer"
	"github.com/pkg/errors"
)

var errGloasCommitteeIndex = errors.New("attestation data's committee index must be < 2")

// Validation
// - The block being voted for (attestation.data.beacon_block_root) passes validation.
// - The attestation's committee index (attestation.data.index) is for the correct subnet.
// - The attestation is unaggregated -- that is, it has exactly one participating validator (len(get_attesting_indices(state, attestation.data, attestation.aggregation_bits)) == 1).
// - attestation.data.slot is within the last ATTESTATION_PROPAGATION_SLOT_RANGE slots (attestation.data.slot + ATTESTATION_PROPAGATION_SLOT_RANGE >= current_slot >= attestation.data.slot).
// - The signature of attestation is valid.
func (s *Service) validateCommitteeIndexBeaconAttestation(
	ctx context.Context,
	pid peer.ID,
	msg *pubsub.Message,
) (pubsub.ValidationResult, error) {
	start := time.Now()
	defer func() {
		attestationVerificationGossipSummary.Observe(float64(time.Since(start).Milliseconds()))
	}()

	if pid == s.cfg.p2p.PeerID() {
		return pubsub.ValidationAccept, nil
	}
	// Attestation processing requires the target block to be present in the database, so we'll skip
	// validating or processing attestations until fully synced.
	if s.cfg.initialSync.Syncing() {
		return pubsub.ValidationIgnore, nil
	}

	ctx, span := trace.StartSpan(ctx, "sync.validateCommitteeIndexBeaconAttestation")
	defer span.End()

	if msg.Topic == nil {
		return pubsub.ValidationReject, p2p.ErrInvalidTopic
	}

	m, err := s.decodePubsubMessage(msg)
	if err != nil {
		tracing.AnnotateError(span, err)
		return pubsub.ValidationReject, err
	}

	att, ok := m.(eth.Att)
	if !ok {
		return pubsub.ValidationReject, errWrongMessage
	}
	if err := helpers.ValidateNilAttestation(att); err != nil {
		return pubsub.ValidationReject, wrapAttestationError(err, att)
	}

	data := att.GetData()

	// Do not process slot 0 attestations.
	if data.Slot == 0 {
		return pubsub.ValidationIgnore, nil
	}

	// Attestation's slot is within ATTESTATION_PROPAGATION_SLOT_RANGE and early attestation
	// processing tolerance.
	if err := helpers.ValidateAttestationTime(data.Slot, s.cfg.clock.GenesisTime(), earlyAttestationProcessingTolerance); err != nil {
		tracing.AnnotateError(span, err)
		return pubsub.ValidationIgnore, err
	}
	if err := helpers.ValidateSlotTargetEpoch(data); err != nil {
		return pubsub.ValidationReject, wrapAttestationError(err, att)
	}

	committeeIndex := att.GetCommitteeIndex()

	// Generate cache key for unaggregated attestation tracking
	attKey, err := generateUnaggregatedAttCacheKey(att)
	if err != nil {
		log.WithError(err).Error("Could not generate cache key for attestation tracking")
		return pubsub.ValidationIgnore, nil
	}

	if !s.slasherEnabled {
		// Verify this the first attestation received for the participating validator for the slot. This verification is here to return early if we've already seen this attestation.
		// This verification is carried again later after all other validations to avoid TOCTOU issues.
		if s.hasSeenUnaggregatedAtt(attKey) {
			return pubsub.ValidationIgnore, nil
		}
		// Reject an attestation if it references an invalid block.
		if s.hasBadBlock(bytesutil.ToBytes32(data.BeaconBlockRoot)) ||
			s.hasBadBlock(bytesutil.ToBytes32(data.Target.Root)) {
			attBadBlockCount.Inc()
			return pubsub.ValidationReject, wrapAttestationError(errors.New("attestation data references bad block root"), att)
		}
	}

	if err := validateAttestationDataIndex(att); err != nil {
		return pubsub.ValidationReject, wrapAttestationError(err, att)
	}
	if att.Version() >= version.Izar && data.Target.Epoch < params.BeaconConfig().IzarForkEpoch {
		return pubsub.ValidationIgnore, nil
	}

	// Verify the block being voted and the processed state is in beaconDB and the block has passed validation if it's in the beaconDB.
	blockRoot := bytesutil.ToBytes32(data.BeaconBlockRoot)
	if !s.hasBlockAndState(ctx, blockRoot) {
		verified := false
		if s.shouldVerifyForUnknownBlock(blockRoot, data.Target) {
			_, res, err := s.validateUnaggregatedAttWithTargetState(ctx, att, *msg.Topic)
			if res == pubsub.ValidationReject {
				return res, err
			}
			verified = res == pubsub.ValidationAccept
		}
		s.savePendingAtt(pid, att)
		s.requestBlockForPendingAtt(pid, blockRoot, verified)
		return pubsub.ValidationIgnore, nil
	}
	// Block exists - verify it's in forkchoice (i.e., it's a descendant of the finalized checkpoint)
	if !s.cfg.chain.InForkchoice(blockRoot) {
		tracing.AnnotateError(span, blockchain.ErrNotDescendantOfFinalized)
		return pubsub.ValidationIgnore, blockchain.ErrNotDescendantOfFinalized
	}
	if err = s.cfg.chain.VerifyLmdFfgConsistency(ctx, att); err != nil {
		tracing.AnnotateError(span, err)
		attBadLmdConsistencyCount.Inc()
		return pubsub.ValidationReject, wrapAttestationError(err, att)
	}
	if res, err := s.validateGloasCommitteeIndexForKnownBlock(ctx, att); res != pubsub.ValidationAccept {
		return res, wrapAttestationError(err, att)
	}
	if att.Version() >= version.Izar && !s.blockStateHoldsAttestingSet(blockRoot, data.Target.Epoch) {
		return pubsub.ValidationIgnore, nil
	}

	attForValidation, validationRes, err := s.validateUnaggregatedAttWithTargetState(ctx, att, *msg.Topic)
	if validationRes != pubsub.ValidationAccept {
		return validationRes, err
	}

	// The event feed and the slasher take BLS attestations.
	if att.Version() >= version.Izar {
		if first := s.setSeenUnaggregatedAtt(attKey); !first {
			return pubsub.ValidationIgnore, nil
		}
		msg.ValidatorData = attForValidation
		return pubsub.ValidationAccept, nil
	}

	var (
		eventType feed.EventType
		eventData any
	)
	if singleAtt, ok := att.(*eth.SingleAttestation); ok {
		eventType = operation.SingleAttReceived
		eventData = &operation.SingleAttReceivedData{
			Attestation: singleAtt,
		}
	} else {
		eventType = operation.UnaggregatedAttReceived
		eventData = &operation.UnAggregatedAttReceivedData{
			Attestation: att,
		}
	}

	if s.slasherEnabled {
		// Feed the indexed attestation to slasher if enabled. This action
		// is done in the background to avoid adding more load to this critical code path.
		go func() {
			// Using a different context to prevent timeouts as this operation can be expensive
			// and we want to avoid affecting the critical code path.
			ctx := context.TODO()
			preState, err := s.cfg.chain.AttestationTargetState(ctx, data.Target)
			if err != nil {
				log.WithError(err).Error("Could not retrieve pre state")
				tracing.AnnotateError(span, err)
				return
			}
			committee, err := helpers.BeaconCommitteeFromState(ctx, preState, data.Slot, committeeIndex)
			if err != nil {
				log.WithError(err).Error("Could not get attestation committee")
				tracing.AnnotateError(span, err)
				return
			}
			indexedAtt, err := attestation.ConvertToIndexed(ctx, attForValidation, committee)
			if err != nil {
				log.WithError(err).Error("Could not convert to indexed attestation")
				tracing.AnnotateError(span, err)
				return
			}
			s.cfg.slasherAttestationsFeed.Send(&types.WrappedIndexedAtt{IndexedAtt: indexedAtt})
		}()
	}

	// Notify other services in the beacon node
	s.cfg.attestationNotifier.OperationFeed().Send(&feed.Event{
		Type: eventType,
		Data: eventData,
	})

	if first := s.setSeenUnaggregatedAtt(attKey); !first {
		// Another concurrent validation processed the same attestation meanwhile
		return pubsub.ValidationIgnore, nil
	}

	// Attach final validated attestation to the message for further pipeline use
	msg.ValidatorData = attForValidation

	return pubsub.ValidationAccept, nil
}

// validateUnaggregatedAttWithTargetState runs the attestation checks that only depend on the target checkpoint state,
// including the signature. It does not require the attested block to be known. It returns the attestation in the
// format used by the pool and signature verification.
func (s *Service) validateUnaggregatedAttWithTargetState(ctx context.Context, att eth.Att, topic string) (eth.Att, pubsub.ValidationResult, error) {
	ctx, span := trace.StartSpan(ctx, "sync.validateUnaggregatedAttWithTargetState")
	defer span.End()

	data := att.GetData()
	preState, err := s.cfg.chain.AttestationTargetState(ctx, data.Target)
	if err != nil {
		tracing.AnnotateError(span, err)
		return nil, pubsub.ValidationIgnore, err
	}

	validationRes, err := s.validateUnaggregatedAttTopic(ctx, att, preState, topic)
	if validationRes != pubsub.ValidationAccept {
		return nil, validationRes, wrapAttestationError(err, att)
	}

	committee, err := helpers.BeaconCommitteeFromState(ctx, preState, data.Slot, att.GetCommitteeIndex())
	if err != nil {
		tracing.AnnotateError(span, err)
		return nil, pubsub.ValidationIgnore, err
	}

	validationRes, err = validateAttesterData(ctx, att, committee)
	if validationRes != pubsub.ValidationAccept {
		return nil, validationRes, wrapAttestationError(err, att)
	}

	if single, ok := att.(*eth.SingleAttestationIzar); ok {
		if err := izar.VerifySingleAttestationSignature(preState, single); err != nil {
			attBadSignatureBatchCount.Inc()
			return nil, pubsub.ValidationReject, wrapAttestationError(err, att)
		}
		return single, pubsub.ValidationAccept, nil
	}

	attForValidation := att
	if att.Version() >= version.Electra {
		singleAtt, ok := att.(*eth.SingleAttestation)
		if !ok {
			return nil, pubsub.ValidationIgnore, fmt.Errorf(
				"attestation has wrong type (expected %T, got %T)",
				&eth.SingleAttestation{}, att,
			)
		}
		attForValidation = singleAtt.ToAttestationElectra(committee)
	}

	validationRes, err = s.validateUnaggregatedAttWithState(ctx, attForValidation, preState)
	if validationRes != pubsub.ValidationAccept {
		return nil, validationRes, wrapAttestationError(err, att)
	}

	return attForValidation, pubsub.ValidationAccept, nil
}

// This validates beacon unaggregated attestation has correct topic string.
func (s *Service) validateUnaggregatedAttTopic(ctx context.Context, a eth.Att, bs state.ReadOnlyBeaconState, t string) (pubsub.ValidationResult, error) {
	ctx, span := trace.StartSpan(ctx, "sync.validateUnaggregatedAttTopic")
	defer span.End()

	_, valCount, result, err := s.validateCommitteeIndexAndCount(ctx, a, bs)
	if result != pubsub.ValidationAccept {
		return result, err
	}
	subnet := helpers.ComputeSubnetForAttestation(valCount, a)
	format := p2p.GossipTypeMapping[reflect.TypeFor[*eth.Attestation]()]
	digest := s.currentForkDigest()
	expected := fmt.Sprintf(format, digest, subnet) + s.cfg.p2p.Encoding().ProtocolSuffix()
	if t != expected {
		return pubsub.ValidationReject, errors.New("attestation's subnet does not match with pubsub topic")
	}

	return pubsub.ValidationAccept, nil
}

// validateAttestationDataIndex checks the range of attestation.data.index, which needs neither
// the attested block nor a state.
func validateAttestationDataIndex(a eth.Att) error {
	if a.Version() < version.Electra {
		return nil
	}
	data := a.GetData()
	if slots.ToEpoch(data.Slot) >= params.BeaconConfig().GloasForkEpoch {
		if data.CommitteeIndex >= 2 {
			return errGloasCommitteeIndex
		}
		return nil
	}
	// [REJECT] attestation.data.index == 0 (New in Electra, removed in Gloas)
	if data.CommitteeIndex != 0 {
		return errors.New("attestation data's committee index must be 0")
	}
	return nil
}

func (s *Service) validateCommitteeIndexAndCount(
	ctx context.Context,
	a eth.Att,
	bs state.ReadOnlyBeaconState,
) (primitives.CommitteeIndex, uint64, pubsub.ValidationResult, error) {
	if err := validateAttestationDataIndex(a); err != nil {
		return 0, 0, pubsub.ValidationReject, err
	}

	valCount, err := helpers.ActiveValidatorCount(ctx, bs, slots.ToEpoch(a.GetData().Slot))
	if err != nil {
		return 0, 0, pubsub.ValidationIgnore, err
	}
	count := helpers.SlotCommitteeCount(valCount)
	var ci primitives.CommitteeIndex
	if a.Version() >= version.Electra && !a.IsSingle() {
		bitCount := a.CommitteeBitsVal().Count()
		if bitCount == 0 {
			return 0, 0, pubsub.ValidationReject, fmt.Errorf("committee bits have no bit set")
		}
		if bitCount != 1 {
			return 0, 0, pubsub.ValidationReject, fmt.Errorf("expected 1 committee bit indice got %d", bitCount)
		}
		ci = primitives.CommitteeIndex(a.CommitteeBitsVal().BitIndices()[0])
	} else {
		ci = a.GetCommitteeIndex()
	}
	if uint64(ci) >= count {
		return 0, 0, pubsub.ValidationReject, fmt.Errorf("committee index %d >= %d", ci, count)
	}
	return ci, valCount, pubsub.ValidationAccept, nil
}

func validateAttesterData(
	ctx context.Context,
	a eth.Att,
	committee []primitives.ValidatorIndex,
) (pubsub.ValidationResult, error) {
	if a.Version() >= version.Electra {
		if !a.IsSingle() {
			return pubsub.ValidationIgnore, fmt.Errorf("attestation of type %T is not a single attestation", a)
		}
		return validateAttestingIndex(ctx, a.GetAttestingIndex(), committee)
	}

	// Verify number of aggregation bits matches the committee size.
	if err := helpers.VerifyBitfieldLength(a.GetAggregationBits(), uint64(len(committee))); err != nil {
		return pubsub.ValidationReject, err
	}
	// Attestation must be unaggregated and the bit index must exist in the range of committee indices.
	// Note: The Ethereum Beacon chain spec suggests (len(get_attesting_indices(state, attestation.data, attestation.aggregation_bits)) == 1)
	// however this validation can be achieved without use of get_attesting_indices which is an O(n) lookup.
	if a.GetAggregationBits().Count() != 1 || a.GetAggregationBits().BitIndices()[0] >= len(committee) {
		return pubsub.ValidationReject, errors.New("attestation bitfield is invalid")
	}

	return pubsub.ValidationAccept, nil
}

// This validates beacon unaggregated attestation using the given state, the validation consists of signature verification.
func (s *Service) validateUnaggregatedAttWithState(ctx context.Context, a eth.Att, bs state.ReadOnlyBeaconState) (pubsub.ValidationResult, error) {
	ctx, span := trace.StartSpan(ctx, "sync.validateUnaggregatedAttWithState")
	defer span.End()

	set, err := blocks.AttestationSignatureBatch(ctx, bs, []eth.Att{a})
	if err != nil {
		tracing.AnnotateError(span, err)
		attBadSignatureBatchCount.Inc()
		return pubsub.ValidationReject, err
	}

	return s.validateWithBatchVerifier(ctx, "attestation", set)
}

func validateAttestingIndex(
	ctx context.Context,
	attestingIndex primitives.ValidatorIndex,
	committee []primitives.ValidatorIndex,
) (pubsub.ValidationResult, error) {
	_, span := trace.StartSpan(ctx, "sync.validateAttestingIndex")
	defer span.End()

	// _[REJECT]_ The attester is a member of the committee -- i.e.
	//  `attestation.attester_index in get_beacon_committee(state, attestation.data.slot, index)`.
	inCommittee := slices.Contains(committee, attestingIndex)
	if !inCommittee {
		return pubsub.ValidationReject, errors.Errorf("attester %d is not a member of the committee", attestingIndex)
	}

	return pubsub.ValidationAccept, nil
}

func (s *Service) validateGloasCommitteeIndexForKnownBlock(ctx context.Context, a eth.Att) (pubsub.ValidationResult, error) {
	data := a.GetData()
	if a.Version() < version.Electra || slots.ToEpoch(data.Slot) < params.BeaconConfig().GloasForkEpoch {
		return pubsub.ValidationAccept, nil
	}
	return s.validateGloasCommitteeIndex(ctx, data)
}

// validateGloasCommitteeIndex validates committee index rules for Gloas fork.
// [REJECT] attestation.data.index < 2. (New in Gloas)
// [REJECT] attestation.data.index == 0 if block.slot == attestation.data.slot. (New in Gloas)
// [REJECT] If attestation.data.index == 1, the execution payload for the block passes validation. (New in Gloas)
// [IGNORE] When attestation.data.index == 1, the execution payload for the block has been seen. (New in Gloas)
// [IGNORE] When attestation.data.index == 1, the execution payload for the block is not optimistic. (New in Gloas)
func (s *Service) validateGloasCommitteeIndex(ctx context.Context, data *eth.AttestationData) (pubsub.ValidationResult, error) {
	if data.CommitteeIndex >= 2 {
		return pubsub.ValidationReject, errGloasCommitteeIndex
	}

	// Same-slot attestations must use committee index 0
	if data.CommitteeIndex != 0 {
		blockRoot := bytesutil.ToBytes32(data.BeaconBlockRoot)
		slot, err := s.cfg.chain.RecentBlockSlot(blockRoot)
		if err != nil {
			return pubsub.ValidationIgnore, err
		}
		if slot == data.Slot {
			return pubsub.ValidationReject, errors.New("same slot attestations must use committee index 0")
		}
		// [REJECT] If index == 1, the execution payload for the block must not be invalid.
		if s.hasBadPayload(blockRoot) {
			return pubsub.ValidationReject, errors.New("execution payload for attested block is invalid")
		}
		// [IGNORE] If index == 1, the execution payload for the block must have been seen.
		if !s.cfg.chain.HasFullNode(blockRoot) {
			return pubsub.ValidationIgnore, errors.New("execution payload for attested block has not been seen")
		}
		// [IGNORE] If index == 1, the execution payload for the block must not be optimistic.
		optimistic, err := s.cfg.chain.IsOptimisticForRoot(ctx, blockRoot)
		if err != nil {
			return pubsub.ValidationIgnore, err
		}
		if optimistic {
			return pubsub.ValidationIgnore, errors.New("execution payload for attested block is optimistic")
		}
	}

	return pubsub.ValidationAccept, nil
}

// generateUnaggregatedAttCacheKey generates the cache key for unaggregated attestation tracking.
func generateUnaggregatedAttCacheKey(att eth.Att) (string, error) {
	if att.Version() >= version.Izar {
		return izarAttCacheKey(att), nil
	}
	var attester uint64
	if att.Version() >= version.Electra {
		if !att.IsSingle() {
			return "", errors.New("non-single Electra attestation")
		}
		attester = uint64(att.GetAttestingIndex())
	} else {
		aggBits := att.GetAggregationBits()
		if aggBits.Count() != 1 {
			return "", errors.New("attestation does not have exactly 1 bit set")
		}
		attester = uint64(att.GetAggregationBits().BitIndices()[0])
	}

	b := make([]byte, 24)
	binary.LittleEndian.PutUint64(b, uint64(att.GetData().Slot))
	binary.LittleEndian.PutUint64(b[8:16], uint64(att.GetCommitteeIndex()))
	binary.LittleEndian.PutUint64(b[16:], attester)
	return string(b), nil
}

// Returns true if the attestation was already seen for the participating validator for the slot.
func (s *Service) hasSeenUnaggregatedAtt(key string) bool {
	s.seenUnAggregatedAttestationLock.RLock()
	defer s.seenUnAggregatedAttestationLock.RUnlock()

	_, seen := s.seenUnAggregatedAttestationCache.Get(key)
	return seen
}

// Set an incoming attestation as seen for the participating validator for the slot.
// Returns false if the attestation was already seen.
func (s *Service) setSeenUnaggregatedAtt(key string) bool {
	s.seenUnAggregatedAttestationLock.Lock()
	defer s.seenUnAggregatedAttestationLock.Unlock()
	_, seen := s.seenUnAggregatedAttestationCache.Get(key)
	if seen {
		return false
	}
	s.seenUnAggregatedAttestationCache.Add(key, true)
	return true
}

// hasBlockAndState returns true if the beacon node knows about a block and associated state in the
// database or cache.
func (s *Service) hasBlockAndState(ctx context.Context, blockRoot [32]byte) bool {
	hasStateSummary := s.cfg.beaconDB.HasStateSummary(ctx, blockRoot)
	hasState := hasStateSummary || s.cfg.beaconDB.HasState(ctx, blockRoot)
	return hasState && s.cfg.chain.HasBlock(ctx, blockRoot)
}

func wrapAttestationError(err error, att eth.Att) error {
	slotsPerEpoch := params.BeaconConfig().SlotsPerEpoch
	committeeIndex := att.GetCommitteeIndex()

	attData := att.GetData()
	slot := attData.Slot
	slotInEpoch := slot % slotsPerEpoch
	oldCommitteeIndex := attData.CommitteeIndex
	blockRoot := fmt.Sprintf("%#x", attData.BeaconBlockRoot)
	sourceRoot := fmt.Sprintf("%#x", attData.Source.Root)
	sourceEpoch := attData.Source.Epoch
	targetEpoch := attData.Target.Epoch
	targetRoot := fmt.Sprintf("%#x", attData.Target.Root)

	return errors.Wrapf(
		err,
		"attSlot: %d, attSlotInEpoch: %d, attOldCommitteeIndex: %d, attCommitteeIndex: %d, attBlockRoot: %s, attSource: {root: %s, epoch: %d}, attTarget: {root: %s, epoch: %d}",
		slot, slotInEpoch, oldCommitteeIndex, committeeIndex, blockRoot, sourceRoot, sourceEpoch, targetRoot, targetEpoch,
	)
}
