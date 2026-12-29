package cache

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	lruwrpr "github.com/OffchainLabs/prysm/v7/cache/lru"
	"github.com/OffchainLabs/prysm/v7/crypto/hash"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	"github.com/OffchainLabs/prysm/v7/monitoring/tracing/trace"
	lru "github.com/hashicorp/golang-lru"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

var (
	skipSlotCacheHit = promauto.NewCounter(prometheus.CounterOpts{
		Name: "skip_slot_cache_hit",
		Help: "The total number of cache hits on the skip slot cache.",
	})
	skipSlotCacheMiss = promauto.NewCounter(prometheus.CounterOpts{
		Name: "skip_slot_cache_miss",
		Help: "The total number of cache misses on the skip slot cache.",
	})
)

// SkipSlotCacheKey identifies a starting state in SkipSlotCache. Build it with NewSkipSlotCacheKey.
type SkipSlotCacheKey [32]byte

// SkipSlotCache stores states advanced to a later slot, and lets only one caller at a time advance a given state.
//
// It works like a map from a starting state to the same state, advanced to a later slot:
//
//	key(state at slot 31) -> the same state, advanced to slot 33
//
// The key, built by NewSkipSlotCacheKey, only identifies the starting state. Callers advancing the same state
// to different slots share the same key. The state already cached by an earlier caller may then be at another
// slot than the wanted one: always check its slot before using it.
//
// Only one caller at a time can hold a key. For example, callers A and B both have the same state at slot 31,
// and want to advance it to slot 33:
//   - A acquires the key. Nothing is cached: A processes slots 32 and 33.
//   - B tries to acquire the same key, and waits.
//   - A puts the state at slot 33 in the cache, and releases the key.
//   - B acquires the key, and gets the state at slot 33 without computing anything.
//
// If A fails, it releases the key without putting anything in the cache, and B does the computation.
//
// Example: st is a state at slot 31, and we want to advance it to slot 33 (requestedSlot).
//
//	// Build the key first: processSlots, below, may modify st in place, which would change its key.
//	key, err := cache.NewSkipSlotCacheKey(st)
//	if err != nil {
//		return nil, fmt.Errorf("skip slot cache key: %w", err)
//	}
//
//	// Wait until no other caller holds the key, and claim it.
//	cached, release, err := skipSlotCache.Acquire(ctx, key)
//	if err != nil {
//		return nil, fmt.Errorf("acquire: %w", err)
//	}
//	defer release()
//
//	// An earlier caller already advanced the same state to slot 33: reuse its result.
//	if cached != nil && cached.Slot() == requestedSlot {
//		return cached, nil
//	}
//
//	// An earlier caller advanced the same state, but not up to slot 33: continue from its result.
//	if cached != nil && cached.Slot() < requestedSlot {
//		st = cached
//	}
//
//	// Otherwise, nothing is cached, or an earlier caller advanced the same state past slot 33.
//	// A state cannot go back: ignore this result, and start from st.
//
//	// Compute the missing slots, up to slot 33.
//	st, err = processSlots(ctx, st, requestedSlot)
//	if err != nil {
//		return nil, fmt.Errorf("process slots: %w", err)
//	}
//
//	// Store the result before the deferred release. Otherwise, the next caller would not find it.
//	// It replaces the cached state, if any, even if that one is at a later slot.
//	skipSlotCache.Put(ctx, key, st)
//
//	return st, nil
type SkipSlotCache struct {
	cache      *lru.Cache
	lock       sync.Mutex
	disabled   atomic.Bool                    // Allow for programmatic toggling of the cache, useful during initial sync.
	inProgress map[SkipSlotCacheKey]chan bool // Claimed keys. The channel is closed when the claim is released.
}

// NewSkipSlotCache initializes the map and underlying cache.
func NewSkipSlotCache() *SkipSlotCache {
	return &SkipSlotCache{
		cache:      lruwrpr.New(8),
		inProgress: make(map[SkipSlotCacheKey]chan bool),
	}
}

