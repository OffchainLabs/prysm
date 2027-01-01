package izar

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/testing/spectest/shared/izar/epoch_processing"
)

func TestMinimal_Izar_EpochProcessing_PendingDepositsChurn(t *testing.T) {
	epoch_processing.RunPendingDepositsChurnTests(t, "minimal")
}
