package cache

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/assert"
	"github.com/OffchainLabs/prysm/v7/testing/require"
)

func envelopeForSlot(t *testing.T, slot primitives.Slot) interfaces.ROExecutionPayloadEnvelope {
	t.Helper()
	envelope, err := blocks.WrappedROExecutionPayloadEnvelope(&ethpb.ExecutionPayloadEnvelope{
		Payload:               &enginev1.ExecutionPayloadGloas{SlotNumber: slot, BlockHash: make([]byte, 32), ParentHash: make([]byte, 32)},
		BeaconBlockRoot:       make([]byte, 32),
		ParentBeaconBlockRoot: make([]byte, 32),
		ExecutionRequests:     &enginev1.ExecutionRequestsGloas{},
	})
	require.NoError(t, err)
	return envelope
}

func TestExecutionPayloadEnvelopeCache_Add(t *testing.T) {
	t.Run("evicts older slots", func(t *testing.T) {
		cache := NewExecutionPayloadEnvelopeCache()
		cache.Add(10, envelopeForSlot(t, 10), nil, nil)
		cache.Add(11, envelopeForSlot(t, 11), nil, nil)

		got, _, _ := cache.Take(10)
		assert.Equal(t, true, got == nil)
		got, _, _ = cache.Take(11)
		require.NotNil(t, got)
		assert.Equal(t, primitives.Slot(11), got.Slot())
	})

	t.Run("keeps newer slot when adding for older slot", func(t *testing.T) {
		cache := NewExecutionPayloadEnvelopeCache()
		cache.Add(11, envelopeForSlot(t, 11), nil, nil)
		cache.Add(10, envelopeForSlot(t, 10), nil, nil)

		got, _, _ := cache.Take(10)
		require.NotNil(t, got)
		got, _, _ = cache.Take(11)
		require.NotNil(t, got)
	})

	t.Run("nil receiver is a no-op", func(t *testing.T) {
		var cache *ExecutionPayloadEnvelopeCache
		cache.Add(1, envelopeForSlot(t, 1), nil, nil)
	})
}

func TestExecutionPayloadEnvelopeCache_Peek(t *testing.T) {
	t.Run("returns stored envelope without evicting", func(t *testing.T) {
		cache := NewExecutionPayloadEnvelopeCache()
		cache.Add(10, envelopeForSlot(t, 10), nil, nil)

		got, _, _ := cache.Peek(10)
		require.NotNil(t, got)
		got, _, _ = cache.Peek(10)
		require.NotNil(t, got)
	})

	t.Run("nil receiver returns nils", func(t *testing.T) {
		var cache *ExecutionPayloadEnvelopeCache
		got, _, _ := cache.Peek(1)
		assert.Equal(t, true, got == nil)
	})
}

func TestExecutionPayloadEnvelopeCache_Take(t *testing.T) {
	t.Run("returns stored envelope and evicts entry", func(t *testing.T) {
		cache := NewExecutionPayloadEnvelopeCache()
		envelope := envelopeForSlot(t, 10)
		blobs := [][]byte{{0xaa}}
		proofs := [][]byte{{0xbb}}
		cache.Add(10, envelope, blobs, proofs)

		got, gotBlobs, gotProofs := cache.Take(10)
		require.NotNil(t, got)
		assert.Equal(t, primitives.Slot(10), got.Slot())
		assert.DeepEqual(t, blobs, gotBlobs)
		assert.DeepEqual(t, proofs, gotProofs)

		got, _, _ = cache.Take(10)
		assert.Equal(t, true, got == nil)
	})

	t.Run("missing slot returns nils", func(t *testing.T) {
		cache := NewExecutionPayloadEnvelopeCache()
		got, _, _ := cache.Take(42)
		assert.Equal(t, true, got == nil)
	})

	t.Run("nil receiver returns nils", func(t *testing.T) {
		var cache *ExecutionPayloadEnvelopeCache
		got, _, _ := cache.Take(1)
		assert.Equal(t, true, got == nil)
	})
}
