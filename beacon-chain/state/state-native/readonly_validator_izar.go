package state_native

import (
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state/stateutil"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
)

type readOnlyValidatorIzar struct {
	validator stateutil.CompactValidatorIzar
}

var _ = state.ReadOnlyValidator(readOnlyValidatorIzar{})

func (v readOnlyValidatorIzar) EffectiveBalance() uint64 {
	return v.validator.EffectiveBalance
}

func (v readOnlyValidatorIzar) MaxEffectiveBalance() uint64 {
	return v.validator.MaxEffectiveBalance
}

func (v readOnlyValidatorIzar) ActivationEligibilityEpoch() primitives.Epoch {
	return v.validator.ActivationEligibilityEpoch
}

func (v readOnlyValidatorIzar) ActivationEpoch() primitives.Epoch {
	return v.validator.ActivationEpoch
}

func (v readOnlyValidatorIzar) WithdrawableEpoch() primitives.Epoch {
	return v.validator.WithdrawableEpoch
}

func (v readOnlyValidatorIzar) ExitEpoch() primitives.Epoch {
	return v.validator.ExitEpoch
}

func (v readOnlyValidatorIzar) PublicKey() [fieldparams.BLSPubkeyLength]byte {
	return stateutil.PadXMSSPubkey(v.validator.PublicKey[:])
}

func (v readOnlyValidatorIzar) GetWithdrawalCredentials() []byte {
	credentials := stateutil.ExecutionAddressCredentials(v.validator.ExecutionAddress[:])
	return credentials[:]
}

func (v readOnlyValidatorIzar) Slashed() bool {
	return v.validator.Slashed
}

// Spec: has_execution_address, the only credential check left at Izar.
func (v readOnlyValidatorIzar) HasETH1WithdrawalCredentials() bool {
	return v.validator.ExecutionAddress != [fieldparams.FeeRecipientLength]byte{}
}

// The balance limit is its own field at Izar, so no validator reads as compounding.
func (v readOnlyValidatorIzar) HasCompoundingWithdrawalCredentials() bool {
	return false
}

func (v readOnlyValidatorIzar) HasExecutionWithdrawalCredentials() bool {
	return v.HasETH1WithdrawalCredentials()
}

func (v readOnlyValidatorIzar) Copy() *ethpb.Validator {
	return v.validator.ToLegacyProto()
}

func (v readOnlyValidatorIzar) CopyIzar() *ethpb.ValidatorIzar {
	return v.validator.ToProto()
}
