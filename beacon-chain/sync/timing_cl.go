package sync

import (
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/blocks"
	cltel "github.com/OffchainLabs/prysm/v7/monitoring/telemetry/cl"
	"github.com/pkg/errors"
)

// The pending store keeps one copy of a root and stores nothing once a slot is full, pending and stored are its state before and after the insert.
func heldCLBlock(attempt *cltel.Attempt, pending, stored bool) {
	switch {
	case pending:
		attempt.Duplicate()
	case stored:
		attempt.Deferred()
	default:
		attempt.Dropped()
	}
}

func (s *Service) clBlockRetryOutcome(err error, root [32]byte) string {
	switch {
	case err == nil || errors.Is(err, ErrOptimisticParent):
		return "accepted"
	case errors.Is(err, blocks.ErrInvalidSignature), errors.Is(err, blocks.ErrInvalidProposerIndex), errors.Is(err, errBlockSlotNotAfterParent), s.hasBadBlock(root):
		return "rejected"
	}
	return "ignored"
}
