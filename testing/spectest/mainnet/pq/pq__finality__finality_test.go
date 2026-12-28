package pq

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/testing/spectest/shared/pq/finality"
)

func TestMainnet_PQ_Finality(t *testing.T) {
	finality.RunFinalityTest(t, "mainnet")
}
