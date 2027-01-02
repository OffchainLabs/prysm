package blockchain

import (
	"context"
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	forkchoicetypes "github.com/OffchainLabs/prysm/v7/beacon-chain/forkchoice/types"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
)

const fcrTestBalance = uint64(32_000_000_000)

// The state holds the attesting sets of its previous, current and next epoch, each with the given core.
func izarStateAtEpoch(t *testing.T, epoch primitives.Epoch, core []primitives.ValidatorIndex, options ...func(*ethpb.BeaconStateIzar) error) state.BeaconState {
	options = append([]func(*ethpb.BeaconStateIzar) error{util.WithActiveValidatorsIzar(8, fcrTestBalance), func(s *ethpb.BeaconStateIzar) error {
		s.Slot = params.BeaconConfig().SlotsPerEpoch.Mul(uint64(epoch))
		for i, v := range s.Validators {
			v.PublicKey[0] = byte(i + 1)
		}
		for _, e := range []primitives.Epoch{epoch - 1, epoch, epoch + 1} {
			s.AttestingSets[e%3] = &ethpb.AttestingSet{Epoch: e, Core: core}
		}
		return nil
	}}, options...)
	st, err := util.NewBeaconStateIzar(options...)
	require.NoError(t, err)
	return st
}

// Every validator is active at the fork, the last one only from the fork epoch on.
func hezeStateBeforeIzar(t *testing.T, slot primitives.Slot) state.BeaconState {
	cfg := params.BeaconConfig()
	st, err := util.NewBeaconStateHeze(func(s *ethpb.BeaconStateHeze) error {
		s.Slot = slot
		s.Validators = make([]*ethpb.Validator, 65)
		s.Balances = make([]uint64, len(s.Validators))
		s.InactivityScores = make([]uint64, len(s.Validators))
		s.PreviousEpochParticipation = make([]byte, len(s.Validators))
		s.CurrentEpochParticipation = make([]byte, len(s.Validators))
		s.ValidatorPqRegistrations = make([]*ethpb.ValidatorPQRegistration, len(s.Validators))
		for i := range s.Validators {
			pubkey := make([]byte, 48)
			pubkey[0], pubkey[47] = byte(i), 1
			credentials := make([]byte, 32)
			credentials[0], credentials[31] = cfg.ETH1AddressWithdrawalPrefixByte, byte(i)
			s.Validators[i] = &ethpb.Validator{
				PublicKey:             pubkey,
				WithdrawalCredentials: credentials,
				EffectiveBalance:      cfg.MinActivationBalance,
				ExitEpoch:             cfg.FarFutureEpoch,
				WithdrawableEpoch:     cfg.FarFutureEpoch,
			}
			s.Balances[i] = cfg.MinActivationBalance
			pqData := make([]byte, 80)
			pqData[0], pqData[1], pqData[40] = byte(i), 2, byte(i)
			s.ValidatorPqRegistrations[i] = &ethpb.ValidatorPQRegistration{
				ValidatorIndex: primitives.ValidatorIndex(i),
				TargetIndex:    primitives.ValidatorIndex(i),
				PqData:         pqData,
				SweepThreshold: make([]byte, 2),
			}
		}
		s.Validators[64].ActivationEpoch = izarTestForkEpoch
		return nil
	})
	require.NoError(t, err)
	return st
}

// The block is saved with its state and inserted in fork choice on top of parent.
func saveFCRBlock(t *testing.T, service *Service, tr *testServiceRequirements, st state.BeaconState, parent [32]byte) [32]byte {
	blk := util.NewBeaconBlock()
	blk.Block.Slot = st.Slot()
	blk.Block.ParentRoot = parent[:]
	util.SaveBlock(t, tr.ctx, tr.db, blk)
	root, err := blk.Block.HashTreeRoot()
	require.NoError(t, err)
	require.NoError(t, tr.db.SaveState(tr.ctx, st, root))
	cp := &ethpb.Checkpoint{Root: params.BeaconConfig().ZeroHash[:]}
	fcState, roblock, err := prepareForkchoiceState(tr.ctx, st.Slot(), root, parent, [32]byte{}, cp, cp)
	require.NoError(t, err)
	require.NoError(t, service.cfg.ForkChoiceStore.InsertNode(tr.ctx, fcState, roblock))
	return root
}

