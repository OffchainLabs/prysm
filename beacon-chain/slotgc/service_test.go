package slotgc

import (
	"context"
	"errors"
	"runtime"
	"runtime/debug"
	"testing"
	"time"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/cache"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/startup"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
)

// fakeChain is a sync checker and a head fetcher.
type fakeChain struct {
	synced bool
	head   state.ReadOnlyBeaconState
	err    error
}

// Synced implements SyncChecker.
func (f *fakeChain) Synced() bool { return f.synced }

// HeadStateReadOnly implements HeadFetcher.
func (f *fakeChain) HeadStateReadOnly(context.Context) (state.ReadOnlyBeaconState, error) {
	return f.head, f.err
}

func TestService_maybeCollect(t *testing.T) {
	const slot = primitives.Slot(3)

	helpers.ClearCache()
	head, _ := util.DeterministicGenesisStateFulu(t, 64)
	proposer, err := helpers.BeaconProposerIndexAtSlot(t.Context(), head, slot+1)
	require.NoError(t, err)

	for _, tt := range []struct {
		name        string
		currentSlot primitives.Slot
		syncing     bool
		growth      float64
		attached    []primitives.ValidatorIndex
		headErr     error
		want        outcome
	}{
		{name: "no attached validator", currentSlot: slot, growth: 0.5, want: outcomeCollected},
		{name: "growth at the threshold", currentSlot: slot, growth: minHeapGrowth, want: outcomeCollected},
		{name: "growth below the threshold", currentSlot: slot, growth: 0.19, want: outcomeLowGrowth},
		{name: "syncing", currentSlot: slot, syncing: true, growth: 0.5, want: outcomeSyncing},
		{name: "late tick", currentSlot: slot + 1, growth: 0.5, want: outcomeLate},
		{name: "proposing", currentSlot: slot, growth: 0.5, attached: []primitives.ValidatorIndex{proposer}, want: outcomeProposal},
		{name: "attached but not proposing", currentSlot: slot, growth: 0.5, attached: []primitives.ValidatorIndex{proposer + 1}, want: outcomeCollected},
		{name: "unknown proposer", currentSlot: slot, growth: 0.5, attached: []primitives.ValidatorIndex{proposer + 1}, headErr: errors.New("head"), want: outcomeProposal},
		{name: "head not needed without attached validator", currentSlot: slot, growth: 0.5, headErr: errors.New("head"), want: outcomeCollected},
	} {
		t.Run(tt.name, func(t *testing.T) {
			attached := cache.NewSubscribedValidatorsCache()
			for _, index := range tt.attached {
				attached.Add(index)
			}
			chain := &fakeChain{synced: !tt.syncing, head: head, err: tt.headErr}
			s := New(t.Context(), &Config{SyncChecker: chain, HeadFetcher: chain, AttachedValidators: attached})
			collections := 0
			s.heapGrowth = func() float64 { return tt.growth }
			s.collect = func() { collections++ }

			require.Equal(t, tt.want, s.maybeCollect(slot, tt.currentSlot))
			require.Equal(t, tt.want == outcomeCollected, collections == 1)
		})
	}
}

func TestService_Start(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.SlotDurationMilliseconds = 200
	params.OverrideBeaconConfig(cfg)

	clock := startup.NewClockSynchronizer()
	require.NoError(t, clock.SetClock(startup.NewClock(time.Now(), [32]byte{})))
	chain := &fakeChain{synced: true}
	s := New(t.Context(), &Config{
		ClockWaiter:        clock,
		SyncChecker:        chain,
		HeadFetcher:        chain,
		AttachedValidators: cache.NewSubscribedValidatorsCache(),
	})
	collected := make(chan bool, 100)
	s.heapGrowth = func() float64 { return 1 }
	s.collect = func() { collected <- true }

	stopped := make(chan bool)
	go func() {
		s.Start()
		close(stopped)
	}()

	for range 2 {
		select {
		case <-collected:
		case <-time.After(10 * time.Second):
			t.Fatal("no collection")
		}
	}

	require.NoError(t, s.Stop())
	select {
	case <-stopped:
	case <-time.After(10 * time.Second):
		t.Fatal("the service did not stop")
	}
}

func TestHeapGrowth(t *testing.T) {
	// An automatic collection would reset the growth.
	defer debug.SetGCPercent(debug.SetGCPercent(-1))

	runtime.GC()
	before := heapGrowth()

	garbage := make([]byte, 64<<20)
	require.Equal(t, true, heapGrowth() > before+1)
	runtime.KeepAlive(garbage)

	runtime.GC()
	runtime.GC()
	require.Equal(t, true, heapGrowth() < minHeapGrowth)
}
