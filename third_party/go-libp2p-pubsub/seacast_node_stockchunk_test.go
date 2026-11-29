package pubsub

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	pb "github.com/libp2p/go-libp2p-pubsub/pb"
	"github.com/libp2p/go-libp2p/core/host"
)

// TestSeacastNodeStockChunkPullAges: a peer offers ids shaped as chunk ids on a stock topic, which is
// not a path topic, so the router's own chunk pull takes them, with the node on as well as off. The
// pull keeps 64 of the peer's groups, and ages them offerTTL after their last offer. With the node
// on, a chunk held back over the IHAVE limits (the 11th offer-bearing RPC in one heartbeat) is
// retried at the next heartbeat and clears, so nothing of it stays after the peer leaves.
func TestSeacastNodeStockChunkPullAges(t *testing.T) {
	for _, v := range []struct {
		name         string
		nodeOn       bool
		groups, rpcs int // ids, each of its own root; rpcs > 1: one id per RPC
	}{{"node", true, 70, 1}, {"no-node", false, 70, 1}, {"held", true, 11, 11}} {
		t.Run(v.name, func(t *testing.T) {
			synctestTest(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				hosts := getDefaultHosts(t, 2)
				pathTopic, stock := "seg/col/0", "stock"
				var breaks, parks, retries atomic.Int64
				psubs := getGossipsubsOptFn(ctx, hosts, func(i int, _ host.Host) []Option {
					if i == 1 {
						return nil // B: a plain gossipsub peer
					}
					opts := []Option{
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
					}
					if v.nodeOn {
						T := &testObjectType{name: "col", params: TypeParams{RNode: 2}, topics: []string{pathTopic}, store: NewMapCellStore(),
							topicOf: func(root string) (string, bool) { return pathTopic, len(root) == haveRootLen }}
						opts = append(opts, WithSeacast([]ObjectType{T}, nil))
					}
					return opts
				})
				A, B := psubs[0], hosts[1].ID()
				for _, ps := range psubs {
					if _, err := ps.Subscribe(stock); err != nil {
						t.Fatal(err)
					}
				}
				connect(t, hosts[0], hosts[1])
				time.Sleep(2 * time.Second)

				ids := make([]string, 0, v.groups)
				for g := 0; g < v.groups; g++ {
					root := make([]byte, haveRootLen)
					root[0], root[1] = 0xC0, byte(g)
					ids = append(ids, root2id(root))
				}
				type state struct {
					node             bool
					peerGroups, held int
				}
				read := func() state {
					var s state
					done := make(chan struct{})
					A.eval <- func() {
						gs := A.rt.(*GossipSubRouter)
						s.node = gs.node != nil
						s.peerGroups = len(gs.pull.lastOffer[B])
						for _, mid := range ids {
							if gs.pull.held.Holds(seacastGID(mid[:haveRootLen]), 0) {
								s.held++
							}
						}
						close(done)
					}
					<-done
					return s
				}
				batches := [][]string{ids}
				if v.rpcs > 1 {
					batches = nil
					for _, mid := range ids {
						batches = append(batches, []string{mid})
					}
				}
				done := make(chan struct{})
				A.eval <- func() {
					topic := stock
					for _, b := range batches {
						A.rt.(*GossipSubRouter).HandleRPC(&RPC{from: B, RPC: pb.RPC{Control: &pb.ControlMessage{
							Ihave: []*pb.ControlIHave{{TopicID: &topic, MessageIDs: b}}}}})
					}
					close(done)
				}
				<-done
				s1 := read()
				time.Sleep(offerTTL + 31*time.Second)
				s2 := read()
				hosts[0].Network().ClosePeer(B)
				time.Sleep(2 * time.Second)
				s3 := read()

				if s1.node != v.nodeOn {
					t.Fatalf("node built %v, want %v", s1.node, v.nodeOn)
				}
				wantGroups, wantHeld := min(v.groups, offeredRootsPerPeer), 0
				if v.rpcs > 1 {
					wantHeld = 1 // the 11th RPC is over the limits
				}
				if s1.peerGroups != wantGroups || s1.held != wantHeld {
					t.Fatalf("after the offers: %d of B's groups kept, %d held; want %d, %d", s1.peerGroups, s1.held, wantGroups, wantHeld)
				}
				if s2.peerGroups != 0 || s2.held != 0 {
					t.Fatalf("past offerTTL: %d of B's groups kept, %d held; want 0, 0", s2.peerGroups, s2.held)
				}
				if s3.held != 0 {
					t.Fatalf("after B left: %d held; want 0", s3.held)
				}
			})
		})
	}
}

// root2id is the tests' chunk id (seacastTestIndex) of index 0 of root.
func root2id(root []byte) string { return string(root) + string([]byte{0}) }
