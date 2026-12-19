package blockchain

import (
	"context"

	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	cltel "github.com/OffchainLabs/prysm/v7/monitoring/telemetry/cl"
	orbittel "github.com/OffchainLabs/prysm/v7/monitoring/telemetry/orbit"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
)

func orbitVerification(ctx context.Context, b blocks.ROBlock, batch bool) (context.Context, *orbittel.Verification) {
	if b.Version() != version.PQ || !orbittel.Enabled() {
		return ctx, nil
	}
	attempt, local := cltel.ProcessingAttempt(ctx)
	missing := "not_exposed"
	// The cl profile tracks no processing attempt for a local proposal or a batch import.
	if batch || local || !cltel.Enabled() {
		missing = "not_applicable"
	}
	return orbittel.Verifying(ctx, b.Block().Slot(), b.Root(), attempt, missing)
}
