package heze

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/testing/spectest/shared/heze/fork"
)

func TestMinimal_Heze_Transition(t *testing.T) {
	t.Skip(hezeVectorsSkip)
	fork.RunForkTransitionTest(t, "minimal")
}
