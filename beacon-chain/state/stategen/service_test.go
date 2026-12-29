package stategen

import (
	"context"
	"fmt"
	"testing"

	testDB "github.com/OffchainLabs/prysm/v7/beacon-chain/db/testing"
	doublylinkedtree "github.com/OffchainLabs/prysm/v7/beacon-chain/forkchoice/doubly-linked-tree"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/assert"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
)

func TestResume(t *testing.T) {
	ctx := t.Context()
	beaconDB := testDB.SetupDB(t)

	service := New(beaconDB, doublylinkedtree.New())
	b := util.NewBeaconBlock()
	util.SaveBlock(t, ctx, service.beaconDB, b)
	root, err := b.Block.HashTreeRoot()
	require.NoError(t, err)
	beaconState, _ := util.DeterministicGenesisState(t, 32)
	require.NoError(t, beaconState.SetSlot(params.BeaconConfig().SlotsPerEpoch))
	require.NoError(t, service.beaconDB.SaveState(ctx, beaconState, root))
	require.NoError(t, service.beaconDB.SaveGenesisBlockRoot(ctx, root))
	require.NoError(t, service.beaconDB.SaveFinalizedCheckpoint(ctx, &ethpb.Checkpoint{Root: root[:]}))

	resumeState, err := service.Resume(ctx, beaconState)
	require.NoError(t, err)
	require.DeepSSZEqual(t, beaconState.ToContainerUnsafe(), resumeState.ToContainerUnsafe())
	assert.Equal(t, service.finalizedInfo.root, root, "Did not get wanted root")
	assert.Equal(t, beaconState.Slot(), service.migratedSlot)
	require.Equal(t, float64(beaconState.Slot()), readStateGenMetric(t, migrateToColdMigratedSlot).Gauge.GetValue())
}

func TestFillPubkeyCache(t *testing.T) {
	// The registry spans several batches, and the last one is partial.
	newState := func(t *testing.T) state.BeaconState {
		st, _ := util.DeterministicGenesisState(t, 2*pubkeyCacheBatchSize+10)
		return st
	}
	// corrupt replaces the public key of a validator with one that is not a valid point.
	corrupt := func(t *testing.T, st state.BeaconState, idx primitives.ValidatorIndex, activation primitives.Epoch) {
		val, err := st.ValidatorAtIndex(idx)
		require.NoError(t, err)
		val.PublicKey = make([]byte, 48)
		val.ActivationEpoch = activation
		require.NoError(t, st.UpdateValidatorAtIndex(idx, val))
	}

	// The registry has 3 batches. With 2 workers, a batch may have to wait for a free worker. With 4, it never does.
	for _, workers := range []int{2, 4} {
		t.Run(fmt.Sprintf("%d workers", workers), func(t *testing.T) {
			t.Run("all active", func(t *testing.T) {
				require.NoError(t, fillPubkeyCache(t.Context(), newState(t), 0, workers))
			})

			t.Run("invalid active key in a full batch", func(t *testing.T) {
				st := newState(t)
				corrupt(t, st, 3, 0)
				require.ErrorContains(t, "could not unmarshal bytes into public key", fillPubkeyCache(t.Context(), st, 0, workers))
			})

			t.Run("invalid active key in the last partial batch", func(t *testing.T) {
				st := newState(t)
				corrupt(t, st, 2*pubkeyCacheBatchSize+9, 0)
				require.ErrorContains(t, "could not unmarshal bytes into public key", fillPubkeyCache(t.Context(), st, 0, workers))
			})

			t.Run("inactive validators are skipped", func(t *testing.T) {
				st := newState(t)
				corrupt(t, st, 3, 5)
				require.NoError(t, fillPubkeyCache(t.Context(), st, 0, workers))
			})

			t.Run("canceled context", func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				cancel()
				require.ErrorIs(t, fillPubkeyCache(ctx, newState(t), 0, workers), context.Canceled)
			})
		})
	}
}
