package pubsub

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	core "github.com/cskiraly/seacast-go"
	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/core/peer"
)

// seacastNodeRouters are routers on hosts with the SEACAST node, one path topic, seg/col/0.
func seacastNodeRouters(ctx context.Context, hosts []host.Host) []*PubSub {
	topic := "seg/col/0"
	return getGossipsubsOptFn(ctx, hosts, func(int, host.Host) []Option {
		T := &testObjectType{name: "col", params: TypeParams{RNode: 2}, topics: []string{topic}, store: NewMapCellStore(),
			topicOf: func(root string) (string, bool) { return topic, len(root) == haveRootLen }}
		return []Option{
			WithMessageIdFn(seacastTestID),
			WithHaveBitmaps(seacastTestIndex),
			WithPhaseForwarding(func(string) bool { return false }, 2),
			WithSeacast([]ObjectType{T}, nil),
		}
	})
}

var _ core.GossipTargets[peer.ID] = (*nodeBinding)(nil)

// TestSeacastNodeGossipTo: the heartbeat's gossip may offer a group to a peer eligible on the
// group's topic: B, joined to it, while outside A's mesh there; not B in A's mesh, and not C, which
// is not joined to the topic.
func TestSeacastNodeGossipTo(t *testing.T) {
	synctestTest(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		hosts := getDefaultHosts(t, 3)
		psubs := seacastNodeRouters(ctx, hosts)
		topic := "seg/col/0"
		for _, ps := range psubs[:2] {
			if _, err := ps.Subscribe(topic); err != nil {
				t.Fatal(err)
			}
		}
		connect(t, hosts[0], hosts[1])
		connect(t, hosts[0], hosts[2])
		time.Sleep(2 * time.Second)
		B, C := hosts[1].ID(), hosts[2].ID()
		g := seacastGID(strings.Repeat("g", haveRootLen))
		var outside, inMesh, notJoined bool
		joinPushRun(psubs[0], func(gs *GossipSubRouter) {
			delete(gs.mesh[topic], B)
			outside = gs.node.GossipTo(B, g)
			gs.mesh[topic][B] = struct{}{}
			inMesh = gs.node.GossipTo(B, g)
			notJoined = gs.node.GossipTo(C, g)
		})
		if !outside || inMesh || notJoined {
			t.Fatalf("B outside the mesh %v, B in it %v, C not joined %v; want true, false, false", outside, inMesh, notJoined)
		}
	})
}

// TestSeacastNodeCounterFields: the node's counters of an offer passed over for an outstanding ask,
// a deferred retry and drop_offer's two effects feed the router's fields of the same events.
func TestSeacastNodeCounterFields(t *testing.T) {
	var ctr SeacastCounters
	out := nodeCounters(&ctr, nil)
	want := map[string]*atomic.Int64{
		"AskOutstanding": &ctr.AskOutstanding, "RetryDeferred": &ctr.RetryDeferred,
		"PromiseClosedWithOffer": &ctr.F13Closed, "AskDroppedWithOffer": &ctr.F13AskDropped,
	}
	found := 0
	for c := range core.Counters {
		name := core.CounterName(core.Counter(c))
		if w, ok := want[name]; ok {
			found++
			if out[c] != w {
				t.Errorf("the node's %s feeds %p, want %p", name, out[c], w)
			}
		}
	}
	if found != len(want) {
		t.Errorf("%d of the %d counters are the node's", found, len(want))
	}
}

// TestSeacastNodeConfigRules: the node's config takes the router's own rules where the core's
// default differs: a dropped group's queued holdings leave the queues with it, and a peer's gossip
// offers go as one entry, as the router sent a peer's IHAVEs in one RPC.
func TestSeacastNodeConfigRules(t *testing.T) {
	synctestTest(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		ps := seacastNodeRouters(ctx, getDefaultHosts(t, 1))[0]
		var cfg core.Config
		var err error
		joinPushRun(ps, func(gs *GossipSubRouter) { cfg, err = gs.node.config(gs.nodePayloadType()) })
		if err != nil {
			t.Fatal(err)
		}
		if !cfg.DiscardHoldings || !cfg.GossipOneEntry {
			t.Errorf("DiscardHoldings %v, GossipOneEntry %v; want both", cfg.DiscardHoldings, cfg.GossipOneEntry)
		}
	})
}
