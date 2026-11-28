package pubsub

import (
	"context"
	"strings"
	"testing"
	"time"

	pb "github.com/libp2p/go-libp2p-pubsub/pb"
)

// --- The pending gossip against a scheduled RPC, and a local batch aborted ---

// TestSeacastTracePendingRefused: a bitmap IHAVE waits in S's pending gossip for B (queued for the
// heartbeat's flush), and B's queue is full with the writer held. A scheduled RPC to B then takes
// the pending gossip with it, as a separate RPC tried first. In "pending-refused-whole" the router's
// sendRPC runs as it is: both are refused. In "pending-refused-pop-between" its steps are run in
// two parts, as trace 2 split a push: the pending RPC, refused and its bits owed; then, after one
// writer pop, the scheduled RPC, admitted. The owed bits and the scheduled RPC's result are noted
// apart.
func TestSeacastTracePendingRefused(t *testing.T) {
	for _, between := range []bool{false, true} {
		name := "pending-refused-whole"
		if between {
			name = "pending-refused-pop-between"
		}
		t.Run(name, func(t *testing.T) {
			synctestTest(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				root := strings.Repeat("p", haveRootLen)
				topic := "t"
				s := newV05Scene(t, ctx, SpecV05All, "", 0, nil)
				s.rec.set(func(r *traceRec) { r.detail = true })
				s.psubs[0].sendDelay.Store(int64(100 * time.Millisecond))
				var q *rpcQueue
				traceOn(s.gs, func() { q = traceFillTo(s.gs, s.B, topic, 0) })
				// The writer pops one filler and holds it in the send delay; then the queue is topped up.
				time.Sleep(5 * time.Millisecond)
				traceOn(s.gs, func() { traceFillTo(s.gs, s.B, topic, 0) })
				s.rec.mark("the case: "+name, true)
				traceOn(s.gs, func() {
					s.gs.enqueueGossip(s.B, &pb.ControlIHave{TopicID: &topic, MessageIDs: []string{encodeHave(root, bitsOf(1, 2))}})
					s.rec.note("a bitmap IHAVE of chunks 1 and 2 pending for B")
					s.rec.owedNote(q)
				})
				scheduled := rpcWithControl(nil, []*pb.ControlIHave{{TopicID: &topic, MessageIDs: []string{"scheduled"}}}, nil, nil, nil, nil)
				if !between {
					traceOn(s.gs, func() {
						ok := s.gs.sendRPC(s.B, scheduled, false)
						s.rec.note("sendRPC's result for the scheduled RPC: %v", ok)
						s.rec.owedNote(q)
					})
				} else {
					traceOn(s.gs, func() {
						var pending RPC
						s.gs.piggybackGossip(s.B, &pending, s.gs.gossip[s.B])
						delete(s.gs.gossip, s.B)
						ok := s.gs.doSendRPC(&pending, s.B, q, false)
						s.rec.note("the pending RPC admitted %v", ok)
						s.rec.owedNote(q)
					})
					for popped := false; !popped; {
						time.Sleep(time.Millisecond)
						traceOn(s.gs, func() {
							n, c := q.Occupancy()
							if popped = n < c; popped {
								s.rec.note("the writer popped")
								s.rec.owedNote(q)
							}
						})
					}
					traceOn(s.gs, func() {
						ok := s.gs.doSendRPC(scheduled, s.B, q, false)
						s.rec.note("the scheduled RPC admitted %v", ok)
						s.rec.owedNote(q)
					})
				}
				s.psubs[0].sendDelay.Store(int64(traceWriteHold))
				traceIdle(s.gs, q)
				s.rec.check(t, name, "# The pending gossip against a scheduled RPC (seacast_trace_local_test.go, TestSeacastTracePendingRefused/"+name+").\n")
			})
		})
	}
}
