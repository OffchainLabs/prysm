package genesis

import (
	"context"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/blocks"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/decoupled"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
)

// The genesis block is rebuilt from the state, so the header has to commit to an empty Decoupled body.
func decoupledGenesis(ctx context.Context, pre state.BeaconState) (state.BeaconState, error) {
	st, err := decoupled.UpgradeToDecoupled(pre)
	if err != nil {
		return nil, err
	}
	blk, err := blocks.NewGenesisBlockForState(ctx, st)
	if err != nil {
		return nil, err
	}
	bodyRoot, err := blk.Block().Body().HashTreeRoot()
	if err != nil {
		return nil, err
	}
	header := st.LatestBlockHeader()
	header.BodyRoot = bodyRoot[:]
	return st, st.SetLatestBlockHeader(header)
}
