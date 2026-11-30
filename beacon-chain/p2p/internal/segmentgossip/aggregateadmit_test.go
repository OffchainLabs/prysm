package segmentgossip_test

import (
	"bytes"
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/internal/segmentgossip"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/golang/snappy"
	pubsub "github.com/libp2p/go-libp2p-pubsub"
	pubsubpb "github.com/libp2p/go-libp2p-pubsub/pb"
)

// The aggregates' admission before the seen check (pubsub.SeacastAdmitting), as pq-silver f06eaec1c2
// takes a chunk (read_chunk, mod.rs:579-591): "An aggregate's group opens with its claim. A chunk
// without one is of a sender that took this node to have it: not taken, and no fault of the sender."
// A refused copy's id stays unseen, so a later copy with the claim can open the group.
//
// Silver reads a chunk to the end before it takes the next. Prysm validates off the router's
// goroutine, after the router admitted every message of the RPC, so the claim a copy carries is noted
// at its admission: a claimless copy of the group that comes after it, in the same RPC or before the
// claimed copy's validation opened the record, is taken, and the record opens with the noted claim.

// A claimless chunk of a group the type has no record of is refused at admission; a copy with
// the claim is taken, and its claim noted; a claimless copy of a noted group is then taken, and the
// record opens with the noted claim. The first claim noted stands. A group with a record takes any
// copy; a freed group's copies, claimed or not, are refused. A message that is no attached message
// is taken, for validation to judge.
func TestAggregateTypeAdmit(t *testing.T) {
	v := loadAggregateVectors(t)
	typ := newRuleType(v, segmentgossip.AggregateRuleSilver)
	g := newRuleGroup(t, v, 0b111, 0, false)

	require.Equal(t, false, typ.SeacastAdmit(g.root, stored(v, g, 1, false)), "a claimless chunk of an unknown group")
	require.Equal(t, true, typ.SeacastAdmit(g.root, stored(v, g, 0, true)), "a chunk with the claim")
	require.Equal(t, true, typ.SeacastAdmit(g.root, stored(v, g, 1, false)), "a claimless chunk of a noted group")
	other := claimWith(t, v, 0b011)
	require.Equal(t, true, typ.SeacastAdmit(g.root, withClaim(v, g, 2, other)), "a second claim")
	require.Equal(t, true, typ.Open(g.root, v.Topic, nil, g.n, g.k, ruleSender), "the record opens with the noted claim")
	require.DeepEqual(t, g.claim, typ.ClaimOf(g.root), "the first claim noted stands")
	require.Equal(t, true, typ.SeacastAdmit(g.root, stored(v, g, 3, false)), "a claimless chunk of a recorded group")

	h := newRuleGroup(t, v, 0b011, 1, false)
	require.Equal(t, false, typ.Open(h.root, v.Topic, nil, h.n, h.k, ruleSender), "no claim given and none noted")
	_, ok := typ.Held(h.root)
	require.Equal(t, false, ok)

	ended := typ.Ending(v.Input.Slot + 1)
	require.DeepEqual(t, []string{g.root}, ended)
	typ.Advance(v.Input.Slot+1, ended)
	require.Equal(t, false, typ.SeacastAdmit(g.root, stored(v, g, 0, true)), "a freed group's chunk with the claim")
	require.Equal(t, false, typ.SeacastAdmit(g.root, stored(v, g, 1, false)), "a freed group's claimless chunk")

	topic := v.Topic
	junk := &pubsub.Message{Message: &pubsubpb.Message{Data: []byte{0xff, 0xff, 0xff}, Topic: &topic}}
	require.Equal(t, true, typ.SeacastAdmit(h.root, junk), "a message that does not decode")
	plain := &pubsub.Message{Message: &pubsubpb.Message{Data: snappy.Encode(nil, []byte{9, 0, 1}), Topic: &topic}}
	require.Equal(t, true, typ.SeacastAdmit(h.root, plain), "a message that does not split")
	wrong := bytes.Clone(h.claim)
	wrong[0] = 2
	require.Equal(t, false, typ.SeacastAdmit(h.root, withClaim(v, h, 0, wrong)), "a claim of another version is no claim")
}

// The noted claims are a ring of 256, as the freed keys are: of 257 groups noted in order, the
// first is forgotten and its claimless copy refused again, and the second's is taken.
func TestAggregateTypeAdmitNotedRing(t *testing.T) {
	v := loadAggregateVectors(t)
	typ := newRuleType(v, segmentgossip.AggregateRuleSilver)
	g := newRuleGroup(t, v, 0b111, 0, false)
	roots := make([]string, 257)
	for i := range roots {
		roots[i] = string(append(bytes.Repeat([]byte{0xE5}, 30), byte(i>>8), byte(i)))
		require.Equal(t, true, typ.SeacastAdmit(roots[i], stored(v, g, 0, true)), "group %d", i)
	}
	require.Equal(t, false, typ.SeacastAdmit(roots[0], stored(v, g, 1, false)), "the forgotten group")
	require.Equal(t, true, typ.SeacastAdmit(roots[1], stored(v, g, 1, false)), "a group still noted")
}

// withClaim is chunk i of g as a peer sends it with claim as its attachment.
func withClaim(v *aggregateVectors, g *ruleGroup, i int, claim []byte) *pubsub.Message {
	topic := v.Topic
	return &pubsub.Message{Message: &pubsubpb.Message{Data: snappy.Encode(nil, segmentgossip.Attach(claim, g.frames[i])), Topic: &topic}}
}
