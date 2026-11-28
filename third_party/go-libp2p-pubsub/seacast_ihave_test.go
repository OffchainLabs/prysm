package pubsub

import (
	"context"
	"fmt"
	"testing"
	"time"

	pb "github.com/libp2p/go-libp2p-pubsub/pb"
	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/core/peer"
)

// newSeacastIHaveCell is the ask cell (seacast_ask_test.go) with B's gossipsub parameters changed
// by mod: the two IHAVE limits set low enough to reach within a heartbeat, and B's heartbeat at
// 5 s, so that none falls between the offers of a case (the counters reset at the heartbeat).
func newSeacastIHaveCell(t *testing.T, mod func(*GossipSubParams), extra ...Option) *seacastAskCell {
	t.Helper()
	c := &seacastAskCell{}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	c.hosts = getDefaultHosts(t, 2)
	c.pubsubs = getGossipsubsOptFn(ctx, c.hosts, func(i int, h host.Host) []Option {
		params := DefaultGossipSubParams()
		params.IDontWantMessageThreshold = 1
		if i == 1 {
			params.HeartbeatInterval = 5 * time.Second
			mod(&params)
		}
		T := &testObjectType{name: "col", params: TypeParams{RNode: 2}, topics: []string{"seg/col/0"}, store: NewMapCellStore()}
		return append([]Option{
			WithGossipSubParams(params),
			WithMessageIdFn(seacastTestID),
			WithHaveBitmaps(seacastTestIndex),
			WithPhaseForwarding(func(topic string) bool { return topic != "seg/col/0" }, 2),
			WithIWantDiscipline(200 * time.Millisecond),
			WithIHaveCommitmentPark(1, 400*time.Millisecond, 30*time.Second, &c.breaks, &c.parks),
			WithIHaveParkPerGroup(nil),
			WithOfferTable(nil),
			WithRequestObservation(),
			WithSeacast([]ObjectType{T}, nil),
		}, extra...)
	})
	for _, ps := range c.pubsubs {
		if _, err := ps.Subscribe("seg/col/0"); err != nil {
			t.Fatal(err)
		}
	}
	connect(t, c.hosts[0], c.hosts[1])
	time.Sleep(2 * time.Second)
	return c
}

// read runs f on router i's goroutine and waits for it.
func (c *seacastAskCell) read(i int, f func(*GossipSubRouter)) {
	gs := c.gs(i)
	done := make(chan struct{})
	gs.p.eval <- func() { f(gs); close(done) }
	<-done
}

// TestSeacastIHaveCountsGoWithConnection: a peer's IHAVE counts are its connection's
// (seacast-lite.md §8.1): when it goes, they go, and a peer reconnecting within the heartbeat starts
// from none. Another peer's stay. The connection closes for real, and its stream's teardown reaches
// the router.
func TestSeacastIHaveCountsGoWithConnection(t *testing.T) {
	synctestTest(t, func(t *testing.T) {
		c := newSeacastIHaveCell(t, func(*GossipSubParams) {}, WithSpecV05(SpecV05{}, nil))
		A, P := c.hosts[0].ID(), peer.ID("another")
		var af, aa, pf, pa int
		c.read(1, func(gs *GossipSubRouter) {
			for _, q := range []peer.ID{A, P} {
				gs.seacast.ihave.Frame(q)
				gs.seacast.ihave.Ask(q)
			}
		})
		if err := c.hosts[1].Network().ClosePeer(A); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Second) // within B's 5 s heartbeat, which would clear the counts anyway
		c.read(1, func(gs *GossipSubRouter) {
			af, aa = gs.seacast.ihave.Counts(A)
			pf, pa = gs.seacast.ihave.Counts(P)
		})
		if af != 0 || aa != 0 || pf != 1 || pa != 1 {
			t.Fatalf("after A's connection went: A's frames %d and asks %d, the other's %d and %d; want 0 0 1 1", af, aa, pf, pa)
		}
	})
}

// TestSeacastIHaveStockKeepsAllowanceCut: on a router with the path, ids outside any group keep the
// stock rule. With MaxIHaveLength 1 at B, A offers two such ids, x and y, in one IHAVE, and x is in
// flight from another peer (the pull discipline refuses it). The allowance is cut before the policies:
// drawn first, x takes the one ask allowed, is refused, and y is held back; drawn second, y is asked.
// So y is asked at once in some rounds and not in others. Asked per candidate, as a chunk is, y would
// be asked in every round. The rounds fall a heartbeat apart, so the limits start again for each. A
// holds neither id, so an ask of it breaks its promise and parks A, for every stock id: each round
// starts with A's park lifted, and drops what it held back, which the heartbeat would ask of A.
func TestSeacastIHaveStockKeepsAllowanceCut(t *testing.T) {
	synctestTest(t, func(t *testing.T) {
		c := newSeacastIHaveCell(t, func(p *GossipSubParams) { p.MaxIHaveLength = 1 }, WithSpecV05(SpecV05{}, nil))
		A, B := c.hosts[0].ID(), c.hosts[1].ID()
		topic := "seg/col/0"
		const rounds = 32
		asked, held := 0, 0
		for k := range rounds {
			x, y := fmt.Sprintf("stock x %02d", k), fmt.Sprintf("stock y %02d", k)
			c.read(1, func(gs *GossipSubRouter) {
				delete(gs.parkGroups, A)
				gs.iwantAsked[x] = time.Now() // asked of another peer now
			})
			c.read(0, func(gsA *GossipSubRouter) {
				gsA.sendRPC(B, rpcWithControl(nil, []*pb.ControlIHave{{TopicID: &topic, MessageIDs: []string{x}}, {TopicID: &topic, MessageIDs: []string{y}}}, nil, nil, nil, nil), false)
			})
			time.Sleep(50 * time.Millisecond)
			if n := c.asksTo(x, A); n != 0 {
				t.Fatalf("round %d: x, in flight, asked %d times", k, n)
			}
			n := c.asksTo(y, A)
			asked += n
			c.read(1, func(gs *GossipSubRouter) {
				_, hx := gs.seacast.heldBack[x]
				_, hy := gs.seacast.heldBack[y]
				if hy {
					held++
				}
				// x drawn first: refused, and y past the allowance, held back. y drawn first: asked,
				// and x held back.
				if !(n == 0 && !hx && hy) && !(n == 1 && hx && !hy) {
					t.Errorf("round %d: y asked %d, x held back %v, y held back %v; want 0 false true or 1 true false", k, n, hx, hy)
				}
				delete(gs.seacast.heldBack, x)
				delete(gs.seacast.heldBack, y)
			})
			time.Sleep(5200 * time.Millisecond) // B's heartbeat: the limits start again
		}
		if asked == 0 || held == 0 || asked+held != rounds {
			t.Fatalf("y asked at once in %d of %d rounds, held back in %d; want some of each, together all", asked, rounds, held)
		}
	})
}
