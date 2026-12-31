package heze

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/testing/spectest/shared/gloas/sanity"
)

func TestMinimal_Heze_Sanity_Slots(t *testing.T) {
	sanity.RunSlotProcessingTests(t, "minimal", version.Heze)
}
