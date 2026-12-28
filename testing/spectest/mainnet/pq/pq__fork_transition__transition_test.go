package pq

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/testing/spectest/shared/pq/fork"
)

func TestMainnet_PQ_Transition(t *testing.T) {
	fork.RunForkTransitionTest(t, "mainnet")
}
