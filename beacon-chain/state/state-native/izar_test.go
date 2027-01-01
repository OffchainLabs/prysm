package state_native_test

import (
	"context"
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state/stateutil"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
)

func izarStateWithRegistry(t *testing.T) state.BeaconState {
	st, err := util.NewBeaconStateIzar(func(s *ethpb.BeaconStateIzar) error {
		s.Validators = []*ethpb.ValidatorIzar{{
			Version:             []byte{stateutil.IzarValidatorVersion},
			PublicKey:           bytesutil.PadTo([]byte{1}, fieldparams.XMSSPubkeyLength),
			VrfRoot:             bytesutil.PadTo([]byte{2}, fieldparams.VRFNodeLength),
			ExecutionAddress:    bytesutil.PadTo([]byte{3}, fieldparams.FeeRecipientLength),
			MaxEffectiveBalance: 64_000_000_000,
			EffectiveBalance:    32_000_000_000,
			ExitEpoch:           params.BeaconConfig().FarFutureEpoch,
			WithdrawableEpoch:   params.BeaconConfig().FarFutureEpoch,
		}}
		s.Balances = []uint64{32_000_000_000}
		s.InactivityScores = []uint64{0}
		s.PreviousEpochParticipation = []byte{0}
		s.CurrentEpochParticipation = []byte{0}
		s.Builders = []*ethpb.BuilderIzar{{
			Pubkey:            bytesutil.PadTo([]byte{4}, fieldparams.XMSSPubkeyLength),
			Version:           []byte{0},
			ExecutionAddress:  bytesutil.PadTo([]byte{5}, fieldparams.FeeRecipientLength),
			Balance:           7,
			WithdrawableEpoch: params.BeaconConfig().FarFutureEpoch,
		}}
		s.CoreEntryBalance = 9
		return nil
	})
	require.NoError(t, err)
	return st
}

func requireRootMatchesContainer(t *testing.T, st state.BeaconState) {
	container, ok := st.ToContainer().(*ethpb.BeaconStateIzar)
	require.Equal(t, true, ok)
	want, err := container.HashTreeRoot()
	require.NoError(t, err)
	got, err := st.HashTreeRoot(context.Background())
	require.NoError(t, err)
	require.Equal(t, want, got)
}

func TestIzarState_RootMatchesContainerAfterWrites(t *testing.T) {
	st := izarStateWithRegistry(t)
	requireRootMatchesContainer(t, st)

	require.NoError(t, st.SetAttestingSet(&ethpb.AttestingSet{Epoch: 4, Core: []primitives.ValidatorIndex{0}, Orbit: []primitives.ValidatorIndex{0}, OrbitCandidateCount: 1}))
	requireRootMatchesContainer(t, st)

	require.NoError(t, st.SetCoreEntryBalance(11))
	requireRootMatchesContainer(t, st)

	require.NoError(t, st.AppendPendingValidatorDeposit(&ethpb.PendingValidatorDeposit{
		Pubkey:           bytesutil.PadTo([]byte{6}, fieldparams.XMSSPubkeyLength),
		VrfRoot:          bytesutil.PadTo([]byte{7}, fieldparams.VRFNodeLength),
		ExecutionAddress: bytesutil.PadTo([]byte{8}, fieldparams.FeeRecipientLength),
		Amount:           1,
	}))
	requireRootMatchesContainer(t, st)

	require.NoError(t, st.AppendValidatorIzar(&ethpb.ValidatorIzar{
		Version:             []byte{stateutil.IzarValidatorVersion},
		PublicKey:           bytesutil.PadTo([]byte{9}, fieldparams.XMSSPubkeyLength),
		VrfRoot:             bytesutil.PadTo([]byte{11}, fieldparams.VRFNodeLength),
		ExecutionAddress:    bytesutil.PadTo([]byte{10}, fieldparams.FeeRecipientLength),
		MaxEffectiveBalance: 32_000_000_000,
		ExitEpoch:           params.BeaconConfig().FarFutureEpoch,
		WithdrawableEpoch:   params.BeaconConfig().FarFutureEpoch,
	}))
	require.NoError(t, st.AppendBalance(0))
	require.NoError(t, st.AppendInactivityScore(0))
	require.NoError(t, st.AppendPreviousParticipationBits(0))
	require.NoError(t, st.AppendCurrentParticipationBits(0))
	requireRootMatchesContainer(t, st)

	index, ok := st.ValidatorIndexByPubkey(stateutil.PadXMSSPubkey(bytesutil.PadTo([]byte{9}, fieldparams.XMSSPubkeyLength)))
	require.Equal(t, true, ok)
	require.Equal(t, primitives.ValidatorIndex(1), index)

	require.NoError(t, st.ApplyToEveryValidator(func(_ int, val state.ReadOnlyValidator) (*ethpb.Validator, error) {
		updated := val.Copy()
		updated.Slashed = true
		return updated, nil
	}))
	requireRootMatchesContainer(t, st)
}

