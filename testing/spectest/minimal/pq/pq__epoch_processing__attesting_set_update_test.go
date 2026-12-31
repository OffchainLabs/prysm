package pq

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/testing/spectest/shared/pq/epoch_processing"
)

func TestMinimal_PQ_EpochProcessing_AttestingSetUpdate(t *testing.T) {
	epoch_processing.RunAttestingSetUpdateTests(t, "minimal")
}
