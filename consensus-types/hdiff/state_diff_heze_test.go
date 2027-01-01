package hdiff

import (
	"bytes"
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/heze"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

func testValidatorPQRegistration(idx primitives.ValidatorIndex, b byte) *ethpb.ValidatorPQRegistration {
	data := make([]byte, fieldparams.ValidatorPQDataLength)
	data[0], data[len(data)-1] = b, b
	return &ethpb.ValidatorPQRegistration{
		ValidatorIndex: idx,
		PqData:         data,
		TargetIndex:    idx,
		SweepThreshold: []byte{b, 0},
		Slot:           primitives.Slot(b),
	}
}

func testBuilderPQRegistration(b byte) *ethpb.BuilderPQRegistration {
	pubkey := make([]byte, fieldparams.BLSPubkeyLength)
	data := make([]byte, fieldparams.BuilderPQDataLength)
	pubkey[0], data[len(data)-1] = b, b
	return &ethpb.BuilderPQRegistration{BuilderPubkey: pubkey, PqData: data, Slot: primitives.Slot(b)}
}

func withPQRegistrations(t *testing.T, st state.BeaconState, validators, builders int) state.BeaconState {
	t.Helper()
	st = st.Copy()
	for i := range validators {
		require.NoError(t, st.AppendValidatorPQRegistration(testValidatorPQRegistration(primitives.ValidatorIndex(i), byte(i+1))))
	}
	bs := make([]*ethpb.BuilderPQRegistration, builders)
	for i := range bs {
		bs[i] = testBuilderPQRegistration(byte(i + 1))
	}
	require.NoError(t, st.SetBuilderPQRegistrations(bs))
	return st
}

func TestHezeDiff(t *testing.T) {
	gloasSource, err := gloasState(t, 64)
	require.NoError(t, err)
	hezeSource, err := heze.UpgradeToHeze(gloasSource.Copy())
	require.NoError(t, err)
	require.Equal(t, version.Heze, hezeSource.Version())

	t.Run("round trip", func(t *testing.T) {
		target := hezeSource.Copy()
		require.NoError(t, target.SetSlot(hezeSource.Slot()+1))
		require.NoError(t, target.SetNextWithdrawalBuilderIndex(42))

		hdiffBytes, err := Diff(hezeSource, target)
		require.NoError(t, err)
		result, err := ApplyDiff(t.Context(), hezeSource.Copy(), hdiffBytes)
		require.NoError(t, err)
		requireEqualState(t, target, result)
	})

	t.Run("cross fork from Gloas", func(t *testing.T) {
		hdiffBytes, err := Diff(gloasSource, hezeSource)
		require.NoError(t, err)
		result, err := ApplyDiff(t.Context(), gloasSource.Copy(), hdiffBytes)
		require.NoError(t, err)
		require.Equal(t, version.Heze, result.Version())
		requireEqualState(t, hezeSource, result)
	})

	t.Run("cross fork from a Gloas base before the end of the eth1 bridge", func(t *testing.T) {
		base, err := gloasState(t, 64)
		require.NoError(t, err)
		start, err := base.DepositRequestsStartIndex()
		require.NoError(t, err)
		require.NotEqual(t, base.Eth1DepositIndex(), start)

		hdiffBytes, err := Diff(base, hezeSource)
		require.NoError(t, err)
		result, err := ApplyDiff(t.Context(), base.Copy(), hdiffBytes)
		require.NoError(t, err)
		requireEqualState(t, hezeSource, result)
	})

	t.Run("cross fork from Gloas to a state with registrations", func(t *testing.T) {
		target := withPQRegistrations(t, hezeSource, 3, 2)
		hdiffBytes, err := Diff(gloasSource, target)
		require.NoError(t, err)
		result, err := ApplyDiff(t.Context(), gloasSource.Copy(), hdiffBytes)
		require.NoError(t, err)
		requireEqualState(t, target, result)
	})

	t.Run("appended and replaced registrations", func(t *testing.T) {
		source := withPQRegistrations(t, hezeSource, 4, 3)
		target := source.Copy()
		require.NoError(t, target.UpdateValidatorPQRegistrationAtIndex(1, testValidatorPQRegistration(1, 200)))
		require.NoError(t, target.AppendValidatorPQRegistration(testValidatorPQRegistration(9, 201)))
		require.NoError(t, target.AppendValidatorPQRegistration(testValidatorPQRegistration(10, 202)))
		builders, err := target.BuilderPQRegistrations()
		require.NoError(t, err)
		builders[2] = testBuilderPQRegistration(210)
		builders = append(builders, testBuilderPQRegistration(211))
		require.NoError(t, target.SetBuilderPQRegistrations(builders))

		hdiffBytes, err := Diff(source, target)
		require.NoError(t, err)
		result, err := ApplyDiff(t.Context(), source.Copy(), hdiffBytes)
		require.NoError(t, err)
		requireEqualState(t, target, result)
	})

	t.Run("a diff beyond the end of the registry is rejected", func(t *testing.T) {
		source := withPQRegistrations(t, hezeSource, 1, 1)
		hdiffBytes, err := Diff(source, withPQRegistrations(t, hezeSource, 3, 1))
		require.NoError(t, err)
		_, err = ApplyDiff(t.Context(), hezeSource.Copy(), hdiffBytes)
		require.ErrorContains(t, "beyond", err)
		hdiffBytes, err = Diff(source, withPQRegistrations(t, hezeSource, 1, 3))
		require.NoError(t, err)
		_, err = ApplyDiff(t.Context(), hezeSource.Copy(), hdiffBytes)
		require.ErrorContains(t, "beyond", err)
	})

	t.Run("a shrunk registry is rejected", func(t *testing.T) {
		source := withPQRegistrations(t, hezeSource, 2, 2)
		_, err := Diff(source, withPQRegistrations(t, hezeSource, 1, 2))
		require.ErrorContains(t, "validator pq registrations", err)
		_, err = Diff(source, withPQRegistrations(t, hezeSource, 2, 1))
		require.ErrorContains(t, "builder pq registrations", err)
	})
}

func TestPQRegistrationsEqual_CoversEveryField(t *testing.T) {
	check := func(t *testing.T, msg proto.Message, equal func(a, b proto.Message) bool) {
		require.Equal(t, true, equal(msg, proto.Clone(msg)))
		fields := msg.ProtoReflect().Descriptor().Fields()
		for i := range fields.Len() {
			field := fields.Get(i)
			changed := proto.Clone(msg)
			value := changed.ProtoReflect().Get(field)
			switch field.Kind() {
			case protoreflect.Uint64Kind:
				value = protoreflect.ValueOfUint64(value.Uint() + 1)
			case protoreflect.BytesKind:
				b := bytes.Clone(value.Bytes())
				b[len(b)-1]++
				value = protoreflect.ValueOfBytes(b)
			default:
				t.Fatalf("field %s has kind %s, which this test does not change", field.Name(), field.Kind())
			}
			changed.ProtoReflect().Set(field, value)
			require.Equal(t, false, proto.Equal(msg, changed))
			require.Equal(t, false, equal(msg, changed), "field %s is not compared", field.Name())
		}
	}
	check(t, testValidatorPQRegistration(3, 7), func(a, b proto.Message) bool {
		return validatorPQRegistrationsEqual(a.(*ethpb.ValidatorPQRegistration), b.(*ethpb.ValidatorPQRegistration))
	})
	check(t, &ethpb.BuilderPQRegistration{
		BuilderPubkey: bytes.Repeat([]byte{1}, fieldparams.BLSPubkeyLength),
		PqData:        bytes.Repeat([]byte{2}, fieldparams.BuilderPQDataLength),
		Slot:          9,
	}, func(a, b proto.Message) bool {
		return builderPQRegistrationsEqual(a.(*ethpb.BuilderPQRegistration), b.(*ethpb.BuilderPQRegistration))
	})
	require.Equal(t, true, validatorPQRegistrationsEqual(nil, nil))
	require.Equal(t, false, validatorPQRegistrationsEqual(nil, testValidatorPQRegistration(3, 7)))
	require.Equal(t, false, builderPQRegistrationsEqual(&ethpb.BuilderPQRegistration{}, nil))
}

func TestDiffIndexed(t *testing.T) {
	source := []*ethpb.ValidatorPQRegistration{
		testValidatorPQRegistration(0, 1),
		testValidatorPQRegistration(1, 2),
		testValidatorPQRegistration(2, 3),
	}
	replaced := testValidatorPQRegistration(1, 9)
	appended := testValidatorPQRegistration(5, 10)
	target := []*ethpb.ValidatorPQRegistration{source[0], replaced, testValidatorPQRegistration(2, 3), appended}

	diffs, err := diffIndexed(source, target, validatorPQRegistrationsEqual)
	require.NoError(t, err)
	require.Equal(t, 2, len(diffs))
	require.Equal(t, uint32(1), diffs[0].index)
	require.Equal(t, replaced, diffs[0].item)
	require.Equal(t, uint32(3), diffs[1].index)
	require.Equal(t, appended, diffs[1].item)

	serialized, err := appendIndexed(nil, diffs)
	require.NoError(t, err)
	require.Equal(t, 8+2*(4+validatorPQRegistrationSize), len(serialized))
	read, err := readIndexed(&serialized, validatorPQRegistrationSize, func() *ethpb.ValidatorPQRegistration { return &ethpb.ValidatorPQRegistration{} })
	require.NoError(t, err)
	require.Equal(t, 0, len(serialized))

	require.Equal(t, len(diffs), len(read))
	for i := range diffs {
		require.Equal(t, diffs[i].index, read[i].index)
		require.DeepSSZEqual(t, diffs[i].item, read[i].item)
	}

	truncated, err := appendIndexed(nil, diffs)
	require.NoError(t, err)
	truncated = truncated[:len(truncated)-1]
	_, err = readIndexed(&truncated, validatorPQRegistrationSize, func() *ethpb.ValidatorPQRegistration { return &ethpb.ValidatorPQRegistration{} })
	require.ErrorIs(t, err, errDataSmall)
}
