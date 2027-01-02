package epoch_processing

import (
	"context"
	"path"
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/electra"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/spectest/utils"
)

func RunPendingDepositsTests(t *testing.T, config string, fork int) {
	runPendingDepositsTestsAt(t, config, fork, "epoch_processing/pending_deposits/pyspec_tests")
}

func RunPendingDepositsChurnTests(t *testing.T, config string, fork int) {
	runPendingDepositsTestsAt(t, config, fork, "epoch_processing/pending_deposits_churn/pyspec_tests")
}

func runPendingDepositsTestsAt(t *testing.T, config string, fork int, testPath string) {
	require.NoError(t, utils.SetConfig(t, config))

	base := params.BeaconConfig().Copy()
	defer params.OverrideBeaconConfig(base)
	testFolders, testsFolderPath := utils.TestFolders(t, config, version.String(fork), testPath)
	for _, folder := range testFolders {
		t.Run(folder.Name(), func(t *testing.T) {
			folderPath := path.Join(testsFolderPath, folder.Name())
			params.OverrideBeaconConfig(utils.CaseConfig(t, base, folderPath))
			RunEpochOperationTest(t, fork, folderPath, processPendingDeposits)
		})
	}
}

func processPendingDeposits(t *testing.T, st state.BeaconState) (state.BeaconState, error) {
	tab, err := helpers.TotalActiveBalance(context.TODO(), st)
	require.NoError(t, err)
	return st, electra.ProcessPendingDeposits(context.TODO(), st, primitives.Gwei(tab))
}