// NewSkipSlotCacheKey returns the key identifying st in SkipSlotCache.
// States at different slots, or on different forks, have different keys.
func NewSkipSlotCacheKey(st state.ReadOnlyBeaconState) (SkipSlotCacheKey, error) {
	header := st.LatestBlockHeader()
	if header == nil {
		return SkipSlotCacheKey{}, errors.New("nil latest block header in state")
	}

	root, err := header.HashTreeRoot()
	if err != nil {
		return SkipSlotCacheKey{}, fmt.Errorf("latest block header hash tree root: %w", err)
	}

	// The slot alone is not enough: states of different forks can be at the same slot.
	// The header root alone is not enough: the header is the one of the latest block, and stays
	// the same when the state is advanced through empty slots.
	// Using both is much cheaper than computing the state root.
	return hash.Hash(append(bytesutil.Bytes32(uint64(st.Slot())), root[:]...)), nil
}

// Enable the skip slot cache.
func (c *SkipSlotCache) Enable() {
	c.disabled.Store(false)
}

// Disable the skip slot cache.
func (c *SkipSlotCache) Disable() {
	c.disabled.Store(true)
}

// Acquire waits until no other caller holds key, claims it, and returns a copy of the cached state, if any.
// key must be built from the state to advance, with NewSkipSlotCacheKey.
// If the returned state is nil, or is not at the wanted slot, the caller should compute the state it needs,
// and call Put before release.
// If the returned error is nil, the caller must always call release. Calling it several times is safe.
// Otherwise, key is not claimed and release is nil: the caller must not call it.
// When the cache is disabled, Acquire neither waits nor claims key.
func (c *SkipSlotCache) Acquire(ctx context.Context, key SkipSlotCacheKey) (st state.BeaconState, release func(), err error) {
	ctx, span := trace.StartSpan(ctx, "skipSlotCache.Acquire")
	defer span.End()

	if c.disabled.Load() {
		// Return a miss result if cache is not enabled.
		skipSlotCacheMiss.Inc()
		return nil, func() {}, nil
	}

	waited, err := c.claim(ctx, key)
	if err != nil {
		return nil, nil, fmt.Errorf("claim: %w", err)
	}

	span.SetAttributes(trace.BoolAttribute("inProgress", waited))
	release = sync.OnceFunc(func() { c.unclaim(key) })

	// Read the cache only once key is claimed. Otherwise, a state stored in between would be missed.
	item, exists := c.cache.Get(key)
	hit := exists && item != nil
	span.SetAttributes(trace.BoolAttribute("hit", hit))
	if !hit {
		skipSlotCacheMiss.Inc()
		return nil, release, nil
	}

	skipSlotCacheHit.Inc()
	return item.(state.BeaconState).Copy(), release, nil
}

// claim waits until key is not claimed, and claims it. It returns true if it had to wait.
func (c *SkipSlotCache) claim(ctx context.Context, key SkipSlotCacheKey) (bool, error) {
	waited := false
	for {
		if err := ctx.Err(); err != nil {
			return waited, fmt.Errorf("context: %w", err)
		}

		released, ok := c.tryClaim(key)
		if ok {
			return waited, nil
		}

		waited = true
		select {
		case <-released:
		case <-ctx.Done():
			return waited, fmt.Errorf("wait for release: %w", ctx.Err())
		}
	}
}

// tryClaim claims key and returns true if it is not claimed yet.
// Otherwise, it returns false, and a channel closed when the current claim is released.
func (c *SkipSlotCache) tryClaim(key SkipSlotCacheKey) (<-chan bool, bool) {
	c.lock.Lock()
	defer c.lock.Unlock()

	if released, claimed := c.inProgress[key]; claimed {
		return released, false
	}

	c.inProgress[key] = make(chan bool)
	return nil, true
}

// unclaim removes the claim on key, and wakes up all the callers waiting for it.
func (c *SkipSlotCache) unclaim(key SkipSlotCacheKey) {
	c.lock.Lock()
	defer c.lock.Unlock()

	close(c.inProgress[key])
	delete(c.inProgress, key)
}

// Put the response in the cache.
func (c *SkipSlotCache) Put(_ context.Context, key SkipSlotCacheKey, state state.BeaconState) {
	if c.disabled.Load() {
		return
	}

	// Copy state so cached value is not mutated.
	c.cache.Add(key, state.Copy())
}
