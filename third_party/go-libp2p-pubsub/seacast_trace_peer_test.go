package pubsub

import (
	"context"
	"strings"
	"testing"
	"time"

	pb "github.com/libp2p/go-libp2p-pubsub/pb"
	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/core/network"
	"github.com/libp2p/go-libp2p/core/peer"
)

// --- A peer's queue and streams: before the queue, the hello, an incoming close, a replaced queue ---

// v05Scene is two routers on the v05 fixture: S (router 0), traced toward B (router 1), with
// opts added to S's options, and the frames of root S publishes before they connect (so S holds
// them and B doesn't). B has subscribed to "t".
type v05Scene struct {
	rec    *traceRec
	ctr    *SpecV05Counters
	hosts  []host.Host
	psubs  []*PubSub
	topics []*Topic
	gs     *GossipSubRouter
	B      peer.ID
}

// traceWriteHold is the send delay the scenes keep on S's writer between the cases' own holds. The
// router traces an admitted RPC after its push, so an idle writer could write it before the admit
// line; held for a moment of virtual time, the writer writes only once the router's loop is idle.
const traceWriteHold = time.Millisecond

func newV05Scene(t *testing.T, ctx context.Context, rules SpecV05, root string, early int, before func(s *v05Scene), opts ...Option) *v05Scene {
	s := &v05Scene{rec: newTraceRec(), ctr: &SpecV05Counters{}}
	s.hosts = v05Hosts(t, 2, 20, 25*time.Millisecond)
	s.B = s.hosts[1].ID()
	s.rec.to = s.B
	s.psubs = getGossipsubsOptFn(ctx, s.hosts, func(i int, _ host.Host) []Option {
		o := append(v05Base(nil), WithSpecV05(rules, s.ctr), WithPeerOutboundQueueSize(8))
		if i == 0 {
			o = append(o, WithRawTracer(s.rec))
			o = append(o, opts...)
		}
		return o
	})
	s.gs = s.psubs[0].rt.(*GossipSubRouter)
	s.topics = v05Join(t, s.psubs)
	newV05Collect(ctx, t, s.topics)
	if early > 0 {
		var batch MessageBatch
		for i := 0; i < early; i++ {
			if err := s.topics[0].AddToBatch(ctx, &batch, v05Frame(root, byte(i))); err != nil {
				t.Fatal(err)
			}
		}
		if err := s.psubs[0].PublishBatch(&batch); err != nil {
			t.Fatal(err)
		}
	}
	if before != nil {
		before(s)
	}
	connectAll(t, s.hosts)
	time.Sleep(1500 * time.Millisecond)
	s.psubs[0].sendDelay.Store(int64(traceWriteHold))
	return s
}

// waitFor is a barrier: it returns once the trace has the line, in virtual time, or fails after
// limit.
func (r *traceRec) waitFor(t *testing.T, line string, limit time.Duration) {
	t.Helper()
	r.waitForN(t, line, 1, limit)
}

// waitForN is waitFor for the line's nth occurrence.
func (r *traceRec) waitForN(t *testing.T, line string, n int, limit time.Duration) {
	t.Helper()
	for end := time.Now().Add(limit); time.Now().Before(end); time.Sleep(time.Millisecond) {
		r.mu.Lock()
		seen := 0
		for _, l := range r.lines {
			if l == line {
				seen++
			}
		}
		r.mu.Unlock()
		if seen >= n {
			return
		}
	}
	t.Fatalf("no %q (occurrence %d) within %v", line, n, limit)
}

// traceStream is h's open pubsub stream to p in the direction dir.
func traceStream(t *testing.T, h host.Host, p peer.ID, dir network.Direction) network.Stream {
	t.Helper()
	for _, c := range h.Network().ConnsToPeer(p) {
		for _, st := range c.GetStreams() {
			if st.Stat().Direction == dir && strings.Contains(string(st.Protocol()), "meshsub") {
				return st
			}
		}
	}
	t.Fatalf("no %v pubsub stream to %s", dir, p)
	return nil
}

