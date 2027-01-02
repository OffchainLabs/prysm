package blockchain

import (
	"slices"
	"testing"
	"time"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	forkchoicetypes "github.com/OffchainLabs/prysm/v7/beacon-chain/forkchoice/types"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/operations/attestations/izarpool"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
)

func TestProcessIzarAttestations_DueVotesReachForkChoice(t *testing.T) {
	helpers.ClearCache()
	service, tr := minimalTestService(t)
	ctx, fcs := tr.ctx, tr.fcs
	service.cfg.IzarAttPool = izarpool.New()
	service.genesisTime = time.Now().Add(-params.SlotsDuration(2, params.BeaconConfig()))

	genesisState, keys := util.DeterministicGenesisState(t, 64)
	require.NoError(t, service.saveGenesisData(ctx, genesisState))
	require.NoError(t, fcs.UpdateJustifiedCheckpoint(ctx, &forkchoicetypes.Checkpoint{Epoch: 0, Root: service.originBlockRoot}))
	blk, err := util.GenerateFullBlock(genesisState.Copy(), keys, util.DefaultBlockGenConfig(), 1)
	require.NoError(t, err)
	root, err := blk.Block.HashTreeRoot()
	require.NoError(t, err)
	wsb, err := blocks.NewSignedBeaconBlock(blk)
	require.NoError(t, err)
	roblock, err := blocks.NewROBlockWithRoot(wsb, root)
	require.NoError(t, err)
	preState, err := service.GetBlockPreState(ctx, roblock)
	require.NoError(t, err)
	postState, err := service.validateStateTransition(ctx, preState, wsb)
	require.NoError(t, err)
	require.NoError(t, service.savePostStateInfo(ctx, root, wsb, postState))
	fcs.Lock()
	require.NoError(t, service.postBlockProcess(&postBlockProcessConfig{ctx, roblock, [32]byte{}, postState, false}))
	fcs.Unlock()
	require.NoError(t, service.cfg.BeaconDB.SaveBlock(ctx, wsb))

	data := func(slot primitives.Slot) *ethpb.AttestationData {
		return &ethpb.AttestationData{
			Slot:            slot,
			BeaconBlockRoot: root[:],
			Source:          &ethpb.Checkpoint{Root: make([]byte, 32)},
			Target:          &ethpb.Checkpoint{Root: service.originBlockRoot[:]},
		}
	}
	committee, err := helpers.BeaconCommitteeFromState(ctx, postState, 1, 0)
	require.NoError(t, err)
	require.Equal(t, true, len(committee) > 1)
	for _, attester := range committee {
		require.Equal(t, true, service.cfg.IzarAttPool.Save(&ethpb.SingleAttestationIzar{AttesterIndex: attester, Data: data(1)}))
	}
	notDue := &ethpb.SingleAttestationIzar{AttesterIndex: 63, Data: data(2)}
	require.Equal(t, false, slices.Contains(committee, 63))
	require.Equal(t, true, service.cfg.IzarAttPool.Save(notDue))

	fcs.Lock()
	service.processAttestations(ctx, 0)
	_, err = fcs.Head(ctx)
	fcs.Unlock()
	require.NoError(t, err)

	weight, err := fcs.ConsensusNodeWeight(root)
	require.NoError(t, err)
	require.Equal(t, uint64(len(committee))*params.BeaconConfig().MaxEffectiveBalance, weight)
	all := func(*ethpb.SingleAttestationIzar) bool { return true }
	require.DeepEqual(t, []*ethpb.SingleAttestationIzar{notDue}, service.cfg.IzarAttPool.TakeForkchoice(all))
	require.Equal(t, len(committee)+1, len(service.cfg.IzarAttPool.Pending()))
}

func TestProcessIzarAttestations_PrunesTargetsBeforeThePreviousEpoch(t *testing.T) {
	service, tr := minimalTestService(t)
	service.cfg.IzarAttPool = izarpool.New()
	service.genesisTime = genesisForEpoch(3)
	vote := func(epoch primitives.Epoch) *ethpb.SingleAttestationIzar {
		return &ethpb.SingleAttestationIzar{Data: &ethpb.AttestationData{
			Slot:            params.BeaconConfig().SlotsPerEpoch.Mul(uint64(epoch)),
			BeaconBlockRoot: make([]byte, 32),
			Source:          &ethpb.Checkpoint{Root: make([]byte, 32)},
			Target:          &ethpb.Checkpoint{Epoch: epoch, Root: make([]byte, 32)},
		}}
	}
	expired, previous, current := vote(1), vote(2), vote(3)
	for _, single := range []*ethpb.SingleAttestationIzar{expired, previous, current} {
		require.Equal(t, true, service.cfg.IzarAttPool.Save(single))
	}

	service.processIzarAttestations(tr.ctx, 0)
	require.DeepEqual(t, []*ethpb.SingleAttestationIzar{previous, current}, service.cfg.IzarAttPool.Pending())
}
