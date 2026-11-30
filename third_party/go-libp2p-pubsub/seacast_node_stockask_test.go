package pubsub

import (
	"context"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	core "github.com/cskiraly/seacast-go"
	pb "github.com/libp2p/go-libp2p-pubsub/pb"
	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/core/peer"
)

// TestSeacastNodeDroppedStockAskLeavesQueue: with the node on, an ask of a stock message still queued
// to a peer when the peer's offer of it is dropped (the offer table's sweep, seacastOfferDropped)
// leaves the peer's queue in both forms it takes there: the frame's typed stock ask, and an IWANT of
// the router's own RPC (a retry, a last resort). Another id's ask in the same IWANT stays, and so
// does its record; so does an IHAVE that rides with an IWANT of the id, and what is left is written
// without the id's asks. F is a peer whose queue is attached to the node with no sending loop, so
// what the drop leaves stays to be read.
func TestSeacastNodeDroppedStockAskLeavesQueue(t *testing.T) {
	const pathTopic = "seg/col/0"
	const m, o, x, stockTopic = "stock-message-mmmmmmm", "stock-message-ooooooo", "stock-message-xxxxxxx", "stock"
	synctestTest(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		hosts := getDefaultHosts(t, 1)
		var breaks, parks, retries atomic.Int64
		psubs := getGossipsubsOptFn(ctx, hosts, func(int, host.Host) []Option {
			T := &testObjectType{name: "col", params: TypeParams{RNode: 2}, topics: []string{pathTopic}, store: NewMapCellStore(),
				topicOf: func(root string) (string, bool) { return pathTopic, len(root) == haveRootLen }}
			return []Option{
				WithMessageIdFn(seacastTestID),
				WithHaveBitmaps(seacastTestIndex),
				WithPhaseForwarding(func(string) bool { return false }, 2),
				WithIWantDiscipline(time.Second),
				WithIHaveCommitmentPark(3, time.Second, time.Minute, &breaks, &parks),
				WithIHaveParkPerGroup(func(mid string) (string, bool) {
					root, _, ok := seacastTestIndex(mid)
					return root, ok
				}),
				WithOfferTable(&retries),
				WithSeacast([]ObjectType{T}, nil),
			}
		})
		A := psubs[0]
		F := peer.ID("F, with no sending loop")
		type queued struct {
			typed, wire, ihave []string
			wireItems          int
		}
		var before, after queued
		var written, writtenIHave []string
		var open, recM, recO, hasNode bool
		var dropped int64
		done := make(chan struct{})
		A.eval <- func() {
			defer close(done)
			gs := A.rt.(*GossipSubRouter)
			if hasNode = gs.node != nil; !hasNode {
				return
			}
			rq := newRpcQueue(16)
			rq.peer = F
			gs.p.peers[F] = rq
			gs.p.queueHooks(rq) // F's queue attached to the node, as a new peer's is
			defer func() {
				gs.node.queueGone(F)
				delete(gs.p.peers, F)
			}()
			read := func() (out queued) {
				q := gs.node.queues[F].q
				q.Lock()
				defer q.Unlock()
				for _, lane := range [...]core.Lane{core.LaneUrgent, core.LaneNormal} {
					for k := range q.Len(lane) {
						for _, it := range q.At(lane, k).Items {
							if a := it.Ask; a != nil && a.Ask.Stock {
								out.typed = append(out.typed, a.Ask.WireID)
							}
							if ids := wireAskIDs(it); len(ids) > 0 {
								out.wire = append(out.wire, ids...)
								out.wireItems++
							}
							if w, ok := it.Wire.(*RPC); ok {
								for _, ih := range w.GetControl().GetIhave() {
									out.ihave = append(out.ihave, ih.GetMessageIDs()...)
								}
							}
						}
					}
				}
				return out
			}
			// The frame's typed stock ask, as SelectOffers' stock pick makes it; its push records it
			// (nodeQueue.pushParts).
			gs.node.w.Enqueue(rq.node.end, core.Entry{Lane: core.LaneNormal, Items: []core.EntryItem{
				{Ask: &core.AskItem{Ask: core.WireAsk{WireID: m, Stock: true}, Purpose: core.AskOnOffer}}}})
			// The router's IWANTs, each recorded as its dispatch site records it (noteIWantSent).
			iwant := func(ids ...string) *RPC {
				return rpcWithControl(nil, nil, []*pb.ControlIWant{{MessageIDs: ids}}, nil, nil, nil)
			}
			gs.noteIWantSent(F, []string{m, o})
			gs.sendRPC(F, iwant(m, o), false)
			gs.noteIWantSent(F, []string{m})
			gs.sendRPC(F, iwant(m), false)
			// An IWANT of m with an IHAVE of x in one RPC; the record of m is open already.
			topic := stockTopic
			gs.sendRPC(F, rpcWithControl(nil, []*pb.ControlIHave{{TopicID: &topic, MessageIDs: []string{x}}},
				[]*pb.ControlIWant{{MessageIDs: []string{m}}}, nil, nil, nil), false)
			before = read()
			open = gs.seacastOfferDropped(F, m)
			after = read()
			// What is left, popped and encoded as the sending loop would (nodeSendLoop).
			w, ref := gs.node.w, rq.node.ref
			for range 16 {
				b, ok, err := w.Poll(ref)
				if !ok || err != nil {
					break
				}
				b, mode := w.Finalize(ref, b)
				if mode == core.SkipWrite {
					continue
				}
				for _, rpc := range gs.nodeEncodeBatch(rq.peer, b.Entry.Items) {
					for _, iw := range rpc.GetControl().GetIwant() {
						written = append(written, iw.GetMessageIDs()...)
					}
					for _, ih := range rpc.GetControl().GetIhave() {
						writtenIHave = append(writtenIHave, ih.GetMessageIDs()...)
					}
				}
				w.Done(ref, b, core.WriteOK, time.Now())
			}
			recM, recO = gs.seacastAskIsQueued(F, m), gs.seacastAskIsQueued(F, o)
			dropped = gs.seacast.ctr.F13AskDropped.Load()
		}
		<-done
		if !hasNode {
			t.Fatal("the node is off")
		}
		if !slices.Equal(before.typed, []string{m}) || !slices.Equal(before.wire, []string{m, o, m, m}) ||
			!slices.Equal(before.ihave, []string{x}) {
			t.Fatalf("queued before the drop: typed %q, router's asks %q, offers %q; want [m], [m o m m], [x]",
				before.typed, before.wire, before.ihave)
		}
		if !open || dropped != 1 {
			t.Errorf("the drop: open %v, asks dropped %d; want true, 1", open, dropped)
		}
		if len(after.typed) != 0 || !slices.Equal(after.wire, []string{o}) || after.wireItems != 1 {
			t.Errorf("queued after the drop: typed %q, router's %q in %d items; want none, [o] in 1", after.typed, after.wire, after.wireItems)
		}
		if recM || !recO {
			t.Errorf("queued records after the drop: m %v, o %v; want false, true", recM, recO)
		}
		if !slices.Equal(after.ihave, []string{x}) {
			t.Errorf("offers queued after the drop: %q; want [x]", after.ihave)
		}
		if !slices.Equal(written, []string{o}) || !slices.Equal(writtenIHave, []string{x}) {
			t.Errorf("written after the drop: asks %q, offers %q; want [o], [x]", written, writtenIHave)
		}
	})
}

