package izar

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/testing/spectest/shared/izar/sanity"
)

func TestMainnet_Izar_Finality(t *testing.T) {
	sanity.RunBlockProcessingTest(t, "mainnet", "finality/finality/pyspec_tests")
}
