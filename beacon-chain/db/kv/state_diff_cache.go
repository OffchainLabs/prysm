package kv

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"time"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/cmd/beacon-chain/flags"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/golang/snappy"
	pkgerrors "github.com/pkg/errors"
	"go.etcd.io/bbolt"
)

type anchor struct {
	slot primitives.Slot
	data []byte
}

// anchorMemoSize is how many ready-to-use anchors are kept alongside the compressed ones.
const anchorMemoSize = 2

// anchorMemoEntry is a ready-to-use anchor. A nil state marks an unused entry.
type anchorMemoEntry struct {
	level int
	state state.BeaconState
}

type stateDiffCache struct {
	sync.RWMutex
	anchors          []anchor
	levelsWithData   []bool
	offset           uint64
	anchorGeneration uint64
	// memo is an LRU of ready-to-use anchors. The unused entries are always last.
	memo [anchorMemoSize]anchorMemoEntry
}

// memoGet returns the memoized anchor for the level, promoting it to most recently used. Callers must hold
// the write lock.
func (c *stateDiffCache) memoGet(level int) state.BeaconState {
	for i, e := range c.memo {
		if e.state == nil || e.level != level {
			continue
		}
		if i > 0 {
			copy(c.memo[1:i+1], c.memo[:i])
			c.memo[0] = e
		}
		return e.state
	}
	return nil
}

// memoPut inserts an anchor as most recently used. It replaces the entry of the same level if there is one,
// and otherwise evicts the least recently used entry when the memo is full. Callers must hold the write lock.
func (c *stateDiffCache) memoPut(level int, st state.BeaconState) {
	c.memoRemove(level)
	copy(c.memo[1:], c.memo[:len(c.memo)-1])
	c.memo[0] = anchorMemoEntry{level: level, state: st}
	c.reportMemoEntries()
}

// memoRemove removes the memoized anchor for the level, and moves the older entries up to leave no gap.
// Callers must hold the write lock.
func (c *stateDiffCache) memoRemove(level int) {
	for i, e := range c.memo {
		if e.state == nil || e.level != level {
			continue
		}
		copy(c.memo[i:], c.memo[i+1:])
		c.memo[len(c.memo)-1] = anchorMemoEntry{}
		return
	}
}

// reportMemoEntries reports the number of live memo entries while holding the cache lock.
func (c *stateDiffCache) reportMemoEntries() {
	entries := 0
	for _, entry := range c.memo {
		if entry.state != nil {
			entries++
		}
	}
	stateDiffAnchorMemoEntries.Set(float64(entries))
}

func populateStateDiffCacheFromDB(s *Store, offset uint64) (*stateDiffCache, error) {
	cache := &stateDiffCache{
		anchors:        make([]anchor, len(flags.Get().StateDiffExponents)-1),
		levelsWithData: make([]bool, len(flags.Get().StateDiffExponents)),
		offset:         offset,
	}

	if err := s.db.View(func(tx *bbolt.Tx) error {
		bucket := tx.Bucket(stateDiffBucket)
		if bucket == nil {
			return bbolt.ErrBucketNotFound
		}
		for level := range cache.levelsWithData {
			if level == 0 {
				if bucket.Get(makeKeyForStateDiffTree(0, offset)) != nil {
					cache.levelsWithData[level] = true
				}
				continue
			}
			cursor := bucket.Cursor()
			prefix := []byte{byte(level)}
			key, _ := cursor.Seek(prefix)
			if key != nil && key[0] == byte(level) {
				slot, ok := slotFromStateDiffKey(key)
				if !ok {
					return ErrStateDiffCorrupted
				}
				if slot < offset {
					return ErrStateDiffCorrupted
				}
				if computeLevel(offset, primitives.Slot(slot)) != level {
					return ErrStateDiffCorrupted
				}
				if !hasCompleteDiffAtLevelSlot(bucket, level, slot) {
					return ErrStateDiffCorrupted
				}
				cache.levelsWithData[level] = true
			}
		}
		return nil
	}); err != nil {
		return nil, err
	}

	// The offset snapshot must always exist; its absence means the tree is unreadable.
	if _, err := s.getFullSnapshot(offset); err != nil {
		if errors.Is(err, errSnapshotNotFound) {
			return nil, pkgerrors.Wrapf(ErrStateDiffMissingSnapshot, "offset snapshot at slot %d", offset)
		}
		return nil, pkgerrors.Wrapf(ErrStateDiffCorrupted, "failed to load offset snapshot at slot %d: %v", offset, err)
	}
	anchorSlot := latestLevelZeroSlot(s, offset)
	// Only cache anchor if there are higher levels that need it.
	// With a single exponent, len(anchors)==0 and no caching is needed.
	if len(cache.anchors) > 0 {
		// Cache the newest level-0 snapshot, not the one at the offset: once the tree spans more than
		// 2^exponents[0] slots the offset snapshot is no longer the anchor any live write resolves to.
		anchor0, err := s.getFullSnapshot(anchorSlot)
		if err != nil {
			return nil, pkgerrors.Wrapf(ErrStateDiffCorrupted, "failed to load level 0 snapshot at slot %d: %v", anchorSlot, err)
		}
		if err := cache.setAnchor(0, anchor0); err != nil {
			return nil, err
		}
	}
	cache.levelsWithData[0] = true
	setOffsetGauge(offset)
	stateDiffLastSavedSlot.WithLabelValues(levelLabel(0)).Set(float64(anchorSlot))

	return cache, nil
}

