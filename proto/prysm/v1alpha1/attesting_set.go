package eth

import (
	"slices"

	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
)

// Spec: AttestingSet
type AttestingSet struct {
	Epoch               primitives.Epoch
	Core                []primitives.ValidatorIndex `ssz-max:"16384"`
	Orbit               []primitives.ValidatorIndex `ssz-max:"16384"`
	OrbitCandidateCount uint64
}

func (a *AttestingSet) Copy() *AttestingSet {
	if a == nil {
		return nil
	}
	return &AttestingSet{
		Epoch:               a.Epoch,
		Core:                slices.Clone(a.Core),
		Orbit:               slices.Clone(a.Orbit),
		OrbitCandidateCount: a.OrbitCandidateCount,
	}
}
