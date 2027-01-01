package epoch_processing

import (
	"path"
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/izar"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/spectest/utils"
)

func RunAttestingSetUpdateTests(t *testing.T, config string) {
	require.NoError(t, utils.SetConfig(t, config))

	base := params.BeaconConfig().Copy()
	defer params.OverrideBeaconConfig(base)
	testFolders, testsFolderPath := utils.TestFolders(t, config, version.String(version.Izar), "epoch_processing/attesting_set_update/pyspec_tests")
	if len(testFolders) == 0 {
		t.Fatalf("No test folders found for %s/%s/%s", config, version.String(version.Izar), "epoch_processing/attesting_set_update/pyspec_tests")
	}
	for _, folder := range testFolders {
		t.Run(folder.Name(), func(t *testing.T) {
			folderPath := path.Join(testsFolderPath, folder.Name())
			// The cases override the core size, the orbit size and the churn limits.
			params.OverrideBeaconConfig(utils.CaseConfig(t, base, folderPath))
			RunEpochOperationTest(t, folderPath, func(_ *testing.T, st state.BeaconState) (state.BeaconState, error) {
				return st, izar.ProcessAttestingSetUpdate(st)
			})
		})
	}
}
