package beacon_api

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/time/slots"
)

// isPQEpoch reports whether `epoch` is in the PQ fork.
func isPQEpoch(epoch primitives.Epoch) bool {
	return epoch >= params.BeaconConfig().PQForkEpoch
}

// isPQForkActive reports whether the PQ fork is active now, from the genesis time of the beacon node of `genesisProvider`.
// It asks nothing to the beacon node when the PQ fork is not scheduled or is at genesis.
func isPQForkActive(ctx context.Context, genesisProvider GenesisProvider) (bool, error) {
	config := params.BeaconConfig()

	switch config.PQForkEpoch {
	case config.FarFutureEpoch:
		return false, nil
	case 0:
		return true, nil
	}

	genesis, err := genesisProvider.Genesis(ctx)
	if err != nil {
		return false, fmt.Errorf("genesis: %w", err)
	}

	genesisTime, err := strconv.ParseInt(genesis.GenesisTime, 10, 64)
	if err != nil {
		return false, fmt.Errorf("parse genesis time %s: %w", genesis.GenesisTime, err)
	}

	return isPQEpoch(slots.ToEpoch(slots.CurrentSlot(time.Unix(genesisTime, 0)))), nil
}
