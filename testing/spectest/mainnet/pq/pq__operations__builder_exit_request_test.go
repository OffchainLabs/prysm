package pq

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/testing/spectest/shared/pq/operations"
)

func TestMainnet_PQ_Operations_BuilderExitRequest(t *testing.T) {
	operations.RunBuilderExitRequestTest(t, "mainnet")
}
