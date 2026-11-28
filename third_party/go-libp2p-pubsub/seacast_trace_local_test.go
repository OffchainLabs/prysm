package pubsub

import (
	"context"
	"strings"
	"testing"
	"time"

	pb "github.com/libp2p/go-libp2p-pubsub/pb"
	"github.com/libp2p/go-libp2p/core/peer"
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

// TestSeacastTraceLocalBatchAbort: S builds a local batch of chunks 0 and 1 of a group on traceCol1.
// Chunk 0 is preprocessed and validated; S's validator of the topic rejects chunk 1, so the batch is
// never published, as Prysm's segment broadcast returns before the shape notification and the
// publication. S's window is at slot 7, and the batch starts 30ms after the case. The trace records
// what S's router kept from the preprocessing: the first topic, the slot it registered the group at
// and its known_at, and then what becomes of B's copy of chunk 0.
func TestSeacastTraceLocalBatchAbort(t *testing.T) {
	synctestTest(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		root := strings.Repeat("z", haveRootLen)
		s := newPathScene(t, ctx, nil)
		s.rec.set(func(r *traceRec) { r.events = true })
		if err := s.psubs[0].RegisterTopicValidator(traceCol1, func(_ context.Context, _ peer.ID, m *Message) ValidationResult {
			if _, i, ok := seacastTestIndex(seacastTestID(m.Message)); ok && i == 1 {
				return ValidationReject
			}
			return ValidationAccept
		}); err != nil {
			t.Fatal(err)
		}
		s.psubs[0].SeacastAdvanceSlot(7)
		var start time.Time
		state := func(when string) {
			traceOn(s.gs, func() {
				sc := s.gs.seacast
				_, own := sc.ownRoots[root]
				slot, slotted := sc.regSlot[root]
				known := "unset"
				if at, ok := sc.knownAt[root]; ok {
					known = at.Sub(start).Round(time.Millisecond).String() + " after the case's start"
				}
				mid := seacastTestID(&pb.Message{Data: seacastCell(root, 0)})
				s.rec.note("%s: placed on %q, registered at slot %d (%v), known_at %s; own root %v, own %d; chunk 0 held %v, seen %v, delivered %v",
					when, sc.rootTopic[root], slot, slotted, known, own, sc.ctr.Own.Load(), s.gs.chunkHeld(root, 0),
					s.gs.p.seenMessage(mid), s.gs.p.deliveredMessages.Has(mid))
			})
		}
		s.rec.mark("the case: a local batch of chunks 0 and 1 on "+traceCol1+", chunk 1 rejected by S's validator", true)
		start = time.Now()
		state("before")
		time.Sleep(30 * time.Millisecond)
		var batch MessageBatch
		tp := s.tps[traceCol1][0]
		for _, i := range []byte{0, 1} {
			err := tp.AddToBatch(ctx, &batch, seacastCell(root, i))
			s.rec.note("chunk %d added to the batch: error %v", i, err != nil)
			if err != nil {
				break
			}
		}
		state("after the abort")
		s.rec.mark("B's copy of chunk 0 on "+traceCol1, false)
		s.inject1(root, 0)
		time.Sleep(5 * time.Millisecond)
		state("after B's copy")
		s.ctrNote("after B's copy", "accepted", "dup-unacked", "dup-acked")
		s.rec.check(t, "local-batch-abort", "# A local batch aborted after one chunk's preprocessing (seacast_trace_local_test.go, TestSeacastTraceLocalBatchAbort).\n")
	})
}

// inject1 hands S chunk i of root on traceCol1 as an RPC from B, on S's loop.
func (s *pathScene) inject1(root string, i byte) {
	s.rec.note("chunk %d from B handed to S", i)
	traceOn(s.gs, func() {
		topic := traceCol1
		s.gs.p.handleIncomingRPC(&RPC{RPC: pb.RPC{Publish: []*pb.Message{{Data: seacastCell(root, i), Topic: &topic}}}, from: s.B})
	})
}