// TestSeacastNodeStaleWriteKeepsNewerAsk: with the node on and promises at the write, a write report
// names only the asks its batch carried. A's IWANT of m to F is popped; F's offer of m is dropped
// (closing that ask's record) and a newer ask of m to F is queued; then the old batch is reported
// written. The newer ask's record stays queued and its score promise pending, as the old queue's
// numbered pop kept them (rpcQueue.dispatch, seacastAskWritten).
func TestSeacastNodeStaleWriteKeepsNewerAsk(t *testing.T) {
	const pathTopic = "seg/col/0"
	const m = "stock-message-mmmmmmm"
	synctestTest(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		hosts := getDefaultHosts(t, 1)
		var breaks, parks, retries atomic.Int64
		psubs := getGossipsubsOptFn(ctx, hosts, func(int, host.Host) []Option {
			T := &testObjectType{name: "col", params: TypeParams{RNode: 2}, topics: []string{pathTopic}, store: NewMapCellStore(),
				topicOf: func(root string) (string, bool) { return pathTopic, len(root) == haveRootLen }}
			return []Option{
				WithMessageIdFn(seacastTestID),
				WithHaveBitmaps(seacastTestIndex),
				WithHaveAnnounceBitmaps(),
				WithPhaseForwarding(func(string) bool { return false }, 2),
				WithIWantDiscipline(time.Second),
				WithIHaveCommitmentPark(3, time.Second, time.Minute, &breaks, &parks),
				WithIHaveParkPerGroup(func(mid string) (string, bool) {
					root, _, ok := seacastTestIndex(mid)
					return root, ok
				}),
				WithOfferTable(&retries),
				WithSpecV05(SpecV05{PromiseAtWrite: true, OfferSkipped: true}, nil), // as Prysm sets them
				WithPromiseTracking(), // the score's promises, which Prysm's peer score keeps
				WithSeacast([]ObjectType{T}, nil),
			}
		})
		A := psubs[0]
		F := peer.ID("F, with no sending loop")
		var hasNode, popped, recBefore bool
		step := func(f func(gs *GossipSubRouter)) {
			done := make(chan struct{})
			A.eval <- func() {
				defer close(done)
				f(A.rt.(*GossipSubRouter))
			}
			<-done
		}
		var w *core.Writer
		var ref core.QueueRef
		var old core.Batch
		ask := func(gs *GossipSubRouter) {
			gs.gossipTracer.AddPromise(F, []string{m}) // as the router's dispatch sites do
			gs.noteIWantSent(F, []string{m})
			gs.sendRPC(F, rpcWithControl(nil, nil, []*pb.ControlIWant{{MessageIDs: []string{m}}}, nil, nil, nil), false)
		}
		step(func(gs *GossipSubRouter) {
			if hasNode = gs.node != nil; !hasNode {
				return
			}
			rq := newRpcQueue(16)
			rq.peer = F
			gs.p.peers[F] = rq
			gs.p.queueHooks(rq) // F's queue attached to the node, as a new peer's is
			w, ref = gs.node.w, rq.node.ref
			for range 16 { // F's queue emptied: what the link's start queued
				b, ok, err := w.Poll(ref)
				if !ok || err != nil {
					break
				}
				if b, mode := w.Finalize(ref, b); mode != core.SkipWrite {
					w.Done(ref, b, core.WriteOK, time.Now())
				}
			}
			ask(gs)
			b, ok, err := w.Poll(ref)
			if popped = ok && err == nil; !popped {
				return
			}
			old, _ = w.Finalize(ref, b)
			gs.seacastOfferDropped(F, m) // the old ask's record closes
			ask(gs)                      // a newer ask of m to F, queued after the pop
			recBefore = gs.seacastAskIsQueued(F, m)
			w.Done(ref, old, core.WriteOK, time.Now()) // the old batch's write reported
		})
		if !hasNode || !popped || !recBefore {
			t.Fatalf("node %v, the old ask popped %v, the newer ask recorded %v; want all true", hasNode, popped, recBefore)
		}
		time.Sleep(10 * time.Millisecond) // the report reaches the router (nodeMailbox)
		var recAfter, pending bool
		step(func(gs *GossipSubRouter) {
			recAfter = gs.seacastAskIsQueued(F, m)
			gs.gossipTracer.Lock()
			_, pending = gs.gossipTracer.pending[m][F]
			gs.gossipTracer.Unlock()
			gs.node.queueGone(F)
			delete(gs.p.peers, F)
		})
		if !recAfter || !pending {
			t.Errorf("after the old batch's report: the newer ask still queued %v, its score promise pending %v; want true, true",
				recAfter, pending)
		}
	})
}