func TestExtractBalanceInfo_IzarCore(t *testing.T) {
	st := izarStateAtEpoch(t, 2, []primitives.ValidatorIndex{0, 1, 2, 3}, func(s *ethpb.BeaconStateIzar) error {
		s.Validators[2].Slashed = true
		s.AttestingSets[2].Orbit = []primitives.ValidatorIndex{6}
		s.AttestingSets[0] = &ethpb.AttestingSet{Epoch: 3, Core: []primitives.ValidatorIndex{4, 5}}
		return nil
	})
	info, err := extractBalanceInfo(t.Context(), st)
	require.NoError(t, err)
	require.DeepEqual(t, []uint64{fcrTestBalance, fcrTestBalance, 0, fcrTestBalance, 0, 0, 0, 0}, info.Balances)
	require.DeepEqual(t, map[primitives.ValidatorIndex]uint64{2: fcrTestBalance}, info.SlashedBalances)
	require.Equal(t, 4*fcrTestBalance, info.TotalActiveBalance)

	empty := izarStateAtEpoch(t, 2, nil)
	info, err = extractBalanceInfo(t.Context(), empty)
	require.NoError(t, err)
	require.Equal(t, params.BeaconConfig().EffectiveBalanceIncrement, info.TotalActiveBalance)
}

func TestCheckpointStateEpoch(t *testing.T) {
	scheduleIzar(t)
	tests := []struct {
		name       string
		checkpoint primitives.Epoch
		clock      primitives.Epoch
		want       primitives.Epoch
	}{
		{name: "before the fork", checkpoint: izarTestForkEpoch - 2, clock: izarTestForkEpoch - 1, want: izarTestForkEpoch - 2},
		{name: "old checkpoint at the fork epoch", checkpoint: izarTestForkEpoch - 2, clock: izarTestForkEpoch, want: izarTestForkEpoch},
		{name: "old checkpoint after the fork", checkpoint: izarTestForkEpoch - 1, clock: izarTestForkEpoch + 1, want: izarTestForkEpoch},
		{name: "fork epoch checkpoint", checkpoint: izarTestForkEpoch, clock: izarTestForkEpoch + 1, want: izarTestForkEpoch},
		{name: "later checkpoint", checkpoint: izarTestForkEpoch + 1, clock: izarTestForkEpoch + 2, want: izarTestForkEpoch + 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &Service{genesisTime: genesisForEpoch(tt.clock)}
			require.Equal(t, tt.want, s.checkpointStateEpoch(tt.checkpoint))
		})
	}
}

func TestBalanceInfoByCheckpoint_AdvancesToTheIzarFork(t *testing.T) {
	helpers.ClearCache()
	scheduleIzar(t)
	service, tr := minimalTestService(t)
	cfg := params.BeaconConfig()
	st := hezeStateBeforeIzar(t, cfg.SlotsPerEpoch.Mul(uint64(izarTestForkEpoch))-1)
	blk := util.NewBeaconBlock()
	blk.Block.Slot = st.Slot()
	util.SaveBlock(t, tr.ctx, tr.db, blk)
	root, err := blk.Block.HashTreeRoot()
	require.NoError(t, err)
	require.NoError(t, tr.db.SaveState(tr.ctx, st, root))
	acc := &fcrBalanceAccessor{s: service}
	cp := forkchoicetypes.Checkpoint{Epoch: izarTestForkEpoch - 1, Root: root}

	service.genesisTime = genesisForEpoch(izarTestForkEpoch - 1)
	info, err := acc.BalanceInfoByCheckpoint(tr.ctx, cp)
	require.NoError(t, err)
	require.Equal(t, uint64(0), info.Balances[64])
	require.Equal(t, 64*cfg.MinActivationBalance, info.TotalActiveBalance)

	// The same checkpoint reads the core of the fork epoch once the clock is past the fork.
	service.genesisTime = genesisForEpoch(izarTestForkEpoch)
	info, err = acc.BalanceInfoByCheckpoint(tr.ctx, cp)
	require.NoError(t, err)
	require.Equal(t, cfg.MinActivationBalance, info.Balances[64])
	require.Equal(t, 65*cfg.MinActivationBalance, info.TotalActiveBalance)
}