func TestIzarState_ValidatorKeepsIzarFields(t *testing.T) {
	st := izarStateWithRegistry(t)

	val, err := st.ValidatorAtIndex(0)
	require.NoError(t, err)
	val.EffectiveBalance = 31_000_000_000
	val.PublicKey = make([]byte, fieldparams.BLSPubkeyLength)
	val.WithdrawalCredentials = make([]byte, 32)
	require.NoError(t, st.UpdateValidatorAtIndex(0, val))

	vrfRoot, err := st.VrfRootAtIndex(0)
	require.NoError(t, err)
	require.Equal(t, [fieldparams.VRFNodeLength]byte{2}, vrfRoot)
	ro, err := st.ValidatorAtIndexReadOnly(0)
	require.NoError(t, err)
	require.Equal(t, uint64(64_000_000_000), ro.MaxEffectiveBalance())
	require.Equal(t, uint64(31_000_000_000), ro.EffectiveBalance())

	container, ok := st.ToContainer().(*ethpb.BeaconStateIzar)
	require.Equal(t, true, ok)
	require.DeepEqual(t, []byte{stateutil.IzarValidatorVersion}, container.Validators[0].Version)
	require.DeepEqual(t, bytesutil.PadTo([]byte{1}, fieldparams.XMSSPubkeyLength), container.Validators[0].PublicKey)
	require.DeepEqual(t, bytesutil.PadTo([]byte{3}, fieldparams.FeeRecipientLength), container.Validators[0].ExecutionAddress)
	require.DeepEqual(t, bytesutil.PadTo([]byte{4}, fieldparams.XMSSPubkeyLength), container.Builders[0].Pubkey)
	requireRootMatchesContainer(t, st)
}

func TestIzarState_ValidatorReadsInPreIzarShape(t *testing.T) {
	st := izarStateWithRegistry(t)
	pubkey := stateutil.PadXMSSPubkey(bytesutil.PadTo([]byte{1}, fieldparams.XMSSPubkeyLength))
	creds := stateutil.ExecutionAddressCredentials(bytesutil.PadTo([]byte{3}, fieldparams.FeeRecipientLength))

	require.Equal(t, 1, st.NumValidators())
	require.Equal(t, pubkey, st.PubkeyAtIndex(0))
	keys, err := st.PublicKeys()
	require.NoError(t, err)
	require.DeepEqual(t, [][fieldparams.BLSPubkeyLength]byte{pubkey}, keys)
	index, ok := st.ValidatorIndexByPubkey(pubkey)
	require.Equal(t, true, ok)
	require.Equal(t, primitives.ValidatorIndex(0), index)

	balance, err := st.EffectiveBalanceAtIndex(0)
	require.NoError(t, err)
	require.Equal(t, uint64(32_000_000_000), balance)
	sum, err := st.EffectiveBalanceSum([]primitives.ValidatorIndex{0, 0})
	require.NoError(t, err)
	require.Equal(t, uint64(64_000_000_000), sum)

	vals := st.Validators()
	require.Equal(t, 1, len(vals))
	require.DeepEqual(t, pubkey[:], vals[0].PublicKey)
	require.DeepEqual(t, creds[:], vals[0].WithdrawalCredentials)

	readOnly := st.ValidatorsReadOnly()
	require.Equal(t, 1, len(readOnly))
	require.Equal(t, pubkey, readOnly[0].PublicKey())
	require.DeepEqual(t, creds[:], readOnly[0].GetWithdrawalCredentials())
	require.Equal(t, true, readOnly[0].HasExecutionWithdrawalCredentials())
	require.Equal(t, false, readOnly[0].HasCompoundingWithdrawalCredentials())

	seen := 0
	for i, val := range st.ValidatorsReadOnlySeq() {
		require.Equal(t, primitives.ValidatorIndex(0), i)
		require.Equal(t, uint64(64_000_000_000), val.MaxEffectiveBalance())
		seen++
	}
	require.Equal(t, 1, seen)
}

