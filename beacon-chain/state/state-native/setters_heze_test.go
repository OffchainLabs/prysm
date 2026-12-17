package state_native_test

import (
	"testing"

	state_native "github.com/OffchainLabs/prysm/v7/beacon-chain/state/state-native"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
)

// validatorPQData returns validator PQ data whose first and last bytes are b.
func validatorPQData(b byte) []byte {
	d := make([]byte, fieldparams.ValidatorPQDataLength)
	d[0], d[len(d)-1] = b, b
	return d
}

// selfRegistration returns a registration of idx for itself with the PQ data validatorPQData(b).
func selfRegistration(idx primitives.ValidatorIndex, b byte) *ethpb.ValidatorPQRegistration {
	return &ethpb.ValidatorPQRegistration{
		ValidatorIndex: idx,
		PqData:         validatorPQData(b),
		TargetIndex:    idx,
		SweepThreshold: []byte{b, 0},
		Slot:           primitives.Slot(b),
	}
}

// consolidation returns a registration of idx that consolidates into target.
func consolidation(idx, target primitives.ValidatorIndex) *ethpb.ValidatorPQRegistration {
	return &ethpb.ValidatorPQRegistration{
		ValidatorIndex: idx,
		PqData:         make([]byte, fieldparams.ValidatorPQDataLength),
		TargetIndex:    target,
		SweepThreshold: make([]byte, fieldparams.SweepThresholdLength),
	}
}

func TestSetValidatorPQRegistration(t *testing.T) {
	t.Run("self registrations", func(t *testing.T) {
		st, err := util.NewBeaconStateHeze()
		require.NoError(t, err)

		ok, err := st.SetValidatorPQRegistration(selfRegistration(3, 1))
		require.NoError(t, err)
		require.Equal(t, true, ok)

		// Same PQ public key as validator 3.
		ok, err = st.SetValidatorPQRegistration(selfRegistration(5, 1))
		require.NoError(t, err)
		require.Equal(t, false, ok)

		ok, err = st.SetValidatorPQRegistration(selfRegistration(7, 2))
		require.NoError(t, err)
		require.Equal(t, true, ok)

		ok, err = st.SetValidatorPQRegistration(selfRegistration(3, 4))
		require.NoError(t, err)
		require.Equal(t, true, ok)

		regs, err := st.ValidatorPQRegistrations()
		require.NoError(t, err)
		require.Equal(t, 2, len(regs))
		require.DeepEqual(t, selfRegistration(3, 4), regs[0])
		require.Equal(t, primitives.ValidatorIndex(7), regs[1].ValidatorIndex)
	})

	t.Run("only the first 40 bytes must be unique", func(t *testing.T) {
		st, err := util.NewBeaconStateHeze()
		require.NoError(t, err)

		ok, err := st.SetValidatorPQRegistration(selfRegistration(1, 1))
		require.NoError(t, err)
		require.Equal(t, true, ok)

		sameKey := selfRegistration(2, 1)
		sameKey.PqData[fieldparams.PQPubkeyLength-1] = 9
		ok, err = st.SetValidatorPQRegistration(sameKey)
		require.NoError(t, err)
		require.Equal(t, true, ok)

		sameKey = selfRegistration(3, 1)
		sameKey.PqData[fieldparams.PQPubkeyLength] = 9
		ok, err = st.SetValidatorPQRegistration(sameKey)
		require.NoError(t, err)
		require.Equal(t, false, ok)
	})

	t.Run("consolidations", func(t *testing.T) {
		st, err := util.NewBeaconStateHeze()
		require.NoError(t, err)

		// Target 1 has not registered.
		ok, err := st.SetValidatorPQRegistration(consolidation(2, 1))
		require.NoError(t, err)
		require.Equal(t, false, ok)

		ok, err = st.SetValidatorPQRegistration(selfRegistration(1, 1))
		require.NoError(t, err)
		require.Equal(t, true, ok)

		ok, err = st.SetValidatorPQRegistration(consolidation(2, 1))
		require.NoError(t, err)
		require.Equal(t, true, ok)

		// Target 2 is registered, but as a consolidation.
		ok, err = st.SetValidatorPQRegistration(consolidation(3, 2))
		require.NoError(t, err)
		require.Equal(t, false, ok)

		// Several consolidations share zero PQ data.
		ok, err = st.SetValidatorPQRegistration(consolidation(3, 1))
		require.NoError(t, err)
		require.Equal(t, true, ok)

		// A consolidation overwrites a self registration.
		ok, err = st.SetValidatorPQRegistration(selfRegistration(4, 4))
		require.NoError(t, err)
		require.Equal(t, true, ok)
		ok, err = st.SetValidatorPQRegistration(consolidation(4, 1))
		require.NoError(t, err)
		require.Equal(t, true, ok)

		regs, err := st.ValidatorPQRegistrations()
		require.NoError(t, err)
		require.Equal(t, 4, len(regs))
		require.DeepEqual(t, selfRegistration(1, 1), regs[0])
		require.DeepEqual(t, consolidation(2, 1), regs[1])
		require.DeepEqual(t, consolidation(3, 1), regs[2])
		require.DeepEqual(t, consolidation(4, 1), regs[3])
	})

	t.Run("invalid lengths", func(t *testing.T) {
		st, err := util.NewBeaconStateHeze()
		require.NoError(t, err)

		reg := selfRegistration(1, 1)
		reg.PqData = reg.PqData[1:]
		_, err = st.SetValidatorPQRegistration(reg)
		require.ErrorContains(t, "invalid validator pq data length", err)

		reg = selfRegistration(1, 1)
		reg.SweepThreshold = nil
		_, err = st.SetValidatorPQRegistration(reg)
		require.ErrorContains(t, "invalid sweep threshold length", err)

		_, err = st.SetValidatorPQRegistration(nil)
		require.ErrorContains(t, "nil validator pq registration", err)
	})
}

