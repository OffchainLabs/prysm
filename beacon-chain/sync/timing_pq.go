package sync

import (
	"context"
	"strconv"
	"strings"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/pq/timing"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	pqtel "github.com/OffchainLabs/prysm/v7/monitoring/telemetry/pq"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	pubsub "github.com/libp2p/go-libp2p-pubsub"
)

func pqValidationOutcome(result pubsub.ValidationResult) string {
	switch result {
	case pubsub.ValidationAccept:
		return "accepted"
	case pubsub.ValidationReject:
		return "rejected"
	}
	return "ignored"
}

func recordPQReceipt(ctx context.Context, msg *pubsub.Message, kind string, data *ethpb.AttestationData, committee primitives.CommitteeIndex, signers uint64, size int) {
	recordPQReceiptOf(ctx, *msg.Topic, []byte(msg.ID), kind, data, committee, signers, size)
}

// recordPQReceiptOf records the receipt of a message with the ID id on topic.
func recordPQReceiptOf(ctx context.Context, topic string, id []byte, kind string, data *ethpb.AttestationData, committee primitives.CommitteeIndex, signers uint64, size int) {
	receipt := timing.ReceiptFrom(ctx)
	if receipt == nil {
		return
	}
	root, err := data.HashTreeRoot()
	if err != nil {
		return
	}
	var subnet any
	if _, rest, ok := strings.Cut(topic, "beacon_attestation_"); ok {
		number, _, _ := strings.Cut(rest, "/")
		if n, err := strconv.ParseUint(number, 10, 64); err == nil {
			subnet = n
		}
	}
	receipt.Received(kind, id, uint64(data.Slot), uint64(committee), subnet, signers, size, root)
}

func (s *Service) receivePQAggregate(msg *pubsub.Message) *pqtel.Attempt {
	if !pqtel.Enabled() || msg.Topic == nil || slots.ToEpoch(s.cfg.clock.CurrentSlot()) < params.BeaconConfig().PQForkEpoch {
		return nil
	}
	return pqtel.Receive(*msg.Topic, []byte(msg.ID), len(msg.Data))
}

func endPQAggregateAttempt(ctx context.Context, attempt *pqtel.Attempt, msg *pubsub.Message, result pubsub.ValidationResult) {
	signed, _ := msg.ValidatorData.(*ethpb.SignedAggregateAttestationAndProofPQ)
	endPQAggregateAttemptOf(ctx, attempt, signed, result)
}

// endPQAggregateAttemptOf ends the attempt of the aggregate signed, nil if it was not decoded, with result.
func endPQAggregateAttemptOf(ctx context.Context, attempt *pqtel.Attempt, signed *ethpb.SignedAggregateAttestationAndProofPQ, result pubsub.ValidationResult) {
	switch {
	case result == pubsub.ValidationAccept && signed != nil:
		// The summary waits for the subscriber, which inserts the aggregate into the pool.
		attempt.Hold(signed)
	case result == pubsub.ValidationReject && ctx.Err() != nil:
		// The gossip validator turns this rejection into an ignore, a validation that ran out of time proves nothing about the message.
		attempt.Expired()
	case result == pubsub.ValidationReject:
		attempt.Rejected()
	default:
		attempt.Ignored()
	}
}
