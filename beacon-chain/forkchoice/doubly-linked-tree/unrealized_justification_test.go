package doublylinkedtree

import (
	"testing"

	"github.com/OffchainLabs/go-bitfield"
	forkchoicetypes "github.com/OffchainLabs/prysm/v7/beacon-chain/forkchoice/types"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
	"github.com/OffchainLabs/prysm/v7/time/slots"
)

func TestStore_SetUnrealizedEpochs(t *testing.T) {
	f := setup(1, 1)
	ctx := t.Context()
	state, blkRoot, err := prepareForkchoiceState(ctx, 100, [32]byte{'a'}, params.BeaconConfig().ZeroHash, [32]byte{'A'}, 1, 1)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, state, blkRoot))
	state, blkRoot, err = prepareForkchoiceState(ctx, 101, [32]byte{'b'}, [32]byte{'a'}, [32]byte{'B'}, 1, 1)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, state, blkRoot))
	state, blkRoot, err = prepareForkchoiceState(ctx, 102, [32]byte{'c'}, [32]byte{'b'}, [32]byte{'C'}, 1, 1)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, state, blkRoot))
	require.Equal(t, primitives.Epoch(1), f.store.emptyNodeByRoot[[32]byte{'b'}].node.unrealizedJustified.Epoch)
	require.Equal(t, primitives.Epoch(1), f.store.emptyNodeByRoot[[32]byte{'b'}].node.unrealizedFinalizedEpoch)
	require.NoError(t, f.store.setUnrealizedJustifiedCheckpoint([32]byte{'b'}, 2, [32]byte{}))
	require.NoError(t, f.store.setUnrealizedFinalizedEpoch([32]byte{'b'}, 2))
	require.Equal(t, primitives.Epoch(2), f.store.emptyNodeByRoot[[32]byte{'b'}].node.unrealizedJustified.Epoch)
	require.Equal(t, primitives.Epoch(2), f.store.emptyNodeByRoot[[32]byte{'b'}].node.unrealizedFinalizedEpoch)

	require.ErrorIs(t, errInvalidUnrealizedJustifiedEpoch, f.store.setUnrealizedJustifiedCheckpoint([32]byte{'b'}, 0, [32]byte{}))
	require.ErrorIs(t, errInvalidUnrealizedFinalizedEpoch, f.store.setUnrealizedFinalizedEpoch([32]byte{'b'}, 0))
}

func TestStore_UpdateUnrealizedCheckpoints(t *testing.T) {
	f := setup(1, 1)
	ctx := t.Context()
	state, blkRoot, err := prepareForkchoiceState(ctx, 100, [32]byte{'a'}, params.BeaconConfig().ZeroHash, [32]byte{'A'}, 1, 1)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, state, blkRoot))
	state, blkRoot, err = prepareForkchoiceState(ctx, 101, [32]byte{'b'}, [32]byte{'a'}, [32]byte{'B'}, 1, 1)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, state, blkRoot))
	state, blkRoot, err = prepareForkchoiceState(ctx, 102, [32]byte{'c'}, [32]byte{'b'}, [32]byte{'C'}, 1, 1)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, state, blkRoot))

}

