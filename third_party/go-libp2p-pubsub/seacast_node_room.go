package pubsub

// The core writer's Room over the hose window: the node-wide frames in flight, which every peer's
// writer shares, with the per-peer frames in flight, their timeouts and their acknowledgements as
// the queue kept them (hose.go).

import (
	"context"
	"sync"
	"time"

	core "github.com/cskiraly/seacast-go"
)

// nodeRoom is the Room over h. A writer with data waiting takes a slot before it chooses (Before);
// each chunk it sends holds one until the peer's holding newly names it, its timeout, or the queue's
// close; a pop that sends no chunk gives its slot back. A second copy of a chunk still in flight to
// the peer gives its slot back at once: one acknowledgement covers both. The first timeout of a
// frame tells the writer (TimedOut), and an acknowledgement after it still samples the controller.
type nodeRoom struct {
	h      *hoseWindow
	mu     sync.Mutex
	queues map[core.QueueRef]*nodeRoomQueue
}

// nodeRoomQueue is one attached queue's part of the room: its frames in flight, the peer's
// holdings as this queue learned them (a release is on newly added indices only, as the queue's
// copy of them was), and the smallest pop-to-acknowledgement seen, the peer's base round trip.
type nodeRoomQueue struct {
	events core.RoomEvents
	sent   map[core.GroupID]map[uint32]nodeSentFrame
	theirs map[core.GroupID]*core.Bits
	minD   time.Duration
	closed bool
}

// nodeSentFrame is a frame in flight: its flight, when it left, and whether its timeout returned
// its slot already.
type nodeSentFrame struct {
	f       core.Flight
	at      time.Time
	expired bool
}

// nodeRoomGrant is one slot of the hose.
type nodeRoomGrant struct{}

func newNodeRoom(h *hoseWindow) *nodeRoom {
	return &nodeRoom{h: h, queues: map[core.QueueRef]*nodeRoomQueue{}}
}

func (r *nodeRoom) Open(q core.QueueRef, events core.RoomEvents) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.queues[q] = &nodeRoomQueue{events: events, sent: map[core.GroupID]map[uint32]nodeSentFrame{},
		theirs: map[core.GroupID]*core.Bits{}}
}

// Before waits for a slot when data waits to be chosen: the same wait as the queue's before a data
// pop, which an urgent entry or the context's end cuts short.
func (r *nodeRoom) Before(_ core.QueueRef, eligibleData bool) core.RoomWait {
	if !eligibleData {
		return nil
	}
	return func(ctx context.Context, urgent <-chan struct{}) (core.Grant, bool, error) {
		granted, err := r.h.acquire(ctx, urgent)
		switch {
		case err != nil:
			return nil, false, err
		case !granted:
			return nil, true, nil
		}
		return nodeRoomGrant{}, false, nil
	}
}

// Take is the slot held, or one taken now if the window has room and nobody waits.
func (r *nodeRoom) Take(_ core.QueueRef, held core.Grant, _ int) (core.Grant, bool) {
	if held != nil {
		return held, true
	}
	h := r.h
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.inflight < h.limit() && len(h.waiters) == 0 {
		h.takeLocked()
		return nodeRoomGrant{}, true
	}
	return nil, false
}

// Settle puts the chunks sent with a grant in flight, each with its timeout (hoseAfterPopLocked).
func (r *nodeRoom) Settle(q core.QueueRef, g core.Grant, sent []core.Flight, at time.Time) {
	if g == nil {
		return
	}
	if len(sent) == 0 {
		r.h.unused()
		return
	}
	r.h.add(len(sent) - 1)
	r.mu.Lock()
	rq := r.queues[q]
	r.mu.Unlock()
	for _, f := range sent {
		if rq == nil || !r.track(q, rq, f, at) {
			r.h.unused() // a queue closed meanwhile, or a second copy in flight
		}
	}
}

// track records f in flight to q's peer from at, with its timeout; false for a second copy of a
// chunk still in flight, or a queue closed meanwhile.
func (r *nodeRoom) track(q core.QueueRef, rq *nodeRoomQueue, f core.Flight, at time.Time) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if rq.closed {
		return false
	}
	byIdx := rq.sent[f.Group]
	if byIdx == nil {
		byIdx = map[uint32]nodeSentFrame{}
		rq.sent[f.Group] = byIdx
	}
	if e, dup := byIdx[f.Index]; dup && !e.expired {
		return false
	}
	byIdx[f.Index] = nodeSentFrame{f: f, at: at}
	time.AfterFunc(r.h.cfg.Timeout, func() { r.expire(q, f.Group, f.Index, at) })
	return true
}