// TestSeacastTraceRecvBeforeQueue: a subscription and an answerable ask arrive from B while S has
// no outgoing queue to B (as when B's stream is handled before S's pending peers are). The test
// takes the queue away for that one RPC, on S's loop. The subscription is recorded; the answer is
// dropped with the whole reply, and nothing is owed (there is no queue to owe it on).
func TestSeacastTraceRecvBeforeQueue(t *testing.T) {
	synctestTest(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		root := strings.Repeat("a", 32)
		s := newV05Scene(t, ctx, SpecV05All, root, 1, nil)
		s.rec.mark("the case: B's subscription to t2 and ask for chunk 0, with no queue to B", true)
		traceOn(s.gs, func() {
			q := s.gs.p.peers[s.B]
			delete(s.gs.p.peers, s.B)
			topic2 := "t2"
			sub := true
			s.gs.p.handleIncomingRPC(&RPC{RPC: pb.RPC{
				Subscriptions: []*pb.RPC_SubOpts{{Subscribe: &sub, Topicid: &topic2}},
				Control:       &pb.ControlMessage{Iwant: []*pb.ControlIWant{{MessageIDs: []string{testMid(root, 0)}}}},
			}, from: s.B})
			_, subscribed := s.gs.p.topics["t2"][s.B]
			s.rec.note("B subscribed to t2 at S: %v", subscribed)
			s.gs.p.peers[s.B] = q
			s.rec.owedNote(q)
		})
		s.rec.note("answers owed (counter) %d", s.ctr.AnswersOwed.Load())
		s.rec.check(t, "recv-before-queue", "# A subscription and an ask before the outgoing queue exists (seacast_trace_peer_test.go, TestSeacastTraceRecvBeforeQueue).\n")
	})
}

// TestSeacastTraceHello: S's queue to B is full from the moment it is made (the test fills it in
// the queue hook, before the stream opens), and the hello still goes first: it is handed to the
// writer apart from the queue and takes none of its places. Then the writer pops the queue.
func TestSeacastTraceHello(t *testing.T) {
	synctestTest(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		var filled int
		s := newV05Scene(t, ctx, SpecV05All, "", 0, func(s *v05Scene) {
			s.rec.mark("the case: the queue to B full before its stream opens", true)
			traceOn(s.gs, func() {
				hook := s.gs.p.queueHooks
				s.gs.p.queueHooks = func(q *rpcQueue) {
					if hook != nil {
						hook(q)
					}
					if q.peer != s.B {
						return
					}
					for {
						if err := q.Push(traceFiller("t"), false); err != nil {
							break
						}
						filled++
					}
					n, c := q.Occupancy()
					s.rec.note("queue made and filled directly (no admit lines): occupancy %d of %d", n, c)
				}
			})
		})
		var q *rpcQueue
		traceOn(s.gs, func() { q = s.gs.p.peers[s.B] })
		traceIdle(s.gs, q)
		var sees bool
		gsB := s.psubs[1].rt.(*GossipSubRouter)
		S := s.hosts[0].ID()
		traceOn(gsB, func() { _, sees = gsB.p.topics["t"][S] })
		s.rec.note("fillers pushed %d; B has S subscribed to t: %v", filled, sees)
		s.rec.check(t, "hello", "# The hello and a full queue (seacast_trace_peer_test.go, TestSeacastTraceHello).\n"+
			"# The hello is the first written line; it has no admit line.\n")
	})
}

// TestSeacastTraceIncomingClose: S's incoming stream from B closes alone (the test runs S's
// handling of that event on its loop; B's outgoing side is left as it is). Then S publishes a
// frame of the group on t.
func TestSeacastTraceIncomingClose(t *testing.T) {
	synctestTest(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		root := strings.Repeat("a", 32)
		s := newV05Scene(t, ctx, SpecV05All, root, 0, nil)
		in := traceStream(t, s.hosts[0], s.B, network.DirInbound)
		state := func(when string) {
			traceOn(s.gs, func() {
				_, sub := s.gs.p.topics["t"][s.B]
				_, mesh := s.gs.mesh["t"][s.B]
				_, q := s.gs.p.peers[s.B]
				s.rec.note("%s: B subscribed to t %v, in the mesh %v, queue %v", when, sub, mesh, q)
			})
		}
		s.rec.mark("the case: S's incoming stream from B closes alone", true)
		state("before")
		traceOn(s.gs, func() { s.gs.p.onClosedIncomingStream(s.B, in.Protocol()) })
		state("after")
		s.rec.mark("S publishes chunk 0 of the group", false)
		var batch MessageBatch
		if err := s.topics[0].AddToBatch(ctx, &batch, v05Frame(root, 0)); err != nil {
			t.Fatal(err)
		}
		if err := s.psubs[0].PublishBatch(&batch); err != nil {
			t.Fatal(err)
		}
		time.Sleep(50 * time.Millisecond)
		var q *rpcQueue
		traceOn(s.gs, func() { q = s.gs.p.peers[s.B] })
		traceIdle(s.gs, q)
		state("at the end")
		s.rec.check(t, "incoming-close", "# An incoming stream closed alone (seacast_trace_peer_test.go, TestSeacastTraceIncomingClose).\n")
	})
}

