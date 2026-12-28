package blockchain

import (
	"context"
	"testing"
	"time"

	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/testing/require"
)

func TestDelayBlockImport(t *testing.T) {
	const offset = 200 * time.Millisecond

	original := blockImportOffset
	t.Cleanup(func() { blockImportOffset = original })

	slotsPerEpoch := params.BeaconConfig().SlotsPerEpoch
	delayedSlot := slotsPerEpoch.Mul(uint64(delayBlockImportPeriod))

	// newService returns a service for which the given slot starts now.
	newService := func(slot primitives.Slot) *Service {
		sinceGenesis := time.Duration(slot) * params.BeaconConfig().SlotDuration()
		return &Service{genesisTime: time.Now().Add(-sinceGenesis)}
	}

	// elapsed returns the time spent in delayBlockImport.
	elapsed := func(t *testing.T, service *Service, slot primitives.Slot) time.Duration {
		start := time.Now()
		require.NoError(t, service.delayBlockImport(t.Context(), slot, [32]byte{}))
		return time.Since(start)
	}

	t.Run("not set", func(t *testing.T) {
		blockImportOffset = func() time.Duration { return 0 }
		require.Equal(t, true, elapsed(t, newService(delayedSlot), delayedSlot) < offset/2)
	})

	blockImportOffset = func() time.Duration { return offset }

	t.Run("delayed slot", func(t *testing.T) {
		require.Equal(t, true, elapsed(t, newService(delayedSlot), delayedSlot) > offset/2)
	})

	t.Run("other slots", func(t *testing.T) {
		for _, slot := range []primitives.Slot{delayedSlot + 1, delayedSlot + slotsPerEpoch} {
			require.Equal(t, true, elapsed(t, newService(slot), slot) < offset/2)
		}
	})

	t.Run("old block", func(t *testing.T) {
		require.Equal(t, true, elapsed(t, newService(delayedSlot+1), delayedSlot) < offset/2)
	})

	t.Run("context canceled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		err := newService(delayedSlot).delayBlockImport(ctx, delayedSlot, [32]byte{})
		require.ErrorIs(t, err, context.Canceled)
	})
}
