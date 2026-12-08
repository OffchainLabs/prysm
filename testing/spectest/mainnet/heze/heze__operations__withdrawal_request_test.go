package heze

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/testing/spectest/shared/heze/operations"
)

func TestMainnet_Heze_Operations_WithdrawalRequest(t *testing.T) {
	t.Skip(hezeVectorsSkip)
	operations.RunWithdrawalRequestTest(t, "mainnet")
}
