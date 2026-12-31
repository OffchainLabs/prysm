package heze

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/testing/spectest/shared/fulu/networking"
)

func TestMainnet_Heze_Networking_CustodyGroups(t *testing.T) {
	networking.RunCustodyGroupsTest(t, "mainnet", "heze")
}

func TestMainnet_Heze_Networking_ComputeCustodyColumnsForCustodyGroup(t *testing.T) {
	networking.RunComputeColumnsForCustodyGroupTest(t, "mainnet", "heze")
}
