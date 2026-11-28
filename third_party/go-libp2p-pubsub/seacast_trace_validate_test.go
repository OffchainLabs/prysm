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