// TestSeacastTraceQueueReplaced: S asks B for an offered chunk; the ask is written on S's queue to
// B, and the test holds that queue's write report. S's outgoing stream is then reset while the
// peers stay connected, so S replaces the queue and opens a new stream. The held report is then
// delivered: from a queue no longer B's, it opens no promise. In "report-first" the report is
// delivered before the reset, for comparison.
func TestSeacastTraceQueueReplaced(t *testing.T) {
	for _, late := range []bool{false, true} {
		name := "queue-replaced-report-first"
		if late {
			name = "queue-replaced-report-late"
		}
		t.Run(name, func(t *testing.T) {
			synctestTest(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				other := strings.Repeat("b", 32)
				s := newV05Scene(t, ctx, SpecV05All, "", 0, nil)
				var old *rpcQueue
				type report struct {
					mids   []string
					popped uint64
					at     time.Time
				}
				held := make(chan report, 4)
				var deliver func([]string, uint64, time.Time)
				traceOn(s.gs, func() {
					old = s.gs.p.peers[s.B]
					old.queueMu.Lock()
					deliver = old.onAsks
					old.onAsks = func(mids []string, popped uint64, at time.Time) { held <- report{mids, popped, at} }
					old.queueMu.Unlock()
				})
				if deliver == nil {
					t.Fatal("the scene: no ask report hook on the queue")
				}
				s.rec.mark("the case: B offers a chunk, S asks", true)
				topic := "t"
				traceOn(s.gs, func() {
					var offer haveBits
					offer.Set(0)
					s.gs.HandleRPC(&RPC{RPC: pb.RPC{Control: &pb.ControlMessage{
						Ihave: []*pb.ControlIHave{{TopicID: &topic, MessageIDs: []string{encodeHave(other, &offer)}}},
					}}, from: s.B})
				})
				var r report
				select {
				case r = <-held:
				case <-time.After(time.Second):
					t.Fatal("no ask report within 1s")
				}
				s.rec.note("the ask's write report held: %d asks", len(r.mids))
				promises := func(when string) {
					time.Sleep(time.Millisecond)
					traceOn(s.gs, func() {})
					s.rec.note("%s: promises opened at write (counters): score %d, park %d", when,
						s.ctr.ScorePromisesAtWrite.Load(), s.ctr.PromisesAtWrite.Load())
				}
				if !late {
					deliver(r.mids, r.popped, r.at)
					promises("the report delivered")
				}
				s.rec.mark("S's outgoing stream to B is reset", false)
				traceStream(t, s.hosts[0], s.B, network.DirOutbound).Reset()
				var cur *rpcQueue
				for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
					traceOn(s.gs, func() { cur = s.gs.p.peers[s.B] })
					if cur != nil && cur != old {
						break
					}
					if time.Now().After(deadline) {
						t.Fatal("no new queue to B within 5s")
					}
				}
				s.rec.waitFor(t, "written sub:+t", 5*time.Second) // the new stream's hello
				s.rec.note("the queue to B replaced, and the new stream's hello written")
				traceIdle(s.gs, cur)
				if late {
					deliver(r.mids, r.popped, r.at)
					promises("the old queue's report delivered")
				}
				s.rec.check(t, name, "# A queue replaced and an old report (seacast_trace_peer_test.go, TestSeacastTraceQueueReplaced/"+name+").\n")
			})
		})
	}
}
