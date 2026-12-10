package doublylinkedtree

import (
	"context"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/forkchoice"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"github.com/pkg/errors"
)

func (f *ForkChoice) SetVoterBalancesByRooter(handler forkchoice.VoterBalancesByRooter) {
	f.voterBalancesByRoot = handler
}

func (f *ForkChoice) countsVotersOnly() bool {
	return f.voterBalancesByRoot != nil && f.store.justifiedCheckpoint.Epoch >= params.BeaconConfig().PQForkEpoch
}

// Spec: get_fork_choice_indices
func (f *ForkChoice) updateVoterBalances(ctx context.Context, root [32]byte) error {
	current := slots.EpochsSinceGenesis(f.store.genesisTime)
	balances, weight, err := f.voterBalancesByRoot(ctx, root, f.store.justifiedCheckpoint.Epoch, current)
	if err != nil && f.store.treeRootNode != nil && f.store.treeRootNode.root != root {
		balances, weight, err = f.voterBalancesByRoot(ctx, f.store.treeRootNode.root, f.store.justifiedCheckpoint.Epoch, current)
	}
	if err != nil {
		return errors.Wrap(err, "could not get voter balances")
	}
	f.justifiedBalances = balances
	f.store.committeeWeight = weight
	return nil
}
