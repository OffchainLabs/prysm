package pubsub

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	pb "github.com/libp2p/go-libp2p-pubsub/pb"
	"github.com/libp2p/go-libp2p/core/peer"
)

// --- Validation on the path, a kept copy resumed, and the source's window timeout ---

// heldValidator is a topic validator that holds each message until the test gives its verdict.
type heldValidator struct {
	in  chan string // the held message's name, as validation takes it
	out chan ValidationResult
}

func newHeldValidator() *heldValidator {
	return &heldValidator{in: make(chan string, 8), out: make(chan ValidationResult)}
}

func (h *heldValidator) fn(rec *traceRec) func(context.Context, peer.ID, *Message) ValidationResult {
	return func(ctx context.Context, _ peer.ID, m *Message) ValidationResult {
		select {
		case h.in <- rec.nameOf(m.Message):
		case <-ctx.Done():
			return ValidationIgnore
		}
		select {
		case r := <-h.out:
			return r
		case <-ctx.Done():
			return ValidationIgnore
		}
	}
}

// held waits for validation to take a message and notes it.
func (h *heldValidator) held(t *testing.T, rec *traceRec) {
	select {
	case name := <-h.in:
		rec.note("validation of msg:%s held", name)
	case <-time.After(time.Second):
		t.Fatal("the scene: nothing reached validation within 1s")
	}
}

// give hands the held message its verdict and lets the router take what follows.
func (h *heldValidator) give(s *pathScene, r ValidationResult) {
	s.rec.note("verdict given: %s", verdictName(r))
	h.out <- r
	time.Sleep(20 * time.Millisecond)
	traceOn(s.gs, func() {})
}

func verdictName(r ValidationResult) string {
	switch r {
	case ValidationAccept:
		return "accept"
	case ValidationReject:
		return "reject"
	case ValidationIgnore:
		return "ignore"
	}
	return fmt.Sprint(int(r))
}

// inject hands S chunk i of root on traceCol0 as an RPC from B, on S's loop. The note comes first,
// so the lines after it are the RPC's effects.
func (s *pathScene) inject(root string, i byte) {
	s.rec.note("chunk %d from B handed to S", i)
	traceOn(s.gs, func() {
		topic := traceCol0
		s.gs.p.handleIncomingRPC(&RPC{RPC: pb.RPC{Publish: []*pb.Message{{Data: seacastCell(root, i), Topic: &topic}}}, from: s.B})
	})
}

// disconnect closes S's connection to B and waits until S has dropped B's queue.
func (s *pathScene) disconnect(t *testing.T) {
	if err := s.hosts[0].Network().ClosePeer(s.B); err != nil {
		t.Fatal(err)
	}
	for start := time.Now(); ; time.Sleep(time.Millisecond) {
		var gone bool
		traceOn(s.gs, func() { _, ok := s.gs.p.peers[s.B]; gone = !ok })
		if gone {
			break
		}
		if time.Since(start) > 2*time.Second {
			t.Fatal("the scene: B still has a queue 2s after the close")
		}
	}
	s.rec.note("B disconnected: S has no queue to B")
}

// ctrNote notes the path's counters named, on S's loop.
func (s *pathScene) ctrNote(when string, names ...string) {
	c := s.gs.seacast.ctr
	all := map[string]*atomic.Int64{
		"accepted": &c.Accepted, "rejected": &c.Rejected, "ignored": &c.Ignored, "expired-dropped": &c.ExpiredDropped,
		"dup-unacked": &c.DupUnacked, "dup-acked": &c.DupAcked, "pending": &c.Pending, "released": &c.Released,
		"tied": &c.Tied, "origin-acked": &c.OriginAcked,
	}
	var parts []string
	traceOn(s.gs, func() {
		for _, n := range names {
			parts = append(parts, fmt.Sprintf("%s %d", n, all[n].Load()))
		}
	})
	s.rec.note("%s: %s", when, strings.Join(parts, ", "))
}

// validateCase is one run of a held validation: disconnect, B disconnects while its chunk is held;
// expire, the group expires while it is held; verdict, what validation then says.
type validateCase struct {
	name               string
	disconnect, expire bool
	verdict            ValidationResult
}

