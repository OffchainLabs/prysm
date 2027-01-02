package transition

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/cache"
)

var ElectraOperations = electraOperations
var GloasOperations = gloasOperations

// UseFreshSkipSlotCache replaces SkipSlotCache with an empty, enabled cache until the end of the test.
// Genesis states of different tests can share the same skip slot cache key.
func UseFreshSkipSlotCache(t *testing.T) {
	previous := SkipSlotCache
	SkipSlotCache = cache.NewSkipSlotCache()
	t.Cleanup(func() { SkipSlotCache = previous })
}
