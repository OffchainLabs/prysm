package stateutil

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/testing/assert"
	"github.com/OffchainLabs/prysm/v7/testing/require"
)

type pubkey = [fieldparams.BLSPubkeyLength]byte

func TestValidatorMapHandler_Get(t *testing.T) {
	registry := []pubkey{{1}, {2}, {3}}
	pubkeyAt := func(index uint64) (pubkey, error) { return registry[index], nil }

	// requireIndex checks that the public key is found at the wanted index.
	requireIndex := func(t *testing.T, handler *ValidatorMapHandler, key pubkey, want primitives.ValidatorIndex) {
		t.Helper()
		got, ok, err := handler.Get(key, len(registry), pubkeyAt)
		require.NoError(t, err)
		require.Equal(t, true, ok)
		require.Equal(t, want, got)
	}

	t.Run("empty registry", func(t *testing.T) {
		_, ok, err := NewValMapHandler().Get(pubkey{1}, 0, pubkeyAt)
		require.NoError(t, err)
		require.Equal(t, false, ok)
	})

	t.Run("reads the registry once", func(t *testing.T) {
		handler, reads := NewValMapHandler(), 0
		for range 2 {
			for i, key := range registry {
				idx, ok, err := handler.Get(key, len(registry), func(index uint64) (pubkey, error) {
					reads++
					return registry[index], nil
				})
				require.NoError(t, err)
				require.Equal(t, true, ok)
				require.Equal(t, primitives.ValidatorIndex(i), idx)
			}
		}
		require.Equal(t, len(registry), reads)

		_, ok, err := handler.Get(pubkey{4}, len(registry), pubkeyAt)
		require.NoError(t, err)
		require.Equal(t, false, ok)
	})

	t.Run("set before and after the build", func(t *testing.T) {
		handler := NewValMapHandler()
		handler.Set(pubkey{4}, 3)
		requireIndex(t, handler, pubkey{1}, 0)
		requireIndex(t, handler, pubkey{4}, 3)
		handler.Set(pubkey{5}, 4)
		requireIndex(t, handler, pubkey{5}, 4)
	})

	t.Run("the last index of a duplicate key wins", func(t *testing.T) {
		handler := NewValMapHandler()
		handler.Set(pubkey{2}, 7)
		requireIndex(t, handler, pubkey{2}, 7)
	})

	t.Run("a failed build is retried", func(t *testing.T) {
		handler, errRead := NewValMapHandler(), errors.New("read")
		handler.Set(pubkey{4}, 3)
		_, ok, err := handler.Get(pubkey{1}, len(registry), func(uint64) (pubkey, error) { return pubkey{}, errRead })
		require.ErrorIs(t, err, errRead)
		require.Equal(t, false, ok)
		requireIndex(t, handler, pubkey{1}, 0)
		requireIndex(t, handler, pubkey{4}, 3)
	})

	t.Run("concurrent calls", func(t *testing.T) {
		handler, reads := NewValMapHandler(), atomic.Int64{}
		var wg sync.WaitGroup
		for i := range 8 {
			wg.Go(func() { handler.Set(pubkey{byte(10 + i)}, primitives.ValidatorIndex(10+i)) })
			wg.Go(func() {
				idx, ok, err := handler.Get(pubkey{3}, len(registry), func(index uint64) (pubkey, error) {
					reads.Add(1)
					return registry[index], nil
				})
				assert.NoError(t, err)
				assert.Equal(t, true, ok)
				assert.Equal(t, primitives.ValidatorIndex(2), idx)
			})
		}
		wg.Wait()
		require.Equal(t, int64(len(registry)), reads.Load())
		for i := range 8 {
			requireIndex(t, handler, pubkey{byte(10 + i)}, primitives.ValidatorIndex(10+i))
		}
	})
}
