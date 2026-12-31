package gloas

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/testing/spectest/shared/gloas/epoch_processing"
)

func TestMinimal_Gloas_EpochProcessing_ParticipationFlagUpdates(t *testing.T) {
	epoch_processing.RunParticipationFlagUpdatesTests(t, "minimal", version.Gloas)
}
