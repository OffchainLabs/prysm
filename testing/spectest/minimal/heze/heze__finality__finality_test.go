package heze

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/testing/spectest/shared/gloas/finality"
)

func TestMinimal_Heze_Finality(t *testing.T) {
	finality.RunFinalityTest(t, "minimal", version.Heze)
}
