package state

import (
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
)

type ReadOnlyValidatorIzar interface {
	ReadOnlyValidator
	CopyIzar() *ethpb.ValidatorIzar
}

type writeOnlyIzarFields interface {
	AppendValidatorIzar(val *ethpb.ValidatorIzar) error
	SetAttestingSet(*ethpb.AttestingSet) error
	SetCoreEntryBalance(primitives.Gwei) error
	AppendPendingValidatorDeposit(*ethpb.PendingValidatorDeposit) error
	SetPendingValidatorDeposits([]*ethpb.PendingValidatorDeposit) error
}

type readOnlyIzarFields interface {
	VrfRootAtIndex(idx primitives.ValidatorIndex) ([fieldparams.VRFNodeLength]byte, error)
	AttestingSet(epoch primitives.Epoch) (*ethpb.AttestingSet, error)
	CoreEntryBalance() (primitives.Gwei, error)
	PendingValidatorDeposits() ([]*ethpb.PendingValidatorDeposit, error)
}
