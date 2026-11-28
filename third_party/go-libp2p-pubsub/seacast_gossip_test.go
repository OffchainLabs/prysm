package pubsub

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	pb "github.com/libp2p/go-libp2p-pubsub/pb"
	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/core/peer"
)

// joinPushRoot is the root of column 0's group that the join_push test publishes.
var joinPushRoot = strings.Repeat("g", haveRootLen-1) + string(rune(0))

// joinPushCell is a cell of column 0's group at index i.
func joinPushCell(i int) []byte {
	return append([]byte(joinPushRoot+string(byte(i))), []byte(strings.Repeat("x", 64))...)
}

// newJoinPushFixture: two routers on one path topic, seg/col/0. Heartbeat gossip is off (Dlazy 0,
// GossipFactor 0) and the type announces at the forward to the mesh alone, so a peer outside the
// mesh learns of a cell only from join_push. A's mesh degree is aD (0: B stays out until a GRAFT),
// B's bD (0: B never grafts A itself). At a mesh
// degree of 0 A accepts a GRAFT only from an outbound peer (the stock rule at Dhi): the callers mark
// B so. Both join the topic; A subscribes, and B is left for the caller to subscribe.
func newJoinPushFixture(t *testing.T, ctx context.Context, joinPush bool, aD, bD int, extraA ...Option) (psubs []*PubSub, tps []*Topic, topic string) {
	hosts := getDefaultHosts(t, 2)
	topic = "seg/col/0"
	psubs = getGossipsubsOptFn(ctx, hosts, func(i int, h host.Host) []Option {
		params := DefaultGossipSubParams()
		params.D, params.Dlo, params.Dhi, params.Dout, params.Dscore = 0, 0, 0, 0, 0
		if d := []int{aD, bD}[i]; d > 0 {
			params.D, params.Dlo, params.Dhi = d, d, d+1 // own GRAFTs at the heartbeat
		}
		params.Dlazy, params.GossipFactor = 0, 0
		params.HeartbeatInterval = time.Second
		T := &testObjectType{name: "col", params: TypeParams{RNode: 2}, topics: []string{topic}, store: NewMapCellStore(),
			topicOf: func(root string) (string, bool) { return topic, len(root) == haveRootLen }}
		opts := []Option{
			WithGossipSubParams(params),
			WithMessageIdFn(seacastTestID),
			WithHaveBitmaps(seacastTestIndex),
			WithPhaseForwarding(func(string) bool { return false }, 2),
			WithSeacast([]ObjectType{T}, nil),
		}
		if joinPush {
			opts = append(opts, WithSeacastJoinPush())
		}
		if i == 0 {
			opts = append(opts, extraA...)
		}
		return opts
	})
	for _, ps := range psubs {
		tp, err := ps.Join(topic)
		if err != nil {
			t.Fatal(err)
		}
		tps = append(tps, tp)
	}
	if _, err := tps[0].Subscribe(); err != nil {
		t.Fatal(err)
	}
	return psubs, tps, topic
}

// joinPushRun runs f on ps's router goroutine and waits for it.
func joinPushRun(ps *PubSub, f func(gs *GossipSubRouter)) {
	done := make(chan struct{})
	ps.eval <- func() { f(ps.rt.(*GossipSubRouter)); close(done) }
	<-done
}

// TestSeacastJoinPushNothing: join_push offers nothing of a group past its lifetime. A publishes a
// group of 8 chunks before B is linked. B, outside A's mesh with the heartbeat's gossip off, can
// learn of the group only from join_push, when A takes B's GRAFT. With the group expired at A first,
// B receives none of it. The control: with the group live, B receives its chunks.
func TestSeacastJoinPushNothing(t *testing.T) {
	for _, tc := range []struct {
		name    string
		expired bool
	}{{"expired", true}, {"live", false}} {
		t.Run(tc.name, func(t *testing.T) {
			synctestTest(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				psubs, tps, topic := newJoinPushFixture(t, ctx, true, 0, 0)
				a, b := psubs[0], psubs[1]
				var batch MessageBatch
				for i := range 8 {
					if err := tps[0].AddToBatch(ctx, &batch, joinPushCell(i)); err != nil {
						t.Fatal(err)
					}
				}
				if err := a.PublishBatch(&batch); err != nil {
					t.Fatal(err)
				}
				sub, err := tps[1].Subscribe()
				if err != nil {
					t.Fatal(err)
				}
				var mu sync.Mutex
				got := 0
				go func() {
					for {
						if _, err := sub.Next(ctx); err != nil {
							return
						}
						mu.Lock()
						got++
						mu.Unlock()
					}
				}()
				connect(t, a.host, b.host)
				time.Sleep(500 * time.Millisecond)
				mu.Lock()
				before := got
				mu.Unlock()
				bid := b.host.ID()
				joinPushRun(a, func(gs *GossipSubRouter) {
					if tc.expired {
						gs.seacastExpire([]string{joinPushRoot}) // the application's expiry, which the node takes
					}
					gs.outbound[bid] = true
					gs.handleGraft(bid, &pb.ControlMessage{Graft: []*pb.ControlGraft{{TopicID: &topic}}})
				})
				time.Sleep(time.Second)
				mu.Lock()
				n := got
				mu.Unlock()
				c := a.rt.(*GossipSubRouter).seacast.ctr
				if before != 0 || c.JoinPushAccepted.Load() != 1 {
					t.Fatalf("the scene: B received %d before the GRAFT, join_push accepted %d; want 0 and 1", before, c.JoinPushAccepted.Load())
				}
				if tc.expired && n != 0 || !tc.expired && n == 0 {
					t.Fatalf("B received %d chunks of the group; want none expired, some live", n)
				}
			})
		})
	}
}

// TestSeacastSourceOverlapCounts is the overlap counter's positive control: a doubled announce,
// a peer both pushed and offered, is counted; the single offer is not.
func TestSeacastSourceOverlapCounts(t *testing.T) {
	p1, p2 := peer.ID("p1"), peer.ID("p2")
	tosend := map[peer.ID]struct{}{p2: {}}
	if n := seacastSourceOverlap([]peer.ID{p1, p2}, tosend); n != 1 {
		t.Fatalf("doubled announce counted %d; want 1", n)
	}
	if n := seacastSourceOverlap([]peer.ID{p1}, tosend); n != 0 {
		t.Fatalf("single offer counted %d; want 0", n)
	}
}
