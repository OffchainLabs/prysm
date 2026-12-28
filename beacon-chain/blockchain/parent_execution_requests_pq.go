package blockchain

import (
	"context"

	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
)

func (s *Service) parentExecutionRequestsPQ(ctx context.Context, parentRoot [32]byte) (*enginev1.ExecutionRequestsPQ, error) {
	envelope, err := s.cfg.BeaconDB.ExecutionPayloadEnvelopePQ(ctx, parentRoot)
	if err != nil {
		// The parent of the first PQ block is a Heze block, and its PQ registration requests are not applied after the fork.
		heze, hezeErr := s.cfg.BeaconDB.ExecutionPayloadEnvelope(ctx, parentRoot)
		if hezeErr != nil {
			return nil, err
		}
		return enginev1.ExecutionRequestsPQFromHeze(heze.Message.ExecutionRequestsHeze), nil
	}
	return envelope.Message.ExecutionRequests, nil
}
