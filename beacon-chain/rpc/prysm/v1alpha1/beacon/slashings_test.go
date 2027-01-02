package beacon

import (
	"testing"

	mock "github.com/OffchainLabs/prysm/v7/beacon-chain/blockchain/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/operations/slashings"
	mockp2p "github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/config/features"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/assert"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

func TestServer_SubmitProposerSlashing(t *testing.T) {
	ctx := t.Context()

	st, privs := util.DeterministicGenesisState(t, 64)
	slashedVal, err := st.ValidatorAtIndex(5)
	require.NoError(t, err)
	// We mark the validator at index 5 as already slashed.
	slashedVal.Slashed = true
	require.NoError(t, st.UpdateValidatorAtIndex(5, slashedVal))

	mb := &mockp2p.MockBroadcaster{}
	bs := &Server{
		HeadFetcher: &mock.ChainService{
			State: st,
		},
		SlashingsPool: slashings.NewPool(),
		Broadcaster:   mb,
	}

	// We want a proposer slashing for validator with index 2 to
	// be included in the pool.
	slashing, err := util.GenerateProposerSlashingForValidator(st, privs[2], primitives.ValidatorIndex(2))
	require.NoError(t, err)

	_, err = bs.SubmitProposerSlashing(ctx, slashing)
	require.NoError(t, err)
	assert.Equal(t, true, mb.BroadcastCalled.Load(), "Expected broadcast to be called")
}

func TestServer_SubmitAttesterSlashing(t *testing.T) {
	ctx := t.Context()
	// We mark the validators at index 5, 6 as already slashed.
	st, privs := util.DeterministicGenesisState(t, 64)
	slashedVal, err := st.ValidatorAtIndex(5)
	require.NoError(t, err)

	// We mark the validator at index 5 as already slashed.
	slashedVal.Slashed = true
	require.NoError(t, st.UpdateValidatorAtIndex(5, slashedVal))

	slot := primitives.Slot(0)
	chain := &mock.ChainService{
		State: st,
		Slot:  &slot,
	}
	mb := &mockp2p.MockBroadcaster{}
	bs := &Server{
		HeadFetcher:        chain,
		GenesisTimeFetcher: chain,
		SlashingsPool:      slashings.NewPool(),
		Broadcaster:        mb,
	}

	generatedSlashing, err := util.GenerateAttesterSlashingForValidator(st, privs[2], primitives.ValidatorIndex(2))
	require.NoError(t, err)

	// We want the intersection of the slashing attesting indices
	// to be slashed, so we expect validators 2 and 3 to be in the response
	// slashed indices.
	_, err = bs.SubmitAttesterSlashing(ctx, generatedSlashing.(*ethpb.AttesterSlashing))
	require.NoError(t, err)
	assert.Equal(t, true, mb.BroadcastCalled.Load(), "Expected broadcast to be called when flag is set")
}

func TestServer_SubmitProposerSlashing_DontBroadcast(t *testing.T) {
	resetCfg := features.InitWithReset(&features.Flags{DisableBroadcastSlashings: true})
	defer resetCfg()
	ctx := t.Context()
	st, privs := util.DeterministicGenesisState(t, 64)
	slashedVal, err := st.ValidatorAtIndex(5)
	require.NoError(t, err)
	// We mark the validator at index 5 as already slashed.
	slashedVal.Slashed = true
	require.NoError(t, st.UpdateValidatorAtIndex(5, slashedVal))

	mb := &mockp2p.MockBroadcaster{}
	bs := &Server{
		HeadFetcher: &mock.ChainService{
			State: st,
		},
		SlashingsPool: slashings.NewPool(),
		Broadcaster:   mb,
	}

	// We want a proposer slashing for validator with index 2 to
	// be included in the pool.
	wanted := &ethpb.SubmitSlashingResponse{
		SlashedIndices: []primitives.ValidatorIndex{2},
	}
	slashing, err := util.GenerateProposerSlashingForValidator(st, privs[2], primitives.ValidatorIndex(2))
	require.NoError(t, err)

	res, err := bs.SubmitProposerSlashing(ctx, slashing)
	require.NoError(t, err)
	if !proto.Equal(wanted, res) {
		t.Errorf("Wanted %v, received %v", wanted, res)
	}

	assert.Equal(t, false, mb.BroadcastCalled.Load(), "Expected broadcast not to be called by default")

	slashing, err = util.GenerateProposerSlashingForValidator(st, privs[5], primitives.ValidatorIndex(5))
	require.NoError(t, err)

	// We do not want a proposer slashing for an already slashed validator
	// (the validator at index 5) to be included in the pool.
	_, err = bs.SubmitProposerSlashing(ctx, slashing)
	require.ErrorContains(t, "Could not insert proposer slashing into pool", err)
}

func TestServer_SubmitAttesterSlashing_DontBroadcast(t *testing.T) {
	resetCfg := features.InitWithReset(&features.Flags{DisableBroadcastSlashings: true})
	defer resetCfg()
	ctx := t.Context()
	// We mark the validators at index 5, 6 as already slashed.
	st, privs := util.DeterministicGenesisState(t, 64)
	slashedVal, err := st.ValidatorAtIndex(5)
	require.NoError(t, err)

	// We mark the validator at index 5 as already slashed.
	slashedVal.Slashed = true
	require.NoError(t, st.UpdateValidatorAtIndex(5, slashedVal))

	slot := primitives.Slot(0)
	chain := &mock.ChainService{
		State: st,
		Slot:  &slot,
	}
	mb := &mockp2p.MockBroadcaster{}
	bs := &Server{
		HeadFetcher:        chain,
		GenesisTimeFetcher: chain,
		SlashingsPool:      slashings.NewPool(),
		Broadcaster:        mb,
	}

	generatedSlashing, err := util.GenerateAttesterSlashingForValidator(st, privs[2], primitives.ValidatorIndex(2))
	require.NoError(t, err)

	// We want the intersection of the slashing attesting indices
	// to be slashed, so we expect validators 2 and 3 to be in the response
	// slashed indices.
	wanted := &ethpb.SubmitSlashingResponse{
		SlashedIndices: []primitives.ValidatorIndex{2},
	}
	res, err := bs.SubmitAttesterSlashing(ctx, generatedSlashing.(*ethpb.AttesterSlashing))
	require.NoError(t, err)
	if !proto.Equal(wanted, res) {
		t.Errorf("Wanted %v, received %v", wanted, res)
	}
	assert.Equal(t, false, mb.BroadcastCalled.Load(), "Expected broadcast not to be called by default")

	generatedSlashing, err = util.GenerateAttesterSlashingForValidator(st, privs[5], primitives.ValidatorIndex(5))
	require.NoError(t, err)
	// If any of the attesting indices in the slashing object have already
	// been slashed, we should fail to insert properly into the attester slashing pool.
	_, err = bs.SubmitAttesterSlashing(ctx, generatedSlashing.(*ethpb.AttesterSlashing))
	assert.NotNil(t, err, "Expected including a attester slashing for an already slashed validator to fail")
}

func TestServer_SubmitAttesterSlashingElectra(t *testing.T) {
	ctx := t.Context()
	st, privs := util.DeterministicGenesisStateElectra(t, 64)
	slashedVal, err := st.ValidatorAtIndex(5)
	require.NoError(t, err)
	slashedVal.Slashed = true
	require.NoError(t, st.UpdateValidatorAtIndex(5, slashedVal))

	slot := primitives.Slot(0)
	chain := &mock.ChainService{
		State: st,
		Slot:  &slot,
	}
	mb := &mockp2p.MockBroadcaster{}
	bs := &Server{
		HeadFetcher:        chain,
		GenesisTimeFetcher: chain,
		SlashingsPool:      slashings.NewPool(),
		Broadcaster:        mb,
	}

	generatedSlashing, err := util.GenerateAttesterSlashingForValidator(st, privs[2], primitives.ValidatorIndex(2))
	require.NoError(t, err)

	_, err = bs.SubmitAttesterSlashingElectra(ctx, generatedSlashing.(*ethpb.AttesterSlashingElectra))
	require.NoError(t, err)
	assert.Equal(t, true, mb.BroadcastCalled.Load(), "Expected broadcast to be called when flag is set")
}

func TestServer_SubmitAttesterSlashing_RejectAttesterSlashings(t *testing.T) {
	disabledSlot := params.BeaconConfig().SlotsPerEpoch

	endpoints := []struct {
		name  string
		setup func(t *testing.T) (state.BeaconState, func(bs *Server) (*ethpb.SubmitSlashingResponse, error))
	}{
		{
			name: "SubmitAttesterSlashing",
			setup: func(t *testing.T) (state.BeaconState, func(bs *Server) (*ethpb.SubmitSlashingResponse, error)) {
				st, privs := util.DeterministicGenesisState(t, 64)
				slashing, err := util.GenerateAttesterSlashingForValidator(st, privs[2], primitives.ValidatorIndex(2))
				require.NoError(t, err)
				return st, func(bs *Server) (*ethpb.SubmitSlashingResponse, error) {
					return bs.SubmitAttesterSlashing(t.Context(), slashing.(*ethpb.AttesterSlashing))
				}
			},
		},
		{
			name: "SubmitAttesterSlashingElectra",
			setup: func(t *testing.T) (state.BeaconState, func(bs *Server) (*ethpb.SubmitSlashingResponse, error)) {
				st, privs := util.DeterministicGenesisStateElectra(t, 64)
				slashing, err := util.GenerateAttesterSlashingForValidator(st, privs[2], primitives.ValidatorIndex(2))
				require.NoError(t, err)
				return st, func(bs *Server) (*ethpb.SubmitSlashingResponse, error) {
					return bs.SubmitAttesterSlashingElectra(t.Context(), slashing.(*ethpb.AttesterSlashingElectra))
				}
			},
		},
	}

	tests := []struct {
		name     string
		slot     primitives.Slot
		flagOff  bool
		rejected bool
	}{
		{name: "at disabled epoch", slot: disabledSlot, rejected: true},
		{name: "before disabled epoch", slot: disabledSlot - 1},
		{name: "at disabled epoch with flag off", slot: disabledSlot, flagOff: true},
	}

	for _, ep := range endpoints {
		t.Run(ep.name, func(t *testing.T) {
			for _, tt := range tests {
				t.Run(tt.name, func(t *testing.T) {
					resetCfg := features.InitWithReset(&features.Flags{RejectAttesterSlashings: !tt.flagOff})
					defer resetCfg()
					params.SetupTestConfigCleanup(t)
					cfg := params.BeaconConfig().Copy()
					cfg.AttesterSlashingsDisabledEpoch = 1
					params.OverrideBeaconConfig(cfg)

					st, submit := ep.setup(t)
					slot := tt.slot
					chain := &mock.ChainService{
						State: st,
						Slot:  &slot,
					}
					pool := slashings.NewPool()
					mb := &mockp2p.MockBroadcaster{}
					bs := &Server{
						HeadFetcher:        chain,
						GenesisTimeFetcher: chain,
						SlashingsPool:      pool,
						Broadcaster:        mb,
					}

					res, err := submit(bs)
					if tt.rejected {
						require.ErrorContains(t, "attester slashings are disabled", err)
						require.Equal(t, codes.InvalidArgument, status.Code(err))
						assert.Equal(t, true, res == nil)
						assert.Equal(t, false, mb.BroadcastCalled.Load())
						assert.Equal(t, 0, len(pool.PendingAttesterSlashings(t.Context(), st, true)))
						return
					}
					require.NoError(t, err)
					require.DeepEqual(t, []primitives.ValidatorIndex{2}, res.SlashedIndices)
					assert.Equal(t, true, mb.BroadcastCalled.Load())
					assert.Equal(t, 1, len(pool.PendingAttesterSlashings(t.Context(), st, true)))
				})
			}
		})
	}
}
