package pubsub

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	pb "github.com/libp2p/go-libp2p-pubsub/pb"
	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/core/peer"
)

// seacastAskCell is n routers on one owned topic with the gate open, the pull discipline (a 200 ms
// window), promises and parks (k = 1, a 400 ms promise), the offer table, v0.5's retry and the
// request ledger, which counts the asks per peer. Every host is connected to the last one, the
// asker.
type seacastAskCell struct {
	pubsubs []*PubSub
	hosts   []host.Host
	breaks  atomic.Int64
	parks   atomic.Int64
}

func newSeacastAskCell(t *testing.T, n int) *seacastAskCell {
	t.Helper()
	c := &seacastAskCell{}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	c.hosts = getDefaultHosts(t, n)
	params := DefaultGossipSubParams()
	params.IDontWantMessageThreshold = 1
	c.pubsubs = getGossipsubsOptFn(ctx, c.hosts, func(i int, h host.Host) []Option {
		T := &testObjectType{name: "col", params: TypeParams{RNode: 2}, topics: []string{"seg/col/0"}, store: NewMapCellStore()}
		return []Option{
			WithGossipSubParams(params),
			WithMessageIdFn(seacastTestID),
			WithHaveBitmaps(seacastTestIndex),
			WithPhaseForwarding(func(topic string) bool { return topic != "seg/col/0" }, 2),
			WithIWantDiscipline(200 * time.Millisecond),
			WithIHaveCommitmentPark(1, 400*time.Millisecond, 30*time.Second, &c.breaks, &c.parks),
			WithIHaveParkPerGroup(nil),
			WithOfferTable(nil),
			WithRequestObservation(),
			WithSpecV05(SpecV05{}, nil),
			WithSeacast([]ObjectType{T}, nil),
		}
	})
	for _, ps := range c.pubsubs {
		if _, err := ps.Subscribe("seg/col/0"); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < n-1; i++ {
		connect(t, c.hosts[i], c.hosts[n-1])
	}
	time.Sleep(2 * time.Second)
	return c
}

func (c *seacastAskCell) gs(i int) *GossipSubRouter { return c.pubsubs[i].rt.(*GossipSubRouter) }

// offerOn sends, from router i to the asker, an IHAVE naming mid on topic.
func (c *seacastAskCell) offerOn(i int, topic, mid string) {
	to := c.hosts[len(c.hosts)-1].ID()
	gs := c.gs(i)
	done := make(chan struct{})
	gs.p.eval <- func() {
		gs.sendRPC(to, rpcWithControl(nil, []*pb.ControlIHave{{TopicID: &topic, MessageIDs: []string{mid}}}, nil, nil, nil, nil), false)
		close(done)
	}
	<-done
	time.Sleep(50 * time.Millisecond)
}

// asksTo counts the asker's asks of mid to peer p, from the request ledger. A chunk's asks count under
// its id and by its index: on the path the asker records no id from an offer, so the asks that follow
// the offerer's (the retry, the last resort, a held-back ask) go by index.
func (c *seacastAskCell) asksTo(mid string, p peer.ID) int {
	n := 0
	forms := []string{mid}
	if root, i, ok := seacastTestIndex(mid); ok {
		forms = append(forms, encodeWant(root, i))
	}
	for _, f := range forms {
		n += c.asksUnder(f, p)
	}
	return n
}

// asksUnder is how many times the cell's last node asked p under mid itself, in that form alone.
func (c *seacastAskCell) asksUnder(mid string, p peer.ID) int {
	gs := c.gs(len(c.hosts) - 1)
	n := 0
	done := make(chan struct{})
	gs.p.eval <- func() {
		if r := gs.reqLedger[mid]; r != nil {
			for _, a := range r.Asks {
				if a.Peer == p {
					n++
				}
			}
		}
		close(done)
	}
	<-done
	return n
}

// eval runs f on router i's goroutine and waits for it.
func (c *seacastAskCell) eval(i int, f func(gs *GossipSubRouter)) {
	gs := c.gs(i)
	done := make(chan struct{})
	gs.p.eval <- func() { f(gs); close(done) }
	<-done
}

// TestSeacastLastResortChunksOnly: B′'s last resort is a rule for chunks (seacast-lite.md §6.1). On a
// stock topic of the same router, P offers B an id outside any group (shorter than a chunk's id
// here) and never answers; the promise breaks and parks P for its ungrouped ids, which share one
// park. The ordinary retry asks a parked peer nothing more, and the park ends PARK_TTL after the
// break. Before B′ was limited to chunks, the last resort asked P once more, at about 810 ms, and
// that ask's broken promise renewed P's park. (A chunk's last resort: TestSeacastNoSecondAskOfAPeer.)
func TestSeacastLastResortChunksOnly(t *testing.T) {
	synctestTest(t, func(t *testing.T) {
		c := newSeacastAskCell(t, 2) // P = 0, B = 1
		const stock = "blocks"
		for _, ps := range c.pubsubs {
			if _, err := ps.Subscribe(stock); err != nil {
				t.Fatal(err)
			}
		}
		time.Sleep(2 * time.Second)
		mid := "a-block-of-20-bytes!" // no group: a chunk's id is 33 bytes in this cell
		P := c.hosts[0].ID()
		start := time.Now()
		c.offerOn(0, stock, mid)
		time.Sleep(3 * time.Second)
		var until time.Time
		c.eval(1, func(gs *GossipSubRouter) {
			if e := gs.parkGroups[P][""]; e != nil {
				until = e.until
			}
		})
		armed := c.gs(1).v05.ctr.LastResortsArmed.Load()
		if n := c.asksTo(mid, P); n != 1 || c.breaks.Load() != 1 || armed != 0 {
			t.Errorf("an ungrouped id's only announcer, parked: %d asks, %d broken promises, %d last resorts armed; want 1 1 0", n, c.breaks.Load(), armed)
		}
		if ends := until.Sub(start); ends <= 30*time.Second || ends > 30*time.Second+600*time.Millisecond {
			t.Errorf("P's park ends %v after the offer, want PARK_TTL after the one break (30 s and the promise)", ends)
		}
	})
}

// TestSeacastStockRetryAsksFree: an id outside any group keeps the ordinary retry, which asks a
// free announcer. On a stock topic P offers B an ungrouped id and is asked; Q offers it inside the
// ask window and is not; the retry after the window passes over P, whose ask is open, and asks Q.
// (A retry that sent such an id to B′, whose lists now keep chunks only, would ask nobody.)
func TestSeacastStockRetryAsksFree(t *testing.T) {
	synctestTest(t, func(t *testing.T) {
		c := newSeacastAskCell(t, 3) // P = 0, Q = 1, B = 2
		const stock = "blocks"
		for _, ps := range c.pubsubs {
			if _, err := ps.Subscribe(stock); err != nil {
				t.Fatal(err)
			}
		}
		time.Sleep(2 * time.Second)
		mid := "another-block-20-byt" // no group: a chunk's id is 33 bytes in this cell
		P, Q := c.hosts[0].ID(), c.hosts[1].ID()
		c.offerOn(0, stock, mid) // about 0 to 50 ms
		c.offerOn(1, stock, mid) // about 50 to 100 ms, inside the window
		if p, q := c.asksTo(mid, P), c.asksTo(mid, Q); p != 1 || q != 0 {
			t.Fatalf("inside the window: asks to P %d, to Q %d; want 1 0", p, q)
		}
		time.Sleep(250 * time.Millisecond) // about 350 ms: the retry ran at about 205 ms
		if p, q := c.asksTo(mid, P), c.asksTo(mid, Q); p != 1 || q != 1 {
			t.Fatalf("after the window: asks to P %d, to Q %d; want 1 1", p, q)
		}
	})
}
