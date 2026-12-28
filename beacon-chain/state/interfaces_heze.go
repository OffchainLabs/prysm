package state

import (
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
)

type readOnlyHezeFields interface {
	ValidatorPQRegistrations() ([]*ethpb.ValidatorPQRegistration, error)
	BuilderPQRegistrations() ([]*ethpb.BuilderPQRegistration, error)
}

type writeOnlyHezeFields interface {
	AppendValidatorPQRegistration(*ethpb.ValidatorPQRegistration) error
	UpdateValidatorPQRegistrationAtIndex(uint64, *ethpb.ValidatorPQRegistration) error
	SetBuilderPQRegistrations([]*ethpb.BuilderPQRegistration) error
}
