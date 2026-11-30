package segmentgossip_test

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"slices"
	"testing"

	"github.com/OffchainLabs/go-bitfield"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/internal/segmentgossip"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/container/segments"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/golang/snappy"
	pubsub "github.com/libp2p/go-libp2p-pubsub"
	pubsubpb "github.com/libp2p/go-libp2p-pubsub/pb"
	"github.com/libp2p/go-libp2p/core/peer"
)

var (
	_ pubsub.Decoder          = (*segmentgossip.AggregateType)(nil)
	_ pubsub.SeacastReleasing = (*segmentgossip.AggregateType)(nil)
)

// The aggregates' rule (aggregaterule.go): pq-silver f06eaec1c2's scenario tests of its rule
// (crates/gossip/src/handler/seacast/tests.rs:578-760), ported to the type with the same bits. A
// group is opened as its first chunk from a peer passes validation, and its level 2 is the type's
// Decode over the chunks the node holds.

// ruleGroup is an aggregate's group as a node meets it: its group key (the root), the aggregator's
// claim, its count and threshold, and each chunk's frame.
type ruleGroup struct {
	root   string
	claim  []byte
	n, k   int
	frames [][]byte
}

// newRuleGroup is the group of the vectors' aggregate with one byte of aggregation bits, given as
// Silver's tests give them (aggregate_of: the delimiter is the highest bit set), and salt as the
// first byte of its proof, so that two aggregates of the same bits are two groups. It is cut as the
// vectors' group is. With spoil, the last parity segment is not the code's, under a root that commits
// to it (Silver's aggregate_frames with spoil).
func newRuleGroup(t *testing.T, v *aggregateVectors, bits, salt byte, spoil bool) *ruleGroup {
	t.Helper()
	signed := vectorAggregateWith(v, primitives.Slot(v.Input.Slot), v.Input.Committee, bitfield.Bitlist{bits})
	signed.Message.Proof[0] = salt
	claim, ok := segmentgossip.AggregateClaim(signed)
	require.Equal(t, true, ok)
	ssz, err := signed.MarshalSSZ()
	require.NoError(t, err)
	body := snappy.Encode(nil, ssz)
	h, err := segments.HasherByID(segments.HashSHA256)
	require.NoError(t, err)
	k := (len(ssz) + 16<<10 - 1) / (16 << 10)
	segs, err := segments.Build(body, segments.Layout{SegmentSize: (len(body) + k - 1) / k, Hasher: h, Encoding: segments.EncodingSnappy, Parity: k})
	require.NoError(t, err)
	if spoil {
		last := segs[len(segs)-1]
		last.Data = bytes.Clone(last.Data)
		last.Data[0] ^= 1
		leaves := make([][]byte, len(segs))
		for i, m := range segs {
			leaves[i] = m.Data
		}
		tree, err := segments.BuildTree(h, leaves)
		require.NoError(t, err)
		d := *segs[0].Descriptor
		d.Root = tree.Root()
		for i, m := range segs {
			m.Descriptor = &d
			m.Proof, err = tree.Proof(i)
			require.NoError(t, err)
		}
	}
	require.NoError(t, segments.WithAttachedKey(segs, h))
	g := &ruleGroup{claim: claim, n: len(segs), k: k}
	for _, m := range segs {
		f, err := m.MarshalAttached()
		require.NoError(t, err)
		g.frames = append(g.frames, f)
	}
	g.root = string(g.frames[0][:32])
	return g
}

// claimWith is the claim of the vectors' aggregate with one byte of aggregation bits.
func claimWith(t *testing.T, v *aggregateVectors, bits byte) []byte {
	t.Helper()
	claim, ok := segmentgossip.AggregateClaim(vectorAggregateWith(v, primitives.Slot(v.Input.Slot), v.Input.Committee, bitfield.Bitlist{bits}))
	require.Equal(t, true, ok)
	return claim
}

// ruleSender is the peer every chunk of the tests comes from.
const ruleSender = peer.ID("t-sender")

