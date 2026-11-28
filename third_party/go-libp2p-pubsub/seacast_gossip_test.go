package pubsub

import (
	"context"
	"strings"
	"testing"
	"time"

	pb "github.com/libp2p/go-libp2p-pubsub/pb"
	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/core/peer"
)

// joinPushCell is a cell of column 0's group at index i.
func joinPushCell(i int) []byte {
	root := strings.Repeat("g", haveRootLen-1) + string(rune(0))
	return append([]byte(root+string(byte(i))), []byte(strings.Repeat("x", 64))...)
}

// newJoinPushFixture: two routers on one path topic, seg/col/0. Heartbeat gossip is off (Dlazy 0,
// GossipFactor 0) and the type announces at the forward to the mesh alone, so a peer outside the
// mesh learns of a cell only from join_push. A's mesh degree is aD (0: B stays out until a GRAFT),
// B's bD (0: B never grafts A itself). At a mesh
// degree of 0 A accepts a GRAFT only from an outbound peer (the stock rule at Dhi): the callers mark
// B so.
func newJoinPushFixture(t *testing.T, ctx context.Context, joinPush bool, aD, bD int, extraA ...Option) (psubs []*PubSub, topic string) {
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
	if _, err := psubs[0].Subscribe(topic); err != nil {
		t.Fatal(err)
	}
	return psubs, topic
}

// joinPushRun runs f on ps's router goroutine and waits for it.
func joinPushRun(ps *PubSub, f func(gs *GossipSubRouter)) {
	done := make(chan struct{})
	ps.eval <- func() { f(ps.rt.(*GossipSubRouter)); close(done) }
	<-done
}

// joinPushHeld is what B stores of column 0's group, by index.
func joinPushHeld(ps *PubSub) (held []uint32) {
	joinPushRun(ps, func(gs *GossipSubRouter) {
		if e := gs.have.mine[seacastGID(strings.Repeat("g", haveRootLen-1)+string(rune(0)))]; e != nil {
			for i := uint32(0); i < 8; i++ {
				if e.Bits.Has(i) {
					held = append(held, i)
				}
			}
		}
	})
	return held
}

// TestSeacastJoinPushNothing: join_push offers nothing of a group past its lifetime.
func TestSeacastJoinPushNothing(t *testing.T) {
	for _, tc := range []struct {
		name    string
		expired bool
	}{{"expired", true}} {
		t.Run(tc.name, func(t *testing.T) {
			synctestTest(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				psubs, topic := newJoinPushFixture(t, ctx, true, 0, 0)
				a, b := psubs[0], psubs[1]
				if err := a.Publish(topic, joinPushCell(1)); err != nil {
					t.Fatal(err)
				}
				if _, err := b.Subscribe(topic); err != nil {
					t.Fatal(err)
				}
				connect(t, a.host, b.host)
				time.Sleep(500 * time.Millisecond)
				root := strings.Repeat("g", haveRootLen-1) + string(rune(0))
				bid := b.host.ID()
				joinPushRun(a, func(gs *GossipSubRouter) {
					if tc.expired {
						gs.seacastExpire([]string{root}) // the application's expiry, which the node takes
					}
					gs.outbound[bid] = true
					gs.handleGraft(bid, &pb.ControlMessage{Graft: []*pb.ControlGraft{{TopicID: &topic}}})
				})
				time.Sleep(300 * time.Millisecond)
				c := a.rt.(*GossipSubRouter).seacast.ctr
				want := int64(1)
				if c.JoinPushAccepted.Load() != want || c.JoinPushIDs.Load() != 0 || len(joinPushHeld(b)) != 0 {
					t.Fatalf("accepted %d (want %d), ids %d, B holds %v; want nothing offered or held", c.JoinPushAccepted.Load(), want, c.JoinPushIDs.Load(), joinPushHeld(b))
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
