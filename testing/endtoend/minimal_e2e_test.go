package endtoend

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/testing/endtoend/types"
)

// TestEndToEnd_MinimalConfig is the pre-submit e2e test for the transition from Fulu to Gloas.
// It is the only minimal test with a fork transition. It runs 10 epochs, so that all evaluators complete:
//   - Participation at epoch 2
//   - BPO 1 at epoch 2 (15 blobs)
//   - Finalization at epoch 3
//   - BPO 2 at epoch 3 (21 blobs)
//   - Gloas fork transition at epoch 4
//   - Exit proposed at epoch 4 (the earliest possible due to ShardCommitteePeriod=4)
//   - Exit confirmed at epoch 5
//   - Withdrawal submitted at epoch 5
//   - Withdrawal verified at epoch 8 (exit epoch 4 + 1 + MaxSeedLookahead + MinValidatorWithdrawabilityDelay + 1)
//   - Deposits verified at epoch 9
func TestEndToEnd_MinimalConfig(t *testing.T) {
	cfg := types.InitForkCfg(version.Fulu, version.Gloas, params.E2ETestConfig())
	// The blob limits increase before Gloas, as on mainnet.
	cfg.GloasForkEpoch = 4
	cfg.BlobSchedule = []params.BlobScheduleEntry{
		{Epoch: cfg.ElectraForkEpoch, MaxBlobsPerBlock: uint64(cfg.DeprecatedMaxBlobsPerBlockElectra)},
		{Epoch: 2, MaxBlobsPerBlock: 15},
		{Epoch: 3, MaxBlobsPerBlock: 21},
	}
	cfg.InitializeForkSchedule()

	r := e2eMinimal(t, cfg,
		types.WithCheckpointSync(),
		types.WithEpochs(10),
		types.WithExitEpoch(4), // Minimum due to ShardCommitteePeriod=4
		types.WithLargeBlobs(), // Use large blob transactions for BPO testing
	)
	r.run()
}
