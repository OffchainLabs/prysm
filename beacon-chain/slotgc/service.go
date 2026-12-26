// Package slotgc runs the garbage collector at a quiet time of the slot.
package slotgc

import (
	"context"
	"fmt"
	"runtime"
	"runtime/metrics"
	"time"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/startup"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"github.com/sirupsen/logrus"
)

const (
	// collectBPS is when to collect, in basis points of the slot. It is 9.6 seconds in a slot of 12 seconds. The
	// aggregates (8 seconds before Gloas) and the payload attestations (9 seconds from Gloas) are then due, and
	// more than 2 seconds are left before the next block.
	collectBPS = primitives.BP(8000)

	minHeapGrowth = 0.2 // Heap growth since the last collection, relative to the live heap, worth a collection.

	liveHeapMetric    = "/gc/heap/live:bytes"                // Heap marked live by the last collection.
	currentHeapMetric = "/memory/classes/heap/objects:bytes" // Live objects, and dead ones not freed yet.
)

const (
	outcomeCollected outcome = "collected"        // The garbage collector ran.
	outcomeLate      outcome = "skipped_late"     // The slot was already over.
	outcomeSyncing   outcome = "skipped_syncing"  // The node is syncing, where no time of the slot is quiet.
	outcomeLowGrowth outcome = "skipped_growth"   // There is too little to free.
	outcomeProposal  outcome = "skipped_proposal" // An attached validator proposes, or could propose, in the next slot.
)

type (
	// outcome is what a tick led to.
	outcome string

	// SyncChecker tells whether the node is synced.
	SyncChecker interface {
		Synced() bool
	}

	// HeadFetcher retrieves the head state.
	HeadFetcher interface {
		HeadStateReadOnly(ctx context.Context) (state.ReadOnlyBeaconState, error)
	}

	// AttachedValidators tells which validators are attached to the node.
	AttachedValidators interface {
		Validating() bool
		Has(index primitives.ValidatorIndex) bool
	}

	// Config holds the dependencies of the service.
	Config struct {
		ClockWaiter        startup.ClockWaiter
		SyncChecker        SyncChecker
		HeadFetcher        HeadFetcher
		AttachedValidators AttachedValidators
	}

	// Service runs the garbage collector late in the slot when the heap has grown enough. The automatic
	// collections, which can start at any time, then become rare. They still bound the heap during bursts.
	Service struct {
		ctx    context.Context
		cancel context.CancelFunc
		cfg    *Config

		heapGrowth func() float64 // heap growth since the last collection, relative to the live heap
		collect    func()         // runs a full collection, and blocks until it is done
	}
)

var (
	outcomes = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "slot_gc_total",
		Help: "Number of slots by outcome of the garbage collection planned late in the slot.",
	}, []string{"outcome"})

	duration = promauto.NewHistogram(prometheus.HistogramOpts{
		Name:    "slot_gc_duration_seconds",
		Help:    "Duration of the garbage collections run late in the slot. The application keeps running meanwhile.",
		Buckets: []float64{0.1, 0.25, 0.5, 0.75, 1, 1.5, 2, 3, 5, 10},
	})
)

// New returns a new service.
func New(ctx context.Context, cfg *Config) *Service {
	ctx, cancel := context.WithCancel(ctx)
	return &Service{ctx: ctx, cancel: cancel, cfg: cfg, heapGrowth: heapGrowth, collect: runtime.GC}
}

// Start runs the service until it is stopped.
func (s *Service) Start() {
	clock, err := s.cfg.ClockWaiter.WaitForClock(s.ctx)
	if err != nil {
		log.WithError(err).Error("Failed to wait for the clock")
		return
	}

	cfg := params.BeaconConfig()
	ticker := slots.NewSlotTickerWithOffset(clock.GenesisTime(), cfg.SlotComponentDuration(collectBPS), cfg.SlotDuration())
	defer ticker.Done()

	for {
		select {
		case slot := <-ticker.C():
			outcomes.WithLabelValues(string(s.maybeCollect(slot, clock.CurrentSlot()))).Inc()
		case <-s.ctx.Done():
			return
		}
	}
}

// Stop stops the service.
func (s *Service) Stop() error {
	s.cancel()
	return nil
}

// Status always returns nil, because the node works without this service.
func (*Service) Status() error {
	return nil
}

// maybeCollect runs the garbage collector if it is worth it and does not disturb the duties of the node.
func (s *Service) maybeCollect(slot, currentSlot primitives.Slot) outcome {
	// The previous collection, or a busy machine, can delay a tick.
	if slot != currentSlot {
		return outcomeLate
	}

	if !s.cfg.SyncChecker.Synced() {
		return outcomeSyncing
	}

	growth := s.heapGrowth()
	if growth < minHeapGrowth {
		return outcomeLowGrowth
	}

	proposing, err := s.proposing(slot + 1)
	if err != nil {
		log.WithError(err).WithField("slot", slot+1).Debug("Failed to check for a proposal, skipping the garbage collection")
		return outcomeProposal
	}
	if proposing {
		return outcomeProposal
	}

	start := time.Now()
	s.collect()
	elapsed := time.Since(start)

	duration.Observe(elapsed.Seconds())
	log.WithFields(logrus.Fields{
		"slot":       slot,
		"heapGrowth": fmt.Sprintf("%.0f%%", growth*100),
		"duration":   elapsed,
	}).Info("Ran the garbage collector")

	return outcomeCollected
}

// proposing tells whether an attached validator proposes the block of the slot.
func (s *Service) proposing(slot primitives.Slot) (bool, error) {
	if !s.cfg.AttachedValidators.Validating() {
		return false, nil
	}

	st, err := s.cfg.HeadFetcher.HeadStateReadOnly(s.ctx)
	if err != nil {
		return false, fmt.Errorf("head state read only: %w", err)
	}

	proposer, err := helpers.BeaconProposerIndexAtSlot(s.ctx, st, slot)
	if err != nil {
		return false, fmt.Errorf("beacon proposer index at slot: %w", err)
	}

	return s.cfg.AttachedValidators.Has(proposer), nil
}

// heapGrowth returns the growth of the heap since the last collection, relative to the live heap.
// It returns 0 before the first collection. Unlike runtime.ReadMemStats, it does not stop the world.
func heapGrowth() float64 {
	samples := []metrics.Sample{{Name: liveHeapMetric}, {Name: currentHeapMetric}}
	metrics.Read(samples)

	for _, sample := range samples {
		if sample.Value.Kind() != metrics.KindUint64 {
			return 0
		}
	}

	live, current := samples[0].Value.Uint64(), samples[1].Value.Uint64()
	if live == 0 || current <= live {
		return 0
	}

	return float64(current-live) / float64(live)
}
