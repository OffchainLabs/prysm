package pubsub

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	pb "github.com/libp2p/go-libp2p-pubsub/pb"
)

// --- The hose's waits, the queue's waits, and an ask reissued ---

// traceHose is the node-wide hose of one frame: a window of 1 that doesn't move (Min = Max = 1).
var traceHose = HoseConfig{Target: 20 * time.Millisecond, Kp: 1, Init: 1, Min: 1, Max: 1, Timeout: 1500 * time.Millisecond, FrameSlots: true}

// hoseNote notes the hose's state: frames in flight against its limit, waiters, slots taken.
func (r *traceRec) hoseNote(when string, h *hoseWindow) {
	h.mu.Lock()
	inflight, limit, waiters, acquires := h.inflight, h.limit(), len(h.waiters), h.acquires
	h.mu.Unlock()
	r.note("%s: hose %d of %d in flight, %d waiting, %d slots taken", when, inflight, limit, waiters, acquires)
}

// hoseCase is one run of the hose wait: S's only hose slot is taken by the test (another peer's
// frame in flight), and a chunk is queued to B; then what is the case's.
type hoseCase struct {
	name, about string
	then        func(t *testing.T, s *v05Scene, h *hoseWindow, q *rpcQueue, root string)
}

var hoseCases = []hoseCase{
	{"hose-wait-urgent", "an urgent entry while B's queue waits for the hose, then the slot released", func(t *testing.T, s *v05Scene, h *hoseWindow, q *rpcQueue, root string) {
		traceOn(s.gs, func() {
			s.gs.sendRPC(s.B, rpcWithControl(nil, nil, nil, nil, nil, []*pb.ControlIDontWant{{MessageIDs: []string{"urgent"}}}), true)
		})
		time.Sleep(5 * time.Millisecond)
		s.rec.hoseNote("after the urgent entry", h)
		h.release(0, false, false)
		s.rec.note("the test's slot released")
		time.Sleep(5 * time.Millisecond)
		s.rec.hoseNote("after the release", h)
	}},
	{"hose-discard-waiting", "the waiting group's entries discarded, then the slot released", func(t *testing.T, s *v05Scene, h *hoseWindow, q *rpcQueue, root string) {
		n := q.discardGroup(root, func(*pb.Message) bool { return true }, func(string) bool { return true })
		s.rec.note("discarded %d entries of the group", n)
		time.Sleep(5 * time.Millisecond)
		s.rec.hoseNote("after the discard", h)
		h.release(0, false, false)
		s.rec.note("the test's slot released")
		time.Sleep(5 * time.Millisecond)
		s.rec.hoseNote("after the release", h)
	}},
	{"hose-close-waiting", "B's queue closed while it waits behind the test's frame, then the slot released", func(t *testing.T, s *v05Scene, h *hoseWindow, q *rpcQueue, root string) {
		traceOn(s.gs, func() {
			q.Close()
			delete(s.gs.p.peers, s.B) // as handleDeadPeers does with a closed queue
		})
		s.rec.note("B's queue closed")
		time.Sleep(5 * time.Millisecond)
		s.rec.hoseNote("after the close", h)
		h.release(0, false, false)
		s.rec.note("the test's slot released")
		time.Sleep(5 * time.Millisecond)
		s.rec.hoseNote("after the release", h)
	}},
}

// TestSeacastTraceHoseWait: S's hose has one slot, which the test takes, as another peer's frame in
// flight would. A chunk queued to B then waits for the hose: its writer registers a wait. The cases:
// an urgent entry interrupts the wait and goes, and the wait is registered again; the group's
// entries are discarded while the wait stays registered, and the slot, once released, is granted
// and given back unused; B's queue is closed while waiting, and the grant that comes later goes
// back.
func TestSeacastTraceHoseWait(t *testing.T) {
	for _, c := range hoseCases {
		t.Run(c.name, func(t *testing.T) {
			synctestTest(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				root := strings.Repeat("h", 32)
				s := newV05Scene(t, ctx, SpecV05{OfferSkipped: true}, root, 1, nil, WithHoseWindow(traceHose))
				h := s.psubs[0].hose
				q := s.queueOf()
				s.rec.mark("the case: "+c.about, true)
				s.rec.hoseNote("before", h)
				if granted, err := h.acquire(ctx, nil); !granted || err != nil {
					t.Fatalf("the scene: the test's slot not granted (%v, %v)", granted, err)
				}
				s.rec.hoseNote("the test holds the slot", h)
				traceOn(s.gs, func() {
					topic := "t"
					s.gs.sendRPC(s.B, &RPC{RPC: pb.RPC{Publish: []*pb.Message{{Data: v05Frame(root, 0), Topic: &topic}}}}, false)
				})
				time.Sleep(5 * time.Millisecond)
				s.rec.hoseNote("chunk 0 queued", h)
				c.then(t, s, h, q, root)
				s.rec.check(t, c.name, "# The hose's wait (seacast_trace_hose_test.go, TestSeacastTraceHoseWait/"+c.name+").\n")
			})
		})
	}
}

func (s *v05Scene) queueOf() *rpcQueue {
	var q *rpcQueue
	traceOn(s.gs, func() { q = s.gs.p.peers[s.B] })
	return q
}

