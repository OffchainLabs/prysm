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
// does its record. F is a peer whose queue is attached to the node with no sending loop, so what the
// drop leaves stays to be read.
func TestSeacastNodeDroppedStockAskLeavesQueue(t *testing.T) {
	const pathTopic = "seg/col/0"
	const m, o = "stock-message-mmmmmmm", "stock-message-ooooooo"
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
			typed, wire []string
			wireItems   int
		}
		var before, after queued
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
			before = read()
			open = gs.seacastOfferDropped(F, m)
			after = read()
			recM, recO = gs.seacastAskIsQueued(F, m), gs.seacastAskIsQueued(F, o)
			dropped = gs.seacast.ctr.F13AskDropped.Load()
		}
		<-done
		if !hasNode {
			t.Fatal("the node is off")
		}
		if !slices.Equal(before.typed, []string{m}) || !slices.Equal(before.wire, []string{m, o, m}) {
			t.Fatalf("queued before the drop: typed %q, router's %q; want [m], [m o m]", before.typed, before.wire)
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
	})
}
