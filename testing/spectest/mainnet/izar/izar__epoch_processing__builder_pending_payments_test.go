package izar

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/testing/spectest/shared/izar/epoch_processing"
)

func TestMainnet_Izar_EpochProcessing_BuilderPendingPayments(t *testing.T) {
	epoch_processing.RunBuilderPendingPaymentsTests(t, "mainnet")
}
