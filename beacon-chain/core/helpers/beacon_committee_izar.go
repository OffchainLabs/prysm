package helpers

import (
	"slices"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/crypto/hash"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/time/slots"
)

// Spec: get_active_validator_indices
func attestingSetIndices(s state.ReadOnlyBeaconState, epoch primitives.Epoch) ([]primitives.ValidatorIndex, error) {
	set, err := s.AttestingSet(epoch)
	if err != nil {
		return nil, err
	}
	indices := make([]primitives.ValidatorIndex, 0, len(set.Core)+len(set.Orbit))
	indices = append(append(indices, set.Core...), set.Orbit...)
	slices.Sort(indices)
	return indices, nil
}

// The Izar attesting set depends on balances and finality, so two chains can share a seed and differ in committees.
func committeeCacheKey(s state.ReadOnlyBeaconState, epoch primitives.Epoch, seed [32]byte) ([32]byte, error) {
	if s.Version() < version.Izar || epoch == 0 {
		return seed, nil
	}
	// The set of an epoch is picked at the start of the epoch before it, the upgrade picks the set of the fork epoch.
	picked := epoch - 1
	if epoch == params.BeaconConfig().IzarForkEpoch {
		picked = epoch
	}
	if picked == 0 {
		return seed, nil
	}
	start, err := slots.EpochStart(picked)
	if err != nil {
		return [32]byte{}, err
	}
	root, err := s.BlockRootAtIndex(uint64((start - 1) % params.BeaconConfig().SlotsPerHistoricalRoot))
	if err != nil {
		return [32]byte{}, err
	}
	return hash.Hash(append(seed[:], root...)), nil
}
