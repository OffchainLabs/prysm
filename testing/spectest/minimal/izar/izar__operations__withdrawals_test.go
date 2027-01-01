package izar

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/testing/spectest/shared/izar/operations"
)

func TestMinimal_Izar_Operations_Withdrawals(t *testing.T) {
	operations.RunWithdrawalsTest(t, "minimal")
}
