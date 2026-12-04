package sync

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/pq"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/pq/timing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/p2p"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/woof"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	pqtel "github.com/OffchainLabs/prysm/v7/monitoring/telemetry/pq"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	pubsub "github.com/libp2p/go-libp2p-pubsub"
)

// aggregateValidator is the woof.Validator of the node: the checks of EIP-8529 aggregates,
// from the gossip validation of aggregates.
type aggregateValidator struct {
	s *Service
}

// woofTopic returns the Waggle topic of the EIP-8529 aggregates of the fork digest of nse.
//
// Spec: /eth2/{fork_digest}/beacon_aggregate_and_proof/ssz_snappy
func (s *Service) woofTopic(nse params.NetworkScheduleEntry) string {
	return s.addDigestToTopic(p2p.AggregateAndProofSubnetTopicFormat, nse.ForkDigest) + s.cfg.p2p.Encoding().ProtocolSuffix()
}

// subscribeWoof subscribes to the Waggle topic of the EIP-8529 aggregates of the fork digest of nse,
// in place of the gossipsub topic of aggregates.
func (s *Service) subscribeWoof(nse params.NetworkScheduleEntry) {
	if s.subscriptionRequestExpired(nse) {
		return
	}

	topic := s.woofTopic(nse)
	if err := s.cfg.p2p.SubscribeAggregates(topic); err != nil {
		log.WithError(err).WithField("topic", topic).Error("Could not subscribe to the WOOF topic")
		return
	}

	log.WithField("topic", topic).Info("Subscribed to WOOF topic")
}

// unsubscribeWoof unsubscribes from the Waggle topic of the EIP-8529 aggregates of the fork digest of nse.
func (s *Service) unsubscribeWoof(nse params.NetworkScheduleEntry) {
	if nse.Epoch < params.BeaconConfig().PQForkEpoch {
		return
	}

	topic := s.woofTopic(nse)
	if err := s.cfg.p2p.UnsubscribeAggregates(topic); err != nil {
		log.WithError(err).WithField("topic", topic).Debug("Could not unsubscribe from the WOOF topic")
		return
	}

	log.WithField("topic", topic).Info("Unsubscribed from WOOF topic")
}

// ValidateAggregateID checks that the slot of id is in the propagation range, that topic is the one of the fork
// digest of its epoch, and that its aggregator is in an aggregation committee of the slot.
//
// Spec: Validation, the checks on the AggregateID (EIP-8529)
func (v *aggregateValidator) ValidateAggregateID(ctx context.Context, topic string, id *ethpb.AggregateID) error {
	s := v.s
	if !s.chainStarted.Load() || s.cfg.initialSync.Syncing() {
		return fmt.Errorf("%w: syncing", woof.ErrIgnore)
	}

	if id.Slot == 0 {
		return fmt.Errorf("%w: slot 0", woof.ErrIgnore)
	}

	if err := helpers.ValidateAttestationTime(id.Slot, s.cfg.clock.GenesisTime(), earlyAttestationProcessingTolerance); err != nil {
		return fmt.Errorf("%w: %w", woof.ErrIgnore, err)
	}

	digest, err := p2p.ExtractGossipDigest(topic)
	if err != nil {
		return fmt.Errorf("%w: topic: %w", woof.ErrIgnore, err)
	}

	if want := params.ForkDigest(slots.ToEpoch(id.Slot)); digest != want {
		return fmt.Errorf("%w: topic digest %#x, slot %d has %#x", woof.ErrIgnore, digest, id.Slot, want)
	}

	st, err := s.cfg.chain.HeadStateReadOnly(ctx)
	if err != nil {
		return fmt.Errorf("%w: head state: %w", woof.ErrIgnore, err)
	}

	ok, err := inAggregationCommittee(st.AggregationCommittee, id.Slot, id.AggregatorIndex)
	if err != nil {
		return fmt.Errorf("%w: %w", woof.ErrIgnore, err)
	}

	if !ok {
		return fmt.Errorf("%w: validator %d is not an aggregator at slot %d", woof.ErrReject, id.AggregatorIndex, id.Slot)
	}

	return nil
}

// ValidateHeader checks a header as the gossip validation of aggregates did, without the proof.
//
// Spec: Validation, the checks on the header (EIP-8529)
func (v *aggregateValidator) ValidateHeader(ctx context.Context, header *ethpb.SignedAggregateHeaderPQ) error {
	result, err := v.s.validateAggregateHeader(ctx, header)
	switch result {
	case pubsub.ValidationAccept:
		return nil
	case pubsub.ValidationReject:
		return fmt.Errorf("%w: %w", woof.ErrReject, err)
	default:
		return fmt.Errorf("%w: %w", woof.ErrIgnore, err)
	}
}

// TrackingEnd returns MAXIMUM_GOSSIP_CLOCK_DISPARITY after the end of slot slot + MIN_ATTESTATION_INCLUSION_DELAY_PQ.
//
// Spec: Aggregate state, the tracking window (EIP-8529)
func (v *aggregateValidator) TrackingEnd(slot primitives.Slot) time.Time {
	cfg := params.BeaconConfig()
	end, err := slots.StartTime(v.s.cfg.clock.GenesisTime(), slot+cfg.MinAttestationInclusionDelayPQ+1)
	if err != nil {
		return time.Time{}
	}

	return end.Add(cfg.MaximumGossipClockDisparityDuration())
}

