package heze_test

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/gloas"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/validators"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	"github.com/OffchainLabs/prysm/v7/testing/require"
)

func TestValidatorExit_RemovesPQRegistration(t *testing.T) {
	st := pqState(t)
	_, err := st.SetValidatorPQRegistration(0, [64]byte{1})
	require.NoError(t, err)
	_, err = st.SetValidatorPQRegistration(3, [64]byte{2})
	require.NoError(t, err)

	_, err = validators.InitiateValidatorExit(t.Context(), st, 0, nil)
	require.NoError(t, err)

	regs, err := st.ValidatorPQRegistrations()
	require.NoError(t, err)
	require.Equal(t, 1, len(regs))
	require.Equal(t, primitives.ValidatorIndex(3), regs[0].ValidatorIndex)
}

func TestBuilderExit_RemovesPQRegistration(t *testing.T) {
	st := pqState(t)
	_, err := st.SetBuilderPQRegistration(bytesutil.ToBytes48(pqPubkey(11)), [32]byte{1})
	require.NoError(t, err)
	_, err = st.SetBuilderPQRegistration(bytesutil.ToBytes48(pqPubkey(13)), [32]byte{2})
	require.NoError(t, err)

	require.NoError(t, gloas.InitiateBuilderExit(st, 0))

	regs, err := st.BuilderPQRegistrations()
	require.NoError(t, err)
	require.Equal(t, 1, len(regs))
	require.DeepEqual(t, pqPubkey(13), regs[0].BuilderPubkey)
}
