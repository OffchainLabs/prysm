package state_native_test

import (
	"testing"

	state_native "github.com/OffchainLabs/prysm/v7/beacon-chain/state/state-native"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
)

func validatorPQData(b byte) [72]byte {
	var d [72]byte
	d[0], d[71] = b, b
	return d
}

func TestSetValidatorPQRegistration(t *testing.T) {
	st, err := util.NewBeaconStateHeze()
	require.NoError(t, err)

	ok, err := st.SetValidatorPQRegistration(3, validatorPQData(1))
	require.NoError(t, err)
	require.Equal(t, true, ok)

	ok, err = st.SetValidatorPQRegistration(5, validatorPQData(1))
	require.NoError(t, err)
	require.Equal(t, false, ok)

	ok, err = st.SetValidatorPQRegistration(7, validatorPQData(2))
	require.NoError(t, err)
	require.Equal(t, true, ok)

	ok, err = st.SetValidatorPQRegistration(3, validatorPQData(4))
	require.NoError(t, err)
	require.Equal(t, true, ok)

	regs, err := st.ValidatorPQRegistrations()
	require.NoError(t, err)
	require.Equal(t, 2, len(regs))
	require.Equal(t, primitives.ValidatorIndex(3), regs[0].ValidatorIndex)
	want := validatorPQData(4)
	require.DeepEqual(t, want[:], regs[0].PqData)
	require.Equal(t, primitives.ValidatorIndex(7), regs[1].ValidatorIndex)
}

func TestSetBuilderPQRegistration(t *testing.T) {
	st, err := util.NewBeaconStateHeze()
	require.NoError(t, err)
	a, b := [48]byte{1}, [48]byte{2}

	ok, err := st.SetBuilderPQRegistration(a, [36]byte{9})
	require.NoError(t, err)
	require.Equal(t, true, ok)

	ok, err = st.SetBuilderPQRegistration(b, [36]byte{9})
	require.NoError(t, err)
	require.Equal(t, false, ok)

	ok, err = st.SetBuilderPQRegistration(a, [36]byte{9})
	require.NoError(t, err)
	require.Equal(t, false, ok)

	ok, err = st.SetBuilderPQRegistration(b, [36]byte{8})
	require.NoError(t, err)
	require.Equal(t, true, ok)

	ok, err = st.SetBuilderPQRegistration(a, [36]byte{7})
	require.NoError(t, err)
	require.Equal(t, true, ok)

	regs, err := st.BuilderPQRegistrations()
	require.NoError(t, err)
	require.Equal(t, 2, len(regs))
	require.DeepEqual(t, a[:], regs[0].BuilderPubkey)
	require.DeepEqual(t, []byte{7}, regs[0].PqData[:1])
	require.DeepEqual(t, b[:], regs[1].BuilderPubkey)
}

func TestRemovePQRegistration_MovesLastIntoGap(t *testing.T) {
	st, err := util.NewBeaconStateHeze()
	require.NoError(t, err)
	for i := byte(1); i <= 3; i++ {
		_, err := st.SetValidatorPQRegistration(primitives.ValidatorIndex(i), validatorPQData(i))
		require.NoError(t, err)
		_, err = st.SetBuilderPQRegistration([48]byte{i}, [36]byte{i})
		require.NoError(t, err)
	}
	require.NoError(t, st.RemoveValidatorPQRegistration(1))
	require.NoError(t, st.RemoveValidatorPQRegistration(99))
	require.NoError(t, st.RemoveBuilderPQRegistration([48]byte{1}))
	require.NoError(t, st.RemoveBuilderPQRegistration([48]byte{99}))

	vals, err := st.ValidatorPQRegistrations()
	require.NoError(t, err)
	require.Equal(t, 2, len(vals))
	require.Equal(t, primitives.ValidatorIndex(3), vals[0].ValidatorIndex)
	require.Equal(t, primitives.ValidatorIndex(2), vals[1].ValidatorIndex)

	builders, err := st.BuilderPQRegistrations()
	require.NoError(t, err)
	require.Equal(t, 2, len(builders))
	require.Equal(t, byte(3), builders[0].BuilderPubkey[0])
	require.Equal(t, byte(2), builders[1].BuilderPubkey[0])
}