func newRuleType(v *aggregateVectors, rule segmentgossip.AggregateRule) *segmentgossip.AggregateType {
	return segmentgossip.NewAggregateType(segmentgossip.AggregateConfig{Topics: []string{v.Topic}, UplinkMbps: 50, Rule: rule})
}

// stored is chunk i of g as the node stores it: the message as it came, with the claim when it is the
// first chunk of the group to come.
func stored(v *aggregateVectors, g *ruleGroup, i int, claimed bool) *pubsub.Message {
	var attachment []byte
	if claimed {
		attachment = g.claim
	}
	topic := v.Topic
	return &pubsub.Message{Message: &pubsubpb.Message{Data: snappy.Encode(nil, segmentgossip.Attach(attachment, g.frames[i])), Topic: &topic}}
}

// receive is chunks idx of g coming from ruleSender and passing validation: the first opens the
// group's record (and ranks it) unless the record stands; each is stored.
func receive(t *testing.T, typ *segmentgossip.AggregateType, v *aggregateVectors, g *ruleGroup, idx ...int) {
	t.Helper()
	for _, i := range idx {
		_, open := typ.Held(g.root)
		if !open {
			typ.Open(g.root, v.Topic, g.claim, g.n, g.k, ruleSender)
		}
		typ.Store().Put(g.root, uint32(i), stored(v, g, i, !open))
	}
}

// from is the indices lo to hi-1.
func from(lo, hi int) []int {
	var out []int
	for i := lo; i < hi; i++ {
		out = append(out, i)
	}
	return out
}

// level2 is the type's level 2 over the chunks of g the node holds, as the node runs it at K: it
// reports whether the group passed.
func level2(t *testing.T, typ *segmentgossip.AggregateType, g *ruleGroup) bool {
	t.Helper()
	var held []uint32
	for i := range g.n {
		if _, ok := typ.Store().Get(g.root, uint32(i)); ok {
			held = append(held, uint32(i))
		}
	}
	_, ok := typ.Decode(g.root, held)()
	return ok
}

// heldStates is each group's held state; every group must have a record.
func heldStates(t *testing.T, typ *segmentgossip.AggregateType, gs ...*ruleGroup) []bool {
	t.Helper()
	out := make([]bool, len(gs))
	for i, g := range gs {
		held, ok := typ.Held(g.root)
		require.Equal(t, true, ok, "group %d has no record", i)
		out[i] = held
	}
	return out
}

// Silver's the_aggregate_with_the_most_votes_is_forwarded: of the aggregates of a slot and
// committee one is forwarded, the first, until one with strictly more of the votes comes. For
// 0b011, 0b110, 0b111 and 0b111, the held states are [false, true] after the first two and
// [true, true, false, true] after all four.
func TestAggregateRuleMostVotesForwarded(t *testing.T) {
	v := loadAggregateVectors(t)
	typ := newRuleType(v, "")
	gs := []*ruleGroup{
		newRuleGroup(t, v, 0b011, 0, false), newRuleGroup(t, v, 0b110, 1, false),
		newRuleGroup(t, v, 0b111, 2, false), newRuleGroup(t, v, 0b111, 3, false),
	}
	receive(t, typ, v, gs[0], 0)
	receive(t, typ, v, gs[1], 0)
	require.DeepEqual(t, []bool{false, true}, heldStates(t, typ, gs[:2]...))
	receive(t, typ, v, gs[2], 0)
	receive(t, typ, v, gs[3], 0)
	require.DeepEqual(t, []bool{true, true, false, true}, heldStates(t, typ, gs...))
}

