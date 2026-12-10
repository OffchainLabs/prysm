package state

import (
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
)

type writeOnlyPQFields interface {
	SetAggregationCommitteeWindow([]*ethpb.AggregationCommittees) error
	RotateAggregationCommitteeWindow([]*ethpb.AggregationCommittees) error
	AppendValidatorPQ(val *ethpb.Validator, vrfRoot [32]byte) error
	SetAttestingSet(*ethpb.AttestingSet) error
	SetCoreEntryBalance(primitives.Gwei) error
}

type readOnlyPQFields interface {
	AggregationCommitteeWindow() ([]*ethpb.AggregationCommittees, error)
	AggregationCommittee(slot primitives.Slot, index primitives.CommitteeIndex) ([]primitives.ValidatorIndex, error)
	VrfRootAtIndex(idx primitives.ValidatorIndex) ([32]byte, error)
	AttestingSet(epoch primitives.Epoch) (*ethpb.AttestingSet, error)
	CoreEntryBalance() (primitives.Gwei, error)
}