func TestShufflingSource(t *testing.T) {
	helpers.ClearCache()
	scheduleIzar(t)
	service, tr := minimalTestService(t)
	// The first Izar block makes fork choice read the core balances, which these bare states cannot give.
	service.cfg.ForkChoiceStore.SetBalancesByRooter(func(context.Context, [32]byte, primitives.Epoch) ([]uint64, error) { return nil, nil })
	spe := params.BeaconConfig().SlotsPerEpoch
	core := []primitives.ValidatorIndex{0, 1, 2, 3}

	genesis, err := util.NewBeaconState()
	require.NoError(t, err)
	genesisRoot := saveFCRBlock(t, service, tr, genesis, [32]byte{})
	hezeRoot := saveFCRBlock(t, service, tr, hezeStateBeforeIzar(t, spe.Mul(uint64(izarTestForkEpoch-1))), genesisRoot)
	forkRoot := saveFCRBlock(t, service, tr, izarStateAtEpoch(t, izarTestForkEpoch, core), hezeRoot)
	head, err := util.NewBeaconState()
	require.NoError(t, err)
	require.NoError(t, head.SetSlot(spe.Mul(uint64(izarTestForkEpoch+2))+1))
	headRoot := saveFCRBlock(t, service, tr, head, forkRoot)

	heze := hezeStateBeforeIzar(t, spe.Mul(uint64(izarTestForkEpoch-1)))
	tests := []struct {
		name      string
		headState state.BeaconState
		epoch     primitives.Epoch
		headRoot  [32]byte
		wantHead  bool
		wantRoot  [32]byte
	}{
		{name: "head before Izar", headState: heze, epoch: izarTestForkEpoch - 3, wantHead: true},
		{name: "last epoch before the fork of a head before Izar", headState: heze, epoch: izarTestForkEpoch - 1, wantHead: true},
		{name: "fork epoch of a head before Izar", headState: heze, headRoot: hezeRoot, epoch: izarTestForkEpoch, wantRoot: hezeRoot},
		{name: "next epoch of the head", headState: izarStateAtEpoch(t, izarTestForkEpoch+2, core), epoch: izarTestForkEpoch + 3, wantHead: true},
		{name: "epoch of the head", headState: izarStateAtEpoch(t, izarTestForkEpoch+2, core), epoch: izarTestForkEpoch + 2, wantHead: true},
		{name: "previous epoch of the head", headState: izarStateAtEpoch(t, izarTestForkEpoch+2, core), epoch: izarTestForkEpoch + 1, wantHead: true},
		{name: "two epochs before the head", headState: izarStateAtEpoch(t, izarTestForkEpoch+2, core), epoch: izarTestForkEpoch, wantRoot: forkRoot},
		{name: "fork epoch of a head in it", headState: izarStateAtEpoch(t, izarTestForkEpoch, core), epoch: izarTestForkEpoch, wantHead: true},
		{name: "previous epoch before the fork", headState: izarStateAtEpoch(t, izarTestForkEpoch, core), epoch: izarTestForkEpoch - 1, wantRoot: hezeRoot},
	}
	acc := &fcrCommitteeAccessor{s: service}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := headRoot
			if tt.headRoot != ([32]byte{}) {
				root = tt.headRoot
			}
			got, err := acc.shufflingSource(tr.ctx, tt.headState, root, tt.epoch)
			require.NoError(t, err)
			if tt.wantHead {
				require.Equal(t, state.ReadOnlyBeaconState(tt.headState), got)
				return
			}
			require.Equal(t, spe.Mul(uint64(tt.epoch)), got.Slot())
			require.Equal(t, tt.epoch >= izarTestForkEpoch, got.Version() >= version.Izar)
			cached, err := service.checkpointStateCache.StateByCheckpoint(&ethpb.Checkpoint{Epoch: tt.epoch, Root: tt.wantRoot[:]})
			require.NoError(t, err)
			require.Equal(t, got, cached)
		})
	}

	_, err = acc.shufflingSource(tr.ctx, izarStateAtEpoch(t, izarTestForkEpoch+2, core), [32]byte{'x'}, izarTestForkEpoch)
	require.ErrorContains(t, "could not get the head ancestor at the epoch start", err)
}

