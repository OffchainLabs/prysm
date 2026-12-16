package blockchain

import (
	"testing"

	forkchoicetypes "github.com/OffchainLabs/prysm/v7/beacon-chain/forkchoice/types"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
	"github.com/OffchainLabs/prysm/v7/time/slots"
)

func TestService_VerifyWeakSubjectivityRoot(t *testing.T) {
	b := util.NewBeaconBlock()
	b.Block.Slot = 1792480
	r, err := b.Block.HashTreeRoot()
	require.NoError(t, err)

	forkBlock := util.NewBeaconBlock()
	forkBlock.Block.Slot = b.Block.Slot
	forkBlock.Block.ProposerIndex = 1
	forkRoot, err := forkBlock.Block.HashTreeRoot()
	require.NoError(t, err)

	blockEpoch := slots.ToEpoch(b.Block.Slot)
	childSlot, err := slots.EpochStart(blockEpoch + 1)
	require.NoError(t, err)
	childBlock := util.NewBeaconBlock()
	childBlock.Block.Slot = childSlot
	childBlock.Block.ParentRoot = r[:]
	childRoot, err := childBlock.Block.HashTreeRoot()
	require.NoError(t, err)
	tests := []struct {
		wsVerified     bool
		disabled       bool
		wantErr        error
		checkpt        *ethpb.Checkpoint
		finalizedEpoch primitives.Epoch
		name           string
	}{
		{
			name:     "nil root and epoch",
			disabled: true,
		},
		{
			name:           "not yet to verify, ws epoch higher than finalized epoch",
			checkpt:        &ethpb.Checkpoint{Root: bytesutil.PadTo([]byte{'a'}, 32), Epoch: blockEpoch},
			finalizedEpoch: blockEpoch - 1,
		},
		{
			name:           "can't find the block in DB",
			checkpt:        &ethpb.Checkpoint{Root: bytesutil.PadTo([]byte{'a'}, fieldparams.RootLength), Epoch: 1},
			finalizedEpoch: blockEpoch + 1,
			wantErr:        errWSBlockNotFound,
		},
		{
			name:           "can't find the block corresponds to ws epoch in DB",
			checkpt:        &ethpb.Checkpoint{Root: r[:], Epoch: blockEpoch - 2}, // Root belongs in epoch 1.
			finalizedEpoch: blockEpoch - 1,
			wantErr:        errWSBlockNotFoundInEpoch,
		},
		{
			name:           "block in db but not canonical",
			checkpt:        &ethpb.Checkpoint{Root: forkRoot[:], Epoch: blockEpoch},
			finalizedEpoch: blockEpoch + 1,
			wantErr:        errWSBlockNotCanonical,
		},
		{
			name:           "canonical block from next epoch fails epoch range",
			checkpt:        &ethpb.Checkpoint{Root: childRoot[:], Epoch: blockEpoch},
			finalizedEpoch: blockEpoch + 1,
			wantErr:        errWSBlockNotFoundInEpoch,
		},
		{
			name:           "can verify and pass",
			checkpt:        &ethpb.Checkpoint{Root: r[:], Epoch: blockEpoch},
			finalizedEpoch: blockEpoch + 1,
		},
		{
			name:           "canonical block before an empty epoch start slot passes",
			checkpt:        &ethpb.Checkpoint{Root: childRoot[:], Epoch: blockEpoch + 2},
			finalizedEpoch: blockEpoch + 3,
		},
		{
			name:           "earlier canonical block fails when the epoch start slot has a block",
			checkpt:        &ethpb.Checkpoint{Root: r[:], Epoch: blockEpoch + 1},
			finalizedEpoch: blockEpoch + 2,
			wantErr:        errWSBlockNotFoundInEpoch,
		},
		{
			name:           "not yet to verify, equal epoch",
			checkpt:        &ethpb.Checkpoint{Root: r[:], Epoch: blockEpoch},
			finalizedEpoch: blockEpoch,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := testServiceWithDB(t)
			beaconDB := s.cfg.BeaconDB
			util.SaveBlock(t, t.Context(), beaconDB, b)
			util.SaveBlock(t, t.Context(), beaconDB, forkBlock)
			util.SaveBlock(t, t.Context(), beaconDB, childBlock)
			require.NoError(t, beaconDB.SaveGenesisBlockRoot(t.Context(), bytesutil.ToBytes32(b.Block.ParentRoot)))
			require.NoError(t, beaconDB.SaveFinalizedCheckpoint(t.Context(), &ethpb.Checkpoint{Root: childRoot[:], Epoch: blockEpoch + 1}))
			wv, err := NewWeakSubjectivityVerifier(tt.checkpt, beaconDB)
			require.NoError(t, err)
			s.cfg.WeakSubjectivityCheckpt = tt.checkpt
			s.wsVerifier = wv
			require.Equal(t, !tt.disabled, wv.enabled)
			require.NoError(t, s.cfg.ForkChoiceStore.UpdateFinalizedCheckpoint(&forkchoicetypes.Checkpoint{Epoch: tt.finalizedEpoch}))
			cp := s.cfg.ForkChoiceStore.FinalizedCheckpoint()
			err = s.wsVerifier.VerifyWeakSubjectivity(t.Context(), cp.Epoch)
			if tt.wantErr == nil {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, tt.wantErr)
			}
		})
	}
}

func TestVerifyWeakSubjectivity_CheckpointBlockBeforeEpochStart(t *testing.T) {
	ctx := t.Context()
	beaconDB := testServiceWithDB(t).cfg.BeaconDB
	spe := params.BeaconConfig().SlotsPerEpoch
	saveBlock := func(slot primitives.Slot, parent [32]byte) [32]byte {
		blk := util.NewBeaconBlock()
		blk.Block.Slot = slot
		blk.Block.ParentRoot = parent[:]
		util.SaveBlock(t, ctx, beaconDB, blk)
		root, err := blk.Block.HashTreeRoot()
		require.NoError(t, err)
		return root
	}
	// Epoch 1 starts with block a, epoch 2 starts with an empty slot, and c is finalized at the start of epoch 3.
	genesis := saveBlock(0, [32]byte{})
	require.NoError(t, beaconDB.SaveGenesisBlockRoot(ctx, genesis))
	a := saveBlock(spe, genesis)
	b := saveBlock(2*spe+5, a)
	c := saveBlock(3*spe, b)
	require.NoError(t, beaconDB.SaveFinalizedCheckpoint(ctx, &ethpb.Checkpoint{Root: c[:], Epoch: 3}))

	tests := []struct {
		name    string
		root    [32]byte
		epoch   primitives.Epoch
		wantErr error
	}{
		{name: "last block before an empty epoch start passes", root: a, epoch: 2},
		{name: "genesis fails for an epoch that starts with a block", root: genesis, epoch: 1, wantErr: errWSBlockNotFoundInEpoch},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			wv, err := NewWeakSubjectivityVerifier(&ethpb.Checkpoint{Root: tt.root[:], Epoch: tt.epoch}, beaconDB)
			require.NoError(t, err)
			err = wv.VerifyWeakSubjectivity(ctx, 4)
			if tt.wantErr == nil {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, tt.wantErr)
			}
		})
	}
}