// Silver's the_next_best_aggregate_is_forwarded_when_the_best_fails: when the aggregate
// forwarded fails level 2, the held one with the most votes is forwarded in its place. For 0b111
// (spoiled), 0b001 and 0b011 the held states are [false, true, true]; once the best fails, left one
// data segment short for the code to compute from the spoiled parity, [true, true, false]. The next
// best then passes its own level 2.
func TestAggregateRuleNextBestWhenBestFails(t *testing.T) {
	v := loadAggregateVectors(t)
	typ := newRuleType(v, "")
	best, least, next := newRuleGroup(t, v, 0b111, 0, true), newRuleGroup(t, v, 0b001, 1, false), newRuleGroup(t, v, 0b011, 2, false)
	receive(t, typ, v, best, 1)
	receive(t, typ, v, least, 0)
	receive(t, typ, v, next, 0)
	require.DeepEqual(t, []bool{false, true, true}, heldStates(t, typ, best, least, next))
	receive(t, typ, v, best, from(2, best.n)...)
	require.Equal(t, false, level2(t, typ, best), "the spoiled group passed")
	require.DeepEqual(t, []bool{true, true, false}, heldStates(t, typ, best, least, next))
	receive(t, typ, v, next, from(1, next.n)...)
	require.Equal(t, true, level2(t, typ, next))
	require.DeepEqual(t, []bool{true, true, false}, heldStates(t, typ, best, least, next))
}

// Silver's no_aggregate_takes_the_place_of_one_that_passed: when the aggregate forwarded
// passes level 2 it stands for its slot and committee, and no held one is forwarded in its place
// before its own level 2: [false, true].
func TestAggregateRuleNoneTakesThePlaceOfOneThatPassed(t *testing.T) {
	v := loadAggregateVectors(t)
	typ := newRuleType(v, "")
	first, other := newRuleGroup(t, v, 0b011, 0, false), newRuleGroup(t, v, 0b110, 1, false)
	receive(t, typ, v, first, 0)
	receive(t, typ, v, other, 0)
	receive(t, typ, v, first, from(1, first.n)...)
	require.Equal(t, true, level2(t, typ, first))
	require.DeepEqual(t, []bool{false, true}, heldStates(t, typ, first, other))
}

// Silver's the_writes_of_a_held_group_wait_for_its_level_2: a chunk's write is put off while
// its group is held, and given back once the group passes level 2: exactly the write put off, once.
// Failed, it is never given back. The write given back goes with the claim, since the peer was not
// told of the group by a write put off.
func TestAggregateRuleWritesWaitForLevel2(t *testing.T) {
	v := loadAggregateVectors(t)
	p := peer.ID("t-peer")
	for _, passed := range []bool{true, false} {
		t.Run(fmt.Sprintf("passed %v", passed), func(t *testing.T) {
			typ := newRuleType(v, "")
			best, covered := newRuleGroup(t, v, 0b111, 0, false), newRuleGroup(t, v, 0b011, 1, false)
			receive(t, typ, v, best, 0)
			receive(t, typ, v, covered, 3)
			require.DeepEqual(t, []bool{false, true}, heldStates(t, typ, best, covered))
			m := stored(v, covered, 3, true)
			require.Equal(t, true, typ.SeacastWrite(covered.root, 3, m, p) == nil, "a held group's chunk written")
			require.Equal(t, 0, len(typ.SeacastReleased()))
			typ.Settle(covered.root, passed)
			var want []pubsub.SeacastPutOff
			if passed {
				want = []pubsub.SeacastPutOff{{Root: covered.root, Index: 3, Peer: p}}
			}
			require.DeepEqual(t, want, typ.SeacastReleased())
			require.Equal(t, 0, len(typ.SeacastReleased()), "a write given back twice")
			w := typ.SeacastWrite(covered.root, 3, m, p)
			if !passed {
				require.Equal(t, true, w == nil, "a failed group's chunk written")
				require.Equal(t, 0, len(typ.SeacastReleased()), "a failed group's write put off")
				return
			}
			require.NotNil(t, w)
			dec, err := snappy.Decode(nil, w.GetData())
			require.NoError(t, err)
			require.DeepEqual(t, segmentgossip.Attach(covered.claim, covered.frames[3]), dec)
		})
	}
}