// Epoch 2    |   Epoch 3
//
//	    |
//	  C |
//	/   |
//
// A <-- B    |
//
//	\   |
//	  ---- D
//
// B is the first block that justifies A.
func TestStore_LongFork(t *testing.T) {
	f := setup(1, 1)
	ctx := t.Context()
	state, blkRoot, err := prepareForkchoiceState(ctx, 75, [32]byte{'a'}, params.BeaconConfig().ZeroHash, [32]byte{'A'}, 1, 1)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, state, blkRoot))
	state, blkRoot, err = prepareForkchoiceState(ctx, 80, [32]byte{'b'}, [32]byte{'a'}, [32]byte{'B'}, 1, 1)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, state, blkRoot))
	require.NoError(t, f.store.setUnrealizedJustifiedCheckpoint([32]byte{'b'}, 2, [32]byte{}))
	state, blkRoot, err = prepareForkchoiceState(ctx, 95, [32]byte{'c'}, [32]byte{'b'}, [32]byte{'C'}, 1, 1)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, state, blkRoot))
	require.NoError(t, f.store.setUnrealizedJustifiedCheckpoint([32]byte{'c'}, 2, [32]byte{}))

	// Add an attestation to c, it is head
	f.ProcessAttestation(ctx, []uint64{0}, [32]byte{'c'}, params.BeaconConfig().SlotsPerEpoch, true)
	f.justifiedBalances = []uint64{100}
	c := f.store.emptyNodeByRoot[[32]byte{'c'}]
	require.Equal(t, primitives.Epoch(2), slots.ToEpoch(c.node.slot))
	driftGenesisTime(f, c.node.slot, 0)
	headRoot, err := f.Head(ctx)
	require.NoError(t, err)
	require.Equal(t, [32]byte{'c'}, headRoot)

	// c remains the head even if a block d with higher realized justification is seen
	ha := [32]byte{'a'}
	state, blkRoot, err = prepareForkchoiceState(ctx, 103, [32]byte{'d'}, [32]byte{'b'}, [32]byte{'D'}, 2, 1)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, state, blkRoot))
	require.NoError(t, f.UpdateJustifiedCheckpoint(ctx, &forkchoicetypes.Checkpoint{Epoch: 2, Root: ha}))
	d := f.store.emptyNodeByRoot[[32]byte{'d'}]
	require.Equal(t, primitives.Epoch(3), slots.ToEpoch(d.node.slot))
	driftGenesisTime(f, d.node.slot, 0)
	require.Equal(t, true, d.node.viableForHead(f.store.justifiedCheckpoint.Epoch, slots.ToEpoch(d.node.slot)))
	headRoot, err = f.Head(ctx)
	require.NoError(t, err)
	require.Equal(t, [32]byte{'c'}, headRoot)
	require.Equal(t, uint64(0), f.store.emptyNodeByRoot[[32]byte{'d'}].node.weight)
	require.Equal(t, uint64(100), f.store.emptyNodeByRoot[[32]byte{'c'}].node.weight)
}

