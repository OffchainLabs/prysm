package pubsub

import (
	"context"
	"strings"
	"testing"
	"time"

	pb "github.com/libp2p/go-libp2p-pubsub/pb"
	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/core/peer"
)

// --- One frame's parts, in the order the router takes them ---

const (
	traceCol0  = "seg/col/0"
	traceCol1  = "seg/col/1"
	traceStock = "stock"
)

// pathScene is two routers on SEACAST's path: S (router 0), traced toward B (router 1), and one
// object type over two topics, traceCol0 and traceCol1, beside a stock topic. Both routers have
// subscribed to traceCol0 and the stock topic; S has also subscribed to traceCol1, B has only
// joined it. The core pulls (the park per group and the offer table, as in v05Base). S's store is
// st and its object type T; filter, when set, is S's peer filter. extra adds options to router i.
type pathScene struct {
	rec    *traceRec
	ctr    *SpecV05Counters
	hosts  []host.Host
	psubs  []*PubSub
	tps    map[string][]*Topic
	gs     *GossipSubRouter
	B      peer.ID
	st     *MapCellStore
	T      *testObjectType
	filter func(p peer.ID, topic string) bool
}

func newPathScene(t *testing.T, ctx context.Context, early func(s *pathScene), extra ...func(i int) []Option) *pathScene {
	s := &pathScene{rec: newTraceRec(), ctr: &SpecV05Counters{}, tps: map[string][]*Topic{}}
	s.rec.id = seacastTestID
	s.rec.detail = true
	s.hosts = v05Hosts(t, 2, 20, 25*time.Millisecond)
	s.B = s.hosts[1].ID()
	s.rec.to = s.B
	params := DefaultGossipSubParams()
	params.IDontWantMessageThreshold = 1
	params.Dlazy = 0
	params.GossipFactor = 0
	onPath := func(tp string) bool { return tp == traceCol0 || tp == traceCol1 }
	s.psubs = getGossipsubsOptFn(ctx, s.hosts, func(i int, _ host.Host) []Option {
		st := NewMapCellStore()
		if i == 0 {
			s.st = st
		}
		T := &testObjectType{name: "col", params: TypeParams{RNode: 2}, topics: []string{traceCol0, traceCol1}, store: st}
		if i == 0 {
			s.T = T
		}
		opts := []Option{
			WithGossipSubParams(params), WithMessageSignaturePolicy(StrictNoSign), WithNoAuthor(),
			WithMessageIdFn(seacastTestID), WithHaveBitmaps(seacastTestIndex), WithHaveAnnounceBitmaps(),
			WithPhaseForwarding(func(tp string) bool { return !onPath(tp) }, 2),
			WithIWantDiscipline(200 * time.Millisecond),
			// The core's pull (pullOn): the park per group, its promise, the offer table.
			WithIHaveCommitmentPark(1, 400*time.Millisecond, 30*time.Second, nil, nil),
			WithIHaveParkPerGroup(nil),
			WithOfferTable(nil),
			WithSeacast([]ObjectType{T}, nil),
			WithSpecV05(SpecV05{OfferSkipped: true}, s.ctr),
		}
		if i == 0 {
			opts = append(opts, WithRawTracer(s.rec), WithPeerFilter(func(p peer.ID, topic string) bool {
				if s.filter != nil {
					return s.filter(p, topic)
				}
				return true
			}))
		}
		for _, f := range extra {
			opts = append(opts, f(i)...)
		}
		return opts
	})
	s.gs = s.psubs[0].rt.(*GossipSubRouter)
	for _, topic := range []string{traceCol0, traceCol1, traceStock} {
		for i, ps := range s.psubs {
			tp, err := ps.Join(topic)
			if err != nil {
				t.Fatal(err)
			}
			s.tps[topic] = append(s.tps[topic], tp)
			if topic == traceCol1 && i == 1 {
				continue // B joins traceCol1 without subscribing
			}
			sub, err := tp.Subscribe()
			if err != nil {
				t.Fatal(err)
			}
			go func() {
				for {
					if _, err := sub.Next(ctx); err != nil {
						return
					}
				}
			}()
		}
	}
	if early != nil {
		early(s)
	}
	connectAll(t, s.hosts)
	time.Sleep(2 * time.Second)
	s.psubs[0].sendDelay.Store(int64(traceWriteHold))
	return s
}