// ProcessAggregate validates an aggregate rebuilt from its chunks as the gossip validation did,
// and inserts it into the pool if valid.
//
// Spec: Aggregate state, the aggregate with every chunk (EIP-8529)
func (v *aggregateValidator) ProcessAggregate(ctx context.Context, aggregate *woof.Aggregate) error {
	s := v.s
	ctx, cancel := context.WithTimeout(ctx, pubsubMessageTimeout)
	defer cancel()

	attempt := s.receiveWoofAggregate(aggregate)
	ctx, receipt := timing.WithReceipt(pqtel.WithAttempt(ctx, attempt))
	result, err := s.validateDecodedAggregate(ctx, aggregate.From, aggregate.Signed, aggregate.Topic, aggregate.ID, aggregate.FirstChunk)
	receipt.Validated(pqValidationOutcome(result))
	endPQAggregateAttemptOf(ctx, attempt, aggregate.Signed, result)

	switch {
	case result == pubsub.ValidationAccept:
		if err := s.beaconAggregateProofSubscriber(ctx, aggregate.Signed); err != nil {
			return fmt.Errorf("%w: save aggregate: %w", woof.ErrIgnore, err)
		}

		return nil
	case result == pubsub.ValidationReject && ctx.Err() == nil:
		return fmt.Errorf("%w: %w", woof.ErrReject, err)
	default:
		return fmt.Errorf("%w: %w", woof.ErrIgnore, err)
	}
}

// receiveWoofAggregate starts the telemetry attempt of an aggregate rebuilt from its chunks.
// Its receipt is the arrival of its first chunk, and its gossip ID is its AggregateID.
func (s *Service) receiveWoofAggregate(aggregate *woof.Aggregate) *pqtel.Attempt {
	if !pqtel.Enabled() {
		return nil
	}

	return pqtel.ReceiveAt(aggregate.Topic, aggregate.ID, aggregate.Bytes, aggregate.FirstChunk)
}

// validateAggregateHeader checks a header as the gossip validation of aggregates did, without the proof:
// the attestation data, the committee, the aggregation bits, the aggregator and its signature.
func (s *Service) validateAggregateHeader(ctx context.Context, header *ethpb.SignedAggregateHeaderPQ) (pubsub.ValidationResult, error) {
	if header == nil || header.Message == nil {
		return pubsub.ValidationReject, errNilMessage
	}

	aggregate := header.Message.Aggregate
	if err := helpers.ValidateNilAttestation(aggregate); err != nil {
		return pubsub.ValidationReject, err
	}

	data := aggregate.Data
	if err := helpers.ValidateSlotTargetEpoch(data); err != nil {
		return pubsub.ValidationReject, err
	}

	bs, err := s.cfg.chain.AttestationTargetState(ctx, data.Target)
	if err != nil {
		return pubsub.ValidationIgnore, fmt.Errorf("target state: %w", err)
	}

	committeeIndex, _, result, err := s.validateCommitteeIndexAndCount(ctx, aggregate, bs)
	if result != pubsub.ValidationAccept {
		return result, fmt.Errorf("committee index: %w", err)
	}

	committee, err := helpers.BeaconCommitteeFromState(ctx, bs, data.Slot, committeeIndex)
	if err != nil {
		return pubsub.ValidationIgnore, fmt.Errorf("committee: %w", err)
	}

	if err := helpers.VerifyBitfieldLength(aggregate.AggregationBits, uint64(len(committee))); err != nil {
		return pubsub.ValidationReject, err
	}

	if result, err := s.validateIndexInCommittee(ctx, aggregate, header.Message.AggregatorIndex, committee); result != pubsub.ValidationAccept {
		return result, fmt.Errorf("aggregator in committee: %w", err)
	}

	if err := pq.VerifyAggregateHeader(bs, header); err != nil {
		return pubsub.ValidationReject, fmt.Errorf("aggregator: %w", err)
	}

	return pubsub.ValidationAccept, nil
}

// inAggregationCommittee returns whether validator is in an aggregation committee of slot.
// committeeOf returns the aggregation committee of an index of slot, and an error for an index beyond the last one.
func inAggregationCommittee(
	committeeOf func(primitives.Slot, primitives.CommitteeIndex) ([]primitives.ValidatorIndex, error),
	slot primitives.Slot,
	validator primitives.ValidatorIndex,
) (bool, error) {
	// The first committee exists at any slot of the window: an error there means the slot is out of it.
	committee, err := committeeOf(slot, 0)
	if err != nil {
		return false, fmt.Errorf("aggregation committees of slot %d: %w", slot, err)
	}

	for index := primitives.CommitteeIndex(1); ; index++ {
		if slices.Contains(committee, validator) {
			return true, nil
		}

		if uint64(index) >= params.BeaconConfig().MaxCommitteesPerSlotPQ {
			return false, nil
		}

		committee, err = committeeOf(slot, index)
		if err != nil {
			return false, nil
		}
	}
}