//	Epoch 1                Epoch 2               Epoch 3
//	                |                      |
//	                |                      |
//
// A <-- B <-- C <-- D <-- E <-- F <-- G <-- H |
//
//	|        \             |
//	|         --------------- I
//	|                      |
//
// E justifies A. G justifies E.
func TestStore_NoDeadLock(t *testing.T) {
	f := setup(0, 0)
	ctx := t.Context()

	// Epoch 1 blocks
	state, blkRoot, err := prepareForkchoiceState(ctx, 100, [32]byte{'a'}, params.BeaconConfig().ZeroHash, [32]byte{'A'}, 0, 0)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, state, blkRoot))
	state, blkRoot, err = prepareForkchoiceState(ctx, 101, [32]byte{'b'}, [32]byte{'a'}, [32]byte{'B'}, 0, 0)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, state, blkRoot))
	state, blkRoot, err = prepareForkchoiceState(ctx, 102, [32]byte{'c'}, [32]byte{'b'}, [32]byte{'C'}, 0, 0)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, state, blkRoot))
	state, blkRoot, err = prepareForkchoiceState(ctx, 103, [32]byte{'d'}, [32]byte{'c'}, [32]byte{'D'}, 0, 0)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, state, blkRoot))

	// Epoch 2 Blocks
	state, blkRoot, err = prepareForkchoiceState(ctx, 104, [32]byte{'e'}, [32]byte{'d'}, [32]byte{'E'}, 0, 0)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, state, blkRoot))
	require.NoError(t, f.store.setUnrealizedJustifiedCheckpoint([32]byte{'e'}, 1, [32]byte{}))
	state, blkRoot, err = prepareForkchoiceState(ctx, 105, [32]byte{'f'}, [32]byte{'e'}, [32]byte{'F'}, 0, 0)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, state, blkRoot))
	require.NoError(t, f.store.setUnrealizedJustifiedCheckpoint([32]byte{'f'}, 1, [32]byte{}))
	state, blkRoot, err = prepareForkchoiceState(ctx, 106, [32]byte{'g'}, [32]byte{'f'}, [32]byte{'G'}, 0, 0)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, state, blkRoot))
	require.NoError(t, f.store.setUnrealizedJustifiedCheckpoint([32]byte{'g'}, 2, [32]byte{}))
	require.NoError(t, f.store.setUnrealizedFinalizedEpoch([32]byte{'g'}, 1))
	f.store.unrealizedJustifiedCheckpoint = &forkchoicetypes.Checkpoint{Epoch: 2}
	f.store.unrealizedFinalizedCheckpoint = &forkchoicetypes.Checkpoint{Epoch: 1}
	state, blkRoot, err = prepareForkchoiceState(ctx, 107, [32]byte{'h'}, [32]byte{'g'}, [32]byte{'H'}, 0, 0)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, state, blkRoot))
	require.NoError(t, f.store.setUnrealizedJustifiedCheckpoint([32]byte{'h'}, 2, [32]byte{}))
	require.NoError(t, f.store.setUnrealizedFinalizedEpoch([32]byte{'h'}, 1))
	// Add an attestation for h
	f.ProcessAttestation(ctx, []uint64{0}, [32]byte{'h'}, params.BeaconConfig().SlotsPerEpoch, true)

	// Epoch 3
	// Current Head is H
	f.justifiedBalances = []uint64{100}
	headRoot, err := f.Head(ctx)
	require.NoError(t, err)
	require.Equal(t, [32]byte{'h'}, headRoot)
	require.Equal(t, primitives.Epoch(0), f.JustifiedCheckpoint().Epoch)

	// Insert Block I, it becomes Head
	hr := [32]byte{'i'}
	state, blkRoot, err = prepareForkchoiceState(ctx, 108, hr, [32]byte{'f'}, [32]byte{'I'}, 1, 0)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, state, blkRoot))
	ha := [32]byte{'a'}
	require.NoError(t, f.UpdateJustifiedCheckpoint(ctx, &forkchoicetypes.Checkpoint{Epoch: 1, Root: ha}))
	headRoot, err = f.Head(ctx)
	require.NoError(t, err)
	require.Equal(t, [32]byte{'i'}, headRoot)
	require.Equal(t, primitives.Epoch(1), f.JustifiedCheckpoint().Epoch)
	require.Equal(t, primitives.Epoch(0), f.FinalizedCheckpoint().Epoch)

	// Realized Justified checkpoints, H becomes head
	require.NoError(t, f.updateUnrealizedCheckpoints(ctx))
	headRoot, err = f.Head(ctx)
	require.NoError(t, err)
	require.Equal(t, [32]byte{'h'}, headRoot)
	require.Equal(t, primitives.Epoch(2), f.JustifiedCheckpoint().Epoch)
	require.Equal(t, primitives.Epoch(1), f.FinalizedCheckpoint().Epoch)
}

