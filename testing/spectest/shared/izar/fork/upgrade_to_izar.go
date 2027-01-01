package fork

import (
	"path"
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/gloas"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	state_native "github.com/OffchainLabs/prysm/v7/beacon-chain/state/state-native"
	"github.com/OffchainLabs/prysm/v7/config/params"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/spectest/utils"
	"github.com/OffchainLabs/prysm/v7/testing/util"
	"github.com/golang/snappy"
)

func RunUpgradeToIzar(t *testing.T, config string) {
	runCases(t, config, "fork/fork/pyspec_tests", func(t *testing.T, casePath string) {
		pre := &ethpb.BeaconStateHeze{}
		require.NoError(t, pre.UnmarshalSSZ(readSSZ(t, casePath, "pre.ssz_snappy")), "Failed to unmarshal")
		preState, err := state_native.New(pre)
		require.NoError(t, err)
		postState, err := gloas.UpgradeToIzar(t.Context(), preState)
		require.NoError(t, err)

		expected := &ethpb.BeaconStateIzar{}
		require.NoError(t, expected.UnmarshalSSZ(readSSZ(t, casePath, "post.ssz_snappy")), "Failed to unmarshal")
		require.DeepSSZEqual(t, expected, postState.ToContainerUnsafe(), "Post state does not match expected")
	})
}

func runCases(t *testing.T, config, folderPath string, run func(t *testing.T, casePath string)) {
	require.NoError(t, utils.SetConfig(t, config))

	base := params.BeaconConfig().Copy()
	defer params.OverrideBeaconConfig(base)
	testFolders, testsFolderPath := utils.TestFolders(t, config, version.String(version.Izar), folderPath)
	if len(testFolders) == 0 {
		t.Fatalf("No test folders found for %s/%s/%s", config, version.String(version.Izar), folderPath)
	}
	for _, folder := range testFolders {
		t.Run(folder.Name(), func(t *testing.T) {
			casePath := path.Join(testsFolderPath, folder.Name())
			params.OverrideBeaconConfig(utils.CaseConfig(t, base, casePath))
			helpers.ClearCache()
			run(t, casePath)
		})
	}
}

func readSSZ(t *testing.T, casePath, name string) []byte {
	file, err := util.BazelFileBytes(casePath, name)
	require.NoError(t, err)
	ssz, err := snappy.Decode(nil /* dst */, file)
	require.NoError(t, err, "Failed to decompress")
	return ssz
}
