package izar

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/testing/spectest/shared/izar/operations"
)

func TestMainnet_Izar_Operations_ExecutionPayloadBid(t *testing.T) {
	operations.RunExecutionPayloadBidTest(t, "mainnet")
}