//	  Epoch  2       |         Epoch 3
//	                 |
//	            -- D (late)
//	           /     |
//	A <- B <- C      |
//	           \     |
//	            -- -- -- E <- F <- G <- H
//	                 |
//
// D justifies and comes late.
func TestStore_ForkNextEpoch(t *testing.T) {
	f := setup(1, 0)
	ctx := t.Context()

	// Epoch 1 blocks (D does not arrive)
	state, blkRoot, err := prepareForkchoiceState(ctx, 92, [32]byte{'a'}, params.BeaconConfig().ZeroHash, [32]byte{'A'}, 1, 0)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, state, blkRoot))
	state, blkRoot, err = prepareForkchoiceState(ctx, 93, [32]byte{'b'}, [32]byte{'a'}, [32]byte{'B'}, 1, 0)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, state, blkRoot))
	state, blkRoot, err = prepareForkchoiceState(ctx, 94, [32]byte{'c'}, [32]byte{'b'}, [32]byte{'C'}, 1, 0)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, state, blkRoot))

	// Epoch 2 blocks
	state, blkRoot, err = prepareForkchoiceState(ctx, 96, [32]byte{'e'}, [32]byte{'c'}, [32]byte{'E'}, 1, 0)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, state, blkRoot))
	state, blkRoot, err = prepareForkchoiceState(ctx, 97, [32]byte{'f'}, [32]byte{'e'}, [32]byte{'F'}, 1, 0)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, state, blkRoot))
	state, blkRoot, err = prepareForkchoiceState(ctx, 98, [32]byte{'g'}, [32]byte{'f'}, [32]byte{'G'}, 1, 0)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, state, blkRoot))
	state, blkRoot, err = prepareForkchoiceState(ctx, 99, [32]byte{'h'}, [32]byte{'g'}, [32]byte{'H'}, 1, 0)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, state, blkRoot))

	// Insert an attestation to H, H is head
	f.ProcessAttestation(ctx, []uint64{0}, [32]byte{'h'}, params.BeaconConfig().SlotsPerEpoch, true)
	f.justifiedBalances = []uint64{100}
	headRoot, err := f.Head(ctx)
	require.NoError(t, err)
	require.Equal(t, [32]byte{'h'}, headRoot)
	require.Equal(t, primitives.Epoch(1), f.JustifiedCheckpoint().Epoch)

	// D arrives late, D is head
	state, blkRoot, err = prepareForkchoiceState(ctx, 95, [32]byte{'d'}, [32]byte{'c'}, [32]byte{'D'}, 1, 0)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, state, blkRoot))
	require.NoError(t, f.store.setUnrealizedJustifiedCheckpoint([32]byte{'d'}, 2, [32]byte{}))
	f.store.unrealizedJustifiedCheckpoint = &forkchoicetypes.Checkpoint{Epoch: 2}
	require.NoError(t, f.updateUnrealizedCheckpoints(ctx))
	headRoot, err = f.Head(ctx)
	require.NoError(t, err)
	require.Equal(t, [32]byte{'d'}, headRoot)
	require.Equal(t, primitives.Epoch(2), f.JustifiedCheckpoint().Epoch)
	require.Equal(t, uint64(0), f.store.emptyNodeByRoot[[32]byte{'d'}].node.weight)
	require.Equal(t, uint64(100), f.store.emptyNodeByRoot[[32]byte{'h'}].node.weight)
	// Set current epoch to 3, and H's unrealized checkpoint. Check it's head
	driftGenesisTime(f, 99, 0)
	require.NoError(t, f.store.setUnrealizedJustifiedCheckpoint([32]byte{'h'}, 2, [32]byte{}))
	headRoot, err = f.Head(ctx)
	require.NoError(t, err)
	require.Equal(t, [32]byte{'h'}, headRoot)
	require.Equal(t, primitives.Epoch(2), f.JustifiedCheckpoint().Epoch)
	require.Equal(t, uint64(0), f.store.emptyNodeByRoot[[32]byte{'d'}].node.weight)
	require.Equal(t, uint64(100), f.store.emptyNodeByRoot[[32]byte{'h'}].node.weight)
}

