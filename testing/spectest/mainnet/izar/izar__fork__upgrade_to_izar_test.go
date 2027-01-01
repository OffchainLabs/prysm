package izar

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/testing/spectest/shared/izar/fork"
)

func TestMainnet_Izar_UpgradeToIzar(t *testing.T) {
	fork.RunUpgradeToIzar(t, "mainnet")
}
