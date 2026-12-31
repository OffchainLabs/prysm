package state_native_test

import (
	"encoding/json"
	"math/rand"
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	state_native "github.com/OffchainLabs/prysm/v7/beacon-chain/state/state-native"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
)

func validatorPQRegistration(idx primitives.ValidatorIndex, seed uint64) *ethpb.ValidatorPQRegistration {
	data := make([]byte, fieldparams.ValidatorPQDataLength)
	data[0], data[1], data[len(data)-1] = byte(seed), byte(seed>>8), byte(seed)
	return &ethpb.ValidatorPQRegistration{
		ValidatorIndex: idx,
		PqData:         data,
		TargetIndex:    idx,
		SweepThreshold: []byte{byte(seed), 0},
		Slot:           primitives.Slot(seed),
	}
}

func builderPQRegistration(b byte) *ethpb.BuilderPQRegistration {
	pubkey := make([]byte, fieldparams.BLSPubkeyLength)
	data := make([]byte, fieldparams.BuilderPQDataLength)
	pubkey[0], data[0] = b, b
	return &ethpb.BuilderPQRegistration{BuilderPubkey: pubkey, PqData: data, Slot: primitives.Slot(b)}
}

func requireContainerRoot(t *testing.T, st state.BeaconState) [32]byte {
	t.Helper()
	got, err := st.HashTreeRoot(t.Context())
	require.NoError(t, err)
	container, err := state_native.ContainerFrom[*ethpb.BeaconStateHeze](st.ToContainer())
	require.NoError(t, err)
	want, err := container.HashTreeRoot()
	require.NoError(t, err)
	require.Equal(t, want, got)
	return got
}

func TestValidatorPQRegistrations_AppendAndUpdate(t *testing.T) {
	st, err := util.NewBeaconStateHeze()
	require.NoError(t, err)
	regs, err := st.ValidatorPQRegistrations()
	require.NoError(t, err)
	require.Equal(t, 0, len(regs))
	empty := requireContainerRoot(t, st)

	first, second := validatorPQRegistration(3, 1), validatorPQRegistration(7, 2)
	require.NoError(t, st.AppendValidatorPQRegistration(first))
	require.NoError(t, st.AppendValidatorPQRegistration(second))
	appended := requireContainerRoot(t, st)
	require.NotEqual(t, empty, appended)

	replacement := validatorPQRegistration(3, 9)
	require.NoError(t, st.UpdateValidatorPQRegistrationAtIndex(0, replacement))
	require.NotEqual(t, appended, requireContainerRoot(t, st))

	regs, err = st.ValidatorPQRegistrations()
	require.NoError(t, err)
	require.Equal(t, 2, len(regs))
	require.Equal(t, replacement, regs[0])
	require.Equal(t, second, regs[1])

	regs[0] = first
	regs, err = st.ValidatorPQRegistrations()
	require.NoError(t, err)
	require.Equal(t, replacement, regs[0])

	require.ErrorContains(t, "out of bounds", st.UpdateValidatorPQRegistrationAtIndex(2, first))
	require.ErrorContains(t, "nil", st.UpdateValidatorPQRegistrationAtIndex(0, nil))
	require.ErrorContains(t, "nil", st.AppendValidatorPQRegistration(nil))
}

func TestValidatorPQRegistrations_SeqAndCount(t *testing.T) {
	st, err := util.NewBeaconStateHeze()
	require.NoError(t, err)
	for i := range 3 {
		require.NoError(t, st.AppendValidatorPQRegistration(validatorPQRegistration(primitives.ValidatorIndex(i), uint64(i+1))))
	}
	count, err := st.NumValidatorPQRegistrations()
	require.NoError(t, err)
	require.Equal(t, uint64(3), count)

	want, err := st.ValidatorPQRegistrations()
	require.NoError(t, err)
	var positions []uint64
	for i, reg := range st.ValidatorPQRegistrationsSeq() {
		positions = append(positions, i)
		require.Equal(t, true, want[i] == reg)
	}
	require.DeepEqual(t, []uint64{0, 1, 2}, positions)

	visited := 0
	for range st.ValidatorPQRegistrationsSeq() {
		visited++
		break
	}
	require.Equal(t, 1, visited)
	require.NoError(t, st.AppendValidatorPQRegistration(validatorPQRegistration(3, 4)))
}

