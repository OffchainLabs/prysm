package heze_test

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/gloas"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/heze"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/validators"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
)

func TestValidatorExit_KeepsPQRegistration(t *testing.T) {
	st := pqState(t)
	require.NoError(t, heze.ProcessValidatorPQRegistrationRequests(st, []*enginev1.ValidatorPQRegistrationRequest{
		selfRequest(1, 1),
		selfRequest(4, 2),
	}))

	_, err := validators.InitiateValidatorExit(t.Context(), st, 0, nil)
	require.NoError(t, err)

	regs, err := st.ValidatorPQRegistrations()
	require.NoError(t, err)
	require.Equal(t, 2, len(regs))
	require.Equal(t, primitives.ValidatorIndex(0), regs[0].ValidatorIndex)
	require.Equal(t, primitives.ValidatorIndex(3), regs[1].ValidatorIndex)
}

func TestValidatorPQConsolidation_IgnoredWhenTargetIsExiting(t *testing.T) {
	st := pqState(t)
	require.NoError(t, heze.ProcessValidatorPQRegistrationRequests(st, []*enginev1.ValidatorPQRegistrationRequest{
		selfRequest(4, 1),
	}))

	_, err := validators.InitiateValidatorExit(t.Context(), st, 3, nil)
	require.NoError(t, err)

	require.NoError(t, heze.ProcessValidatorPQRegistrationRequests(st, []*enginev1.ValidatorPQRegistrationRequest{
		consolidationRequest(1, 4),
	}))

	regs, err := st.ValidatorPQRegistrations()
	require.NoError(t, err)
	require.Equal(t, 1, len(regs))
	require.Equal(t, primitives.ValidatorIndex(3), regs[0].ValidatorIndex)
	require.Equal(t, primitives.ValidatorIndex(3), regs[0].TargetIndex)
}

func TestBuilderExit_KeepsPQRegistration(t *testing.T) {
	st := pqState(t)
	_, err := st.SetBuilderPQRegistration(bytesutil.ToBytes48(pqPubkey(11)), [40]byte{1}, 0)
	require.NoError(t, err)
	_, err = st.SetBuilderPQRegistration(bytesutil.ToBytes48(pqPubkey(13)), [40]byte{2}, 0)
	require.NoError(t, err)

	require.NoError(t, gloas.InitiateBuilderExit(st, 0))

	regs, err := st.BuilderPQRegistrations()
	require.NoError(t, err)
	require.Equal(t, 2, len(regs))
	require.DeepEqual(t, pqPubkey(11), regs[0].BuilderPubkey)
	require.DeepEqual(t, pqPubkey(13), regs[1].BuilderPubkey)
}
