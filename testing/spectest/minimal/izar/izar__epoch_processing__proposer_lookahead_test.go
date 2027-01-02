package izar

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/testing/spectest/shared/izar/epoch_processing"
)

func TestMinimal_Izar_EpochProcessing_ProposerLookahead(t *testing.T) {
	epoch_processing.RunProposerLookaheadTests(t, "minimal")
}