func TestFCRCommittee_IzarEpochBeforeTheHeadWindow(t *testing.T) {
	helpers.ClearCache()
	scheduleIzar(t)
	service, tr := minimalTestService(t)
	// The first Izar block makes fork choice read the core balances, which these bare states cannot give.
	service.cfg.ForkChoiceStore.SetBalancesByRooter(func(context.Context, [32]byte, primitives.Epoch) ([]uint64, error) { return nil, nil })
	spe := params.BeaconConfig().SlotsPerEpoch

	genesis, err := util.NewBeaconState()
	require.NoError(t, err)
	genesisRoot := saveFCRBlock(t, service, tr, genesis, [32]byte{})
	forkState := izarStateAtEpoch(t, izarTestForkEpoch, []primitives.ValidatorIndex{0, 1, 2, 3, 4, 5})
	forkRoot := saveFCRBlock(t, service, tr, forkState, genesisRoot)
	headState := izarStateAtEpoch(t, izarTestForkEpoch+2, []primitives.ValidatorIndex{6, 7})
	require.NoError(t, headState.SetSlot(headState.Slot()+1))
	headRoot := saveFCRBlock(t, service, tr, headState, forkRoot)
	service.head = &head{root: headRoot, state: headState, slot: headState.Slot()}
	acc := &fcrCommitteeAccessor{s: service}

	var got []primitives.ValidatorIndex
	for slot := spe.Mul(uint64(izarTestForkEpoch)); slot < spe.Mul(uint64(izarTestForkEpoch+1)); slot++ {
		members, err := acc.Committee(tr.ctx, slot)
		require.NoError(t, err)
		got = append(got, members...)
	}
	require.Equal(t, 6, len(got))
	for _, idx := range got {
		require.Equal(t, true, idx < 6)
	}
}

func TestFCRSeed_IzarKeysTheChain(t *testing.T) {
	service, _ := minimalTestService(t)
	acc := &fcrCommitteeAccessor{s: service}
	domain := params.BeaconConfig().DomainBeaconAttester
	epoch := izarTestForkEpoch + 2

	headState := izarStateAtEpoch(t, epoch, nil)
	service.head = &head{state: headState}
	seed, err := helpers.Seed(headState, epoch, domain)
	require.NoError(t, err)
	want, err := helpers.CommitteeCacheKey(headState, epoch, seed)
	require.NoError(t, err)
	got, err := acc.Seed(t.Context(), epoch)
	require.NoError(t, err)
	require.Equal(t, want, got)
	require.NotEqual(t, seed, got)

	before, err := util.NewBeaconState()
	require.NoError(t, err)
	service.head = &head{state: before}
	seed, err = helpers.Seed(before, epoch, domain)
	require.NoError(t, err)
	got, err = acc.Seed(t.Context(), epoch)
	require.NoError(t, err)
	require.Equal(t, seed, got)
}
