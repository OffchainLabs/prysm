package mainnet

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/testing/spectest/shared/common/gossip"
)

func TestMainnet_Bellatrix_Networking_Gossip(t *testing.T) {
	gossip.Run(t, "mainnet", version.Bellatrix)
}
