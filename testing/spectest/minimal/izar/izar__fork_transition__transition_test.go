package izar

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/testing/spectest/shared/izar/fork"
)

func TestMinimal_Izar_Transition(t *testing.T) {
	fork.RunForkTransitionTest(t, "minimal")
}