// Silver's an_aggregate_a_valid_one_covers_is_never_forwarded: an aggregate that passes level 2
// after one that has its votes passed is never forwarded; one with a vote more is. For 0b0111,
// 0b0011, 0b0111 and 0b1001, each received without its first chunk and decoded in turn, forwarded is
// [true, false, false, true], and all four pass (and so are delivered). Once 0b0111 passed, a claim
// of 0b0011 or 0b0111 is covered and one of 0b1111 is not (Silver's
// our_aggregate_is_not_sent_under_one_that_has_its_votes, the type's part).
func TestAggregateRuleCoveredNeverForwarded(t *testing.T) {
	v := loadAggregateVectors(t)
	typ := newRuleType(v, "")
	var forwarded []bool
	for i, bits := range []byte{0b0111, 0b0011, 0b0111, 0b1001} {
		g := newRuleGroup(t, v, bits, byte(i), false)
		receive(t, typ, v, g, from(1, g.n)...)
		require.Equal(t, true, level2(t, typ, g), "%04b did not pass", bits)
		held, ok := typ.Held(g.root)
		require.Equal(t, true, ok)
		forwarded = append(forwarded, !held)
		if i == 0 {
			for _, c := range []struct {
				bits    byte
				covered bool
			}{{0b0011, true}, {0b0111, true}, {0b1111, false}} {
				require.Equal(t, c.covered, typ.Covered(claimWith(t, v, c.bits)), "covered %04b", c.bits)
			}
		}
	}
	require.DeepEqual(t, []bool{true, false, false, true}, forwarded)
}

// A held group's chunk is not written and the group is not offered; a group the type has no
// record of is offered. A held group's put-off list stops at 1,024: of 1,100 writes put off, the
// first 1,024 are given back, in the order they were put off, once the group passes.
func TestAggregateRuleHeldIsNotWrittenOrOffered(t *testing.T) {
	v := loadAggregateVectors(t)
	typ := newRuleType(v, "")
	best, covered := newRuleGroup(t, v, 0b111, 0, false), newRuleGroup(t, v, 0b011, 1, false)
	receive(t, typ, v, best, 0)
	receive(t, typ, v, covered, 0)
	require.Equal(t, true, typ.SeacastOfferable(best.root))
	require.Equal(t, false, typ.SeacastOfferable(covered.root))
	require.Equal(t, true, typ.SeacastOfferable(string(bytes.Repeat([]byte{0xEE}, 32))))
	m := stored(v, covered, 0, true)
	for i := range 1100 {
		w := typ.SeacastWrite(covered.root, uint32(i%covered.n), m, peer.ID(fmt.Sprintf("t-%d", i)))
		require.Equal(t, true, w == nil, "write %d of a held group made", i)
	}
	typ.Settle(covered.root, true)
	got := typ.SeacastReleased()
	require.Equal(t, 1024, len(got))
	for i, w := range got {
		require.DeepEqual(t, pubsub.SeacastPutOff{Root: covered.root, Index: uint32(i % covered.n), Peer: peer.ID(fmt.Sprintf("t-%d", i))}, w)
	}
	require.Equal(t, true, typ.SeacastOfferable(covered.root))
}

