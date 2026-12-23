//go:build minimal

package validator

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/operations/slashings"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/config/features"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/crypto/bls"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
)

func TestServer_getSlashings(t *testing.T) {
	beaconState, privKeys := util.DeterministicGenesisState(t, 64)

	proposerServer := &Server{
		SlashingsPool: slashings.NewPool(),
	}

	proposerSlashings := make([]*ethpb.ProposerSlashing, params.BeaconConfig().MaxProposerSlashings)
	for i := primitives.ValidatorIndex(0); uint64(i) < params.BeaconConfig().MaxProposerSlashings; i++ {
		proposerSlashing, err := util.GenerateProposerSlashingForValidator(beaconState, privKeys[i], i)
		require.NoError(t, err)
		proposerSlashings[i] = proposerSlashing
		err = proposerServer.SlashingsPool.InsertProposerSlashing(t.Context(), beaconState, proposerSlashing)
		require.NoError(t, err)
	}

	attSlashings := make([]ethpb.AttSlashing, params.BeaconConfig().MaxAttesterSlashings)
	for i := uint64(0); i < params.BeaconConfig().MaxAttesterSlashings; i++ {
		attesterSlashing, err := util.GenerateAttesterSlashingForValidator(
			beaconState,
			privKeys[i+params.BeaconConfig().MaxProposerSlashings],
			primitives.ValidatorIndex(i+params.BeaconConfig().MaxProposerSlashings),
		)
		require.NoError(t, err)
		attSlashings[i] = attesterSlashing
		err = proposerServer.SlashingsPool.InsertAttesterSlashing(t.Context(), beaconState, attesterSlashing)
		require.NoError(t, err)
	}

	p, a := proposerServer.getSlashings(t.Context(), beaconState)
	require.Equal(t, len(p), int(params.BeaconConfig().MaxProposerSlashings))
	require.Equal(t, len(a), int(params.BeaconConfig().MaxAttesterSlashings))
	require.DeepEqual(t, p, proposerSlashings)
	require.DeepEqual(t, a, attSlashings)
}

func TestServer_getSlashings_RejectAttesterSlashings(t *testing.T) {
	tests := []struct {
		name            string
		genesis         func(testing.TB, uint64) (state.BeaconState, []bls.SecretKey)
		atDisabledEpoch bool
		disabled        bool
		want            int
	}{
		{name: "gloas", genesis: util.DeterministicGenesisStateGloas, atDisabledEpoch: true, want: 0},
		{name: "gloas with the feature disabled", genesis: util.DeterministicGenesisStateGloas, atDisabledEpoch: true, disabled: true, want: 1},
		{name: "pre-gloas", genesis: util.DeterministicGenesisStateFulu, want: 1},
		{name: "pre-gloas at the disabled epoch", genesis: util.DeterministicGenesisStateFulu, atDisabledEpoch: true, want: 0},
		{name: "pre-gloas at the disabled epoch with the feature disabled", genesis: util.DeterministicGenesisStateFulu, atDisabledEpoch: true, disabled: true, want: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetCfg := features.InitWithReset(&features.Flags{RejectAttesterSlashings: !tt.disabled})
			defer resetCfg()
			params.SetupTestConfigCleanup(t)
			cfg := params.BeaconConfig().Copy()
			cfg.AttesterSlashingsDisabledEpoch = cfg.FarFutureEpoch
			if tt.atDisabledEpoch {
				cfg.AttesterSlashingsDisabledEpoch = 0
			}
			params.OverrideBeaconConfig(cfg)
			beaconState, privKeys := tt.genesis(t, 64)
			proposerServer := &Server{
				SlashingsPool: slashings.NewPool(),
			}

			proposerSlashing, err := util.GenerateProposerSlashingForValidator(beaconState, privKeys[0], 0)
			require.NoError(t, err)
			require.NoError(t, proposerServer.SlashingsPool.InsertProposerSlashing(t.Context(), beaconState, proposerSlashing))
			attesterSlashing, err := util.GenerateAttesterSlashingForValidator(beaconState, privKeys[1], 1)
			require.NoError(t, err)
			require.NoError(t, proposerServer.SlashingsPool.InsertAttesterSlashing(t.Context(), beaconState, attesterSlashing))

			p, a := proposerServer.getSlashings(t.Context(), beaconState)
			require.DeepEqual(t, []*ethpb.ProposerSlashing{proposerSlashing}, p)
			require.Equal(t, tt.want, len(a))
		})
	}
}
