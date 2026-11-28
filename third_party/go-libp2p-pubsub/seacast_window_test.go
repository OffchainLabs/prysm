package pubsub

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/core/peer"
)

// seacastWindowCell is two routers on one owned topic, every root of slots placed by the type, B's
// validator counting its calls; A publishes, B is read.
type seacastWindowCell struct {
	a, b       *PubSub
	gsA, gsB   *GossipSubRouter
	stores     []*MapCellStore
	validated  atomic.Int64
	hosts      []host.Host
	breaks     atomic.Int64
	parks      atomic.Int64
	withPull   bool
	pubsubs    []*PubSub
	cancelFunc context.CancelFunc
}

func newSeacastWindowCell(t *testing.T, slots map[string]uint64, withPull bool) *seacastWindowCell {
	t.Helper()
	c := &seacastWindowCell{withPull: withPull}
	ctx, cancel := context.WithCancel(context.Background())
	c.cancelFunc = cancel
	t.Cleanup(cancel)
	c.stores = make([]*MapCellStore, 2)
	c.hosts = getDefaultHosts(t, 2)
	params := DefaultGossipSubParams()
	params.IDontWantMessageThreshold = 1
	c.pubsubs = getGossipsubsOptFn(ctx, c.hosts, func(i int, h host.Host) []Option {
		c.stores[i] = NewMapCellStore()
		T := &testObjectType{name: "col", params: TypeParams{RNode: 2}, topics: []string{"seg/col/0"}, store: c.stores[i], slots: slots}
		opts := []Option{
			WithGossipSubParams(params),
			WithMessageIdFn(seacastTestID),
			WithHaveBitmaps(seacastTestIndex),
			WithPhaseForwarding(func(topic string) bool { return topic != "seg/col/0" }, 2),
		}
		if withPull {
			// The pull discipline, promises and parks, the offer table and v0.5's retry and expiry,
			// as the harness's cells run them: what the window has to drop.
			opts = append(opts,
				WithIWantDiscipline(200*time.Millisecond),
				WithIHaveCommitmentPark(1, 400*time.Millisecond, 30*time.Second, &c.breaks, &c.parks),
				WithIHaveParkPerGroup(nil),
				WithOfferTable(nil),
			)
		}
		opts = append(opts, WithSeacast([]ObjectType{T}, nil))
		if withPull {
			opts = append(opts, WithSpecV05(SpecV05{}, nil))
		}
		return opts
	})
	c.a, c.b = c.pubsubs[0], c.pubsubs[1]
	c.gsA, c.gsB = c.a.rt.(*GossipSubRouter), c.b.rt.(*GossipSubRouter)
	if err := c.b.RegisterTopicValidator("seg/col/0", func(context.Context, peer.ID, *Message) ValidationResult {
		c.validated.Add(1)
		return ValidationAccept
	}); err != nil {
		t.Fatal(err)
	}
	for _, ps := range c.pubsubs {
		if _, err := ps.Subscribe("seg/col/0"); err != nil {
			t.Fatal(err)
		}
	}
	connect(t, c.hosts[0], c.hosts[1])
	time.Sleep(2 * time.Second)
	return c
}

func (c *seacastWindowCell) read(gs *GossipSubRouter, f func()) {
	done := make(chan struct{})
	gs.p.eval <- func() { f(); close(done) }
	<-done
}

func seacastCell(root string, index byte) []byte {
	return append([]byte(root+string(index)), []byte(strings.Repeat("x", 64))...)
}

// TestSeacastWindowMonotone: the node's slot never goes back; and WithSeacastLimits sets the window
// after WithSeacast, refusing a zero window or an order without the path.
func TestSeacastWindowMonotone(t *testing.T) {
	synctestTest(t, func(t *testing.T) {
		c := newSeacastWindowCell(t, map[string]uint64{}, false)
		c.b.SeacastAdvanceSlot(7)
		c.b.SeacastAdvanceSlot(5)
		s, ok := c.b.SeacastSlot()
		if !ok || s != 7 || c.gsB.seacast.ctr.SlotRegress.Load() != 1 {
			t.Fatalf("slot %d %v, regressions %d; want 7 true 1", s, ok, c.gsB.seacast.ctr.SlotRegress.Load())
		}
		if err := WithSeacastLimits(SeacastLimits{PendingPerPeer: 8, LiveWindow: 3})(c.b); err != nil {
			t.Fatal(err)
		}
		var lim SeacastLimits
		c.read(c.gsB, func() { lim = c.gsB.seacast.limits })
		if lim.PendingPerPeer != 8 || lim.LiveWindow != 3 {
			t.Fatalf("limits %+v, want pending 8 window 3", lim)
		}
		if err := WithSeacastLimits(SeacastLimits{PendingPerPeer: 8})(c.b); err == nil {
			t.Fatal("a zero window was accepted")
		}
	})
}

// TestSeacastAdvanceSlotWithRunsOnTheRouter: the hook of SeacastAdvanceSlotWith runs on the router's
// goroutine, after the router took the slot and before the call returns, so nothing else the router
// runs falls between the two advances.
func TestSeacastAdvanceSlotWithRunsOnTheRouter(t *testing.T) {
	synctestTest(t, func(t *testing.T) {
		c := newSeacastWindowCell(t, nil, false)
		var saw uint64
		var hookDone bool
		var probeRan atomic.Bool
		c.b.SeacastAdvanceSlotWith(5, func(slot uint64) {
			saw = c.gsB.seacast.slot
			go func() {
				c.b.eval <- func() { probeRan.Store(true) }
			}()
			synctest.Wait()
			if probeRan.Load() {
				t.Error("the router ran a probe while the hook ran: the hook is not on the router's goroutine")
			}
			hookDone = true
		})
		if !hookDone {
			t.Fatal("the call returned before its hook ran")
		}
		if saw != 5 {
			t.Fatalf("the hook saw the router's slot %d, want 5", saw)
		}
	})
}
