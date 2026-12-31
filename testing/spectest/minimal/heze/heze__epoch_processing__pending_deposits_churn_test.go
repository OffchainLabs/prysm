package heze

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/testing/spectest/shared/gloas/epoch_processing"
)

func TestMinimal_Heze_EpochProcessing_PendingDepositsChurn(t *testing.T) {
	epoch_processing.RunPendingDepositsChurnTests(t, "minimal", version.Heze)
}