// TestSeacastTraceValidateLate: B's chunk 0 of a live group is held in S's validation. Then B
// disconnects, or the group expires, and the verdict comes: accept or reject. The trace records S's
// events, its sends to B and the accept path's counters, and whether S holds the chunk and has
// marked its id rejected.
func TestSeacastTraceValidateLate(t *testing.T) {
	cases := []validateCase{
		{name: "validate-disconnect-accept", disconnect: true, verdict: ValidationAccept},
		{name: "validate-disconnect-reject", disconnect: true, verdict: ValidationReject},
		{name: "validate-expired-accept", expire: true, verdict: ValidationAccept},
		{name: "validate-expired-reject", expire: true, verdict: ValidationReject},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctestTest(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				root := strings.Repeat("v", haveRootLen)
				s := newPathScene(t, ctx, nil)
				hv := newHeldValidator()
				if err := s.psubs[0].RegisterTopicValidator(traceCol0, hv.fn(s.rec)); err != nil {
					t.Fatal(err)
				}
				s.rec.set(func(r *traceRec) { r.events = true })
				s.rec.mark("the case: "+c.name, true)
				s.inject(root, 0)
				hv.held(t, s.rec)
				if c.disconnect {
					s.disconnect(t)
				}
				if c.expire {
					s.psubs[0].SeacastExpire([]string{root})
					traceOn(s.gs, func() {})
					s.rec.note("the group expired")
				}
				hv.give(s, c.verdict)
				var holds, rejected bool
				traceOn(s.gs, func() {
					holds = s.gs.chunkHeld(root, 0)
					_, rejected = s.gs.seacast.rejected[seacastTestID(&pb.Message{Data: seacastCell(root, 0)})]
				})
				s.rec.note("S holds chunk 0 %v; its id marked rejected %v", holds, rejected)
				s.ctrNote("after", "accepted", "rejected", "ignored", "expired-dropped")
				s.rec.check(t, c.name, "# A validation held, then a late verdict (seacast_trace_validate_test.go, TestSeacastTraceValidateLate/"+c.name+").\n"+
					"# Lines: admit, drop and written are S's sends to B; validate, deliver, duplicate and reject are S's events.\n")
			})
		})
	}
}

// TestSeacastTraceValidateDuplicate: B's chunk 0 is held in S's validation, and another copy comes
// from B meanwhile. After the accept, a third copy comes. The trace shows which copies are
// acknowledged with S's holding.
func TestSeacastTraceValidateDuplicate(t *testing.T) {
	synctestTest(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		root := strings.Repeat("u", haveRootLen)
		s := newPathScene(t, ctx, nil)
		hv := newHeldValidator()
		if err := s.psubs[0].RegisterTopicValidator(traceCol0, hv.fn(s.rec)); err != nil {
			t.Fatal(err)
		}
		s.rec.set(func(r *traceRec) { r.events = true })
		s.rec.mark("the case: a second copy while the first is validated, a third after", true)
		s.inject(root, 0)
		hv.held(t, s.rec)
		s.inject(root, 0)
		time.Sleep(5 * time.Millisecond)
		s.ctrNote("after the second copy", "dup-unacked", "dup-acked")
		hv.give(s, ValidationAccept)
		s.inject(root, 0)
		time.Sleep(5 * time.Millisecond)
		s.ctrNote("after the third copy", "accepted", "dup-unacked", "dup-acked")
		traceIdle(s.gs, s.queue())
		s.rec.check(t, "validate-seen-duplicate", "# A seen duplicate while validating (seacast_trace_validate_test.go, TestSeacastTraceValidateDuplicate).\n")
	})
}

// TestSeacastTraceValidateThrottle: S's validator of traceCol0 takes one message at a time. B's chunk
// 0 is held there, and chunk 1 comes meanwhile. After chunk 0's accept, chunk 1 comes again.
func TestSeacastTraceValidateThrottle(t *testing.T) {
	synctestTest(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		root := strings.Repeat("w", haveRootLen)
		s := newPathScene(t, ctx, nil)
		hv := newHeldValidator()
		if err := s.psubs[0].RegisterTopicValidator(traceCol0, hv.fn(s.rec), WithValidatorConcurrency(1)); err != nil {
			t.Fatal(err)
		}
		s.rec.set(func(r *traceRec) { r.events = true })
		s.rec.mark("the case: the topic's validator full (concurrency 1) when chunk 1 comes", true)
		s.inject(root, 0)
		hv.held(t, s.rec)
		s.inject(root, 1)
		time.Sleep(5 * time.Millisecond)
		hv.give(s, ValidationAccept)
		s.inject(root, 1)
		time.Sleep(5 * time.Millisecond)
		var h0, h1 bool
		traceOn(s.gs, func() { h0, h1 = s.gs.chunkHeld(root, 0), s.gs.chunkHeld(root, 1) })
		s.rec.note("S holds chunk 0 %v, chunk 1 %v", h0, h1)
		s.ctrNote("after", "accepted", "ignored", "dup-unacked", "dup-acked")
		traceIdle(s.gs, s.queue())
		s.rec.check(t, "validate-throttled", "# The per-topic throttle (seacast_trace_validate_test.go, TestSeacastTraceValidateThrottle).\n")
	})
}

