package pubsub

import (
	"context"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	pb "github.com/libp2p/go-libp2p-pubsub/pb"
	"github.com/libp2p/go-libp2p-pubsub/timecache"
	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/core/peer"
	"github.com/libp2p/go-libp2p/core/protocol"
)

// seacastTieCell is n routers on one owned topic with every gate closed (HeaderKnown false), the
// pull discipline, promises and parks, the offer table and v0.5's retry, as the harness's cells run
// them; the last router's validator counts its calls, and waits on hold while one is set. Every host
// is connected to the last one.
type seacastTieCell struct {
	pubsubs   []*PubSub
	hosts     []host.Host
	stores    []*MapCellStore
	types     []*testObjectType
	validated atomic.Int64
	hold      atomic.Pointer[chan struct{}]
	breaks    atomic.Int64
	parks     atomic.Int64
}

func newSeacastTieCell(t *testing.T, n int, limits ...SeacastLimits) *seacastTieCell {
	t.Helper()
	c := &seacastTieCell{}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	c.stores = make([]*MapCellStore, n)
	c.types = make([]*testObjectType, n)
	c.hosts = getDefaultHosts(t, n)
	params := DefaultGossipSubParams()
	params.IDontWantMessageThreshold = 1
	c.pubsubs = getGossipsubsOptFn(ctx, c.hosts, func(i int, h host.Host) []Option {
		c.stores[i] = NewMapCellStore()
		T := &testObjectType{name: "col", params: TypeParams{RNode: 2}, topics: []string{"seg/col/0"}, store: c.stores[i], gateClosed: true}
		c.types[i] = T
		opts := []Option{
			WithGossipSubParams(params),
			WithMessageIdFn(seacastTestID),
			WithHaveBitmaps(seacastTestIndex),
			WithPhaseForwarding(func(topic string) bool { return topic != "seg/col/0" }, 2),
			WithIWantDiscipline(200 * time.Millisecond),
			WithIHaveCommitmentPark(1, 400*time.Millisecond, 30*time.Second, &c.breaks, &c.parks),
			WithIHaveParkPerGroup(nil),
			WithOfferTable(nil),
			WithSeacast([]ObjectType{T}, nil),
			WithSpecV05(SpecV05{}, nil),
		}
		if len(limits) > 0 {
			opts = append(opts, WithSeacastLimits(limits[0]))
		}
		return opts
	})
	last := c.pubsubs[n-1]
	if err := last.RegisterTopicValidator("seg/col/0", func(_ context.Context, _ peer.ID, m *Message) ValidationResult {
		c.validated.Add(1)
		if h := c.hold.Load(); h != nil {
			<-*h
		}
		if _, i, ok := seacastTestIndex(seacastTestID(m.Message)); ok && i >= 32 {
			return ValidationReject // level 1: an index the group has not, by the test type's count
		}
		return ValidationAccept
	}); err != nil {
		t.Fatal(err)
	}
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

func (c *seacastTieCell) gs(i int) *GossipSubRouter { return c.pubsubs[i].rt.(*GossipSubRouter) }

func (c *seacastTieCell) read(i int, f func(gs *GossipSubRouter)) {
	gs := c.gs(i)
	done := make(chan struct{})
	gs.p.eval <- func() { f(gs); close(done) }
	<-done
}

// TestSeacastTieDropsQueuedAsks: at the tie of p's copy of a chunk, by either path that ties p (its
// copy kept at the closed gate, and its copy of a chunk another peer's copy of which waits), p's asks
// of that chunk still queued go, in either lane and in any form that names it, the probe's own among
// them, and each closes with the score's pending promise (seacast-lite.md §7.2's filter_entry,
// tied_to_root). p's ask of another chunk and r's asks of the chunk stay, though the chunk's cell was
// probed at r. A later ask of the chunk to p is refused where it is made, and one of another chunk is
// not. On a hand-built router, through the admission (seacastAdmit).
func TestSeacastTieDropsQueuedAsks(t *testing.T) {
	root := strings.Repeat("t", haveRootLen)
	topic := "seg/col/0"
	host := getDefaultHosts(t, 1)[0]
	p, r, s := peer.ID("p"), peer.ID("r"), peer.ID("s")
	six, seven := root+string(byte(6)), root+string(byte(7)) // seacastTestID's form
	sixByIndex, probe := encodeWantV2(root, 6, false, 0), encodeWantV2Probe(root, 6)
	for _, path := range []string{"kept", "another copy"} {
		T := &testObjectType{name: "col", params: TypeParams{RNode: 2}, topics: []string{topic}, gateClosed: true}
		ctr := &SeacastCounters{}
		qp, qr := newRpcQueue(16), newRpcQueue(16)
		gs := &GossipSubRouter{peers: map[peer.ID]protocol.ID{p: GossipSubID_v12, r: GossipSubID_v12}}
		gs.p = &PubSub{host: host, idGen: &msgIDGenerator{Default: seacastTestID, topicGens: map[string]MsgIdFunction{}},
			seenMessages: timecache.NewTimeCache(time.Minute), peers: map[peer.ID]*rpcQueue{p: qp, r: qr},
			maxMessageSize: DefaultMaxMessageSize, maxControlMessageSize: DefaultMaxControlMessageSize}
		gs.have = newHaveState(seacastTestIndex)
		probed := &haveBits{}
		probed.Set(6)
		gs.seacast = &seacast{types: map[string]ObjectType{topic: T}, ctr: ctr, limits: SeacastLimits{PendingPerPeer: 2},
			probeAsks: map[string]struct{}{probe: {}}, probeCells: map[string]*haveBits{root: probed}}
		gt := newGossipTracer()
		gt.atWrite = true
		gs.gossipTracer = gt
		ask := func(q *rpcQueue, urgent bool, ids ...string) {
			rpc := &RPC{RPC: pb.RPC{Control: &pb.ControlMessage{Iwant: []*pb.ControlIWant{{MessageIDs: ids}}}}}
			rpc.size = 10
			push := q.Push
			if urgent {
				push = q.UrgentPush
			}
			if err := push(rpc, false); err != nil {
				t.Fatal(err)
			}
		}
		ask(qp, false, six, seven)
		ask(qp, true, sixByIndex) // a plain WANT, on the urgent lane as seacastAsk sends it
		ask(qp, false, probe)
		ask(qr, false, six)
		ask(qr, false, probe) // the cell probed at r
		gs.seacastAskQueued(p, []string{six, seven, sixByIndex, probe})
		gs.seacastAskQueued(r, []string{six, probe})
		for _, id := range []string{six, seven, sixByIndex} {
			gt.AddPromise(p, []string{id})
		}
		gt.AddPromise(r, []string{six})

		arrive := func(from peer.ID) {
			m := &Message{Message: &pb.Message{Topic: &topic, Data: append([]byte(six), 'x')}, ReceivedFrom: from}
			if gs.seacastAdmit(m, false) {
				t.Fatalf("%s: a copy of a closed gate admitted", path)
			}
		}
		if path == "another copy" {
			arrive(s) // s's copy waits, so p's is another copy of it (seacastTie)
		}
		arrive(p)
		if !gs.seacast.ties.Tied(p, seacastGID(root), 6) || ctr.PendingDup.Load() != map[string]int64{"kept": 0, "another copy": 1}[path] {
			t.Fatalf("%s: p tied %v, another copy %d", path, gs.seacast.ties.Tied(p, seacastGID(root), 6), ctr.PendingDup.Load())
		}

		left := func(q *rpcQueue) (ids []string) {
			q.queueMu.Lock()
			defer q.queueMu.Unlock()
			for _, rpc := range append(slices.Clone(q.queue.priority), q.queue.normal...) {
				for _, w := range rpc.GetControl().GetIwant() {
					ids = append(ids, w.GetMessageIDs()...)
				}
			}
			return ids
		}
		if ids := left(qp); qp.queue.Len() != 1 || !slices.Equal(ids, []string{seven}) {
			t.Errorf("%s: p's queue after the tie: %d RPCs asking %q; want 1 asking %q", path, qp.queue.Len(), ids, []string{seven})
		}
		if ids := left(qr); qr.queue.Len() != 2 || !slices.Equal(ids, []string{six, probe}) {
			t.Errorf("%s: r's queue after p's tie: %d RPCs asking %q; want 2 asking %q", path, qr.queue.Len(), ids, []string{six, probe})
		}
		pending := func(mid string, q peer.ID) bool {
			gt.Lock()
			defer gt.Unlock()
			_, ok := gt.pending[mid][q]
			return ok
		}
		for _, c := range []struct {
			p    peer.ID
			id   string
			want bool
		}{{p, six, false}, {p, sixByIndex, false}, {p, probe, false}, {p, seven, true}, {r, six, true}, {r, probe, true}} {
			if got := gs.seacastAskIsQueued(c.p, c.id); got != c.want {
				t.Errorf("%s: %s's ask %q queued after the tie: %v, want %v", path, string(c.p), c.id, got, c.want)
			}
			if c.id == probe {
				continue // no score promise was made for it
			}
			if got := pending(c.id, c.p); got != c.want {
				t.Errorf("%s: %s's score promise for %q pending after the tie: %v, want %v", path, string(c.p), c.id, got, c.want)
			}
		}

		if gs.seacastAsk(p, root, 6, false, 0) || ctr.AskOutside.Load() != 0 || qp.queue.Len() != 1 {
			t.Errorf("%s: an ask of the tied chunk made after the tie: refused outside may_be_asked %d, queue %d; want refused, 0, 1", path, ctr.AskOutside.Load(), qp.queue.Len())
		}
		if !gs.seacastAsk(p, root, 7, false, 0) || qp.queue.Len() != 2 {
			t.Errorf("%s: an ask of another chunk after the tie not queued: queue %d, want 2", path, qp.queue.Len())
		}
	}
}

// TestSeacastWaitExpiredRegistersNothing: the heartbeat's expiry test of a wait reads the owner and
// the tombstone only, never the types' TopicOf, so a root no wait could name any more (forgotten by
// the window) is not registered again. Waits get their owner before they are stored and go before it
// does, so no flow reaches this: the test calls the function on an unregistered root.
func TestSeacastWaitExpiredRegistersNothing(t *testing.T) {
	synctestTest(t, func(t *testing.T) {
		root := strings.Repeat("x", haveRootLen)
		c := newSeacastTieCell(t, 1)
		var expired, registered bool
		c.read(0, func(gs *GossipSubRouter) {
			gs.seacastAdvanceSlot(3)
			expired = gs.seacastWaitExpired(root)
			_, registered = gs.seacast.roots[root]
		})
		if expired || registered {
			t.Fatalf("an unregistered root: expired %v, registered %v; want false false", expired, registered)
		}
	})
}
