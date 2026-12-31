package pq

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/testing/spectest/shared/pq/operations"
)

func TestMainnet_PQ_Operations_Attestation(t *testing.T) {
	operations.RunAttestationTest(t, "mainnet")
}
