package blockchain

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/OffchainLabs/go-bitfield"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/transition"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/crypto/bls"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/testing/assert"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	dto "github.com/prometheus/client_model/go"
	logTest "github.com/sirupsen/logrus/hooks/test"
)

func TestStore_OnAttestation_ErrorConditions(t *testing.T) {
	service, tr := minimalTestService(t)
	ctx, beaconDB := tr.ctx, tr.db

	_, err := blockTree1(t, beaconDB, []byte{'g'})
	require.NoError(t, err)

	blkWithoutState := util.NewBeaconBlock()
	blkWithoutState.Block.Slot = 0
	util.SaveBlock(t, ctx, beaconDB, blkWithoutState)

	cp := &ethpb.Checkpoint{}
	st, roblock, err := prepareForkchoiceState(ctx, 0, [32]byte{}, [32]byte{}, params.BeaconConfig().ZeroHash, cp, cp)
	require.NoError(t, err)
	require.NoError(t, service.cfg.ForkChoiceStore.InsertNode(ctx, st, roblock))

	blkWithStateBadAtt := util.NewBeaconBlock()
	blkWithStateBadAtt.Block.Slot = 1
	r, err := blkWithStateBadAtt.Block.HashTreeRoot()
	require.NoError(t, err)
	cp = &ethpb.Checkpoint{Root: r[:]}
	st, roblock, err = prepareForkchoiceState(ctx, blkWithStateBadAtt.Block.Slot, r, [32]byte{}, params.BeaconConfig().ZeroHash, cp, cp)
	require.NoError(t, err)
	require.NoError(t, service.cfg.ForkChoiceStore.InsertNode(ctx, st, roblock))
	util.SaveBlock(t, ctx, beaconDB, blkWithStateBadAtt)
	BlkWithStateBadAttRoot, err := blkWithStateBadAtt.Block.HashTreeRoot()
	require.NoError(t, err)

	s, err := util.NewBeaconState()
	require.NoError(t, err)
	require.NoError(t, s.SetSlot(100*params.BeaconConfig().SlotsPerEpoch))
	require.NoError(t, service.cfg.BeaconDB.SaveState(ctx, s, BlkWithStateBadAttRoot))

	blkWithValidState := util.NewBeaconBlock()
	blkWithValidState.Block.Slot = 32
	util.SaveBlock(t, ctx, beaconDB, blkWithValidState)

	blkWithValidStateRoot, err := blkWithValidState.Block.HashTreeRoot()
	require.NoError(t, err)
	s, err = util.NewBeaconState()
	require.NoError(t, err)
	err = s.SetFork(&ethpb.Fork{
		Epoch:           0,
		CurrentVersion:  params.BeaconConfig().GenesisForkVersion,
		PreviousVersion: params.BeaconConfig().GenesisForkVersion,
	})
	require.NoError(t, err)
	require.NoError(t, service.cfg.BeaconDB.SaveState(ctx, s, blkWithValidStateRoot))

	service.head = &head{
		state: st,
	}

	tests := []struct {
		name      string
		a         ethpb.Att
		wantedErr string
	}{
		{
			name:      "attestation's data slot not aligned with target vote",
			a:         util.HydrateAttestation(&ethpb.Attestation{Data: &ethpb.AttestationData{Slot: params.BeaconConfig().SlotsPerEpoch, Target: &ethpb.Checkpoint{Root: make([]byte, 32)}}}),
			wantedErr: "slot 32 does not match target epoch 0",
		},
		{
			name: "process attestation doesn't match current epoch",
			a: util.HydrateAttestation(&ethpb.Attestation{Data: &ethpb.AttestationData{Slot: 100 * params.BeaconConfig().SlotsPerEpoch, Target: &ethpb.Checkpoint{Epoch: 100,
				Root: BlkWithStateBadAttRoot[:]}}}),
			wantedErr: "target epoch 100 does not match current epoch",
		},
		{
			name:      "process nil attestation",
			a:         nil,
			wantedErr: "attestation is nil",
		},
		{
			name:      "process nil field (a.Data) in attestation",
			a:         &ethpb.Attestation{},
			wantedErr: "attestation is nil",
		},
		{
			name: "process nil field (a.Target) in attestation",
			a: &ethpb.Attestation{
				Data: &ethpb.AttestationData{
					BeaconBlockRoot: make([]byte, fieldparams.RootLength),
					Target:          nil,
					Source:          &ethpb.Checkpoint{Root: make([]byte, fieldparams.RootLength)},
				},
				AggregationBits: make([]byte, 1),
				Signature:       make([]byte, 96),
			},
			wantedErr: "attestation's target can't be nil",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := service.OnAttestation(ctx, tt.a, 0)
			if tt.wantedErr != "" {
				assert.ErrorContains(t, tt.wantedErr, err)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

func TestStore_OnAttestation_Ok_DoublyLinkedTree(t *testing.T) {
	eval := func(ctx context.Context, service *Service, genesisState state.BeaconState, pks []bls.SecretKey) {
		service.SetGenesisTime(time.Unix(time.Now().Unix()-int64(params.BeaconConfig().SecondsPerSlot), 0))
		require.NoError(t, service.saveGenesisData(ctx, genesisState))
		att, err := util.GenerateAttestations(genesisState, pks, 1, 0, false)
		require.NoError(t, err)
		tRoot := bytesutil.ToBytes32(att[0].GetData().Target.Root)
		copied := genesisState.Copy()
		copied, err = transition.ProcessSlots(ctx, copied, 1)
		require.NoError(t, err)
		require.NoError(t, service.cfg.BeaconDB.SaveState(ctx, copied, tRoot))
		ojc := &ethpb.Checkpoint{Epoch: 0, Root: tRoot[:]}
		ofc := &ethpb.Checkpoint{Epoch: 0, Root: tRoot[:]}
		state, roblock, err := prepareForkchoiceState(ctx, 0, tRoot, tRoot, params.BeaconConfig().ZeroHash, ojc, ofc)
		require.NoError(t, err)
		require.NoError(t, service.cfg.ForkChoiceStore.InsertNode(ctx, state, roblock))
		require.NoError(t, service.OnAttestation(ctx, att[0], 0))
	}

	t.Run("pre-Electra", func(t *testing.T) {
		service, tr := minimalTestService(t)
		ctx := tr.ctx
		genesisState, pks := util.DeterministicGenesisState(t, 64)
		eval(ctx, service, genesisState, pks)
	})
	t.Run("post-Electra", func(t *testing.T) {
		service, tr := minimalTestService(t)
		ctx := tr.ctx
		genesisState, pks := util.DeterministicGenesisStateElectra(t, 64)
		eval(ctx, service, genesisState, pks)
	})
}

func TestOnAttestation_GloasSameSlotPayloadVote(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig()
	cfg.GloasForkEpoch = 0
	params.OverrideBeaconConfig(cfg)

	service, tr := minimalTestService(t)
	ctx := tr.ctx

	genesisState, _ := util.DeterministicGenesisStateGloas(t, 64)
	service.SetGenesisTime(time.Unix(time.Now().Unix()-int64(2*params.BeaconConfig().SecondsPerSlot), 0))
	require.NoError(t, service.saveGenesisData(ctx, genesisState))
	genesisRoot := service.originBlockRoot

	// payloadVote builds a committee-index-1 (payload-present) attestation for the
	// genesis block (slot 0), dated attSlot.
	payloadVote := func(attSlot primitives.Slot) ethpb.Att {
		committee, err := helpers.BeaconCommitteeFromState(ctx, genesisState, attSlot, 0)
		require.NoError(t, err)
		require.NotEqual(t, 0, len(committee))
		aggBits := bitfield.NewBitlist(uint64(len(committee)))
		aggBits.SetBitAt(0, true)
		cb := primitives.NewAttestationCommitteeBits()
		cb.SetBitAt(0, true)
		return &ethpb.AttestationElectra{
			AggregationBits: aggBits,
			CommitteeBits:   cb,
			Data: &ethpb.AttestationData{
				Slot:            attSlot,
				CommitteeIndex:  1,
				BeaconBlockRoot: genesisRoot[:],
				Source:          &ethpb.Checkpoint{Epoch: 0, Root: genesisRoot[:]},
				Target:          &ethpb.Checkpoint{Epoch: 0, Root: genesisRoot[:]},
			},
			Signature: make([]byte, 96),
		}
	}

	t.Run("same-slot payload vote is skipped", func(t *testing.T) {
		logHook := logTest.NewGlobal()
		require.NoError(t, service.OnAttestation(ctx, payloadVote(0), 0))
		require.LogsContain(t, logHook, "Skipping same-slot payload-present attestation")
	})

	t.Run("prior-slot payload vote is processed", func(t *testing.T) {
		logHook := logTest.NewGlobal()
		require.NoError(t, service.OnAttestation(ctx, payloadVote(1), 0))
		require.LogsDoNotContain(t, logHook, "Skipping same-slot payload-present attestation")
	})
}

func TestService_GetRecentPreState(t *testing.T) {
	service, _ := minimalTestService(t)
	ctx := t.Context()

	s, err := util.NewBeaconState()
	require.NoError(t, err)
	ckRoot := bytesutil.PadTo([]byte{'A'}, fieldparams.RootLength)
	cp0 := &ethpb.Checkpoint{Epoch: 0, Root: ckRoot}
	err = s.SetFinalizedCheckpoint(cp0)
	require.NoError(t, err)

	st, blk, err := prepareForkchoiceState(ctx, 31, [32]byte(ckRoot), [32]byte{}, [32]byte{'R'}, cp0, cp0)
	require.NoError(t, err)
	require.NoError(t, service.cfg.ForkChoiceStore.InsertNode(ctx, st, blk))
	service.head = &head{
		root:  [32]byte(ckRoot),
		state: s,
		block: blk,
		slot:  31,
	}
	require.NotNil(t, service.getRecentPreState(ctx, &ethpb.Checkpoint{Epoch: 1, Root: ckRoot}))
}

func TestService_GetRecentPreState_NextEpochUsesHeadState(t *testing.T) {
	service, _ := minimalTestService(t)
	ctx := t.Context()

	s, err := util.NewBeaconState()
	require.NoError(t, err)
	require.NoError(t, s.SetSlot(31))
	ckRoot := bytesutil.PadTo([]byte{'A'}, fieldparams.RootLength)
	cp0 := &ethpb.Checkpoint{Epoch: 0, Root: ckRoot}
	require.NoError(t, s.SetFinalizedCheckpoint(cp0))

	st, blk, err := prepareForkchoiceState(ctx, 31, [32]byte(ckRoot), [32]byte{}, [32]byte{'R'}, cp0, cp0)
	require.NoError(t, err)
	require.NoError(t, service.cfg.ForkChoiceStore.InsertNode(ctx, st, blk))
	service.head = &head{
		root:  [32]byte(ckRoot),
		state: s,
		block: blk,
		slot:  31,
	}
	recent := service.getRecentPreState(ctx, &ethpb.Checkpoint{Epoch: 1, Root: ckRoot})
	require.NotNil(t, recent)
	require.Equal(t, primitives.Slot(31), recent.Slot())
}

func TestService_GetRecentPreState_NextEpochCommitteesMatchAdvancedState(t *testing.T) {
	helpers.ClearCache()
	defer helpers.ClearCache()
	ctx := t.Context()

	st, _ := util.DeterministicGenesisState(t, 8192)
	require.NoError(t, st.SetSlot(31))

	activeCount, err := helpers.ActiveValidatorCount(ctx, st, 1)
	require.NoError(t, err)
	committeeCount := helpers.SlotCommitteeCount(activeCount)
	require.Equal(t, true, committeeCount > 1)

	headCommittees := make(map[[2]uint64][]primitives.ValidatorIndex)
	for slot := primitives.Slot(32); slot < 64; slot++ {
		for idx := primitives.CommitteeIndex(0); idx < primitives.CommitteeIndex(committeeCount); idx++ {
			committee, err := helpers.BeaconCommitteeFromState(ctx, st, slot, idx)
			require.NoError(t, err)
			headCommittees[[2]uint64{uint64(slot), uint64(idx)}] = committee
		}
	}

	// Cleared so the advanced state's committees are computed independently, the committee cache is seed keyed.
	helpers.ClearCache()
	advanced, err := transition.ProcessSlots(ctx, st.Copy(), 32)
	require.NoError(t, err)
	for slot := primitives.Slot(32); slot < 64; slot++ {
		for idx := primitives.CommitteeIndex(0); idx < primitives.CommitteeIndex(committeeCount); idx++ {
			committee, err := helpers.BeaconCommitteeFromState(ctx, advanced, slot, idx)
			require.NoError(t, err)
			require.DeepEqual(t, headCommittees[[2]uint64{uint64(slot), uint64(idx)}], committee)
		}
	}
}

func TestService_GetRecentPreState_ForkBoundaryFallsBack(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.AltairForkEpoch = 1
	params.OverrideBeaconConfig(cfg)

	service, _ := minimalTestService(t)
	ctx := t.Context()

	s, _ := util.DeterministicGenesisState(t, 64)
	require.NoError(t, s.SetSlot(31))
	ckRoot := bytesutil.PadTo([]byte{'A'}, fieldparams.RootLength)
	cp0 := &ethpb.Checkpoint{Epoch: 0, Root: ckRoot}
	require.NoError(t, s.SetFinalizedCheckpoint(cp0))

	st, blk, err := prepareForkchoiceState(ctx, 31, [32]byte(ckRoot), [32]byte{}, [32]byte{'R'}, cp0, cp0)
	require.NoError(t, err)
	require.NoError(t, service.cfg.ForkChoiceStore.InsertNode(ctx, st, blk))
	service.head = &head{
		root:  [32]byte(ckRoot),
		state: s,
		block: blk,
		slot:  31,
	}
	recent := service.getRecentPreState(ctx, &ethpb.Checkpoint{Epoch: 1, Root: ckRoot})
	require.NotNil(t, recent)
	require.Equal(t, primitives.Slot(32), recent.Slot())
	require.Equal(t, version.Altair, recent.Version())
}

func TestService_GetRecentPreState_Epoch_0(t *testing.T) {
	service, _ := minimalTestService(t)
	ctx := t.Context()
	require.IsNil(t, service.getRecentPreState(ctx, &ethpb.Checkpoint{}))
}

func TestService_GetRecentPreState_Old_Checkpoint(t *testing.T) {
	service, _ := minimalTestService(t)
	ctx := t.Context()
	s, err := util.NewBeaconState()
	require.NoError(t, err)
	ckRoot := bytesutil.PadTo([]byte{'A'}, fieldparams.RootLength)
	cp0 := &ethpb.Checkpoint{Epoch: 0, Root: ckRoot}
	err = s.SetFinalizedCheckpoint(cp0)
	require.NoError(t, err)

	st, blk, err := prepareForkchoiceState(ctx, 33, [32]byte(ckRoot), [32]byte{}, [32]byte{'R'}, cp0, cp0)
	require.NoError(t, err)
	require.NoError(t, service.cfg.ForkChoiceStore.InsertNode(ctx, st, blk))
	service.head = &head{
		root:  [32]byte(ckRoot),
		state: s,
		block: blk,
		slot:  33,
	}
	require.IsNil(t, service.getRecentPreState(ctx, &ethpb.Checkpoint{}))
}

func TestService_GetRecentPreState_Same_DependentRoots(t *testing.T) {
	service, _ := minimalTestService(t)
	ctx := t.Context()
	s, err := util.NewBeaconState()
	require.NoError(t, err)
	ckRoot := bytesutil.PadTo([]byte{'A'}, fieldparams.RootLength)
	cp0 := &ethpb.Checkpoint{Epoch: 0, Root: ckRoot}

	// Create a fork 31 <-- 32 <--- 64
	//                 \---------33
	// With the same dependent root at epoch 0 for a checkpoint at epoch 2
	st, blk, err := prepareForkchoiceState(ctx, 31, [32]byte(ckRoot), [32]byte{}, [32]byte{}, cp0, cp0)
	require.NoError(t, err)
	require.NoError(t, service.cfg.ForkChoiceStore.InsertNode(ctx, st, blk))
	st, blk, err = prepareForkchoiceState(ctx, 32, [32]byte{'S'}, blk.Root(), [32]byte{}, cp0, cp0)
	require.NoError(t, err)
	require.NoError(t, service.cfg.ForkChoiceStore.InsertNode(ctx, st, blk))
	st, blk, err = prepareForkchoiceState(ctx, 64, [32]byte{'T'}, blk.Root(), [32]byte{}, cp0, cp0)
	require.NoError(t, err)
	headBlock := blk
	require.NoError(t, service.cfg.ForkChoiceStore.InsertNode(ctx, st, blk))
	st, blk, err = prepareForkchoiceState(ctx, 33, [32]byte{'U'}, [32]byte(ckRoot), [32]byte{}, cp0, cp0)
	require.NoError(t, err)
	require.NoError(t, service.cfg.ForkChoiceStore.InsertNode(ctx, st, blk))
	cpRoot := blk.Root()

	service.head = &head{
		root:  [32]byte{'T'},
		block: headBlock,
		slot:  64,
		state: s,
	}
	require.NotNil(t, service.getRecentPreState(ctx, &ethpb.Checkpoint{Epoch: 2, Root: cpRoot[:]}))
}

func TestService_GetRecentPreState_Different_DependentRoots(t *testing.T) {
	service, _ := minimalTestService(t)
	ctx := t.Context()
	s, err := util.NewBeaconState()
	require.NoError(t, err)
	ckRoot := bytesutil.PadTo([]byte{'A'}, fieldparams.RootLength)
	cp0 := &ethpb.Checkpoint{Epoch: 0, Root: ckRoot}

	// Create a fork 30 <-- 31 <-- 32 <--- 64
	//                 \---------33
	// With the same dependent root at epoch 0 for a checkpoint at epoch 2
	st, blk, err := prepareForkchoiceState(ctx, 30, [32]byte(ckRoot), [32]byte{}, [32]byte{}, cp0, cp0)
	require.NoError(t, err)
	require.NoError(t, service.cfg.ForkChoiceStore.InsertNode(ctx, st, blk))
	st, blk, err = prepareForkchoiceState(ctx, 31, [32]byte{'S'}, blk.Root(), [32]byte{}, cp0, cp0)
	require.NoError(t, err)
	require.NoError(t, service.cfg.ForkChoiceStore.InsertNode(ctx, st, blk))
	st, blk, err = prepareForkchoiceState(ctx, 32, [32]byte{'T'}, blk.Root(), [32]byte{}, cp0, cp0)
	require.NoError(t, err)
	require.NoError(t, service.cfg.ForkChoiceStore.InsertNode(ctx, st, blk))
	st, blk, err = prepareForkchoiceState(ctx, 64, [32]byte{'U'}, blk.Root(), [32]byte{}, cp0, cp0)
	require.NoError(t, err)
	headBlock := blk
	require.NoError(t, service.cfg.ForkChoiceStore.InsertNode(ctx, st, blk))
	st, blk, err = prepareForkchoiceState(ctx, 33, [32]byte{'V'}, [32]byte(ckRoot), [32]byte{}, cp0, cp0)
	require.NoError(t, err)
	require.NoError(t, service.cfg.ForkChoiceStore.InsertNode(ctx, st, blk))
	cpRoot := blk.Root()

	service.head = &head{
		root:  [32]byte{'U'},
		block: headBlock,
		state: s,
		slot:  64,
	}
	require.IsNil(t, service.getRecentPreState(ctx, &ethpb.Checkpoint{Epoch: 2, Root: cpRoot[:]}))
}

func TestService_GetRecentPreState_Different(t *testing.T) {
	service, _ := minimalTestService(t)
	ctx := t.Context()
	s, err := util.NewBeaconState()
	require.NoError(t, err)
	ckRoot := bytesutil.PadTo([]byte{'A'}, fieldparams.RootLength)
	cp0 := &ethpb.Checkpoint{Epoch: 0, Root: ckRoot}
	err = s.SetFinalizedCheckpoint(cp0)
	require.NoError(t, err)

	st, blk, err := prepareForkchoiceState(ctx, 33, [32]byte(ckRoot), [32]byte{}, [32]byte{'R'}, cp0, cp0)
	require.NoError(t, err)
	require.NoError(t, service.cfg.ForkChoiceStore.InsertNode(ctx, st, blk))
	service.head = &head{
		root:  [32]byte(ckRoot),
		state: s,
		block: blk,
		slot:  33,
	}
	require.IsNil(t, service.getRecentPreState(ctx, &ethpb.Checkpoint{}))
}

type recentPreStateBlock struct {
	slot         primitives.Slot
	root, parent byte
}

func setupRecentPreStateChain(t *testing.T, service *Service, chain []recentPreStateBlock, headRoot byte, headStateSlot primitives.Slot) {
	ctx := t.Context()
	cp0 := &ethpb.Checkpoint{Epoch: 0, Root: bytesutil.PadTo([]byte{chain[0].root}, fieldparams.RootLength)}
	s, err := util.NewBeaconState()
	require.NoError(t, err)
	require.NoError(t, s.SetSlot(headStateSlot))
	for _, b := range chain {
		var parent [32]byte
		if b.parent != 0 {
			parent = [32]byte{b.parent}
		}
		st, blk, err := prepareForkchoiceState(ctx, b.slot, [32]byte{b.root}, parent, [32]byte{}, cp0, cp0)
		require.NoError(t, err)
		require.NoError(t, service.cfg.ForkChoiceStore.InsertNode(ctx, st, blk))
		if b.root == headRoot {
			service.head = &head{root: [32]byte{b.root}, block: blk, slot: b.slot, state: s}
		}
	}
}

func TestService_GetRecentPreState_PreviousEpochSameShuffling(t *testing.T) {
	service, _ := minimalTestService(t)
	// A(31) <- B(40) <- D(50) <- C(100), target {2, B}
	setupRecentPreStateChain(t, service, []recentPreStateBlock{{31, 'A', 0}, {40, 'B', 'A'}, {50, 'D', 'B'}, {100, 'C', 'D'}}, 'C', 100)
	recent := service.getRecentPreState(t.Context(), &ethpb.Checkpoint{Epoch: 2, Root: []byte{'B', 31: 0}})
	require.NotNil(t, recent)
	require.Equal(t, primitives.Slot(100), recent.Slot())
}

func TestService_GetRecentPreState_PreviousEpochDifferentShuffling(t *testing.T) {
	service, _ := minimalTestService(t)
	// A(30) <- S(31) <- B(40) <- C(100)
	//      \--- V(40), target {2, V}
	setupRecentPreStateChain(t, service, []recentPreStateBlock{{30, 'A', 0}, {31, 'S', 'A'}, {40, 'B', 'S'}, {100, 'C', 'B'}, {40, 'V', 'A'}}, 'C', 100)
	require.IsNil(t, service.getRecentPreState(t.Context(), &ethpb.Checkpoint{Epoch: 2, Root: []byte{'V', 31: 0}}))
}

func TestService_GetRecentPreState_NextEpochNonHeadTarget(t *testing.T) {
	service, _ := minimalTestService(t)
	// A(31) <- B(40) <- H(50), target {2, B}
	setupRecentPreStateChain(t, service, []recentPreStateBlock{{31, 'A', 0}, {40, 'B', 'A'}, {50, 'H', 'B'}}, 'H', 50)
	recent := service.getRecentPreState(t.Context(), &ethpb.Checkpoint{Epoch: 2, Root: []byte{'B', 31: 0}})
	require.NotNil(t, recent)
	require.Equal(t, primitives.Slot(50), recent.Slot())
}

func TestService_GetRecentPreState_NextEpochNonHeadTargetForkBoundary(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.AltairForkEpoch = 2
	params.OverrideBeaconConfig(cfg)

	service, _ := minimalTestService(t)
	setupRecentPreStateChain(t, service, []recentPreStateBlock{{31, 'A', 0}, {40, 'B', 'A'}, {50, 'H', 'B'}}, 'H', 50)
	require.IsNil(t, service.getRecentPreState(t.Context(), &ethpb.Checkpoint{Epoch: 2, Root: []byte{'B', 31: 0}}))
}

func TestService_GetRecentPreState_NextEpochDifferentShuffling(t *testing.T) {
	service, _ := minimalTestService(t)
	// A(30) <- S(31) <- H(50)
	//      \--- V(40), target {2, V}
	setupRecentPreStateChain(t, service, []recentPreStateBlock{{30, 'A', 0}, {31, 'S', 'A'}, {50, 'H', 'S'}, {40, 'V', 'A'}}, 'H', 50)
	require.IsNil(t, service.getRecentPreState(t.Context(), &ethpb.Checkpoint{Epoch: 2, Root: []byte{'V', 31: 0}}))
}

func TestService_GetAttPreState_Concurrency(t *testing.T) {
	service, _ := minimalTestService(t)
	ctx := t.Context()

	s, err := util.NewBeaconState()
	require.NoError(t, err)
	ckRoot := bytesutil.PadTo([]byte{'A'}, fieldparams.RootLength)
	err = s.SetFinalizedCheckpoint(&ethpb.Checkpoint{Root: ckRoot})
	require.NoError(t, err)
	val := &ethpb.Validator{PublicKey: bytesutil.PadTo([]byte("foo"), 48), WithdrawalCredentials: bytesutil.PadTo([]byte("bar"), fieldparams.RootLength)}
	err = s.SetValidators([]*ethpb.Validator{val})
	require.NoError(t, err)
	err = s.SetBalances([]uint64{0})
	require.NoError(t, err)
	r := [32]byte{'g'}
	require.NoError(t, service.cfg.BeaconDB.SaveState(ctx, s, r))

	cp1 := &ethpb.Checkpoint{Epoch: 1, Root: ckRoot}
	require.NoError(t, service.cfg.BeaconDB.SaveState(ctx, s, bytesutil.ToBytes32([]byte{'A'})))
	require.NoError(t, service.cfg.BeaconDB.SaveStateSummary(ctx, &ethpb.StateSummary{Root: ckRoot}))

	st, root, err := prepareForkchoiceState(ctx, 100, [32]byte(cp1.Root), [32]byte{}, [32]byte{'R'}, cp1, cp1)
	require.NoError(t, err)
	require.NoError(t, service.cfg.ForkChoiceStore.InsertNode(ctx, st, root))

	var wg sync.WaitGroup
	errChan := make(chan error, 1000)

	for range 1000 {
		wg.Go(func() {
			cp1 := &ethpb.Checkpoint{Epoch: 1, Root: ckRoot}
			_, err := service.getAttPreState(ctx, cp1)
			if err != nil {
				errChan <- err
			}
		})
	}

	go func() {
		wg.Wait()
		close(errChan)
	}()

	select {
	case <-time.After(10 * time.Second):
		t.Fatal("Test timed out")
	case err, ok := <-errChan:
		if ok && err != nil {
			require.ErrorContains(t, "not a checkpoint in forkchoice", err)
		}
	}
}

func TestService_GetAttPreState_RegenSerialized(t *testing.T) {
	service, tr := minimalTestService(t)
	ctx := tr.ctx

	s, err := util.NewBeaconState()
	require.NoError(t, err)
	ckRoot := bytesutil.PadTo([]byte{'A'}, fieldparams.RootLength)
	require.NoError(t, s.SetFinalizedCheckpoint(&ethpb.Checkpoint{Root: ckRoot}))
	val := &ethpb.Validator{PublicKey: bytesutil.PadTo([]byte("foo"), 48), WithdrawalCredentials: bytesutil.PadTo([]byte("bar"), fieldparams.RootLength)}
	require.NoError(t, s.SetValidators([]*ethpb.Validator{val}))
	require.NoError(t, s.SetBalances([]uint64{0}))
	require.NoError(t, service.cfg.BeaconDB.SaveState(ctx, s, bytesutil.ToBytes32(ckRoot)))
	require.NoError(t, service.cfg.BeaconDB.SaveStateSummary(ctx, &ethpb.StateSummary{Root: ckRoot}))

	cp1 := &ethpb.Checkpoint{Epoch: 1, Root: ckRoot}
	st, root, err := prepareForkchoiceState(ctx, 1, [32]byte(cp1.Root), [32]byte{}, [32]byte{'R'}, cp1, cp1)
	require.NoError(t, err)
	require.NoError(t, service.cfg.ForkChoiceStore.InsertNode(ctx, st, root))

	otherRoot := bytesutil.PadTo([]byte{'B'}, fieldparams.RootLength)
	require.NoError(t, service.cfg.BeaconDB.SaveState(ctx, s, bytesutil.ToBytes32(otherRoot)))
	require.NoError(t, service.cfg.BeaconDB.SaveStateSummary(ctx, &ethpb.StateSummary{Root: otherRoot}))
	cp2 := &ethpb.Checkpoint{Epoch: 2, Root: otherRoot}
	st, root, err = prepareForkchoiceState(ctx, 33, [32]byte(cp2.Root), [32]byte(cp1.Root), [32]byte{'R'}, cp1, cp1)
	require.NoError(t, err)
	require.NoError(t, service.cfg.ForkChoiceStore.InsertNode(ctx, st, root))

	regensBefore, waitsBefore := attPreStateMetrics(t)
	logHook := logTest.NewGlobal()
	service.attPreStateRegenSem <- struct{}{}

	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	_, err = service.getAttPreState(cancelled, cp1)
	require.ErrorIs(t, err, context.Canceled)
	<-service.attPreStateRegenSem
	for range 20 {
		_, err = service.getAttPreState(cancelled, cp1)
		require.ErrorIs(t, err, context.Canceled)
	}
	require.Equal(t, 0, len(logHook.AllEntries()), "a dead context must not start a regeneration")
	service.attPreStateRegenSem <- struct{}{}

	const perTarget = 10
	type result struct {
		slot primitives.Slot
		err  error
	}
	done := make(chan result, 2*perTarget)
	for _, cp := range []*ethpb.Checkpoint{cp1, cp2} {
		for range perTarget {
			go func() {
				got, err := service.getAttPreState(ctx, cp)
				if err != nil {
					done <- result{err: err}
					return
				}
				done <- result{slot: got.Slot()}
			}()
		}
	}
	select {
	case r := <-done:
		t.Fatalf("regeneration ran while another regeneration held the lock: slot %d err %v", r.slot, r.err)
	case <-time.After(200 * time.Millisecond):
	}

	<-service.attPreStateRegenSem
	slotCount := map[primitives.Slot]int{}
	for range 2 * perTarget {
		select {
		case r := <-done:
			require.NoError(t, r.err)
			slotCount[r.slot]++
		case <-time.After(10 * time.Second):
			t.Fatalf("regeneration did not resume after the lock was released, completed %v", slotCount)
		}
	}
	assert.Equal(t, perTarget, slotCount[params.BeaconConfig().SlotsPerEpoch])
	assert.Equal(t, perTarget, slotCount[2*params.BeaconConfig().SlotsPerEpoch])

	regens, waits := attPreStateMetrics(t)
	assert.Equal(t, float64(2), regens-regensBefore, "expected exactly one regeneration per target")
	assert.Equal(t, uint64(21+2*perTarget), waits-waitsBefore, "expected cancelled and completed calls to be observed")
	require.Equal(t, 0, len(service.attPreStateRegenSem))
}

func attPreStateMetrics(t *testing.T) (regens float64, waits uint64) {
	var counter, histogram dto.Metric
	require.NoError(t, attPreStateRegenerations.Write(&counter))
	require.NoError(t, attPreStateWaitTime.Write(&histogram))
	return counter.GetCounter().GetValue(), histogram.GetHistogram().GetSampleCount()
}

func TestStore_SaveCheckpointState(t *testing.T) {
	service, tr := minimalTestService(t)
	ctx := tr.ctx

	s, err := util.NewBeaconState()
	require.NoError(t, err)
	err = s.SetFinalizedCheckpoint(&ethpb.Checkpoint{Root: bytesutil.PadTo([]byte{'A'}, fieldparams.RootLength)})
	require.NoError(t, err)
	val := &ethpb.Validator{
		PublicKey:             bytesutil.PadTo([]byte("foo"), 48),
		WithdrawalCredentials: bytesutil.PadTo([]byte("bar"), fieldparams.RootLength),
	}
	err = s.SetValidators([]*ethpb.Validator{val})
	require.NoError(t, err)
	err = s.SetBalances([]uint64{0})
	require.NoError(t, err)
	r := [32]byte{'g'}
	require.NoError(t, service.cfg.BeaconDB.SaveState(ctx, s, r))

	cp1 := &ethpb.Checkpoint{Epoch: 1, Root: bytesutil.PadTo([]byte{'A'}, fieldparams.RootLength)}
	require.NoError(t, service.cfg.BeaconDB.SaveState(ctx, s, bytesutil.ToBytes32([]byte{'A'})))
	require.NoError(t, service.cfg.BeaconDB.SaveStateSummary(ctx, &ethpb.StateSummary{Root: bytesutil.PadTo([]byte{'A'}, fieldparams.RootLength)}))

	st, root, err := prepareForkchoiceState(ctx, 1, [32]byte(cp1.Root), [32]byte{}, [32]byte{'R'}, cp1, cp1)
	require.NoError(t, err)
	require.NoError(t, service.cfg.ForkChoiceStore.InsertNode(ctx, st, root))
	s1, err := service.getAttPreState(ctx, cp1)
	require.NoError(t, err)
	assert.Equal(t, 1*params.BeaconConfig().SlotsPerEpoch, s1.Slot(), "Unexpected state slot")

	cp2 := &ethpb.Checkpoint{Epoch: 2, Root: bytesutil.PadTo([]byte{'B'}, fieldparams.RootLength)}
	require.NoError(t, service.cfg.BeaconDB.SaveState(ctx, s, bytesutil.ToBytes32([]byte{'B'})))
	require.NoError(t, service.cfg.BeaconDB.SaveStateSummary(ctx, &ethpb.StateSummary{Root: bytesutil.PadTo([]byte{'B'}, fieldparams.RootLength)}))

	_, err = service.getAttPreState(ctx, cp2)
	require.ErrorContains(t, "epoch 2 root 0x4200000000000000000000000000000000000000000000000000000000000000: not a checkpoint in forkchoice", err)

	st, root, err = prepareForkchoiceState(ctx, 33, [32]byte(cp2.Root), [32]byte(cp1.Root), [32]byte{'R'}, cp2, cp2)
	require.NoError(t, err)
	require.NoError(t, service.cfg.ForkChoiceStore.InsertNode(ctx, st, root))

	s2, err := service.getAttPreState(ctx, cp2)
	require.NoError(t, err)

	assert.Equal(t, 2*params.BeaconConfig().SlotsPerEpoch, s2.Slot(), "Unexpected state slot")

	s1, err = service.getAttPreState(ctx, cp1)
	require.NoError(t, err)
	assert.Equal(t, 1*params.BeaconConfig().SlotsPerEpoch, s1.Slot(), "Unexpected state slot")

	s1, err = service.checkpointStateCache.StateByCheckpoint(cp1)
	require.NoError(t, err)
	assert.Equal(t, 1*params.BeaconConfig().SlotsPerEpoch, s1.Slot(), "Unexpected state slot")

	s2, err = service.checkpointStateCache.StateByCheckpoint(cp2)
	require.NoError(t, err)
	assert.Equal(t, 2*params.BeaconConfig().SlotsPerEpoch, s2.Slot(), "Unexpected state slot")

	require.NoError(t, s.SetSlot(params.BeaconConfig().SlotsPerEpoch+1))
	cp3 := &ethpb.Checkpoint{Epoch: 1, Root: bytesutil.PadTo([]byte{'C'}, fieldparams.RootLength)}
	require.NoError(t, service.cfg.BeaconDB.SaveState(ctx, s, bytesutil.ToBytes32([]byte{'C'})))
	require.NoError(t, service.cfg.BeaconDB.SaveStateSummary(ctx, &ethpb.StateSummary{Root: bytesutil.PadTo([]byte{'C'}, fieldparams.RootLength)}))
	st, root, err = prepareForkchoiceState(ctx, 31, [32]byte(cp3.Root), [32]byte(cp2.Root), [32]byte{'P'}, cp2, cp2)
	require.NoError(t, err)
	require.NoError(t, service.cfg.ForkChoiceStore.InsertNode(ctx, st, root))

	s3, err := service.getAttPreState(ctx, cp3)
	require.NoError(t, err)
	assert.Equal(t, s.Slot(), s3.Slot(), "Unexpected state slot")
}

func TestStore_UpdateCheckpointState(t *testing.T) {
	service, tr := minimalTestService(t)
	ctx := tr.ctx
	baseState, _ := util.DeterministicGenesisState(t, 1)

	epoch := primitives.Epoch(1)
	blk := util.NewBeaconBlock()
	r1, err := blk.Block.HashTreeRoot()
	require.NoError(t, err)
	checkpoint := &ethpb.Checkpoint{Epoch: epoch, Root: r1[:]}
	require.NoError(t, service.cfg.BeaconDB.SaveState(ctx, baseState, bytesutil.ToBytes32(checkpoint.Root)))
	st, roblock, err := prepareForkchoiceState(ctx, blk.Block.Slot, r1, [32]byte{}, params.BeaconConfig().ZeroHash, checkpoint, checkpoint)
	require.NoError(t, err)
	require.NoError(t, service.cfg.ForkChoiceStore.InsertNode(ctx, st, roblock))
	returned, err := service.getAttPreState(ctx, checkpoint)
	require.NoError(t, err)
	assert.Equal(t, params.BeaconConfig().SlotsPerEpoch.Mul(uint64(checkpoint.Epoch)), returned.Slot(), "Incorrectly returned base state")

	cached, err := service.checkpointStateCache.StateByCheckpoint(checkpoint)
	require.NoError(t, err)
	assert.Equal(t, returned.Slot(), cached.Slot(), "State should have been cached")

	epoch = 2
	blk = util.NewBeaconBlock()
	blk.Block.Slot = 64
	r2, err := blk.Block.HashTreeRoot()
	require.NoError(t, err)
	newCheckpoint := &ethpb.Checkpoint{Epoch: epoch, Root: r2[:]}
	require.NoError(t, service.cfg.BeaconDB.SaveState(ctx, baseState, bytesutil.ToBytes32(newCheckpoint.Root)))
	st, roblock, err = prepareForkchoiceState(ctx, blk.Block.Slot, r2, r1, params.BeaconConfig().ZeroHash, newCheckpoint, newCheckpoint)
	require.NoError(t, err)
	require.NoError(t, service.cfg.ForkChoiceStore.InsertNode(ctx, st, roblock))
	returned, err = service.getAttPreState(ctx, newCheckpoint)
	require.NoError(t, err)
	s, err := slots.EpochStart(newCheckpoint.Epoch)
	require.NoError(t, err)
	baseState, err = transition.ProcessSlots(ctx, baseState, s)
	require.NoError(t, err)
	assert.Equal(t, returned.Slot(), baseState.Slot(), "Incorrectly returned base state")

	cached, err = service.checkpointStateCache.StateByCheckpoint(newCheckpoint)
	require.NoError(t, err)
	require.DeepSSZEqual(t, returned.ToContainerUnsafe(), cached.ToContainerUnsafe())
}

func TestAttEpoch_MatchPrevEpoch(t *testing.T) {
	ctx := t.Context()

	nowTime := time.Unix(int64(params.BeaconConfig().SlotsPerEpoch)*int64(params.BeaconConfig().SecondsPerSlot), 0)
	require.NoError(t, verifyAttTargetEpoch(ctx, time.Unix(0, 0), nowTime, &ethpb.Checkpoint{Root: make([]byte, fieldparams.RootLength)}))
}

func TestAttEpoch_MatchCurrentEpoch(t *testing.T) {
	ctx := t.Context()

	nowTime := time.Unix(int64(params.BeaconConfig().SlotsPerEpoch)*int64(params.BeaconConfig().SecondsPerSlot), 0)
	require.NoError(t, verifyAttTargetEpoch(ctx, time.Unix(0, 0), nowTime, &ethpb.Checkpoint{Epoch: 1}))
}

func TestAttEpoch_NotMatch(t *testing.T) {
	ctx := t.Context()

	nowTime := time.Unix(2*int64(params.BeaconConfig().SlotsPerEpoch)*int64(params.BeaconConfig().SecondsPerSlot), 0)
	err := verifyAttTargetEpoch(ctx, time.Unix(0, 0), nowTime, &ethpb.Checkpoint{Root: make([]byte, fieldparams.RootLength)})
	assert.ErrorContains(t, "target epoch 0 does not match current epoch 2 or prev epoch 1", err)
}

func TestVerifyBeaconBlock_NoBlock(t *testing.T) {
	ctx := t.Context()
	opts := testServiceOptsWithDB(t)
	service, err := NewService(ctx, opts...)
	require.NoError(t, err)

	d := util.HydrateAttestationData(&ethpb.AttestationData{})
	require.Equal(t, errBlockNotFoundInCacheOrDB, service.verifyBeaconBlock(ctx, d))
}

func TestVerifyBeaconBlock_futureBlock(t *testing.T) {
	ctx := t.Context()

	opts := testServiceOptsWithDB(t)
	service, err := NewService(ctx, opts...)
	require.NoError(t, err)

	b := util.NewBeaconBlock()
	b.Block.Slot = 2
	util.SaveBlock(t, ctx, service.cfg.BeaconDB, b)
	r, err := b.Block.HashTreeRoot()
	require.NoError(t, err)
	d := &ethpb.AttestationData{Slot: 1, BeaconBlockRoot: r[:]}

	assert.ErrorContains(t, "could not process attestation for future block", service.verifyBeaconBlock(ctx, d))
}

func TestVerifyBeaconBlock_OK(t *testing.T) {
	ctx := t.Context()

	opts := testServiceOptsWithDB(t)
	service, err := NewService(ctx, opts...)
	require.NoError(t, err)

	b := util.NewBeaconBlock()
	b.Block.Slot = 2
	util.SaveBlock(t, ctx, service.cfg.BeaconDB, b)
	r, err := b.Block.HashTreeRoot()
	require.NoError(t, err)
	d := &ethpb.AttestationData{Slot: 2, BeaconBlockRoot: r[:]}

	assert.NoError(t, service.verifyBeaconBlock(ctx, d), "Did not receive the wanted error")
}

func TestGetAttPreState_HeadState(t *testing.T) {
	service, tr := minimalTestService(t)
	ctx := tr.ctx
	baseState, _ := util.DeterministicGenesisState(t, 1)

	epoch := primitives.Epoch(1)
	blk := util.NewBeaconBlock()
	r1, err := blk.Block.HashTreeRoot()
	require.NoError(t, err)
	checkpoint := &ethpb.Checkpoint{Epoch: epoch, Root: r1[:]}
	require.NoError(t, service.cfg.BeaconDB.SaveState(ctx, baseState, bytesutil.ToBytes32(checkpoint.Root)))
	require.NoError(t, transition.UpdateNextSlotCache(ctx, checkpoint.Root, baseState))
	_, err = service.getAttPreState(ctx, checkpoint)
	require.NoError(t, err)
	st, err := service.checkpointStateCache.StateByCheckpoint(checkpoint)
	require.NoError(t, err)
	require.Equal(t, params.BeaconConfig().SlotsPerEpoch, st.Slot())
}
