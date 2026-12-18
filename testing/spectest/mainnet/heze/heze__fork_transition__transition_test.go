package heze

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/testing/spectest/shared/heze/fork"
)

func TestMainnet_Heze_Transition(t *testing.T) {
	fork.RunForkTransitionTest(t, "mainnet")
}