// latestLevelZeroSlot returns the highest slot holding a full snapshot that is a valid level 0 boundary for
// the given offset, falling back to the offset itself.
func latestLevelZeroSlot(s *Store, offset uint64) uint64 {
	maxSlot, err := latestSlotForLevel(s, 0)
	if err != nil {
		return offset
	}
	if maxSlot <= offset || computeLevel(offset, primitives.Slot(maxSlot)) != 0 {
		return offset
	}
	return maxSlot
}

func validateStateDiffCache(ctx context.Context, s *Store, cache *stateDiffCache) error {
	// Copy level flags under lock, then release before validation work.
	// stateByDiff may consult cache metadata and should never be called while holding cache locks.
	cache.RLock()
	levels := make([]bool, len(cache.levelsWithData))
	copy(levels, cache.levelsWithData)
	cache.RUnlock()

	for level, hasData := range levels {
		if !hasData || level == 0 {
			continue
		}
		maxSlot, err := latestSlotForLevel(s, level)
		if err != nil {
			return err
		}
		if _, err := s.stateByDiff(ctx, primitives.Slot(maxSlot)); err != nil {
			return pkgerrors.Wrapf(ErrStateDiffCorrupted, "state diff validation failed for level %d slot %d: %v", level, maxSlot, err)
		}
		stateDiffLastSavedSlot.WithLabelValues(levelLabel(level)).Set(float64(maxSlot))
	}
	return nil
}

