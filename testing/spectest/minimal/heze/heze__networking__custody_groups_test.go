package heze

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/testing/spectest/shared/fulu/networking"
)

func TestMinimal_Heze_Networking_CustodyGroups(t *testing.T) {
	networking.RunCustodyGroupsTest(t, "minimal", "heze")
}

func TestMinimal_Heze_Networking_ComputeCustodyColumnsForCustodyGroup(t *testing.T) {
	networking.RunComputeColumnsForCustodyGroupTest(t, "minimal", "heze")
}
