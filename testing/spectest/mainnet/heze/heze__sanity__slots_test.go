package heze

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/testing/spectest/shared/gloas/sanity"
)

func TestMainnet_Heze_Sanity_Slots(t *testing.T) {
	sanity.RunSlotProcessingTests(t, "mainnet", version.Heze)
}
