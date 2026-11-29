package pubsub

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	core "github.com/cskiraly/seacast-go"
	pb "github.com/libp2p/go-libp2p-pubsub/pb"
	"github.com/libp2p/go-libp2p/core/host"
)

// TestSeacastNodeIgnoresOtherTopicForms: with the node on, each topic's ids in an IHAVE are of its
// own form. On a path topic an id that is neither a holding's offer nor a chunk's id is ignored, and
// on a stock topic an id of a path topic's form (a chunk's id, a HAVE or WANT pseudo id) is, each
// counted as malformed: the router's own chunk pull and its offer table take nothing of them, over
// the IHAVE limits as well. A stock topic's plain ids, among them one that begins as a v4 WANT does,
// go on as before, and a path topic's chunk ids reach the node.
func TestSeacastNodeIgnoresOtherTopicForms(t *testing.T) {
	const pathTopic, stock = "seg/col/0", "stock"
	rootOf := func(c, g int) string {
		root := make([]byte, haveRootLen)
		root[0], root[1], root[2] = 0xC0, byte(c), byte(g)
		return string(root)
	}
	chunkID := func(root string) string { return root + string([]byte{0}) } // seacastTestIndex's form
	v4Prefix := wantMagic + string([]byte{seacastVersion})
	reservedWant := func(root string) string { // a v4 WANT of its own length, with reserved flag bits
		return v4Prefix + root + string([]byte{0, 0, 0, 0, 0xFC, 0})
	}
	for c, v := range []struct {
		name  string
		topic string
		n     int // ids, each of its own root
		form  func(root string, g int) string
		rpcs  bool // one id per RPC: past the 10th, over the IHAVE limits
		// want: counted as malformed; B's groups in the chunk pull; ids in the offer table for B;
		// ids held back in the chunk pull; offers the node recorded
		malformed, groups, inTable, held, offered int
	}{
		{"chunk-ids-stock", stock, 70, func(r string, _ int) string { return chunkID(r) }, false, 70, 0, 0, 0, 0},
		{"want-ids-stock", stock, 10, func(r string, _ int) string { return encodeWant(r, 0) }, false, 10, 0, 0, 0, 0},
		{"have-offers-stock", stock, 10, func(r string, _ int) string { return encodeHave(r, bitsOf(0)) }, false, 10, 0, 0, 0, 0},
		{"want-ids-path", pathTopic, 10, func(r string, _ int) string { return encodeWant(r, 0) }, false, 10, 0, 0, 0, 0},
		{"chunk-ids-stock-held", stock, 11, func(r string, _ int) string { return chunkID(r) }, true, 11, 0, 0, 0, 0},
		{"control-plain-stock", stock, 10, func(_ string, g int) string { return "plain-id-of-20-bytes"[:19] + string(rune('a'+g)) }, false, 0, 0, 10, 0, 0},
		{"control-chunk-ids-path", pathTopic, 10, func(r string, _ int) string { return chunkID(r) }, false, 0, 0, 0, 0, 10},
		// 20 bytes: the v4 WANT's magic and version, then 15 a stock hash may have
		{"control-want-prefix-stock", stock, 1, func(string, int) string { return v4Prefix + "stock-id-15byte" }, false, 0, 0, 1, 0, 0},
		{"reserved-want-stock", stock, 1, func(r string, _ int) string { return reservedWant(r) }, false, 1, 0, 0, 0, 0},
	} {
		t.Run(v.name, func(t *testing.T) {
			synctestTest(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				hosts := getDefaultHosts(t, 2)
				var breaks, parks, retries atomic.Int64
				psubs := getGossipsubsOptFn(ctx, hosts, func(i int, _ host.Host) []Option {
					if i == 1 {
						return nil // B: a plain gossipsub peer
					}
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
				A, B := psubs[0], hosts[1].ID()
				for _, ps := range psubs {
					for _, topic := range []string{stock, pathTopic} {
						if _, err := ps.Subscribe(topic); err != nil {
							t.Fatal(err)
						}
					}
				}
				connect(t, hosts[0], hosts[1])
				time.Sleep(2 * time.Second)

				ids, roots := make([]string, 0, v.n), make([]string, 0, v.n)
				for g := 0; g < v.n; g++ {
					roots = append(roots, rootOf(c, g))
					ids = append(ids, v.form(roots[g], g))
				}
				batches := [][]string{ids}
				if v.rpcs {
					batches = nil
					for _, mid := range ids {
						batches = append(batches, []string{mid})
					}
				}
				var node, hooked bool
				var malformed int64
				var groups, inTable, held int
				var offered atomic.Int64 // the node's own count, which the router maps nowhere
				done := make(chan struct{})
				A.eval <- func() {
					gs := A.rt.(*GossipSubRouter)
					node = gs.node != nil
					if node {
						for k := range core.Counters {
							if core.CounterName(core.Counter(k)) == "Offered" {
								gs.node.counters[k], hooked = &offered, true
							}
						}
					}
					before := gs.seacast.ctr.Malformed.Load()
					topic := v.topic
					for _, b := range batches {
						gs.HandleRPC(&RPC{from: B, RPC: pb.RPC{Control: &pb.ControlMessage{
							Ihave: []*pb.ControlIHave{{TopicID: &topic, MessageIDs: b}}}}})
					}
					malformed = gs.seacast.ctr.Malformed.Load() - before
					groups = len(gs.pull.lastOffer[B])
					for g, mid := range ids {
						if _, ok := gs.offerTable[mid][B]; ok {
							inTable++
						}
						if gs.pull.held.Holds(seacastGID(roots[g]), 0) {
							held++
						}
					}
					close(done)
				}
				<-done

				if !node || !hooked {
					t.Fatalf("the node built %v, its Offered counter found %v", node, hooked)
				}
				if malformed != int64(v.malformed) || groups != v.groups || inTable != v.inTable || held != v.held || offered.Load() != int64(v.offered) {
					t.Fatalf("malformed %d, B's groups in the pull %d, in the offer table %d, held back %d, offers the node recorded %d; want %d, %d, %d, %d, %d",
						malformed, groups, inTable, held, offered.Load(), v.malformed, v.groups, v.inTable, v.held, v.offered)
				}
			})
		})
	}
}
