package epoch_processing

import (
	"os"
	"path"
	"strings"
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	state_native "github.com/OffchainLabs/prysm/v7/beacon-chain/state/state-native"
	"github.com/OffchainLabs/prysm/v7/build/bazel"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
	"github.com/golang/snappy"
)

type epochOperation func(*testing.T, state.BeaconState) (state.BeaconState, error)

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