// expire returns the slot of a frame whose acknowledgement never came, and tells the writer at its
// first timeout; the frame waits hoseLateHorizon timeouts more for a late acknowledgement.
func (r *nodeRoom) expire(q core.QueueRef, g core.GroupID, i uint32, at time.Time) {
	r.mu.Lock()
	rq := r.queues[q]
	if rq == nil {
		r.mu.Unlock()
		return
	}
	e, ok := rq.sent[g][i]
	if !ok || !e.at.Equal(at) {
		r.mu.Unlock()
		return
	}
	if e.expired {
		delete(rq.sent[g], i)
		if len(rq.sent[g]) == 0 {
			delete(rq.sent, g)
		}
		r.mu.Unlock()
		return
	}
	e.expired = true
	rq.sent[g][i] = e
	timedOut := rq.events.TimedOut
	r.mu.Unlock()
	r.h.release(0, false, false)
	if timedOut != nil {
		timedOut(e.f, time.Now())
	}
	time.AfterFunc(time.Duration(hoseLateHorizon-1)*r.h.cfg.Timeout, func() { r.expire(q, g, i, at) })
}

func (r *nodeRoom) Leave(core.QueueRef)         {}
func (r *nodeRoom) Writing(core.QueueRef, bool) {}

// Release clocks the window on the indices of g the peer newly holds (hoseAckedLocked): each in
// flight gives its slot back with a sample of its queueing delay, or, past its timeout, a late
// sample.
func (r *nodeRoom) Release(q core.QueueRef, g core.GroupID, indices []uint32, at time.Time) {
	r.mu.Lock()
	rq := r.queues[q]
	if rq == nil {
		r.mu.Unlock()
		return
	}
	known := rq.theirs[g]
	if known == nil {
		known = &core.Bits{}
		rq.theirs[g] = known
	}
	type sample struct {
		qd        time.Duration
		ans, late bool
	}
	var samples []sample
	byIdx := rq.sent[g]
	for _, i := range indices {
		if known.Has(i) {
			continue // not newly added: the hose hears only new bits
		}
		known.Set(i)
		e, ok := byIdx[i]
		if !ok {
			continue
		}
		delete(byIdx, i)
		d := at.Sub(e.at)
		if rq.minD == 0 || d < rq.minD {
			rq.minD = d
		}
		samples = append(samples, sample{qd: max(0, d-rq.minD), ans: e.f.Marks&core.MarkSolicited != 0, late: e.expired})
	}
	if byIdx != nil && len(byIdx) == 0 {
		delete(rq.sent, g)
	}
	r.mu.Unlock()
	for _, s := range samples {
		if s.late {
			r.h.lateSample(s.qd, s.ans)
		} else {
			r.h.release(s.qd, true, s.ans)
		}
	}
}

// Forget drops what q learned of the peer's holding of g, when the peer's entry for it ages out:
// a later holding names its indices anew, as the queue's copy forgot them (haveForgetRoot).
func (r *nodeRoom) Forget(q core.QueueRef, g core.GroupID) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if rq := r.queues[q]; rq != nil {
		delete(rq.theirs, g)
	}
}

// Close returns every slot the queue's frames still hold (hoseCloseLocked). As there, the close
// tells the writer of no timeout: a frame still out when its queue closes is not taken as
// acknowledged, which the spec leaves to the implementation (seacast.md §4.7).
func (r *nodeRoom) Close(q core.QueueRef) {
	r.mu.Lock()
	rq := r.queues[q]
	delete(r.queues, q)
	if rq == nil {
		r.mu.Unlock()
		return
	}
	rq.closed = true
	out := 0
	for _, byIdx := range rq.sent {
		for _, e := range byIdx {
			if !e.expired {
				out++
			}
		}
	}
	r.mu.Unlock()
	for range out {
		r.h.release(0, false, false)
	}
}

// nodeOpenRoom is a room that never waits, for a router without the hose.
type nodeOpenRoom struct{}

func (nodeOpenRoom) Open(core.QueueRef, core.RoomEvents)      {}
func (nodeOpenRoom) Before(core.QueueRef, bool) core.RoomWait { return nil }
func (nodeOpenRoom) Take(_ core.QueueRef, held core.Grant, _ int) (core.Grant, bool) {
	if held != nil {
		return held, true
	}
	return nodeRoomGrant{}, true
}
func (nodeOpenRoom) Settle(core.QueueRef, core.Grant, []core.Flight, time.Time) {}
func (nodeOpenRoom) Leave(core.QueueRef)                                        {}
func (nodeOpenRoom) Writing(core.QueueRef, bool)                                {}
func (nodeOpenRoom) Release(core.QueueRef, core.GroupID, []uint32, time.Time)   {}
func (nodeOpenRoom) Close(core.QueueRef)                                        {}
