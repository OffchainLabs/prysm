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

func isIzarEpoch(epoch primitives.Epoch) bool {
	return epoch >= params.BeaconConfig().IzarForkEpoch
}

// Asks the beacon node nothing when the fork is unscheduled or at genesis.
func isIzarForkActive(ctx context.Context, genesisProvider GenesisProvider) (bool, error) {
	config := params.BeaconConfig()

	switch config.IzarForkEpoch {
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

	return isIzarEpoch(slots.ToEpoch(slots.CurrentSlot(time.Unix(genesisTime, 0)))), nil
}