func TestValidatorPQRegistrations_CopyIsIndependent(t *testing.T) {
	st, err := util.NewBeaconStateHeze()
	require.NoError(t, err)
	require.NoError(t, st.AppendValidatorPQRegistration(validatorPQRegistration(1, 1)))
	require.NoError(t, st.AppendValidatorPQRegistration(validatorPQRegistration(2, 2)))
	before := requireContainerRoot(t, st)

	updated := st.Copy()
	require.NoError(t, updated.UpdateValidatorPQRegistrationAtIndex(1, validatorPQRegistration(2, 9)))
	appended := st.Copy()
	require.NoError(t, appended.AppendValidatorPQRegistration(validatorPQRegistration(3, 3)))
	require.NoError(t, st.AppendValidatorPQRegistration(validatorPQRegistration(4, 4)))

	updatedRegs, err := updated.ValidatorPQRegistrations()
	require.NoError(t, err)
	require.Equal(t, 2, len(updatedRegs))
	require.Equal(t, primitives.Slot(9), updatedRegs[1].Slot)
	appendedRegs, err := appended.ValidatorPQRegistrations()
	require.NoError(t, err)
	require.Equal(t, 3, len(appendedRegs))
	require.Equal(t, primitives.ValidatorIndex(3), appendedRegs[2].ValidatorIndex)
	regs, err := st.ValidatorPQRegistrations()
	require.NoError(t, err)
	require.Equal(t, 3, len(regs))
	require.Equal(t, primitives.Slot(2), regs[1].Slot)
	require.Equal(t, primitives.ValidatorIndex(4), regs[2].ValidatorIndex)

	roots := map[[32]byte]bool{before: true}
	for _, s := range []state.BeaconState{st, updated, appended} {
		roots[requireContainerRoot(t, s)] = true
	}
	require.Equal(t, 4, len(roots))
}

func TestValidatorPQRegistrations_AppendOnCopyWhileOriginalUpdates(t *testing.T) {
	const count = 262144
	const pos = 3 * count / 4
	st, err := util.NewBeaconStateHeze(func(seed *ethpb.BeaconStateHeze) error {
		seed.ValidatorPqRegistrations = make([]*ethpb.ValidatorPQRegistration, count)
		for i := range seed.ValidatorPqRegistrations {
			seed.ValidatorPqRegistrations[i] = validatorPQRegistration(primitives.ValidatorIndex(i), 1)
		}
		return nil
	})
	require.NoError(t, err)
	_, err = st.HashTreeRoot(t.Context())
	require.NoError(t, err)

	for i := range 5 {
		cp := st.Copy()
		appended := make(chan error, 1)
		go func() {
			appended <- cp.AppendValidatorPQRegistration(validatorPQRegistration(count, 9))
		}()
		var appendErr error
		returned := false
		for !returned && st.FieldReferencesCount()["validatorPQRegistrations"] > 1 {
			select {
			case appendErr = <-appended:
				returned = true
			default:
			}
		}
		require.NoError(t, st.UpdateValidatorPQRegistrationAtIndex(pos, validatorPQRegistration(pos, uint64(i+2))))
		if !returned {
			appendErr = <-appended
		}
		require.NoError(t, appendErr)

		regs, err := cp.ValidatorPQRegistrations()
		require.NoError(t, err)
		require.Equal(t, count+1, len(regs))
		require.Equal(t, primitives.Slot(i+1), regs[pos].Slot)
		requireContainerRoot(t, cp)
		requireContainerRoot(t, st)
	}
}

func TestValidatorPQRegistrations_IncrementalRoot(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	st, err := util.NewBeaconStateHeze()
	require.NoError(t, err)
	states := []state.BeaconState{st}
	count := make(map[state.BeaconState]uint64)
	seed := uint64(0)
	for round := range 60 {
		s := states[rng.Intn(len(states))]
		if round%7 == 0 {
			cp := s.Copy()
			count[cp] = count[s]
			states = append(states, cp)
			s = cp
		}
		for range rng.Intn(40) {
			seed++
			if count[s] > 0 && rng.Intn(3) == 0 {
				idx := uint64(rng.Int63n(int64(count[s])))
				require.NoError(t, s.UpdateValidatorPQRegistrationAtIndex(idx, validatorPQRegistration(primitives.ValidatorIndex(idx), seed)))
				continue
			}
			require.NoError(t, s.AppendValidatorPQRegistration(validatorPQRegistration(primitives.ValidatorIndex(count[s]), seed)))
			count[s]++
		}
		if rng.Intn(2) == 0 {
			requireContainerRoot(t, s)
		}
	}
	for _, s := range states {
		regs, err := s.ValidatorPQRegistrations()
		require.NoError(t, err)
		require.Equal(t, count[s], uint64(len(regs)))
		requireContainerRoot(t, s)
	}
}

