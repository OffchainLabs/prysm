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

// counts notes the IHAVE limits' counts for B: offer-bearing frames and asks this heartbeat. On
// S's loop.
func (s *pathScene) counts(when string) {
	frames, asked := s.gs.seacast.ihave.Counts(s.B)
	s.rec.note("%s: frames %d, asks %d", when, frames, asked)
}

func bitsOf(is ...uint32) *haveBits {
	var b haveBits
	for _, i := range is {
		b.Set(i)
	}
	return &b
}

// TestSeacastTraceFrameSubGraftHolding: one RPC from B carries a subscription to traceCol1, a chunk
// of a group on it, a GRAFT for it and B's holding of that group's chunks 0 and 1. S holds chunk 0.
// The trace shows the order the router takes them in: the subscription first (handleIncomingRPC),
// the chunk's validation, then the control, the GRAFT before the holding (HandleRPC), and what S
// sends B on the GRAFT before it reads B's holding.
func TestSeacastTraceFrameSubGraftHolding(t *testing.T) {
	synctestTest(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		root := strings.Repeat("j", haveRootLen)
		s := newPathScene(t, ctx, func(s *pathScene) { s.publish(t, traceCol1, root, 0) })
		s.rec.set(func(r *traceRec) { r.recv, r.events = true, true })
		s.rec.mark("the case: B's subscription, chunk 1, GRAFT and holding {0 1} of the group on "+traceCol1+", in one RPC", true)
		traceOn(s.gs, func() {
			topic := traceCol1
			sub := true
			_, mesh := s.gs.mesh[topic][s.B]
			s.rec.note("before: B in S's mesh on %s %v", topic, mesh)
			s.gs.p.handleIncomingRPC(&RPC{RPC: pb.RPC{
				Subscriptions: []*pb.RPC_SubOpts{{Subscribe: &sub, Topicid: &topic}},
				Publish:       []*pb.Message{{Data: seacastCell(root, 1), Topic: &topic}},
				Control: &pb.ControlMessage{
					Graft:     []*pb.ControlGraft{{TopicID: &topic}},
					Idontwant: []*pb.ControlIDontWant{{MessageIDs: []string{encodeHave(root, bitsOf(0, 1))}}},
				},
			}, from: s.B})
			_, subscribed := s.gs.p.topics[topic][s.B]
			_, mesh = s.gs.mesh[topic][s.B]
			s.rec.note("after the RPC: B subscribed %v, in S's mesh %v; S's record of B's holding: 0 %v, 1 %v", subscribed, mesh,
				s.gs.havePeerHolds(s.B, root, 0), s.gs.havePeerHolds(s.B, root, 1))
		})
		time.Sleep(50 * time.Millisecond)
		traceIdle(s.gs, s.queue())
		s.rec.check(t, "frame-sub-graft-holding", "# A subscription, a chunk, a GRAFT and a holding in one RPC (seacast_trace_frame_test.go, TestSeacastTraceFrameSubGraftHolding).\n"+
			"# Lines: recv is the RPC S takes from B; admit, drop and written are S's sends to B; validate, deliver and mesh are S's events.\n")
	})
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

