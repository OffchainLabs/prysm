package sanity

import (
	"fmt"
	"path"
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/transition"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	state_native "github.com/OffchainLabs/prysm/v7/beacon-chain/state/state-native"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/spectest/utils"
	"github.com/OffchainLabs/prysm/v7/testing/util"
	"github.com/golang/snappy"
)

func init() {
	transition.SkipSlotCache.Disable()
}

type blocksMeta struct {
	BlocksCount int `json:"blocks_count"`
}

func RunBlockProcessingTest(t *testing.T, config, folderPath string) {
	runCases(t, config, folderPath, func(t *testing.T, casePath string) {
		st := readState(t, casePath, "pre.ssz_snappy")

		file, err := util.BazelFileBytes(casePath, "meta.yaml")
		require.NoError(t, err)
		meta := &blocksMeta{}
		require.NoError(t, utils.UnmarshalYaml(file, meta), "Failed to Unmarshal")

		var transitionError error
		for i := range meta.BlocksCount {
			block := &ethpb.SignedBeaconBlockIzar{}
			require.NoError(t, block.UnmarshalSSZ(readSSZ(t, casePath, fmt.Sprintf("blocks_%d.ssz_snappy", i))), "Failed to unmarshal")
			wsb, err := blocks.NewSignedBeaconBlock(block)
			require.NoError(t, err)
			var processed state.BeaconState
			processed, transitionError = transition.ExecuteStateTransition(t.Context(), st, wsb)
			if transitionError != nil {
				break
			}
			st = processed
		}

		if _, err := util.BazelFileBytes(casePath, "post.ssz_snappy"); err != nil {
			if transitionError == nil {
				t.Fatal("Did not fail when expected")
			}
			t.Logf("Expected failure; failure reason = %v", transitionError)
			return
		}
		require.NoError(t, transitionError)
		require.DeepSSZEqual(t, st.ToContainerUnsafe(), readState(t, casePath, "post.ssz_snappy").ToContainerUnsafe(), "Post state does not match expected")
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

func readState(t *testing.T, casePath, name string) state.BeaconState {
	base := &ethpb.BeaconStateIzar{}
	require.NoError(t, base.UnmarshalSSZ(readSSZ(t, casePath, name)), "Failed to unmarshal")
	st, err := state_native.NewUnsafe(base)
	require.NoError(t, err)
	return st
}
