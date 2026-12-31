package minimal

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/testing/spectest/shared/common/gossip"
)

func TestMinimal_Phase0_Networking_Gossip(t *testing.T) {
	gossip.Run(t, "minimal", version.Phase0)
}