func TestIzarState_RemovedFieldWritesUnsupported(t *testing.T) {
	st := izarStateWithRegistry(t)

	require.ErrorContains(t, "is not supported", st.SetCurrentSyncCommittee(&ethpb.SyncCommittee{}))
	require.ErrorContains(t, "is not supported", st.SetNextSyncCommittee(&ethpb.SyncCommittee{}))
	require.ErrorContains(t, "is not supported", st.AppendPendingDeposit(&ethpb.PendingDeposit{}))
	require.ErrorContains(t, "is not supported", st.SetPendingDeposits(nil))
	require.ErrorContains(t, "is not supported", st.AppendValidatorPQRegistration(&ethpb.ValidatorPQRegistration{}))
	require.ErrorContains(t, "is not supported", st.UpdateValidatorPQRegistrationAtIndex(0, &ethpb.ValidatorPQRegistration{}))
	require.ErrorContains(t, "is not supported", st.SetBuilderPQRegistrations(nil))
	require.ErrorContains(t, "is not supported", st.SetEth1Data(&ethpb.Eth1Data{}))
	require.ErrorContains(t, "is not supported", st.SetDepositRequestsStartIndex(0))
	require.ErrorContains(t, "is not supported", st.SetValidators(nil))
	require.ErrorContains(t, "is not supported", st.AppendValidator(&ethpb.Validator{}))
	_, err := st.AggregateKeyFromIndices([]uint64{0})
	require.ErrorContains(t, "is not supported", err)
}

func TestIzarState_UnrealizedCheckpointBalances(t *testing.T) {
	const balance = 32_000_000_000
	target := byte(1) << params.BeaconConfig().TimelyTargetFlagIndex
	st, err := util.NewBeaconStateIzar(util.WithActiveValidatorsIzar(5, balance), func(s *ethpb.BeaconStateIzar) error {
		s.Slot = params.BeaconConfig().SlotsPerEpoch
		s.Validators[2].Slashed = true
		s.AttestingSets[0].Core = []primitives.ValidatorIndex{0, 1}
		s.AttestingSets[0].Orbit = []primitives.ValidatorIndex{4}
		s.AttestingSets[1].Core = []primitives.ValidatorIndex{1, 2, 3}
		s.AttestingSets[1].Orbit = []primitives.ValidatorIndex{0}
		s.PreviousEpochParticipation = []byte{target, target, 0, 0, target}
		s.CurrentEpochParticipation = []byte{target, 0, target, target, 0}
		return nil
	})
	require.NoError(t, err)

	active, previous, current, err := st.UnrealizedCheckpointBalances()
	require.NoError(t, err)
	require.Equal(t, uint64(3*balance), active)
	require.Equal(t, uint64(2*balance), previous)
	require.Equal(t, uint64(balance), current)

	t.Run("empty core", func(t *testing.T) {
		st, err := util.NewBeaconStateIzar(util.WithActiveValidatorsIzar(2, balance))
		require.NoError(t, err)
		active, previous, current, err := st.UnrealizedCheckpointBalances()
		require.NoError(t, err)
		increment := params.BeaconConfig().EffectiveBalanceIncrement
		require.Equal(t, increment, active)
		require.Equal(t, increment, previous)
		require.Equal(t, increment, current)
	})

	t.Run("state without the attesting set of its epoch", func(t *testing.T) {
		require.NoError(t, st.SetSlot(fieldparams.AttestingSetEpochs*params.BeaconConfig().SlotsPerEpoch))
		_, _, _, err := st.UnrealizedCheckpointBalances()
		require.ErrorContains(t, "does not hold the attesting set", err)
	})
}