func TestBuilderPQRegistrations_SetAndGet(t *testing.T) {
	st, err := util.NewBeaconStateHeze()
	require.NoError(t, err)
	regs, err := st.BuilderPQRegistrations()
	require.NoError(t, err)
	require.Equal(t, 0, len(regs))
	empty := requireContainerRoot(t, st)

	first, second := builderPQRegistration(1), builderPQRegistration(2)
	require.NoError(t, st.SetBuilderPQRegistrations([]*ethpb.BuilderPQRegistration{first, second}))
	set := requireContainerRoot(t, st)
	require.NotEqual(t, empty, set)

	cp := st.Copy()
	regs, err = cp.BuilderPQRegistrations()
	require.NoError(t, err)
	regs[0] = builderPQRegistration(9)
	require.NoError(t, cp.SetBuilderPQRegistrations(regs))
	require.NotEqual(t, set, requireContainerRoot(t, cp))

	regs, err = st.BuilderPQRegistrations()
	require.NoError(t, err)
	require.Equal(t, 2, len(regs))
	require.Equal(t, first, regs[0])
	require.Equal(t, second, regs[1])
	require.Equal(t, set, requireContainerRoot(t, st))
}

func TestPQRegistrations_MarshalJSON(t *testing.T) {
	st, err := util.NewBeaconStateHeze()
	require.NoError(t, err)
	require.NoError(t, st.AppendValidatorPQRegistration(validatorPQRegistration(3, 7)))
	require.NoError(t, st.SetBuilderPQRegistrations([]*ethpb.BuilderPQRegistration{builderPQRegistration(9)}))

	native, ok := st.(*state_native.BeaconState)
	require.Equal(t, true, ok)
	encoded, err := native.MarshalJSON()
	require.NoError(t, err)
	var decoded struct {
		Validators []*ethpb.ValidatorPQRegistration `json:"validator_pq_registrations"`
		Builders   []*ethpb.BuilderPQRegistration   `json:"builder_pq_registrations"`
	}
	require.NoError(t, json.Unmarshal(encoded, &decoded))
	require.Equal(t, 1, len(decoded.Validators))
	require.Equal(t, primitives.ValidatorIndex(3), decoded.Validators[0].ValidatorIndex)
	require.Equal(t, 1, len(decoded.Builders))
	require.DeepEqual(t, builderPQRegistration(9).BuilderPubkey, decoded.Builders[0].BuilderPubkey)
}

func TestPQRegistrations_SettersRejectMalformedEntries(t *testing.T) {
	st, err := util.NewBeaconStateHeze()
	require.NoError(t, err)

	short := validatorPQRegistration(1, 1)
	short.PqData = short.PqData[:len(short.PqData)-1]
	require.ErrorContains(t, "validator pq data has 79 bytes", st.AppendValidatorPQRegistration(short))
	require.ErrorContains(t, "nil validator pq registration", st.AppendValidatorPQRegistration(nil))
	require.NoError(t, st.AppendValidatorPQRegistration(validatorPQRegistration(1, 1)))
	noThreshold := validatorPQRegistration(1, 2)
	noThreshold.SweepThreshold = nil
	require.ErrorContains(t, "sweep threshold has 0 bytes", st.UpdateValidatorPQRegistrationAtIndex(0, noThreshold))

	shortPubkey := builderPQRegistration(1)
	shortPubkey.BuilderPubkey = shortPubkey.BuilderPubkey[:47]
	require.ErrorContains(t, "builder pubkey at position 0 has 47 bytes", st.SetBuilderPQRegistrations([]*ethpb.BuilderPQRegistration{shortPubkey}))
	noData := builderPQRegistration(1)
	noData.PqData = nil
	require.ErrorContains(t, "builder pq data at position 1 has 0 bytes", st.SetBuilderPQRegistrations([]*ethpb.BuilderPQRegistration{builderPQRegistration(2), noData}))
	require.ErrorContains(t, "nil builder pq registration at position 0", st.SetBuilderPQRegistrations([]*ethpb.BuilderPQRegistration{nil}))

	validators, err := st.ValidatorPQRegistrations()
	require.NoError(t, err)
	require.Equal(t, 1, len(validators))
	builders, err := st.BuilderPQRegistrations()
	require.NoError(t, err)
	require.Equal(t, 0, len(builders))
}

func TestPQRegistrations_NotSupportedBeforeHeze(t *testing.T) {
	st, err := util.NewBeaconStateGloas()
	require.NoError(t, err)
	_, err = st.ValidatorPQRegistrations()
	require.ErrorContains(t, "not supported", err)
	_, err = st.BuilderPQRegistrations()
	require.ErrorContains(t, "not supported", err)
	_, err = st.NumValidatorPQRegistrations()
	require.ErrorContains(t, "not supported", err)
	for range st.ValidatorPQRegistrationsSeq() {
		t.Fatal("a state before Heze has no registrations to iterate")
	}
	require.ErrorContains(t, "not supported", st.AppendValidatorPQRegistration(validatorPQRegistration(1, 1)))
	require.ErrorContains(t, "not supported", st.UpdateValidatorPQRegistrationAtIndex(0, validatorPQRegistration(1, 1)))
	require.ErrorContains(t, "not supported", st.SetBuilderPQRegistrations(nil))
}
