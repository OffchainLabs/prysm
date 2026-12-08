package state

import (
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
)

type readOnlyHezeFields interface {
	ValidatorPQRegistrations() ([]*ethpb.ValidatorPQRegistration, error)
	BuilderPQRegistrations() ([]*ethpb.BuilderPQRegistration, error)
}

type writeOnlyHezeFields interface {
	SetValidatorPQRegistration(idx primitives.ValidatorIndex, pqData [64]byte) (bool, error)
	RemoveValidatorPQRegistration(idx primitives.ValidatorIndex) error
	SetBuilderPQRegistration(pubkey [fieldparams.BLSPubkeyLength]byte, pqData [32]byte) (bool, error)
	RemoveBuilderPQRegistration(pubkey [fieldparams.BLSPubkeyLength]byte) error
	SetValidatorPQRegistrations([]*ethpb.ValidatorPQRegistration) error
	SetBuilderPQRegistrations([]*ethpb.BuilderPQRegistration) error
}
