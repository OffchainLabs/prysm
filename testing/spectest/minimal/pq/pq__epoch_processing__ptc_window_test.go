package pq

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/testing/spectest/shared/pq/epoch_processing"
)

func TestMinimal_PQ_EpochProcessing_PTCWindow(t *testing.T) {
	epoch_processing.RunPTCWindowTests(t, "minimal")
}
