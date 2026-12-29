package cache_test

import (
	"context"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/cache"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	state_native "github.com/OffchainLabs/prysm/v7/beacon-chain/state/state-native"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
)

// skipSlotState returns a state at the given slot.
func skipSlotState(t *testing.T, slot primitives.Slot) state.BeaconState {
	st, err := state_native.New(&ethpb.BeaconState{Slot: slot})
	require.NoError(t, err)
	return st
}

func TestSkipSlotCache_Acquire(t *testing.T) {
	key := cache.SkipSlotCacheKey{'a'}

	t.Run("round trip", func(t *testing.T) {
		c := cache.NewSkipSlotCache()
		want := skipSlotState(t, 10)

		got, release, err := c.Acquire(t.Context(), key)
		require.NoError(t, err)
		require.Equal(t, true, got == nil)
		c.Put(t.Context(), key, want)
		release()

		got, release, err = c.Acquire(t.Context(), key)
		require.NoError(t, err)
		defer release()
		require.DeepEqual(t, want.ToContainer(), got.ToContainer())
	})

	t.Run("concurrent callers compute once", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			c := cache.NewSkipSlotCache()
			want := skipSlotState(t, 10)

			var computations, hits atomic.Int64
			finish := make(chan bool)
			for range 50 {
				go func() {
					st, release, err := c.Acquire(t.Context(), key)
					if err != nil {
						t.Error(err)
						return
					}
					defer release()
					if st != nil {
						hits.Add(1)
						return
					}
					computations.Add(1)
					<-finish
					c.Put(t.Context(), key, want)
				}()
			}

			synctest.Wait()
			require.Equal(t, int64(1), computations.Load())
			require.Equal(t, int64(0), hits.Load())

			close(finish)
			synctest.Wait()
			require.Equal(t, int64(1), computations.Load())
			require.Equal(t, int64(49), hits.Load())
		})
	})

	t.Run("release without result hands over to one waiter", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			c := cache.NewSkipSlotCache()
			_, releaseFirst, err := c.Acquire(t.Context(), key)
			require.NoError(t, err)

			var owners atomic.Int64
			finish := make(chan bool)
			for range 3 {
				go func() {
					_, release, err := c.Acquire(t.Context(), key)
					if err != nil {
						t.Error(err)
						return
					}
					owners.Add(1)
					<-finish
					release()
				}()
			}
			synctest.Wait()
			require.Equal(t, int64(0), owners.Load())

			// The second release must not remove the claim of the new owner.
			releaseFirst()
			synctest.Wait()
			releaseFirst()
			synctest.Wait()
			require.Equal(t, int64(1), owners.Load())

			close(finish)
			synctest.Wait()
			require.Equal(t, int64(3), owners.Load())
		})
	})

	t.Run("cancelled waiter returns", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			c := cache.NewSkipSlotCache()
			_, release, err := c.Acquire(t.Context(), key)
			require.NoError(t, err)
			defer release()

			ctx, cancel := context.WithCancel(t.Context())
			result := make(chan error, 1)
			go func() {
				_, _, err := c.Acquire(ctx, key)
				result <- err
			}()
			synctest.Wait()
			require.Equal(t, 0, len(result))

			cancel()
			require.ErrorIs(t, <-result, context.Canceled)
		})
	})

	t.Run("other key does not wait", func(t *testing.T) {
		c := cache.NewSkipSlotCache()
		_, release, err := c.Acquire(t.Context(), key)
		require.NoError(t, err)
		defer release()

		_, releaseOther, err := c.Acquire(t.Context(), cache.SkipSlotCacheKey{'b'})
		require.NoError(t, err)
		releaseOther()
	})

	t.Run("disabled cache does not wait", func(t *testing.T) {
		c := cache.NewSkipSlotCache()
		c.Put(t.Context(), key, skipSlotState(t, 10))
		_, release, err := c.Acquire(t.Context(), key)
		require.NoError(t, err)

		c.Disable()
		got, releaseDisabled, err := c.Acquire(t.Context(), key)
		require.NoError(t, err)
		require.Equal(t, true, got == nil)
		releaseDisabled()

		// The claim taken before disabling the cache can still be released.
		release()
		c.Enable()
		got, release, err = c.Acquire(t.Context(), key)
		require.NoError(t, err)
		defer release()
		require.Equal(t, primitives.Slot(10), got.Slot())
	})
}

func TestNewSkipSlotCacheKey(t *testing.T) {
	newKey := func(t *testing.T, slot primitives.Slot, bodyRoot byte) cache.SkipSlotCacheKey {
		root := make([]byte, 32)
		root[0] = bodyRoot
		st, err := state_native.New(&ethpb.BeaconState{
			Slot: slot,
			LatestBlockHeader: &ethpb.BeaconBlockHeader{
				ParentRoot: make([]byte, 32),
				StateRoot:  make([]byte, 32),
				BodyRoot:   root,
			},
		})
		require.NoError(t, err)
		key, err := cache.NewSkipSlotCacheKey(st)
		require.NoError(t, err)
		return key
	}

	key := newKey(t, 10, 1)

	t.Run("same slot and header", func(t *testing.T) {
		require.Equal(t, key, newKey(t, 10, 1))
	})

	t.Run("other slot", func(t *testing.T) {
		require.NotEqual(t, key, newKey(t, 11, 1))
	})

	t.Run("other header", func(t *testing.T) {
		require.NotEqual(t, key, newKey(t, 10, 2))
	})

	t.Run("nil header", func(t *testing.T) {
		_, err := cache.NewSkipSlotCacheKey(skipSlotState(t, 10))
		require.ErrorContains(t, "nil latest block header", err)
	})
}