func TestSetBuilderPQRegistration(t *testing.T) {
	st, err := util.NewBeaconStateHeze()
	require.NoError(t, err)
	a, b := [48]byte{1}, [48]byte{2}

	ok, err := st.SetBuilderPQRegistration(a, [40]byte{9}, 1)
	require.NoError(t, err)
	require.Equal(t, true, ok)

	ok, err = st.SetBuilderPQRegistration(b, [40]byte{9}, 2)
	require.NoError(t, err)
	require.Equal(t, false, ok)

	ok, err = st.SetBuilderPQRegistration(a, [40]byte{9}, 1)
	require.NoError(t, err)
	require.Equal(t, false, ok)

	ok, err = st.SetBuilderPQRegistration(b, [40]byte{8}, 2)
	require.NoError(t, err)
	require.Equal(t, true, ok)

	ok, err = st.SetBuilderPQRegistration(a, [40]byte{7}, 1)
	require.NoError(t, err)
	require.Equal(t, true, ok)

	regs, err := st.BuilderPQRegistrations()
	require.NoError(t, err)
	require.Equal(t, 2, len(regs))
	require.DeepEqual(t, a[:], regs[0].BuilderPubkey)
	require.DeepEqual(t, []byte{7}, regs[0].PqData[:1])
	require.Equal(t, primitives.Slot(1), regs[0].Slot)
	require.DeepEqual(t, b[:], regs[1].BuilderPubkey)
	require.Equal(t, primitives.Slot(2), regs[1].Slot)
}

func TestRemovePQRegistration_MovesLastIntoGap(t *testing.T) {
	st, err := util.NewBeaconStateHeze()
	require.NoError(t, err)
	for i := byte(1); i <= 3; i++ {
		_, err := st.SetValidatorPQRegistration(selfRegistration(primitives.ValidatorIndex(i), i))
		require.NoError(t, err)
		_, err = st.SetBuilderPQRegistration([48]byte{i}, [40]byte{i}, primitives.Slot(i))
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
	_, err = st.SetValidatorPQRegistration(selfRegistration(1, 1))
	require.NoError(t, err)
	_, err = st.SetBuilderPQRegistration([48]byte{1}, [40]byte{1}, 1)
	require.NoError(t, err)
	before, err := st.HashTreeRoot(t.Context())
	require.NoError(t, err)

	cp := st.Copy()
	_, err = cp.SetValidatorPQRegistration(selfRegistration(2, 2))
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
		_, err := st.SetValidatorPQRegistration(selfRegistration(primitives.ValidatorIndex(i), i))
		require.NoError(t, err)
		_, err = st.SetBuilderPQRegistration([48]byte{i}, [40]byte{i}, primitives.Slot(i))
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
	_, err = st.SetValidatorPQRegistration(selfRegistration(0, 1))
	require.ErrorContains(t, "not supported", err)
	_, err = st.SetBuilderPQRegistration([48]byte{1}, [40]byte{1}, 1)
	require.ErrorContains(t, "not supported", err)
	require.ErrorContains(t, "not supported", st.RemoveValidatorPQRegistration(0))
	require.ErrorContains(t, "not supported", st.RemoveBuilderPQRegistration([48]byte{1}))
}
