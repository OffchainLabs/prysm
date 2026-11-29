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

// TestSeacastNodeRetrySlack: with the node on, the retry of an ask falls due IWANT_WINDOW +
// RETRY_SLACK after the ask, as the fork's pull armed it (pullArmRetry). B offers one chunk on the
// path topic and never answers A's ask; A's node counts its retry only once the window and the
// slack have passed.
func TestSeacastNodeRetrySlack(t *testing.T) {
	const pathTopic, window = "seg/col/0", time.Second
	synctestTest(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		hosts := getDefaultHosts(t, 2)
		var breaks, parks, retries atomic.Int64
		psubs := getGossipsubsOptFn(ctx, hosts, func(i int, _ host.Host) []Option {
			if i == 1 {
				return nil // B: a plain gossipsub peer, which never answers the ask
			}
			T := &testObjectType{name: "col", params: TypeParams{RNode: 2}, topics: []string{pathTopic}, store: NewMapCellStore(),
				topicOf: func(root string) (string, bool) { return pathTopic, len(root) == haveRootLen }}
			return []Option{
				WithMessageIdFn(seacastTestID),
				WithHaveBitmaps(seacastTestIndex),
				WithPhaseForwarding(func(string) bool { return false }, 2),
				WithIWantDiscipline(window),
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
			if _, err := ps.Subscribe(pathTopic); err != nil {
				t.Fatal(err)
			}
		}
		connect(t, hosts[0], hosts[1])
		time.Sleep(2 * time.Second)

		root := make([]byte, haveRootLen)
		root[0] = 0xC1
		mid := string(root) + string([]byte{0}) // seacastTestIndex's form: chunk 0 of the group
		var offered, retried atomic.Int64
		hooked := 0
		done := make(chan struct{})
		A.eval <- func() {
			gs := A.rt.(*GossipSubRouter)
			if gs.node != nil {
				for k := range core.Counters {
					switch core.CounterName(core.Counter(k)) {
					case "Offered":
						gs.node.counters[k] = &offered
						hooked++
					case "Retry":
						gs.node.counters[k] = &retried
						hooked++
					}
				}
			}
			topic := pathTopic
			gs.HandleRPC(&RPC{from: B, RPC: pb.RPC{Control: &pb.ControlMessage{
				Ihave: []*pb.ControlIHave{{TopicID: &topic, MessageIDs: []string{mid}}}}}})
			close(done)
		}
		<-done
		if hooked != 2 || offered.Load() != 1 {
			t.Fatalf("counters hooked %d, offers the node recorded %d; want 2, 1", hooked, offered.Load())
		}

		var at [3]int64
		time.Sleep(window - time.Millisecond)
		at[0] = retried.Load()
		time.Sleep(2 * time.Millisecond) // the window closed 1 ms ago
		at[1] = retried.Load()
		time.Sleep(5 * time.Millisecond) // RETRY_SLACK (5 ms) passed 1 ms ago
		at[2] = retried.Load()
		if at != [3]int64{0, 0, 1} {
			t.Fatalf("retries counted 1 ms before the window closed, 1 ms after, and 1 ms after the slack: %v; want [0 0 1]", at)
		}
	})
}
