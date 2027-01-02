package transition

import (
	"testing"
	"testing/synctest"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/cache"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	state_native "github.com/OffchainLabs/prysm/v7/beacon-chain/state/state-native"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
)

// TestProcessSlots_ReusesCachedState stores a recognizable state in the cache, that slot processing cannot produce.
func TestProcessSlots_ReusesCachedState(t *testing.T) {
	const (
		slot              = primitives.Slot(32)
		cachedGenesisTime = uint64(123456)
	)

	newState := func(t *testing.T, slot primitives.Slot, genesisTime uint64, parentRoot byte) state.BeaconState {
		root := make([]byte, 32)
		root[0] = parentRoot
		st, err := state_native.New(&ethpb.BeaconState{
			Slot:        slot,
			GenesisTime: genesisTime,
			LatestBlockHeader: &ethpb.BeaconBlockHeader{
				ParentRoot: root,
				StateRoot:  make([]byte, 32),
				BodyRoot:   make([]byte, 32),
			},
		})
		require.NoError(t, err)
		return st
	}

	UseFreshSkipSlotCache(t)

	t.Run("cached state at the requested slot", func(t *testing.T) {
		st := newState(t, slot-1, 0, 1)
		key, err := cache.NewSkipSlotCacheKey(st)
		require.NoError(t, err)
		SkipSlotCache.Put(t.Context(), key, newState(t, slot, cachedGenesisTime, 1))

		got, err := ProcessSlots(t.Context(), st, slot)
		require.NoError(t, err)
		require.Equal(t, slot, got.Slot())
		require.Equal(t, cachedGenesisTime, uint64(got.GenesisTime().Unix()))
	})

	t.Run("callers waiting for the computation in progress", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			st := newState(t, slot-1, 0, 2)
			key, err := cache.NewSkipSlotCacheKey(st)
			require.NoError(t, err)
			_, release, err := SkipSlotCache.Acquire(t.Context(), key)
			require.NoError(t, err)

			type result struct {
				st  state.BeaconState
				err error
			}
			const callers = 10
			results := make(chan result, callers)
			for range callers {
				callerState := st.Copy()
				go func() {
					got, err := ProcessSlots(t.Context(), callerState, slot)
					results <- result{st: got, err: err}
				}()
			}
			synctest.Wait()
			require.Equal(t, 0, len(results))

			SkipSlotCache.Put(t.Context(), key, newState(t, slot, cachedGenesisTime, 2))
			release()
			for range callers {
				res := <-results
				require.NoError(t, res.err)
				require.Equal(t, cachedGenesisTime, uint64(res.st.GenesisTime().Unix()))
			}
		})
	})
}