// TestSeacastTraceFrameMixedOffers: one IHAVE frame from B offers a stock message and a chunk, with
// one ask left (MaxIHaveLength 1 at S). With the stock candidate allowed, it takes the ask and the
// chunk is held back; with it refused (asked of another peer within the ask discipline), the chunk
// takes the ask.
func TestSeacastTraceFrameMixedOffers(t *testing.T) {
	for _, refused := range []bool{false, true} {
		name := "frame-mixed-stock-allowed"
		if refused {
			name = "frame-mixed-stock-refused"
		}
		t.Run(name, func(t *testing.T) {
			synctestTest(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				root := strings.Repeat("m", haveRootLen)
				const stockID = "stock-message"
				s := newPathScene(t, ctx, nil)
				s.rec.mark("the case: one frame offering a stock message and chunk 0 of a group, one ask left", true)
				traceOn(s.gs, func() {
					s.counts("before")
					s.gs.params.MaxIHaveLength = 1
					if refused {
						s.gs.iwantAsked[stockID] = time.Now()
						s.rec.note("the stock message asked of another peer just now")
					}
					stock, col := traceStock, traceCol0
					s.gs.HandleRPC(&RPC{RPC: pb.RPC{Control: &pb.ControlMessage{Ihave: []*pb.ControlIHave{
						{TopicID: &stock, MessageIDs: []string{stockID}},
						{TopicID: &col, MessageIDs: []string{encodeHave(root, bitsOf(0))}},
					}}}, from: s.B})
					_, g, i, _ := s.gs.pullChunk(root + string([]byte{0}))
					_, stockHeld := s.gs.seacast.heldBack[stockID][s.B]
					s.rec.note("held back: chunk 0 %v, the stock message %v", s.gs.pull.held.Holds(g, i), stockHeld)
					s.counts("after")
				})
				traceIdle(s.gs, s.queue())
				s.rec.check(t, name, "# Stock and protocol offers in one frame, one ask left (seacast_trace_frame_test.go, TestSeacastTraceFrameMixedOffers/"+name+").\n")
			})
		})
	}
}

// TestSeacastTraceFrameTwoHaves: one IHAVE frame from B offers chunks 0 and 1 of a group, with one
// ask left. The router draws the order (a shuffle), so the trace names the chunks by role: a is the
// one asked, b the one held back.
func TestSeacastTraceFrameTwoHaves(t *testing.T) {
	synctestTest(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		root := strings.Repeat("n", haveRootLen)
		s := newPathScene(t, ctx, nil)
		s.rec.set(func(r *traceRec) { r.roles = true })
		s.rec.mark("the case: one frame offering chunks 0 and 1, one ask left", true)
		traceOn(s.gs, func() {
			s.gs.params.MaxIHaveLength = 1
			col := traceCol0
			s.gs.HandleRPC(&RPC{RPC: pb.RPC{Control: &pb.ControlMessage{Ihave: []*pb.ControlIHave{
				{TopicID: &col, MessageIDs: []string{encodeHave(root, bitsOf(0, 1))}},
			}}}, from: s.B})
			s.counts("after")
			var held []string
			for i := uint32(0); i < 2; i++ {
				_, g, gi, _ := s.gs.pullChunk(root + string([]byte{byte(i)}))
				if s.gs.pull.held.Holds(g, gi) {
					s.rec.mu.Lock()
					held = append(held, s.rec.index(root, i))
					s.rec.mu.Unlock()
				}
			}
			s.rec.note("held back [%s]", strings.Join(held, " "))
		})
		traceIdle(s.gs, s.queue())
		s.rec.check(t, "frame-two-haves", "# Two offers in one frame, one ask left (seacast_trace_frame_test.go, TestSeacastTraceFrameTwoHaves).\n"+
			"# Roles: a is the chunk asked, b the one held back; which index each is, the router draws.\n")
	})
}

// TestSeacastTraceFrameNoEligible: an IHAVE frame from B whose only offer S already holds: no
// candidate. The trace records whether the frame still counts against the offer-bearing frames.
func TestSeacastTraceFrameNoEligible(t *testing.T) {
	synctestTest(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		root := strings.Repeat("p", haveRootLen)
		s := newPathScene(t, ctx, func(s *pathScene) { s.publish(t, traceCol0, root, 0) })
		s.rec.mark("the case: a frame offering only chunk 0, which S holds", true)
		traceOn(s.gs, func() {
			s.counts("before")
			col := traceCol0
			s.gs.HandleRPC(&RPC{RPC: pb.RPC{Control: &pb.ControlMessage{Ihave: []*pb.ControlIHave{
				{TopicID: &col, MessageIDs: []string{encodeHave(root, bitsOf(0))}},
			}}}, from: s.B})
			s.counts("after")
		})
		traceIdle(s.gs, s.queue())
		s.rec.check(t, "frame-no-eligible", "# An offer with no eligible candidate (seacast_trace_frame_test.go, TestSeacastTraceFrameNoEligible).\n")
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
