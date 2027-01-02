package izar

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/testing/spectest/shared/izar/fork"
)

func TestMinimal_Izar_UpgradeToIzar(t *testing.T) {
	fork.RunUpgradeToIzar(t, "minimal")
}
