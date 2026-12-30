package evaluators

import (
	"context"
	"fmt"

	"github.com/OffchainLabs/prysm/v7/api/client"
	"github.com/OffchainLabs/prysm/v7/api/client/beacon"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/encoding/ssz/detect"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"github.com/pkg/errors"
)

// getBlocksForEpoch returns the canonical blocks of an epoch, in slot order.
func getBlocksForEpoch(ctx context.Context, c *beacon.Client, epoch primitives.Epoch) ([]interfaces.ReadOnlySignedBeaconBlock, error) {
	start, err := slots.EpochStart(epoch)
	if err != nil {
		return nil, fmt.Errorf("get start slot of epoch %d: %w", epoch, err)
	}

	var blks []interfaces.ReadOnlySignedBeaconBlock
	for slot := start; slot < start+params.BeaconConfig().SlotsPerEpoch; slot++ {
		enc, err := c.GetBlock(ctx, beacon.IdFromSlot(slot))
		if errors.Is(err, client.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("get block at slot %d: %w", slot, err)
		}

		vu, err := detect.FromBlock(enc)
		if err != nil {
			return nil, fmt.Errorf("detect fork of block at slot %d: %w", slot, err)
		}

		blk, err := vu.UnmarshalBeaconBlock(enc)
		if err != nil {
			return nil, fmt.Errorf("unmarshal block at slot %d: %w", slot, err)
		}

		blks = append(blks, blk)
	}

	return blks, nil
}
