package epoch_processing

import (
	"path"
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/gloas"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/spectest/utils"
)

// RunProposerLookaheadTests executes "epoch_processing/proposer_lookahead" tests.
func RunProposerLookaheadTests(t *testing.T, config string, fork int) {
	require.NoError(t, utils.SetConfig(t, config))

	testFolders, testsFolderPath := utils.TestFolders(t, config, version.String(fork), "epoch_processing/proposer_lookahead/pyspec_tests")
	for _, folder := range testFolders {
		t.Run(folder.Name(), func(t *testing.T) {
			folderPath := path.Join(testsFolderPath, folder.Name())
			RunEpochOperationTest(t, fork, folderPath, processProposerLookaheadWrapper)
		})
	}
}

func processProposerLookaheadWrapper(t *testing.T, st state.BeaconState) (state.BeaconState, error) {
	ctx := t.Context()
	if err := gloas.ProcessProposerLookahead(ctx, st); err != nil {
		return nil, err
	}
	return st, nil
}
