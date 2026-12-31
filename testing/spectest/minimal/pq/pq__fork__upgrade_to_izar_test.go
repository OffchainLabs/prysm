package pq

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/testing/spectest/shared/pq/fork"
)

func TestMinimal_PQ_UpgradeToIzar(t *testing.T) {
	fork.RunUpgradeToIzar(t, "minimal")
}
