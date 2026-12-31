package pq

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/testing/spectest/shared/pq/fork"
)

func TestMinimal_PQ_Transition(t *testing.T) {
	fork.RunForkTransitionTest(t, "minimal")
}