// publish publishes chunks of root at S on topic, as one batch.
func (s *pathScene) publish(t *testing.T, topic, root string, chunks ...byte) {
	ctx := context.Background()
	var batch MessageBatch
	for _, i := range chunks {
		if err := s.tps[topic][0].AddToBatch(ctx, &batch, seacastCell(root, i)); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.psubs[0].PublishBatch(&batch); err != nil {
		t.Fatal(err)
	}
}

func (s *pathScene) queue() *rpcQueue {
	var q *rpcQueue
	traceOn(s.gs, func() { q = s.gs.p.peers[s.B] })
	return q
}

func bitsOf(is ...uint32) *haveBits {
	var b haveBits
	for _, i := range is {
		b.Set(i)
	}
	return &b
}

// TestSeacastTraceFrameGraftRefused: B's GRAFT for traceCol1 while S holds a backoff for B there.
// The router refuses it with a PRUNE, and nothing of SEACAST's goes with it.
func TestSeacastTraceFrameGraftRefused(t *testing.T) {
	synctestTest(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		root := strings.Repeat("k", haveRootLen)
		s := newPathScene(t, ctx, func(s *pathScene) { s.publish(t, traceCol1, root, 0) })
		s.rec.set(func(r *traceRec) { r.recv, r.events = true, true })
		s.rec.mark("the case: B's GRAFT on "+traceCol1+" during a backoff", true)
		traceOn(s.gs, func() {
			topic := traceCol1
			s.gs.addBackoff(s.B, topic, false)
			s.gs.HandleRPC(&RPC{RPC: pb.RPC{Control: &pb.ControlMessage{
				Graft: []*pb.ControlGraft{{TopicID: &topic}},
			}}, from: s.B})
			_, mesh := s.gs.mesh[topic][s.B]
			s.rec.note("after: B in S's mesh %v", mesh)
		})
		traceIdle(s.gs, s.queue())
		s.rec.check(t, "frame-graft-refused", "# A refused GRAFT (seacast_trace_frame_test.go, TestSeacastTraceFrameGraftRefused).\n")
	})
}

// TestSeacastTraceFramePlainThenProbe: B asks S for chunk 0 by its id, then probes the same index.
// S holds the chunk.
func TestSeacastTraceFramePlainThenProbe(t *testing.T) {
	synctestTest(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		root := strings.Repeat("q", haveRootLen)
		s := newPathScene(t, ctx, func(s *pathScene) { s.publish(t, traceCol0, root, 0) })
		s.rec.set(func(r *traceRec) { r.recv = true })
		s.rec.mark("the case: a plain ask for chunk 0, then a probe of index 0", true)
		ask := func(mid string) {
			traceOn(s.gs, func() {
				rpc := &RPC{RPC: pb.RPC{Control: &pb.ControlMessage{Iwant: []*pb.ControlIWant{{MessageIDs: []string{mid}}}}}, from: s.B}
				s.gs.p.tracer.RecvRPC(rpc)
				s.gs.HandleRPC(rpc)
			})
			traceIdle(s.gs, s.queue())
		}
		ask(root + string([]byte{0}))
		ask(encodeWantV2Probe(root, 0))
		traceOn(s.gs, func() {
			s.rec.note("S's record of B's holding of chunk 0: %v; served from the store (counter) %d", s.gs.havePeerHolds(s.B, root, 0),
				s.gs.seacast.ctr.ServedFromStore.Load())
		})
		s.rec.check(t, "frame-plain-then-probe", "# A plain ask, then a probe of the same index (seacast_trace_frame_test.go, TestSeacastTraceFramePlainThenProbe).\n")
	})
}

// TestSeacastTraceFrameStoreWireTopic: S's message cache misses an asked chunk and its store has it,
// under the type's other topic (traceCol1, as on the other side of a fork boundary), while the group
// is placed on traceCol0. The trace records the lookup, the count, the topic the peer filter is
// asked about and the answer's topic.
func TestSeacastTraceFrameStoreWireTopic(t *testing.T) {
	synctestTest(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		root := strings.Repeat("r", haveRootLen)
		s := newPathScene(t, ctx, nil)
		s.rec.set(func(r *traceRec) { r.recv, r.topics = true, true })
		mid := root + string([]byte{0})
		s.rec.mark("the case: an ask for chunk 0, in S's store under "+traceCol1+", the group placed on "+traceCol0, true)
		traceOn(s.gs, func() {
			s.gs.seacastPlaceRoot(traceCol0, root)
			topic := traceCol1
			s.st.Put(root, 0, &Message{Message: &pb.Message{Data: seacastCell(root, 0), Topic: &topic}})
			_, _, inCache := s.gs.mcache.GetForPeer(mid, s.B)
			s.rec.note("in S's message cache %v; the group's placement %s", inCache, s.gs.seacast.rootTopic[root])
			s.filter = func(p peer.ID, topic string) bool {
				if p == s.B {
					s.rec.note("peer filter asked about %s", topic)
				}
				return true
			}
			rpc := &RPC{RPC: pb.RPC{Control: &pb.ControlMessage{Iwant: []*pb.ControlIWant{{MessageIDs: []string{mid}}}}}, from: s.B}
			s.gs.p.tracer.RecvRPC(rpc)
			s.gs.HandleRPC(rpc)
			s.filter = nil
			s.rec.note("served from the store (counter) %d", s.gs.seacast.ctr.ServedFromStore.Load())
		})
		traceIdle(s.gs, s.queue())
		s.rec.check(t, "frame-store-wire-topic", "# A cache miss answered from the store under another topic (seacast_trace_frame_test.go, TestSeacastTraceFrameStoreWireTopic).\n")
	})
}
