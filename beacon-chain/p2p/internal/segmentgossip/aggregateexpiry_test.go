package segmentgossip_test

import (
	"bytes"
	"fmt"
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/internal/segmentgossip"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/libp2p/go-libp2p/core/peer"
)

// The aggregates' expiry, as pq-silver f06eaec1c2 has it: a group opens at the wall slot of its first
// chunk (mod.rs:579), and is freed at the end of that slot (store.rs:600-617), its chunks and its
// put-off writes with it. A freed key opens nothing again while it is in a ring of 256 (4 * 64, the
// store's freed).

// newClockType is a type whose clock reads *clock until its first advance.
func newClockType(v *aggregateVectors, clock *uint64) *segmentgossip.AggregateType {
	return segmentgossip.NewAggregateType(segmentgossip.AggregateConfig{Topics: []string{v.Topic}, UplinkMbps: 50,
		CurrentSlot: func() uint64 { return *clock }})
}

// A group's record is keyed by the wall slot of its first chunk, not by its claim's slot:
// before the type's first advance the clock's slot, and after it the type's own.
func TestAggregateTypeWallSlot(t *testing.T) {
	v := loadAggregateVectors(t)
	clock := uint64(40)
	typ := newClockType(v, &clock)
	a, b := newRuleGroup(t, v, 0b111, 0, false), newRuleGroup(t, v, 0b011, 1, false)
	require.Equal(t, true, typ.Open(a.root, v.Topic, a.claim, a.n, a.k, ruleSender))
	slot, ok := typ.SlotOf(a.root)
	require.Equal(t, true, ok)
	require.Equal(t, uint64(40), slot, "not the claim's %d", v.Input.Slot)
	typ.Advance(45, nil)
	clock = 99
	require.Equal(t, true, typ.Open(b.root, v.Topic, b.claim, b.n, b.k, ruleSender))
	slot, ok = typ.SlotOf(b.root)
	require.Equal(t, true, ok)
	require.Equal(t, uint64(45), slot)
}

// Silver's a_freed_group_is_not_opened_again: a group is due at the end of its slot and not
// before. Once freed, its record is gone (no topic, no slot, no held state, no chunk in the store),
// a late chunk of it, claim and all, opens nothing, and a chunk of it queued for a peer is not
// written. A group opened in the next slot is due at that slot's end.
func TestAggregateTypeFreedGroupIsNotOpenedAgain(t *testing.T) {
	v := loadAggregateVectors(t)
	clock := uint64(40)
	typ := newClockType(v, &clock)
	g := newRuleGroup(t, v, 0b111, 0, false)
	receive(t, typ, v, g, 0, 1)
	require.Equal(t, 0, len(typ.Ending(40)))
	ended := typ.Ending(41)
	require.DeepEqual(t, []string{g.root}, ended)
	require.Equal(t, false, typ.Freed(g.root))
	typ.Advance(41, ended)
	require.Equal(t, true, typ.Freed(g.root))
	_, ok := typ.Held(g.root)
	require.Equal(t, false, ok, "a freed group's record stands")
	_, ok = typ.TopicOf(g.root)
	require.Equal(t, false, ok)
	_, ok = typ.SlotOf(g.root)
	require.Equal(t, false, ok)
	_, ok = typ.Store().Get(g.root, 0)
	require.Equal(t, false, ok, "a freed group's chunk stays in the store")
	require.Equal(t, false, typ.Open(g.root, v.Topic, g.claim, g.n, g.k, ruleSender), "a freed group opened again")
	_, ok = typ.Held(g.root)
	require.Equal(t, false, ok)
	require.Equal(t, true, typ.SeacastWrite(g.root, 0, stored(v, g, 0, true), peer.ID("t-peer")) == nil,
		"a freed group's chunk written")

	h := newRuleGroup(t, v, 0b011, 1, false)
	receive(t, typ, v, h, 0)
	require.Equal(t, 0, len(typ.Ending(41)))
	require.DeepEqual(t, []string{h.root}, typ.Ending(42))
}

// The freed keys are a ring of 256, as Silver's: of 257 groups freed in the order opened, the
// first is forgotten and opens again, and the second does not.
func TestAggregateTypeFreedRing(t *testing.T) {
	v := loadAggregateVectors(t)
	clock := uint64(40)
	typ := newClockType(v, &clock)
	g := newRuleGroup(t, v, 0b111, 0, false)
	roots := make([]string, 257)
	for i := range roots {
		roots[i] = string(append(bytes.Repeat([]byte{0xF7}, 30), byte(i>>8), byte(i)))
		require.Equal(t, true, typ.Open(roots[i], v.Topic, g.claim, g.n, g.k, ruleSender), "group %d", i)
	}
	ended := typ.Ending(41)
	require.DeepEqual(t, roots, ended)
	typ.Advance(41, ended)
	require.Equal(t, false, typ.Freed(roots[0]))
	require.Equal(t, true, typ.Freed(roots[1]))
	require.Equal(t, true, typ.Open(roots[0], v.Topic, g.claim, g.n, g.k, ruleSender), "the forgotten key")
	require.Equal(t, false, typ.Open(roots[1], v.Topic, g.claim, g.n, g.k, ruleSender), "a key still in the ring")
}

// A freed group's writes go with it: those put off, and those given back but not yet taken.
// Only the groups named at the advance are freed: a group due but not named stays, to go at the next
// advance that names it.
func TestAggregateTypeFreedGroupDropsItsWrites(t *testing.T) {
	v := loadAggregateVectors(t)
	clock := uint64(40)
	typ := newClockType(v, &clock)
	best, covered, other := newRuleGroup(t, v, 0b111, 0, false), newRuleGroup(t, v, 0b011, 1, false), newRuleGroup(t, v, 0b001, 2, false)
	receive(t, typ, v, best, 0)
	receive(t, typ, v, covered, 0)
	receive(t, typ, v, other, 0)
	require.DeepEqual(t, []bool{false, true, true}, heldStates(t, typ, best, covered, other))
	for i := range 3 {
		require.Equal(t, true, typ.SeacastWrite(covered.root, 0, stored(v, covered, 0, true), peer.ID(fmt.Sprintf("t-%d", i))) == nil)
		require.Equal(t, true, typ.SeacastWrite(other.root, 0, stored(v, other, 0, true), peer.ID(fmt.Sprintf("t-%d", i))) == nil)
	}
	typ.Settle(covered.root, true)
	require.Equal(t, 3, typ.PutOffCount(other.root))
	typ.Advance(41, []string{best.root, covered.root, other.root})
	require.Equal(t, 0, len(typ.SeacastReleased()), "a freed group's writes given back")
	require.Equal(t, 0, typ.PutOffCount(other.root))

	d := newRuleGroup(t, v, 0b111, 3, false)
	receive(t, typ, v, d, 0)
	ended := typ.Ending(42)
	require.DeepEqual(t, []string{d.root}, ended)
	typ.Advance(42, nil)
	_, ok := typ.Held(d.root)
	require.Equal(t, true, ok, "a group freed that the advance did not name")
	typ.Advance(43, typ.Ending(43))
	_, ok = typ.Held(d.root)
	require.Equal(t, false, ok)
}
