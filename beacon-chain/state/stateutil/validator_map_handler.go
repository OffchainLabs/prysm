package stateutil

import (
	"fmt"
	"maps"
	"sync"

	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
)

// ValidatorMapHandler holds the pubkey to index map shared by every state copied from a common ancestor.
//
// The map is built from the validator registry by the first lookup. Many states, such as the ones loaded from
// the database to be diffed or replayed, never look a public key up and never pay for the map.
type ValidatorMapHandler struct {
	mu        sync.RWMutex
	built     bool                                                            // whether valIdxMap covers the whole registry
	valIdxMap map[[fieldparams.BLSPubkeyLength]byte]primitives.ValidatorIndex // only the appended validators until built
}

// NewValMapHandler returns a new validator map handler, whose map is not built yet.
func NewValMapHandler() *ValidatorMapHandler {
	return &ValidatorMapHandler{valIdxMap: make(map[[fieldparams.BLSPubkeyLength]byte]primitives.ValidatorIndex)}
}

// Get returns the validator index of the public key.
//
// The first call builds the map from the registry of the calling state, given by its length and by a function
// returning the public key at an index. Any state sharing the handler can build it: they all start with the
// validators of their common ancestor, and Set recorded all those appended since.
func (v *ValidatorMapHandler) Get(
	key [fieldparams.BLSPubkeyLength]byte,
	count int,
	pubkeyAt func(index uint64) ([fieldparams.BLSPubkeyLength]byte, error),
) (primitives.ValidatorIndex, bool, error) {
	v.mu.RLock()
	built := v.built
	idx, ok := v.valIdxMap[key]
	v.mu.RUnlock()

	if built {
		return idx, ok, nil
	}

	v.mu.Lock()
	defer v.mu.Unlock()

	if err := v.build(count, pubkeyAt); err != nil {
		return 0, false, fmt.Errorf("build: %w", err)
	}

	idx, ok = v.valIdxMap[key]
	return idx, ok, nil
}

// Set records the validator index of the public key. It does not build the map.
func (v *ValidatorMapHandler) Set(key [fieldparams.BLSPubkeyLength]byte, index primitives.ValidatorIndex) {
	v.mu.Lock()
	defer v.mu.Unlock()

	v.valIdxMap[key] = index
}

// build fills the map with the registry, unless it is already done. Callers must hold the write lock.
func (v *ValidatorMapHandler) build(
	count int,
	pubkeyAt func(index uint64) ([fieldparams.BLSPubkeyLength]byte, error),
) error {
	if v.built {
		return nil
	}

	valIdxMap := make(map[[fieldparams.BLSPubkeyLength]byte]primitives.ValidatorIndex, count+len(v.valIdxMap))
	for i := range uint64(count) {
		pubkey, err := pubkeyAt(i)
		if err != nil {
			return fmt.Errorf("pubkey at index %d: %w", i, err)
		}
		valIdxMap[pubkey] = primitives.ValidatorIndex(i)
	}

	// The recorded validators were appended after the ones of the common ancestor, and win over them.
	maps.Copy(valIdxMap, v.valIdxMap)

	v.valIdxMap = valIdxMap
	v.built = true
	return nil
}