func latestSlotForLevel(s *Store, level int) (uint64, error) {
	var maxSlot uint64
	found := false
	err := s.db.View(func(tx *bbolt.Tx) error {
		bucket := tx.Bucket(stateDiffBucket)
		if bucket == nil {
			return bbolt.ErrBucketNotFound
		}
		cursor := bucket.Cursor()
		prefix := []byte{byte(level)}
		for key, _ := cursor.Seek(prefix); key != nil && key[0] == byte(level); key, _ = cursor.Next() {
			slot, ok := slotFromStateDiffKey(key)
			if !ok {
				return ErrStateDiffCorrupted
			}
			if !found || slot > maxSlot {
				maxSlot = slot
				found = true
			}
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	if !found {
		return 0, ErrStateDiffCorrupted
	}
	return maxSlot, nil
}

func slotFromStateDiffKey(key []byte) (uint64, bool) {
	if len(key) < 9 {
		return 0, false
	}
	return binary.LittleEndian.Uint64(key[1:9]), true
}

func hasCompleteDiffAtLevelSlot(bucket *bbolt.Bucket, level int, slot uint64) bool {
	key := makeKeyForStateDiffTree(level, slot)
	stateKey := append(append([]byte{}, key...), stateSuffix...)
	validatorKey := append(append([]byte{}, key...), validatorSuffix...)
	balancesKey := append(append([]byte{}, key...), balancesSuffix...)
	return bucket.Get(stateKey) != nil && bucket.Get(validatorKey) != nil && bucket.Get(balancesKey) != nil
}

func newStateDiffCache(s *Store) (*stateDiffCache, error) {
	var offset uint64

	err := s.db.View(func(tx *bbolt.Tx) error {
		bucket := tx.Bucket(stateDiffBucket)
		if bucket == nil {
			return bbolt.ErrBucketNotFound
		}

		offsetBytes := bucket.Get(offsetKey)
		if offsetBytes == nil {
			return errors.New("state diff cache: offset not found")
		}
		offset = binary.LittleEndian.Uint64(offsetBytes)
		return nil
	})
	if err != nil {
		return nil, err
	}

	cache := &stateDiffCache{
		anchors:        make([]anchor, len(flags.Get().StateDiffExponents)-1), // -1 because last level doesn't need to be cached
		levelsWithData: make([]bool, len(flags.Get().StateDiffExponents)),
		offset:         offset,
	}
	setOffsetGauge(offset)
	return cache, nil
}

type getAnchorOpts struct {
	exactSlot *primitives.Slot
}

type optFunc func(*getAnchorOpts)

func withExactSlot(slot primitives.Slot) optFunc {
	return func(opts *getAnchorOpts) {
		opts.exactSlot = &slot
	}
}

// getAnchor returns a copy of the anchor state for the given level; the caller is free to mutate it.
func (c *stateDiffCache) getAnchor(level int, opts ...optFunc) state.BeaconState {
	cfg := getAnchorOpts{}

	for _, opt := range opts {
		opt(&cfg)
	}

	// memoGet promotes the entry it finds, so the lookup needs the write lock. Only the lookup runs under
	// it: the deserialization below is far too expensive to hold any lock across.
	c.Lock()
	if level < 0 || level >= len(c.anchors) {
		c.Unlock()
		return nil
	}
	cachedAnchor := c.anchors[level]
	if cfg.exactSlot != nil && *cfg.exactSlot != cachedAnchor.slot {
		c.Unlock()
		return nil
	}
	if st := c.memoGet(level); st != nil {
		c.Unlock()
		stateDiffAnchorMemo.WithLabelValues("hit").Inc()
		return st.Copy()
	}
	generation := c.anchorGeneration
	c.Unlock()

	if len(cachedAnchor.data) == 0 {
		return nil
	}

	stateDiffAnchorMemo.WithLabelValues("miss").Inc()
	start := time.Now()
	uncompressed, err := snappy.Decode(nil, cachedAnchor.data)
	if err != nil {
		return nil
	}

	st, err := decodeStateSnapshot(uncompressed)
	if err != nil {
		return nil
	}
	stateDiffAnchorDecodeTime.Observe(msSince(start))

	c.Lock()
	// The anchors may have been replaced while we deserialized; memoizing then would cache a stale state.
	if generation == c.anchorGeneration {
		c.memoPut(level, st)
	}
	c.Unlock()
	return st.Copy()
}

// setAnchor replaces the anchor for the given level, both compressed and memoized.
//
// The memo gets a copy of the state rather than a state deserialized later. A copy shares its validator
// registry with the states of the same lineage, while a deserialized state holds a whole registry of its own.
func (c *stateDiffCache) setAnchor(level int, anchorState state.ReadOnlyBeaconState) error {
	c.RLock()
	if level < 0 || level >= len(c.anchors) {
		c.RUnlock()
		return errors.New("state diff cache: anchor level out of range")
	}
	generation := c.anchorGeneration
	c.RUnlock()

	if anchorState == nil {
		return errors.New("state diff cache: anchor cannot be nil")
	}

	encoded, err := encodeStateWithKey(anchorState)
	if err != nil {
		return fmt.Errorf("encode state with key: %w", err)
	}
	compressed := make([]byte, len(encoded))
	copy(compressed, encoded)
	memoized := anchorState.Copy()

	c.Lock()
	defer c.Unlock()

	if generation != c.anchorGeneration {
		return nil
	}
	c.anchors[level] = anchor{slot: anchorState.Slot(), data: compressed}
	c.memoPut(level, memoized)
	// Stop a reader that is still decoding the replaced anchor from memoizing it.
	c.anchorGeneration++
	stateDiffAnchorCacheBytes.WithLabelValues(strconv.Itoa(level)).Set(float64(len(compressed)))
	return nil
}

// reanchor points the cache at a new offset and drops the cached anchors
func (c *stateDiffCache) reanchor(offset uint64, levelsWithData []bool) {
	c.Lock()
	defer c.Unlock()

	c.offset = offset
	setOffsetGauge(offset)
	c.levelsWithData = levelsWithData

	c.clearAnchorsLocked()
}

func (c *stateDiffCache) levelHasData(level int) bool {
	c.RLock()
	defer c.RUnlock()
	if level < 0 || level >= len(c.levelsWithData) {
		return false
	}
	return c.levelsWithData[level]
}

func (c *stateDiffCache) setLevelHasData(level int) error {
	c.Lock()
	defer c.Unlock()
	if level < 0 || level >= len(c.levelsWithData) {
		return errors.New("state diff cache: level data index out of range")
	}
	c.levelsWithData[level] = true
	return nil
}

func (c *stateDiffCache) getOffset() uint64 {
	c.RLock()
	defer c.RUnlock()
	return c.offset
}

func (c *stateDiffCache) setOffset(offset uint64) {
	c.Lock()
	defer c.Unlock()
	c.offset = offset
	setOffsetGauge(offset)
}

func (c *stateDiffCache) clearAnchors() {
	c.Lock()
	defer c.Unlock()
	c.clearAnchorsLocked()
}

// clearAnchorsLocked is clearAnchors, for the callers that already hold the lock.
func (c *stateDiffCache) clearAnchorsLocked() {
	c.anchorGeneration++
	c.anchors = make([]anchor, len(flags.Get().StateDiffExponents)-1) // -1 because last level doesn't need to be cached
	c.memo = [anchorMemoSize]anchorMemoEntry{}
	c.reportMemoEntries()
	for level := range len(c.anchors) {
		stateDiffAnchorCacheBytes.WithLabelValues(strconv.Itoa(level)).Set(0)
	}
}
