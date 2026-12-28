package heze

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/testing/spectest/shared/common/gossip"
)

func TestMinimal_Heze_Networking_Gossip(t *testing.T) {
	gossip.Run(t, "minimal", version.Heze)
}