func TestIzarState_AttestingSet(t *testing.T) {
	st := izarStateWithRegistry(t)

	set, err := st.AttestingSet(1)
	require.NoError(t, err)
	require.Equal(t, primitives.Epoch(1), set.Epoch)

	_, err = st.AttestingSet(3)
	require.ErrorContains(t, "does not hold the attesting set of epoch 3", err)

	want := &ethpb.AttestingSet{Epoch: 3, Core: []primitives.ValidatorIndex{0}, OrbitCandidateCount: 2}
	require.NoError(t, st.SetAttestingSet(want))
	set, err = st.AttestingSet(3)
	require.NoError(t, err)
	require.DeepEqual(t, want, set)
	_, err = st.AttestingSet(0)
	require.ErrorContains(t, "does not hold the attesting set of epoch 0", err)
}

func TestIzarState_CopyIsIndependent(t *testing.T) {
	st := izarStateWithRegistry(t)
	cp := st.Copy()

	require.NoError(t, cp.SetCoreEntryBalance(100))
	val, err := cp.ValidatorAtIndex(0)
	require.NoError(t, err)
	val.EffectiveBalance = 1
	require.NoError(t, cp.UpdateValidatorAtIndex(0, val))
	effectiveBalance, err := st.EffectiveBalanceAtIndex(0)
	require.NoError(t, err)
	require.Equal(t, uint64(32_000_000_000), effectiveBalance)
	require.NoError(t, cp.SetAttestingSet(&ethpb.AttestingSet{Epoch: 3}))
	require.NoError(t, cp.AppendPendingValidatorDeposit(&ethpb.PendingValidatorDeposit{
		Pubkey:           make([]byte, fieldparams.XMSSPubkeyLength),
		VrfRoot:          make([]byte, fieldparams.VRFNodeLength),
		ExecutionAddress: make([]byte, fieldparams.FeeRecipientLength),
	}))

	balance, err := st.CoreEntryBalance()
	require.NoError(t, err)
	require.Equal(t, primitives.Gwei(9), balance)
	_, err = st.AttestingSet(0)
	require.NoError(t, err)
	deposits, err := st.PendingValidatorDeposits()
	require.NoError(t, err)
	require.Equal(t, 0, len(deposits))

	deposits, err = cp.PendingValidatorDeposits()
	require.NoError(t, err)
	require.Equal(t, 1, len(deposits))
	requireRootMatchesContainer(t, st)
	requireRootMatchesContainer(t, cp)
}

func TestIzarState_FieldsUnsupportedBeforeIzar(t *testing.T) {
	st, err := util.NewBeaconStateHeze()
	require.NoError(t, err)

	_, err = st.AttestingSet(0)
	require.ErrorContains(t, "is not supported", err)
	_, err = st.CoreEntryBalance()
	require.ErrorContains(t, "is not supported", err)
	_, err = st.PendingValidatorDeposits()
	require.ErrorContains(t, "is not supported", err)
	_, err = st.VrfRootAtIndex(0)
	require.ErrorContains(t, "is not supported", err)
	require.ErrorContains(t, "is not supported", st.AppendValidatorIzar(&ethpb.ValidatorIzar{}))
	require.ErrorContains(t, "is not supported", st.SetCoreEntryBalance(1))
	require.ErrorContains(t, "is not supported", st.SetAttestingSet(&ethpb.AttestingSet{}))
}