// Added because a mutation of the rule passed the earlier tests: a group that settles held keeps no put-off write,
// so a peer that feeds groups which never pass grows no list. A group held under the primary has its
// writes put off; once its level 2 fails, its list is empty, and 1,100 writes after (more than
// would fill the cap of 1,024) put nothing off and are not made. A later held group then puts off
// its own writes up to the cap, and gives back all 1,024, and only its own, when it passes. The cap
// is a group's, as Silver's DEFERRED is a store slot's, so the later group's part holds whatever the
// failed group kept; the failed group's empty list is what fails if a group settled held still has
// its writes put off.
func TestAggregateRuleFailedGroupKeepsNoPutOff(t *testing.T) {
	v := loadAggregateVectors(t)
	typ := newRuleType(v, "")
	best, failed, later := newRuleGroup(t, v, 0b111, 0, false), newRuleGroup(t, v, 0b011, 1, true), newRuleGroup(t, v, 0b001, 2, false)
	receive(t, typ, v, best, 0)
	receive(t, typ, v, failed, from(1, failed.n)...)
	require.DeepEqual(t, []bool{false, true}, heldStates(t, typ, best, failed))
	m := stored(v, failed, 1, true)
	for i := range 10 {
		require.Equal(t, true, typ.SeacastWrite(failed.root, 1, m, peer.ID(fmt.Sprintf("t-%d", i))) == nil)
	}
	require.Equal(t, 10, typ.PutOffCount(failed.root))
	require.Equal(t, false, level2(t, typ, failed), "the spoiled group passed")
	require.DeepEqual(t, []bool{false, true}, heldStates(t, typ, best, failed))
	require.Equal(t, 0, typ.PutOffCount(failed.root), "a group settled held keeps its put-off writes")
	for i := range 1100 {
		require.Equal(t, true, typ.SeacastWrite(failed.root, uint32(i%failed.n), m, peer.ID(fmt.Sprintf("t-%d", i))) == nil, "write %d of a failed group made", i)
	}
	require.Equal(t, 0, typ.PutOffCount(failed.root), "a group settled held puts writes off")
	require.Equal(t, 0, len(typ.SeacastReleased()))

	receive(t, typ, v, later, 0)
	require.DeepEqual(t, []bool{false, true, true}, heldStates(t, typ, best, failed, later))
	lm := stored(v, later, 0, true)
	for i := range 1100 {
		require.Equal(t, true, typ.SeacastWrite(later.root, 0, lm, peer.ID(fmt.Sprintf("t-%d", i))) == nil)
	}
	require.Equal(t, 1024, typ.PutOffCount(later.root))
	typ.Settle(later.root, true)
	got := typ.SeacastReleased()
	require.Equal(t, 1024, len(got))
	for _, w := range got {
		require.Equal(t, later.root, w.Root)
	}
}

// Our own group goes out whatever its votes, as Silver's settle_ours has it: opened at the source
// ("" for the opener) under a forwarded group with more votes, it is not held and its writes are
// made. It counts as passed: a group it covers that comes later is held.
func TestAggregateRuleOwnGroupGoesOut(t *testing.T) {
	v := loadAggregateVectors(t)
	typ := newRuleType(v, "")
	best, own, later := newRuleGroup(t, v, 0b111, 0, false), newRuleGroup(t, v, 0b011, 1, false), newRuleGroup(t, v, 0b001, 2, false)
	receive(t, typ, v, best, 0)
	require.Equal(t, true, typ.Open(own.root, v.Topic, own.claim, own.n, own.k, ""))
	require.DeepEqual(t, []bool{false, false}, heldStates(t, typ, best, own))
	require.NotNil(t, typ.SeacastWrite(own.root, 0, stored(v, own, 0, false), peer.ID("t-peer")))
	typ.Settle(best.root, false) // the forwarded group fails: none is promoted over our own
	receive(t, typ, v, later, 0)
	require.DeepEqual(t, []bool{true, false, true}, heldStates(t, typ, best, own, later))
}

