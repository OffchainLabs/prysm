package state_native_test

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	statenative "github.com/OffchainLabs/prysm/v7/beacon-chain/state/state-native"
	testtmpl "github.com/OffchainLabs/prysm/v7/beacon-chain/state/testing"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/crypto/bls"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/assert"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
	"github.com/ethereum/go-ethereum/common/hexutil"
)

func TestBeaconState_ValidatorAtIndexReadOnly_HandlesNilSlice_Phase0(t *testing.T) {
	testtmpl.VerifyBeaconStateValidatorAtIndexReadOnlyHandlesNilSlice(t, func() (state.BeaconState, error) {
		return statenative.NewUnsafe(&ethpb.BeaconState{
			Validators: nil,
		})
	})
}

func TestBeaconState_ValidatorAtIndexReadOnly_HandlesNilSlice_Altair(t *testing.T) {
	testtmpl.VerifyBeaconStateValidatorAtIndexReadOnlyHandlesNilSlice(t, func() (state.BeaconState, error) {
		return statenative.NewUnsafe(&ethpb.BeaconStateAltair{
			Validators: nil,
		})
	})
}

func TestBeaconState_ValidatorAtIndexReadOnly_HandlesNilSlice_Bellatrix(t *testing.T) {
	testtmpl.VerifyBeaconStateValidatorAtIndexReadOnlyHandlesNilSlice(t, func() (state.BeaconState, error) {
		return statenative.NewUnsafe(&ethpb.BeaconStateBellatrix{
			Validators: nil,
		})
	})
}

func TestBeaconState_ValidatorAtIndexReadOnly_HandlesNilSlice_Capella(t *testing.T) {
	testtmpl.VerifyBeaconStateValidatorAtIndexReadOnlyHandlesNilSlice(t, func() (state.BeaconState, error) {
		return statenative.NewUnsafe(&ethpb.BeaconStateCapella{
			Validators: nil,
		})
	})
}

func TestBeaconState_ValidatorAtIndexReadOnly_HandlesNilSlice_Deneb(t *testing.T) {
	testtmpl.VerifyBeaconStateValidatorAtIndexReadOnlyHandlesNilSlice(t, func() (state.BeaconState, error) {
		return statenative.NewUnsafe(&ethpb.BeaconStateDeneb{
			Validators: nil,
		})
	})
}

func TestValidatorIndexes(t *testing.T) {
	dState, _ := util.DeterministicGenesisState(t, 10)
	byteValue := dState.PubkeyAtIndex(1)
	t.Run("ValidatorIndexByPubkey", func(t *testing.T) {
		require.Equal(t, hexutil.Encode(byteValue[:]), "0xb89bebc699769726a318c8e9971bd3171297c61aea4a6578a7a4f94b547dcba5bac16a89108b6b6a1fe3695d1a874a0b")
	})
	t.Run("ValidatorAtIndexReadOnly", func(t *testing.T) {
		readOnlyState, err := dState.ValidatorAtIndexReadOnly(1)
		require.NoError(t, err)
		readOnlyBytes := readOnlyState.PublicKey()
		require.NotEmpty(t, readOnlyBytes)
		require.Equal(t, hexutil.Encode(readOnlyBytes[:]), hexutil.Encode(byteValue[:]))
	})
}

func TestValidatorIndexByPubkey_SharedByCopies(t *testing.T) {
	const count = 10

	// requireIndex checks that the public key is found at the wanted index.
	requireIndex := func(t *testing.T, st state.BeaconState, pubkey [48]byte, want primitives.ValidatorIndex) {
		t.Helper()
		got, ok := st.ValidatorIndexByPubkey(pubkey)
		require.Equal(t, true, ok)
		require.Equal(t, want, got)
	}

	appended := [48]byte{0xaa}
	for _, tt := range []struct {
		name        string
		buildBefore bool // look a public key up before appending
		buildFrom   func(ancestor, child state.BeaconState) state.BeaconState
	}{
		{name: "built before the append", buildBefore: true},
		{name: "built after the append by the ancestor", buildFrom: func(ancestor, _ state.BeaconState) state.BeaconState { return ancestor }},
		{name: "built after the append by the child", buildFrom: func(_, child state.BeaconState) state.BeaconState { return child }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ancestor, _ := util.DeterministicGenesisState(t, count)
			container, err := statenative.ContainerFrom[*ethpb.BeaconState](ancestor.ToContainer())
			require.NoError(t, err)
			ancestor, err = statenative.New(container) // The map of a new state is not built.
			require.NoError(t, err)

			child := ancestor.Copy()
			if tt.buildBefore {
				requireIndex(t, ancestor, ancestor.PubkeyAtIndex(0), 0)
			}
			require.NoError(t, child.AppendValidator(&ethpb.Validator{PublicKey: appended[:], WithdrawalCredentials: make([]byte, 32)}))
			if tt.buildFrom != nil {
				builder := tt.buildFrom(ancestor, child)
				requireIndex(t, builder, builder.PubkeyAtIndex(0), 0)
			}

			for i := range primitives.ValidatorIndex(count) {
				requireIndex(t, ancestor, ancestor.PubkeyAtIndex(i), i)
				requireIndex(t, child, child.PubkeyAtIndex(i), i)
			}
			requireIndex(t, child, appended, count)
			_, ok := ancestor.ValidatorIndexByPubkey(appended)
			require.Equal(t, false, ok)
		})
	}

	t.Run("replaced registry", func(t *testing.T) {
		st, _ := util.DeterministicGenesisState(t, count)
		old := st.PubkeyAtIndex(0)
		requireIndex(t, st, old, 0)
		require.NoError(t, st.SetValidators([]*ethpb.Validator{{PublicKey: appended[:], WithdrawalCredentials: make([]byte, 32)}}))
		requireIndex(t, st, appended, 0)
		_, ok := st.ValidatorIndexByPubkey(old)
		require.Equal(t, false, ok)
	})
}