// TestSeacastTraceKeptResumed: traceCol0 has no validator. S has not validated the group's header,
// so B's chunk 0 is kept and B tied; B then offers chunk 1. The header's validation opens the gate:
// the kept copy is resumed, the tie released and the ledger retried. The trace shows the order of
// the fill's holding and the retried ask among S's sends to B.
func TestSeacastTraceKeptResumed(t *testing.T) {
	synctestTest(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		root := strings.Repeat("x", haveRootLen)
		s := newPathScene(t, ctx, nil)
		s.rec.set(func(r *traceRec) { r.events = true })
		traceOn(s.gs, func() { s.T.gateClosed = true })
		s.rec.mark("the case: the header not validated; B's chunk 0, then B's offer of chunk 1; then the header validated", true)
		s.inject(root, 0)
		s.ctrNote("after chunk 0", "pending", "tied")
		s.rec.note("B's offer of chunk 1 handed to S")
		traceOn(s.gs, func() {
			topic := traceCol0
			s.gs.HandleRPC(&RPC{RPC: pb.RPC{Control: &pb.ControlMessage{
				Ihave: []*pb.ControlIHave{{TopicID: &topic, MessageIDs: []string{encodeHave(root, bitsOf(1))}}},
			}}, from: s.B})
		})
		time.Sleep(20 * time.Millisecond)
		s.ctrNote("before the header", "pending", "tied")
		s.rec.mark("the header validated", false)
		traceOn(s.gs, func() { s.T.gateClosed = false })
		s.psubs[0].SeacastHeaderValidated([]string{root})
		traceOn(s.gs, func() {})
		time.Sleep(20 * time.Millisecond)
		var h0 bool
		traceOn(s.gs, func() { h0 = s.gs.chunkHeld(root, 0) })
		s.rec.note("S holds chunk 0 %v", h0)
		s.ctrNote("after", "pending", "released", "accepted")
		s.rec.check(t, "kept-resumed", "# A kept copy resumed on a topic with no validator (seacast_trace_validate_test.go, TestSeacastTraceKeptResumed).\n")
	})
}

// originHose is the source's hose for the timeout cases: a window of 1 that doesn't move, and a
// timeout of 500ms.
var originHose = HoseConfig{Target: 20 * time.Millisecond, Kp: 1, Init: 1, Min: 1, Max: 1, Timeout: 500 * time.Millisecond, FrameSlots: true}

type hosePost struct {
	root string
	idx  uint32
	call func(string, uint32)
}

// TestSeacastTraceOriginTimeout: S publishes chunk 0 of a group as its source, with a hose, and
// pushes it to B. B's validator holds it, so B never acknowledges it. In "origin-timeout-post-then-
// close" the window's timeout posts to S's router; the test holds the post, closes B's queue
// (disconnects B), and then delivers it. In "origin-close-before-timeout" B is disconnected before
// the timeout.
func TestSeacastTraceOriginTimeout(t *testing.T) {
	for _, closeFirst := range []bool{false, true} {
		name := "origin-timeout-post-then-close"
		if closeFirst {
			name = "origin-close-before-timeout"
		}
		t.Run(name, func(t *testing.T) {
			synctestTest(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				root := strings.Repeat("y", haveRootLen)
				s := newPathScene(t, ctx, nil, func(i int) []Option {
					if i == 0 {
						return []Option{WithHoseWindow(originHose)}
					}
					return nil
				})
				hv := newHeldValidator()
				if err := s.psubs[1].RegisterTopicValidator(traceCol0, hv.fn(s.rec)); err != nil {
					t.Fatal(err)
				}
				h := s.psubs[0].hose
				posts := make(chan hosePost, 4)
				traceOn(s.gs, func() {
					q := s.gs.haveQueue(s.B)
					if q == nil {
						t.Fatal("the scene: no queue to B with HAVE dispatch")
					}
					q.queueMu.Lock()
					orig := q.onHoseExpire
					q.onHoseExpire = func(root string, idx uint32) {
						s.rec.note("the window's timeout posts for chunk %d", idx)
						posts <- hosePost{root, idx, orig}
					}
					q.queueMu.Unlock()
				})
				s.rec.mark("the case: "+name, true)
				s.rec.hoseNote("before", h)
				pushed := time.Now()
				s.publish(t, traceCol0, root, 0)
				hv.held(t, s.rec) // at B: chunk 0 arrived, never acknowledged
				s.rec.hoseNote("chunk 0 pushed to B", h)
				s.ctrNote("after the push", "origin-acked")
				if !closeFirst {
					var p hosePost
					select {
					case p = <-posts:
					case <-time.After(2 * time.Second):
						t.Fatal("no window timeout within 2s")
					}
					s.rec.note("the post taken %v after the push", time.Since(pushed).Round(10*time.Millisecond))
					s.rec.hoseNote("after the timeout", h)
					s.disconnect(t)
					s.rec.hoseNote("after the close", h)
					if p.call == nil {
						t.Fatal("the scene: no hook behind the post")
					}
					p.call(p.root, p.idx)
					time.Sleep(5 * time.Millisecond)
					traceOn(s.gs, func() {})
					s.rec.note("the post delivered to S's router")
				} else {
					s.disconnect(t)
					s.rec.hoseNote("after the close", h)
					time.Sleep(originHose.Timeout + 100*time.Millisecond)
					select {
					case <-posts:
						s.rec.note("a window timeout posted")
					default:
						s.rec.note("no window timeout posted by %v after the push", time.Since(pushed).Round(10*time.Millisecond))
					}
				}
				s.ctrNote("at the end", "origin-acked")
				s.rec.check(t, name, "# The source's window timeout and a close (seacast_trace_validate_test.go, TestSeacastTraceOriginTimeout/"+name+").\n")
			})
		})
	}
}
