package helpers

import (
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/crypto/hash"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/time/slots"
)

// The PQ attesting set is picked in the same epoch processing that fixes the seed, so the seed alone does not identify the committees.
func committeeCacheKey(s state.ReadOnlyBeaconState, epoch primitives.Epoch, seed [32]byte) ([32]byte, error) {
	if s.Version() != version.PQ || epoch == 0 {
		return seed, nil
	}
	boundary := epoch - 1
	if epoch == params.BeaconConfig().PQForkEpoch {
		boundary = epoch
	}
	if boundary == 0 {
		return seed, nil
	}
	start, err := slots.EpochStart(boundary)
	if err != nil {
		return [32]byte{}, err
	}
	root, err := s.BlockRootAtIndex(uint64((start - 1) % params.BeaconConfig().SlotsPerHistoricalRoot))
	if err != nil {
		return [32]byte{}, err
	}
	return hash.Hash(append(seed[:], root...)), nil
}