func TestEffectiveBalanceAtIndex(t *testing.T) {
	dState, _ := util.DeterministicGenesisState(t, 10)
	for i := range uint64(10) {
		want, err := dState.ValidatorAtIndexReadOnly(primitives.ValidatorIndex(i))
		require.NoError(t, err)
		got, err := dState.EffectiveBalanceAtIndex(primitives.ValidatorIndex(i))
		require.NoError(t, err)
		require.Equal(t, want.EffectiveBalance(), got)
	}

	_, err := dState.EffectiveBalanceAtIndex(primitives.ValidatorIndex(10))
	require.NotNil(t, err)
}

func TestPendingBalanceToWithdraw(t *testing.T) {
	container := &ethpb.BeaconStateElectra{
		PendingPartialWithdrawals: []*ethpb.PendingPartialWithdrawal{
			{
				Amount: 100,
			},
			{
				Amount: 200,
			},
			{
				Amount: 300,
			},
		},
	}
	state, err := statenative.NewUnsafe(container)
	require.NoError(t, err)

	ab, err := state.PendingBalanceToWithdraw(0)
	require.NoError(t, err)
	require.Equal(t, uint64(600), ab)
}

func TestAggregateKeyFromIndices(t *testing.T) {
	dState, _ := util.DeterministicGenesisState(t, 10)
	pKey1 := dState.PubkeyAtIndex(3)
	pKey2 := dState.PubkeyAtIndex(7)
	pKey3 := dState.PubkeyAtIndex(9)

	aggKey, err := bls.AggregatePublicKeys([][]byte{pKey1[:], pKey2[:], pKey3[:]})
	require.NoError(t, err)

	retKey, err := dState.AggregateKeyFromIndices([]uint64{3, 7, 9})
	require.NoError(t, err)

	assert.Equal(t, true, aggKey.Equals(retKey), "unequal aggregated keys")
}

func TestHasPendingBalanceToWithdraw(t *testing.T) {
	container := &ethpb.BeaconStateElectra{
		PendingPartialWithdrawals: []*ethpb.PendingPartialWithdrawal{
			{
				Amount: 100,
				Index:  1,
			},
			{
				Amount: 200,
				Index:  2,
			},
			{
				Amount: 300,
				Index:  3,
			},
			{
				Amount: 0,
				Index:  4,
			},
		},
	}
	state, err := statenative.NewUnsafe(container)
	require.NoError(t, err)

	ok, err := state.HasPendingBalanceToWithdraw(1)
	require.NoError(t, err)
	require.Equal(t, true, ok)

	ok, err = state.HasPendingBalanceToWithdraw(5)
	require.NoError(t, err)
	require.Equal(t, false, ok)

	// Handle 0 amount case.
	ok, err = state.HasPendingBalanceToWithdraw(4)
	require.NoError(t, err)
	require.Equal(t, false, ok)
}

// BenchmarkValidatorsReadOnlySeq measures the per-validator cost of iterating the
// registry through the ReadOnlyValidator wrapper.
func BenchmarkValidatorsReadOnlySeq(b *testing.B) {
	const n = 2_300_000 // ~ number of validators on mainnet at the time of writing

	vals := make([]*ethpb.Validator, n)
	for i := range vals {
		pk := make([]byte, 48)
		wc := make([]byte, 32)
		pk[0] = byte(i)
		vals[i] = &ethpb.Validator{
			PublicKey:             pk,
			WithdrawalCredentials: wc,
			EffectiveBalance:      32_000_000_000,
			ExitEpoch:             100,
			ActivationEpoch:       1,
		}
	}
	st, err := statenative.NewUnsafe(&ethpb.BeaconStateDeneb{Validators: vals})
	require.NoError(b, err)

	b.ReportAllocs()
	for b.Loop() {
		for _, v := range st.ValidatorsReadOnlySeq() {
			_ = v.EffectiveBalance()
		}
	}
}

// BenchmarkValidatorsReadOnly measures the cost of building the full slice of read-only
// validator wrappers returned by ValidatorsReadOnly.
func BenchmarkValidatorsReadOnly(b *testing.B) {
	const n = 2_300_000 // ~ number of validators on mainnet at the time of writing

	vals := make([]*ethpb.Validator, n)
	for i := range vals {
		pk := make([]byte, 48)
		wc := make([]byte, 32)
		pk[0] = byte(i)
		vals[i] = &ethpb.Validator{
			PublicKey:             pk,
			WithdrawalCredentials: wc,
			EffectiveBalance:      32_000_000_000,
			ExitEpoch:             100,
			ActivationEpoch:       1,
		}
	}
	st, err := statenative.NewUnsafe(&ethpb.BeaconStateDeneb{Validators: vals})
	require.NoError(b, err)

	b.ReportAllocs()
	for b.Loop() {
		ros := st.ValidatorsReadOnly()
		require.Equal(b, n, len(ros))
	}
}

// BenchmarkAggregateKeyFromIndices measures the cost of aggregating validator public
// keys.
func BenchmarkAggregateKeyFromIndices(b *testing.B) {
	n := params.BeaconConfig().MaxValidatorsPerCommittee

	st, _ := util.DeterministicGenesisState(b, n)
	idxs := make([]uint64, n)
	for i := range idxs {
		idxs[i] = uint64(i)
	}

	b.ReportAllocs()
	for b.Loop() {
		_, err := st.AggregateKeyFromIndices(idxs)
		require.NoError(b, err)
	}
}
