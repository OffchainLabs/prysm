package izar

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/testing/spectest/shared/izar/epoch_processing"
)

func TestMainnet_Izar_EpochProcessing_AttestingSetUpdate(t *testing.T) {
	epoch_processing.RunAttestingSetUpdateTests(t, "mainnet")
}
