package sync

import (
	"context"
	"errors"
	"fmt"

	"github.com/OffchainLabs/prysm/v7/config/features"
	pqtel "github.com/OffchainLabs/prysm/v7/monitoring/telemetry/pq"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"google.golang.org/protobuf/proto"
)

// beaconAggregateProofSubscriber forwards the incoming validated aggregated attestation and proof to the
// attestation pool for processing.
func (s *Service) beaconAggregateProofSubscriber(_ context.Context, msg proto.Message) error {
	a, ok := msg.(ethpb.SignedAggregateAttAndProof)
	if !ok {
		return fmt.Errorf("message was not type ethpb.SignedAggregateAttAndProof, type=%T", msg)
	}

	aggregate := a.AggregateAttestationAndProof().AggregateVal()

	if aggregate == nil || aggregate.GetData() == nil {
		return errors.New("nil aggregate")
	}

	if signedPQ, ok := a.(*ethpb.SignedAggregateAttestationAndProofPQ); ok {
		attempt := pqtel.Held(signedPQ)
		inserted, err := s.cfg.pqAttPool.SaveAggregateFrom(signedPQ.Message.Aggregate, signedPQ.Message.Proof, attempt.Origin())
		attempt.Pooled(inserted, err)
		return err
	}

	if features.Get().EnableExperimentalAttestationPool {
		return s.cfg.attestationCache.Add(aggregate)
	} else {
		// An unaggregated attestation can make it here. It’s valid, the aggregator it just itself, although it means poor performance for the subnet.
		if !aggregate.IsAggregated() {
			return s.cfg.attPool.SaveUnaggregatedAttestation(aggregate)
		}
		return s.cfg.attPool.SaveAggregatedAttestation(aggregate)
	}
}