// Under forward-all nothing is held or put off, and no claim is covered: the scenes of the
// most votes and of the covered aggregate leave every group forwarded, every write made, and the
// spoiled group, which fails, forwarded too.
func TestAggregateRuleForwardAll(t *testing.T) {
	v := loadAggregateVectors(t)
	typ := newRuleType(v, segmentgossip.AggregateRuleForwardAll)
	var gs []*ruleGroup
	for i, bits := range []byte{0b011, 0b110, 0b111, 0b111} {
		g := newRuleGroup(t, v, bits, byte(i), false)
		receive(t, typ, v, g, 0)
		gs = append(gs, g)
	}
	require.DeepEqual(t, []bool{false, false, false, false}, heldStates(t, typ, gs...))
	for i, bits := range []byte{0b0111, 0b0011, 0b0111, 0b1001} {
		g := newRuleGroup(t, v, bits, byte(10+i), false)
		receive(t, typ, v, g, from(1, g.n)...)
		require.Equal(t, true, level2(t, typ, g))
		gs = append(gs, g)
	}
	spoiled := newRuleGroup(t, v, 0b1111, 20, true)
	receive(t, typ, v, spoiled, from(1, spoiled.n)...)
	require.Equal(t, false, level2(t, typ, spoiled))
	gs = append(gs, spoiled)
	require.DeepEqual(t, make([]bool, len(gs)), heldStates(t, typ, gs...))
	for _, g := range gs {
		require.Equal(t, true, typ.SeacastOfferable(g.root))
		require.NotNil(t, typ.SeacastWrite(g.root, 1, stored(v, g, 1, false), peer.ID("t-peer")))
	}
	require.Equal(t, false, typ.Covered(claimWith(t, v, 0b0011)))
	require.Equal(t, 0, len(typ.SeacastReleased()))
}

// Level 2: the type's level 2 is Silver's: it rebuilds the missing chunks from those held and
// checks that the cut is the group's. From V2's chunks less the first two (the even ones stored with
// the claim), the two rebuilt messages decompress to 0x0000 || frame with the vectors' ids, and the
// group passes; a group whose parity is not the code's fails. The node decodes a recorded group at K,
// and a root without a record not at all.
func TestAggregateTypeLevel2(t *testing.T) {
	s := newAggregateTypeScene(t, true, "t-opener")
	var held []uint32
	for i := 2; i < len(s.frames); i++ {
		s.t.Store().Put(s.root, uint32(i), s.stored[i])
		held = append(held, uint32(i))
	}
	require.NotNil(t, s.t.Params().DecodeAtK)
	require.Equal(t, true, s.t.Params().DecodeAtK(s.root))
	require.Equal(t, false, s.t.Params().DecodeAtK(string(bytes.Repeat([]byte{0xEE}, 32))))
	out, ok := s.t.Decode(s.root, held)()
	require.Equal(t, true, ok)
	var rebuilt []uint32
	for i := range out {
		rebuilt = append(rebuilt, i)
	}
	slices.Sort(rebuilt)
	require.DeepEqual(t, []uint32{0, 1}, rebuilt)
	for _, i := range rebuilt {
		require.Equal(t, s.v.Topic, out[i].GetTopic())
		dec, err := snappy.Decode(nil, out[i].GetData())
		require.NoError(t, err)
		require.DeepEqual(t, segmentgossip.Attach(nil, s.frames[i]), dec)
		id, ok := segmentgossip.AggregateMessageID(s.v.Topic, dec)
		require.Equal(t, true, ok)
		require.Equal(t, s.v.MessageIDs[i], hex.EncodeToString([]byte(id)))
	}
	h, ok := s.t.Held(s.root)
	require.Equal(t, true, ok)
	require.Equal(t, false, h)

	typ := newRuleType(s.v, "")
	spoiled := newRuleGroup(t, s.v, 0b111, 0, true)
	receive(t, typ, s.v, spoiled, from(1, spoiled.n)...)
	require.Equal(t, false, level2(t, typ, spoiled))
}

// The rule's names, as --seacast-aggregate-rule takes them: silver, the default, and forward-all.
func TestParseAggregateRule(t *testing.T) {
	for name, want := range map[string]segmentgossip.AggregateRule{
		"":            segmentgossip.AggregateRuleSilver,
		"silver":      segmentgossip.AggregateRuleSilver,
		"forward-all": segmentgossip.AggregateRuleForwardAll,
	} {
		got, err := segmentgossip.ParseAggregateRule(name)
		require.NoError(t, err)
		require.Equal(t, want, got, "%q", name)
	}
	_, err := segmentgossip.ParseAggregateRule("strict")
	require.NotNil(t, err)
}
