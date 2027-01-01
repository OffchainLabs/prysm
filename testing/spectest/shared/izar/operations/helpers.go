package operations

import (
	"path"
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	state_native "github.com/OffchainLabs/prysm/v7/beacon-chain/state/state-native"
	"github.com/OffchainLabs/prysm/v7/config/params"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/spectest/utils"
)

func sszToState(b []byte) (state.BeaconState, error) {
	base := &ethpb.BeaconStateIzar{}
	if err := base.UnmarshalSSZ(b); err != nil {
		return nil, err
	}
	return state_native.NewUnsafe(base)
}

func runOperationCases(t *testing.T, config, handler string, run func(t *testing.T, folderPath string)) {
	require.NoError(t, utils.SetConfig(t, config))

	base := params.BeaconConfig().Copy()
	defer params.OverrideBeaconConfig(base)
	testPath := "operations/" + handler + "/pyspec_tests"
	testFolders, testsFolderPath := utils.TestFolders(t, config, version.String(version.Izar), testPath)
	if len(testFolders) == 0 {
		t.Fatalf("No test folders found for %s/%s/%s", config, version.String(version.Izar), testPath)
	}
	for _, folder := range testFolders {
		t.Run(folder.Name(), func(t *testing.T) {
			folderPath := path.Join(testsFolderPath, folder.Name())
			params.OverrideBeaconConfig(utils.CaseConfig(t, base, folderPath))
			run(t, folderPath)
		})
	}
}
