package izar

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/testing/spectest/shared/izar/operations"
)

func TestMainnet_Izar_Operations_BuilderExitRequest(t *testing.T) {
	operations.RunBuilderExitRequestTest(t, "mainnet")
}
