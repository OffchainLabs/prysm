package types

import (
	"math"

	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	log "github.com/sirupsen/logrus"
)

func InitForkCfg(start, end int, c *params.BeaconChainConfig) *params.BeaconChainConfig {
	c = c.Copy()
	if end < start {
		panic("end fork is less than the start fork") // lint:nopanic -- test code.
	}
	if start < version.Fulu {
		log.Fatal("E2e tests require starting from Fulu or later") // lint:nopanic -- test code.
	}
	c.AltairForkEpoch = 0
	c.BellatrixForkEpoch = 0
	c.CapellaForkEpoch = 0
	c.DenebForkEpoch = 0
	c.ElectraForkEpoch = 0
	c.FuluForkEpoch = 0

	if end < version.Heze {
		c.HezeForkEpoch = math.MaxUint64
	}
	if end < version.Gloas {
		c.GloasForkEpoch = math.MaxUint64
	}
	c.TerminalTotalDifficulty = "0"
	c.BlobSchedule = []params.BlobScheduleEntry{
		{Epoch: c.ElectraForkEpoch, MaxBlobsPerBlock: uint64(c.DeprecatedMaxBlobsPerBlockElectra)},
	}
	c.InitializeForkSchedule()
	return c
}