func TestPQRegistrations_CopyOnWrite(t *testing.T) {
	st, err := util.NewBeaconStateHeze()
	require.NoError(t, err)
	_, err = st.SetValidatorPQRegistration(1, validatorPQData(1))
	require.NoError(t, err)
	_, err = st.SetBuilderPQRegistration([48]byte{1}, [36]byte{1})
	require.NoError(t, err)
	before, err := st.HashTreeRoot(t.Context())
	require.NoError(t, err)

	cp := st.Copy()
	_, err = cp.SetValidatorPQRegistration(2, validatorPQData(2))
	require.NoError(t, err)
	require.NoError(t, cp.RemoveValidatorPQRegistration(1))
	require.NoError(t, cp.RemoveBuilderPQRegistration([48]byte{1}))

	vals, err := st.ValidatorPQRegistrations()
	require.NoError(t, err)
	require.Equal(t, 1, len(vals))
	require.Equal(t, primitives.ValidatorIndex(1), vals[0].ValidatorIndex)
	builders, err := st.BuilderPQRegistrations()
	require.NoError(t, err)
	require.Equal(t, 1, len(builders))

	after, err := st.HashTreeRoot(t.Context())
	require.NoError(t, err)
	require.Equal(t, before, after)
	cpRoot, err := cp.HashTreeRoot(t.Context())
	require.NoError(t, err)
	require.NotEqual(t, before, cpRoot)
}

func TestPQRegistrations_HashTreeRoot(t *testing.T) {
	st, err := util.NewBeaconStateHeze()
	require.NoError(t, err)
	empty, err := st.HashTreeRoot(t.Context())
	require.NoError(t, err)

	for i := byte(1); i <= 3; i++ {
		_, err := st.SetValidatorPQRegistration(primitives.ValidatorIndex(i), validatorPQData(i))
		require.NoError(t, err)
		_, err = st.SetBuilderPQRegistration([48]byte{i}, [36]byte{i})
		require.NoError(t, err)
	}
	got, err := st.HashTreeRoot(t.Context())
	require.NoError(t, err)
	require.NotEqual(t, empty, got)

	container, err := state_native.ContainerFrom[*ethpb.BeaconStateHeze](st.ToContainer())
	require.NoError(t, err)
	require.Equal(t, 3, len(container.ValidatorPqRegistrations))
	require.Equal(t, 3, len(container.BuilderPqRegistrations))
	want, err := container.HashTreeRoot()
	require.NoError(t, err)
	require.Equal(t, want, got)

	require.NoError(t, st.RemoveValidatorPQRegistration(2))
	got, err = st.HashTreeRoot(t.Context())
	require.NoError(t, err)
	container, err = state_native.ContainerFrom[*ethpb.BeaconStateHeze](st.ToContainer())
	require.NoError(t, err)
	want, err = container.HashTreeRoot()
	require.NoError(t, err)
	require.Equal(t, want, got)
}

func TestPQRegistrations_NotSupportedBeforeHeze(t *testing.T) {
	st, err := util.NewBeaconStateGloas()
	require.NoError(t, err)
	_, err = st.ValidatorPQRegistrations()
	require.ErrorContains(t, "not supported", err)
	_, err = st.BuilderPQRegistrations()
	require.ErrorContains(t, "not supported", err)
	_, err = st.SetValidatorPQRegistration(0, validatorPQData(1))
	require.ErrorContains(t, "not supported", err)
	_, err = st.SetBuilderPQRegistration([48]byte{1}, [36]byte{1})
	require.ErrorContains(t, "not supported", err)
	require.ErrorContains(t, "not supported", st.RemoveValidatorPQRegistration(0))
	require.ErrorContains(t, "not supported", st.RemoveBuilderPQRegistration([48]byte{1}))
}
