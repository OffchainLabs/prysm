package hdiff

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
)

func TestDiff_RejectsIzarTarget(t *testing.T) {
	source, err := util.NewBeaconStateHeze()
	require.NoError(t, err)
	target, err := util.NewBeaconStateIzar()
	require.NoError(t, err)

	_, err = Diff(source, target)
	require.ErrorContains(t, "unsupported version izar", err)
}