// TestSeacastTraceQueueWaitEnds: a writer waiting in Pop, on an empty queue or on the hose, and how
// the wait ends: its context cancelled, or the queue closed. A standalone queue, no network. A
// wait on the hose that the close doesn't end is ended by releasing the other frame's slot.
func TestSeacastTraceQueueWaitEnds(t *testing.T) {
	synctestTest(t, func(t *testing.T) {
		rec := newTraceRec()
		rec.mark("a writer waiting in Pop, and how the wait ends", true)
		wait := func(name string, h *hoseWindow, end func(q *rpcQueue, cancel context.CancelFunc)) {
			q := newRpcQueue(4)
			if h != nil {
				q.hose = h
				q.enableHave(seacastTestIndexOf, true, false)
				topic := "t"
				if err := q.Push(&RPC{RPC: pb.RPC{Publish: []*pb.Message{{Data: seacastCell(strings.Repeat("w", haveRootLen), 0), Topic: &topic}}}}, false); err != nil {
					t.Fatal(err)
				}
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan error, 1)
			go func() {
				_, err := q.Pop(ctx)
				done <- err
			}()
			time.Sleep(time.Millisecond)
			end(q, cancel)
			time.Sleep(time.Millisecond)
			var err error
			select {
			case err = <-done:
			default:
				// Still waiting: on the hose, only a grant ends it. Release the other frame's slot.
				h.mu.Lock()
				waiters := len(h.waiters)
				h.mu.Unlock()
				rec.note("%s: still waiting (hose waiters %d); the other frame's slot released", name, waiters)
				h.release(0, false, false)
				err = <-done
			}
			kind := "other"
			switch {
			case errors.Is(err, ErrQueueCancelled):
				kind = "cancelled"
			case errors.Is(err, ErrQueueClosed):
				kind = "closed"
			}
			line := name + ": " + kind
			if h != nil {
				h.mu.Lock()
				line += ", hose waiters " + strconv.Itoa(len(h.waiters)) + ", in flight " + strconv.Itoa(h.inflight)
				h.mu.Unlock()
			}
			rec.note("%s", line)
		}
		cancelIt := func(_ *rpcQueue, cancel context.CancelFunc) { cancel() }
		closeIt := func(q *rpcQueue, _ context.CancelFunc) { q.Close() }
		wait("empty queue, context cancelled", nil, cancelIt)
		wait("empty queue, queue closed", nil, closeIt)
		full := func() *hoseWindow {
			h := &hoseWindow{cfg: traceHose, w: traceHose.Init}
			h.takeLocked() // another queue's frame in flight
			return h
		}
		wait("waiting on the hose, context cancelled", full(), cancelIt)
		wait("waiting on the hose, queue closed", full(), closeIt)
		rec.check(t, "queue-wait-ends", "# How a writer's wait in Pop ends (seacast_trace_hose_test.go, TestSeacastTraceQueueWaitEnds).\n")
	})
}

func seacastTestIndexOf(m *pb.Message) (string, uint32, bool) {
	return seacastTestIndex(seacastTestID(m))
}

// TestSeacastTraceAskReissued: S asks B for an offered chunk; the ask is written and the test holds
// its write report. B doesn't answer, so the ask discipline asks again (the same wire id), and the
// new ask is queued behind a held write. The old report is then delivered, with the new ask still
// queued. Then the writer runs.
func TestSeacastTraceAskReissued(t *testing.T) {
	synctestTest(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		other := strings.Repeat("b", 32)
		s := newV05Scene(t, ctx, SpecV05All, "", 0, nil)
		s.rec.set(func(r *traceRec) { r.detail = true })
		q := s.queueOf()
		type report struct {
			mids   []string
			popped uint64
			at     time.Time
		}
		held := make(chan report, 1)
		var deliver func([]string, uint64, time.Time)
		first := true
		traceOn(s.gs, func() {
			q.queueMu.Lock()
			deliver = q.onAsks
			q.onAsks = func(mids []string, popped uint64, at time.Time) {
				if first {
					first = false
					held <- report{mids, popped, at}
					return
				}
				deliver(mids, popped, at)
			}
			q.queueMu.Unlock()
		})
		promises := func(when string) {
			time.Sleep(time.Millisecond)
			traceOn(s.gs, func() {})
			s.rec.note("%s: promises opened at write (counters): score %d, park %d", when,
				s.ctr.ScorePromisesAtWrite.Load(), s.ctr.PromisesAtWrite.Load())
		}
		s.rec.mark("the case: B offers chunk 0 of a group, S asks, the report held", true)
		topic := "t"
		traceOn(s.gs, func() {
			s.gs.HandleRPC(&RPC{RPC: pb.RPC{Control: &pb.ControlMessage{
				Ihave: []*pb.ControlIHave{{TopicID: &topic, MessageIDs: []string{encodeHave(other, bitsOf(0))}}},
			}}, from: s.B})
		})
		r := <-held
		s.rec.note("the first ask's report held (%d asks)", len(r.mids))
		// Hold the writer on a filler for 300ms, so the ask asked again (200ms after the first) stays
		// queued, and the writer runs before the first ask's promise (400ms) is due.
		s.psubs[0].sendDelay.Store(int64(300 * time.Millisecond))
		traceOn(s.gs, func() { s.gs.sendRPC(s.B, traceFiller(topic), false) })
		s.rec.mark("the ask discipline asks again; the writer is held", false)
		s.rec.waitForN(t, "admit iwant:[want:G1/0]", 2, time.Second) // the second ask, queued
		traceOn(s.gs, func() {
			n, c := q.Occupancy()
			s.rec.note("occupancy %d of %d", n, c)
		})
		s.rec.mark("the old report delivered, the new ask still queued", false)
		deliver(r.mids, r.popped, r.at)
		promises("after the old report")
		s.psubs[0].sendDelay.Store(int64(traceWriteHold))
		s.rec.mark("the writer runs", false)
		s.rec.waitForN(t, "written iwant:[want:G1/0]", 2, 3*time.Second) // the second ask's write
		promises("after the new ask's write")
		s.rec.check(t, "ask-reissued", "# An ask reissued under the same wire id, and the old report (seacast_trace_hose_test.go, TestSeacastTraceAskReissued).\n")
	})
}
