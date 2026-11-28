package pubsub

import (
	"strings"
	"testing"
)

// TestSeacastRootTypePlacesOneClaimant: a root no message has placed is placed by the types'
// TopicOf when one type places it, as before; when two do, it stays unplaced and unregistered, and
// the repair lookup finds no type either. Each case runs several roots, so that the map order of
// the types cannot hide a placement by whichever type comes first.
func TestSeacastRootTypePlacesOneClaimant(t *testing.T) {
	newRouter := func(types ...ObjectType) *GossipSubRouter {
		t.Helper()
		ps := &PubSub{rt: &GossipSubRouter{}}
		for _, o := range []Option{
			WithHaveBitmaps(seacastTestIndex),
			WithPhaseForwarding(func(string) bool { return false }, 2),
			WithSeacast(types, nil),
		} {
			if err := o(ps); err != nil {
				t.Fatal(err)
			}
		}
		return ps.rt.(*GossipSubRouter)
	}
	root := func(i int) string { return strings.Repeat(string(rune('a'+i)), haveRootLen) }
	// Both answer for every root on their first topic (testObjectType's default TopicOf).
	pay := &testObjectType{name: "pay", topics: []string{"seg/pay/0"}}
	agg := &testObjectType{name: "agg", topics: []string{"seg/agg/0"}}

	gs := newRouter(pay)
	for i := 0; i < 8; i++ {
		if T := gs.seacastRootType(root(i)); T != pay || gs.seacast.rootTopic[root(i)] != "seg/pay/0" {
			t.Fatalf("one type: root %d placed under %v on %q, want pay on seg/pay/0", i, T, gs.seacast.rootTopic[root(i)])
		}
	}

	gs = newRouter(pay, agg)
	for i := 0; i < 8; i++ {
		if T := gs.seacastRootType(root(i)); T != nil {
			t.Fatalf("two claimants: root %d placed under %s", i, T.Name())
		}
		if _, registered := gs.seacast.roots[root(i)]; registered {
			t.Fatalf("two claimants: root %d registered", i)
		}
		if T := gs.seacastRepairType(root(i)); T != nil {
			t.Fatalf("two claimants: root %d repaired as %s", i, T.Name())
		}
	}

	// One of the two places only what it knows: the other places every root.
	known := root(0)
	aggKnows := &testObjectType{name: "agg", topics: []string{"seg/agg/0"}, topicOf: func(r string) (string, bool) {
		return "seg/agg/0", r == known
	}}
	gs = newRouter(pay, aggKnows)
	if T := gs.seacastRootType(root(1)); T != pay {
		t.Fatalf("one claimant: an unknown root placed under %v, want pay", T)
	}
	if T := gs.seacastRootType(known); T != nil {
		t.Fatalf("two claimants: the root both place went to %s", T.Name())
	}
}