func TestStore_PullTips_Heuristics(t *testing.T) {
	ctx := t.Context()
	t.Run("Current epoch is justified", func(tt *testing.T) {
		f := setup(1, 1)
		st, root, err := prepareForkchoiceState(ctx, 65, [32]byte{'p'}, [32]byte{}, [32]byte{}, 1, 1)
		require.NoError(tt, err)
		require.NoError(tt, f.InsertNode(ctx, st, root))
		f.store.emptyNodeByRoot[[32]byte{'p'}].node.unrealizedJustified.Epoch = primitives.Epoch(2)
		driftGenesisTime(f, 66, 0)

		st, root, err = prepareForkchoiceState(ctx, 66, [32]byte{'h'}, [32]byte{'p'}, [32]byte{}, 1, 1)
		require.NoError(tt, err)
		require.NoError(tt, f.InsertNode(ctx, st, root))
		require.Equal(tt, primitives.Epoch(2), f.store.emptyNodeByRoot[[32]byte{'h'}].node.unrealizedJustified.Epoch)
		require.Equal(tt, primitives.Epoch(1), f.store.emptyNodeByRoot[[32]byte{'h'}].node.unrealizedFinalizedEpoch)
	})

	t.Run("Previous Epoch is justified and too early for current", func(tt *testing.T) {
		f := setup(1, 1)
		st, root, err := prepareForkchoiceState(ctx, 95, [32]byte{'p'}, [32]byte{}, [32]byte{}, 1, 1)
		require.NoError(tt, err)
		require.NoError(tt, f.InsertNode(ctx, st, root))
		f.store.emptyNodeByRoot[[32]byte{'p'}].node.unrealizedJustified.Epoch = primitives.Epoch(2)
		driftGenesisTime(f, 96, 0)

		st, root, err = prepareForkchoiceState(ctx, 96, [32]byte{'h'}, [32]byte{'p'}, [32]byte{}, 1, 1)
		require.NoError(tt, err)
		require.NoError(tt, f.InsertNode(ctx, st, root))
		require.Equal(tt, primitives.Epoch(2), f.store.emptyNodeByRoot[[32]byte{'h'}].node.unrealizedJustified.Epoch)
		require.Equal(tt, primitives.Epoch(1), f.store.emptyNodeByRoot[[32]byte{'h'}].node.unrealizedFinalizedEpoch)
	})
	t.Run("Previous Epoch is justified and not too early for current", func(tt *testing.T) {
		f := setup(1, 1)
		st, root, err := prepareForkchoiceState(ctx, 95, [32]byte{'p'}, [32]byte{}, [32]byte{}, 1, 1)
		require.NoError(tt, err)
		require.NoError(tt, f.InsertNode(ctx, st, root))
		f.store.emptyNodeByRoot[[32]byte{'p'}].node.unrealizedJustified.Epoch = primitives.Epoch(2)
		driftGenesisTime(f, 127, 0)

		st, root, err = prepareForkchoiceState(ctx, 127, [32]byte{'h'}, [32]byte{'p'}, [32]byte{}, 1, 1)
		require.NoError(tt, err)
		require.NoError(tt, f.InsertNode(ctx, st, root))
		// Check that the justification point is not the parent's.
		// This test checks that the heuristics in pullTips did not apply and
		// the test continues to compute a bogus unrealized
		// justification
		require.Equal(tt, primitives.Epoch(1), f.store.emptyNodeByRoot[[32]byte{'h'}].node.unrealizedJustified.Epoch)
	})
	t.Run("Store unrealized justified does not regress on finalized advance", func(tt *testing.T) {
		f := setup(1, 1)
		st, root, err := prepareForkchoiceState(ctx, 95, [32]byte{'p'}, [32]byte{}, [32]byte{}, 1, 1)
		require.NoError(tt, err)
		require.NoError(tt, f.InsertNode(ctx, st, root))
		f.store.unrealizedJustifiedCheckpoint = &forkchoicetypes.Checkpoint{Epoch: 5, Root: [32]byte{'j'}}
		f.store.unrealizedFinalizedCheckpoint = &forkchoicetypes.Checkpoint{}
		driftGenesisTime(f, 127, 0)

		st, root, err = prepareForkchoiceState(ctx, 127, [32]byte{'h'}, [32]byte{'p'}, [32]byte{}, 1, 1)
		require.NoError(tt, err)
		require.NoError(tt, f.InsertNode(ctx, st, root))
		require.Equal(tt, primitives.Epoch(1), f.store.unrealizedFinalizedCheckpoint.Epoch)
		require.Equal(tt, primitives.Epoch(5), f.store.unrealizedJustifiedCheckpoint.Epoch)
		require.Equal(tt, [32]byte{'j'}, f.store.unrealizedJustifiedCheckpoint.Root)
	})
	t.Run("Block from previous Epoch", func(tt *testing.T) {
		f := setup(1, 1)
		st, root, err := prepareForkchoiceState(ctx, 94, [32]byte{'p'}, [32]byte{}, [32]byte{}, 1, 1)
		require.NoError(tt, err)
		require.NoError(tt, f.InsertNode(ctx, st, root))
		f.store.emptyNodeByRoot[[32]byte{'p'}].node.unrealizedJustified.Epoch = primitives.Epoch(2)
		driftGenesisTime(f, 96, 0)

		st, root, err = prepareForkchoiceState(ctx, 95, [32]byte{'h'}, [32]byte{'p'}, [32]byte{}, 1, 1)
		require.NoError(tt, err)
		require.NoError(tt, f.InsertNode(ctx, st, root))
		// Check that the justification point is not the parent's.
		// This test checks that the heuristics in pullTips did not apply and
		// the test continues to compute a bogus unrealized
		// justification
		require.Equal(tt, primitives.Epoch(1), f.store.emptyNodeByRoot[[32]byte{'h'}].node.unrealizedJustified.Epoch)
	})
	t.Run("Previous Epoch is not justified", func(tt *testing.T) {
		f := setup(1, 1)
		st, root, err := prepareForkchoiceState(ctx, 128, [32]byte{'p'}, [32]byte{}, [32]byte{}, 2, 1)
		require.NoError(tt, err)
		require.NoError(tt, f.InsertNode(ctx, st, root))
		driftGenesisTime(f, 129, 0)

		st, root, err = prepareForkchoiceState(ctx, 129, [32]byte{'h'}, [32]byte{'p'}, [32]byte{}, 2, 1)
		require.NoError(tt, err)
		require.NoError(tt, f.InsertNode(ctx, st, root))
		// Check that the justification point is not the parent's.
		// This test checks that the heuristics in pullTips did not apply and
		// the test continues to compute a bogus unrealized
		// justification
		require.Equal(tt, primitives.Epoch(2), f.store.emptyNodeByRoot[[32]byte{'h'}].node.unrealizedJustified.Epoch)
	})
}

