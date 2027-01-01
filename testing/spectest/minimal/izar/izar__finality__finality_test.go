package izar

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/testing/spectest/shared/izar/sanity"
)

func TestMinimal_Izar_Finality(t *testing.T) {
	sanity.RunBlockProcessingTest(t, "minimal", "finality/finality/pyspec_tests")
}
