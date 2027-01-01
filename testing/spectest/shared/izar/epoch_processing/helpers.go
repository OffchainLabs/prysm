package epoch_processing

import (
	"os"
	"path"
	"strings"
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	state_native "github.com/OffchainLabs/prysm/v7/beacon-chain/state/state-native"
	"github.com/OffchainLabs/prysm/v7/build/bazel"
	"github.com/OffchainLabs/prysm/v7/config/params"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/spectest/utils"
	"github.com/OffchainLabs/prysm/v7/testing/util"
	"github.com/golang/snappy"
)

type epochOperation func(*testing.T, state.BeaconState) (state.BeaconState, error)

func runEpochProcessingTests(t *testing.T, config, handler string, operationFn epochOperation) {
	require.NoError(t, utils.SetConfig(t, config))

	base := params.BeaconConfig().Copy()
	defer params.OverrideBeaconConfig(base)
	testPath := "epoch_processing/" + handler + "/pyspec_tests"
	testFolders, testsFolderPath := utils.TestFolders(t, config, version.String(version.Izar), testPath)
	if len(testFolders) == 0 {
		t.Fatalf("No test folders found for %s/%s/%s", config, version.String(version.Izar), testPath)
	}
	for _, folder := range testFolders {
		t.Run(folder.Name(), func(t *testing.T) {
			folderPath := path.Join(testsFolderPath, folder.Name())
			// Cases override config values such as the core size, and their states can share a committee cache key.
			params.OverrideBeaconConfig(utils.CaseConfig(t, base, folderPath))
			helpers.ClearCache()
			RunEpochOperationTest(t, folderPath, operationFn)
		})
	}
}

func RunEpochOperationTest(t *testing.T, testFolderPath string, operationFn epochOperation) {
	preFile, err := util.BazelFileBytes(path.Join(testFolderPath, "pre.ssz_snappy"))
	require.NoError(t, err)
	preState, err := sszSnappyToState(preFile)
	require.NoError(t, err)

	postPath, err := bazel.Runfile(path.Join(testFolderPath, "post.ssz_snappy"))
	postExists := true
	if err != nil && strings.Contains(err.Error(), "could not locate file") {
		postExists = false
	} else if err != nil {
		t.Fatal(err)
	}

	got, err := operationFn(t, preState)
	if !postExists {
		require.NotNil(t, err, "Did not fail when expected")
		return
	}
	require.NoError(t, err)

	postFile, err := os.ReadFile(postPath) // #nosec G304
	require.NoError(t, err)
	want, err := sszSnappyToState(postFile)
	require.NoError(t, err)
	require.DeepSSZEqual(t, got.ToContainerUnsafe(), want.ToContainerUnsafe(), "Post state does not match expected")
}

func sszSnappyToState(b []byte) (state.BeaconState, error) {
	decoded, err := snappy.Decode(nil, b)
	if err != nil {
		return nil, err
	}
	base := &ethpb.BeaconStateIzar{}
	if err := base.UnmarshalSSZ(decoded); err != nil {
		return nil, err
	}
	return state_native.NewUnsafe(base)
}