func TestStore_PullTips_Slashings(t *testing.T) {
	ctx := t.Context()
	slashingBlock := func(tt *testing.T, gloas bool, slot primitives.Slot, root, parent [32]byte, attester bool) blocks.ROBlock {
		var blk any
		if gloas {
			body := &ethpb.BeaconBlockBodyGloas{}
			if attester {
				body.AttesterSlashings = []*ethpb.AttesterSlashingGloas{{}}
			} else {
				body.ProposerSlashings = []*ethpb.ProposerSlashing{{}}
			}
			blk = util.HydrateSignedBeaconBlockGloas(&ethpb.SignedBeaconBlockGloas{
				Block: &ethpb.BeaconBlockGloas{Slot: slot, ParentRoot: parent[:], Body: body},
			})
		} else {
			body := &ethpb.BeaconBlockBodyBellatrix{ExecutionPayload: &enginev1.ExecutionPayload{}}
			if attester {
				body.AttesterSlashings = []*ethpb.AttesterSlashing{{}}
			} else {
				body.ProposerSlashings = []*ethpb.ProposerSlashing{{}}
			}
			blk = &ethpb.SignedBeaconBlockBellatrix{
				Block: &ethpb.BeaconBlockBellatrix{Slot: slot, ParentRoot: parent[:], Body: body},
			}
		}
		signed, err := blocks.NewSignedBeaconBlock(blk)
		require.NoError(tt, err)
		roblock, err := blocks.NewROBlockWithRoot(signed, root)
		require.NoError(tt, err)
		return roblock
	}
	// 43 of 64 equal validators justify an epoch. Slashing validator 0 leaves 42.
	childState := func(tt *testing.T, gloas bool, slot primitives.Slot, previousVoters, currentVoters int) state.BeaconState {
		var st state.BeaconState
		if gloas {
			st, _ = util.DeterministicGenesisStateGloas(tt, 64)
		} else {
			st, _ = util.DeterministicGenesisStateBellatrix(tt, 64)
		}
		require.NoError(tt, st.SetSlot(slot))
		require.NoError(tt, st.SetPreviousJustifiedCheckpoint(&ethpb.Checkpoint{Epoch: 1, Root: bytesutil.PadTo([]byte{'1'}, 32)}))
		require.NoError(tt, st.SetCurrentJustifiedCheckpoint(&ethpb.Checkpoint{Epoch: 2, Root: bytesutil.PadTo([]byte{'2'}, 32)}))
		require.NoError(tt, st.SetFinalizedCheckpoint(&ethpb.Checkpoint{Root: make([]byte, 32)}))
		require.NoError(tt, st.SetJustificationBits(bitfield.Bitvector4{0x06}))
		require.NoError(tt, st.UpdateBlockRootAtIndex(96, [32]byte{'3'}))
		require.NoError(tt, st.UpdateBlockRootAtIndex(128, [32]byte{'4'}))
		target := byte(1) << params.BeaconConfig().TimelyTargetFlagIndex
		previous, current := make([]byte, 64), make([]byte, 64)
		for i := range previousVoters {
			previous[i] = target
		}
		for i := range currentVoters {
			current[i] = target
		}
		require.NoError(tt, st.SetPreviousParticipationBits(previous))
		require.NoError(tt, st.SetCurrentParticipationBits(current))
		val, err := st.ValidatorAtIndex(0)
		require.NoError(tt, err)
		val.Slashed = true
		require.NoError(tt, st.UpdateValidatorAtIndex(0, val))
		return st
	}
	tests := []struct {
		name              string
		parentSlot        primitives.Slot
		slot              primitives.Slot
		parentJustified   primitives.Epoch
		parentFinalized   primitives.Epoch
		previousVoters    int
		currentVoters     int
		wantJustified     primitives.Epoch
		wantJustifiedRoot [32]byte
		wantFinalized     primitives.Epoch
		attester          bool
	}{
		{name: "current epoch justified, proposer slashing", parentSlot: 156, slot: 157, parentJustified: 4, parentFinalized: 2, previousVoters: 44, currentVoters: 43, wantJustified: 3, wantJustifiedRoot: [32]byte{'3'}, wantFinalized: 1},
		{name: "current epoch justified, attester slashing", parentSlot: 156, slot: 157, parentJustified: 4, parentFinalized: 2, previousVoters: 44, currentVoters: 43, wantJustified: 3, wantJustifiedRoot: [32]byte{'3'}, wantFinalized: 1, attester: true},
		{name: "previous epoch justified and too early, proposer slashing", parentSlot: 132, slot: 133, parentJustified: 3, parentFinalized: 1, previousVoters: 43, wantJustified: 2, wantJustifiedRoot: [32]byte{'2'}},
		{name: "previous epoch justified and too early, attester slashing", parentSlot: 132, slot: 133, parentJustified: 3, parentFinalized: 1, previousVoters: 43, wantJustified: 2, wantJustifiedRoot: [32]byte{'2'}, attester: true},
	}
	for _, gloas := range []bool{false, true} {
		for _, tc := range tests {
			name := tc.name
			if gloas {
				name = "gloas, " + name
			}
			t.Run(name, func(tt *testing.T) {
				var f *ForkChoice
				var st state.BeaconState
				var parentBlock blocks.ROBlock
				var err error
				if gloas {
					f = setupGloas(tt, 1, 0)
					st, parentBlock, err = prepareGloasForkchoiceState(ctx, tc.parentSlot, [32]byte{'p'}, [32]byte{}, [32]byte{'P'}, [32]byte{}, 1, 0)
				} else {
					f = setup(1, 0)
					st, parentBlock, err = prepareForkchoiceState(ctx, tc.parentSlot, [32]byte{'p'}, [32]byte{}, [32]byte{}, 1, 0)
				}
				require.NoError(tt, err)
				require.NoError(tt, f.InsertNode(ctx, st, parentBlock))
				parent := f.store.emptyNodeByRoot[[32]byte{'p'}].node
				parent.unrealizedJustified.Epoch = tc.parentJustified
				parent.unrealizedJustified.Root = [32]byte{'P'}
				parent.unrealizedFinalizedEpoch = tc.parentFinalized
				f.store.unrealizedJustifiedCheckpoint = &forkchoicetypes.Checkpoint{Epoch: tc.parentJustified, Root: [32]byte{'P'}}
				f.store.unrealizedFinalizedCheckpoint = &forkchoicetypes.Checkpoint{Epoch: tc.parentFinalized}
				driftGenesisTime(f, tc.slot, 0)

				st = childState(tt, gloas, tc.slot, tc.previousVoters, tc.currentVoters)
				require.NoError(tt, f.InsertNode(ctx, st, slashingBlock(tt, gloas, tc.slot, [32]byte{'h'}, [32]byte{'p'}, tc.attester)))

				node := f.store.emptyNodeByRoot[[32]byte{'h'}].node
				require.Equal(tt, parent, node.parent.node)
				require.Equal(tt, tc.wantJustified, node.unrealizedJustified.Epoch)
				require.Equal(tt, tc.wantJustifiedRoot, node.unrealizedJustified.Root)
				require.Equal(tt, tc.wantFinalized, node.unrealizedFinalizedEpoch)
				require.Equal(tt, tc.parentJustified, f.store.unrealizedJustifiedCheckpoint.Epoch)
				require.Equal(tt, tc.parentFinalized, f.store.unrealizedFinalizedCheckpoint.Epoch)
			})
		}
	}
}
