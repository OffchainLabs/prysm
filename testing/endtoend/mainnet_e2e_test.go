package endtoend

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/testing/endtoend/types"
)

// Run mainnet e2e config with the current release validator against latest beacon node.
func TestEndToEnd_MainnetConfig_ValidatorAtCurrentRelease(t *testing.T) {
	r := e2eMainnet(t, true, false, types.InitForkCfg(version.Fulu, version.Fulu, params.E2EMainnetTestConfig()))
	r.run()
}

func TestEndToEnd_MainnetConfig_MultiClient(t *testing.T) {
	cfg := types.InitForkCfg(version.Fulu, version.Fulu, params.E2EMainnetTestConfig())
	// BPO (Blob Parameter Optimization) schedule
	cfg.BlobSchedule = []params.BlobScheduleEntry{
		{Epoch: cfg.ElectraForkEpoch, MaxBlobsPerBlock: uint64(cfg.DeprecatedMaxBlobsPerBlockElectra)},
		{Epoch: 4, MaxBlobsPerBlock: 15},
		{Epoch: 6, MaxBlobsPerBlock: 21},
	}
	cfg.InitializeForkSchedule()

	e2eMainnet(t, false, true, cfg, types.WithEpochs(8), types.WithLargeBlobs()).run()
}
