package pubsub

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	core "github.com/cskiraly/seacast-go"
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
						if gs.seacast.expired == nil {
							gs.seacast.expired = map[string]struct{}{}
						}
						gs.seacast.expired[root] = struct{}{}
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

// TestSeacastGossipCap: a typed job's ids of a topic are cut to MaxIHaveLength, drawn. With HAVE
// bitmaps announced, a group's ids go out as one bitmap and none is cut, while the ids outside any
// group are; without them, every id counts. The ids handed in are left as they were.
func TestSeacastGossipCap(t *testing.T) {
	gs := &GossipSubRouter{params: DefaultGossipSubParams(), have: newHaveState(seacastTestIndex)}
	gs.params.MaxIHaveLength = 4
	root := strings.Repeat("g", haveRootLen)
	var mids []string
	for i := range 10 {
		mids = append(mids, root+string(byte(i))) // chunk ids of one group
	}
	for i := range 6 {
		mids = append(mids, fmt.Sprintf("plain-%d", i)) // ids outside any group
	}
	in := append([]string(nil), mids...)
	handed := map[string]bool{}
	for _, mid := range in {
		handed[mid] = true
	}
	// kept counts out's grouped and plain ids, each handed in and none repeated.
	kept := func(out []string) (grouped, plain int) {
		t.Helper()
		seen := map[string]bool{}
		for _, mid := range out {
			if seen[mid] || !handed[mid] {
				t.Fatalf("id %q repeated or not handed in: %q", mid, out)
			}
			seen[mid] = true
			if strings.HasPrefix(mid, "plain-") {
				plain++
			} else {
				grouped++
			}
		}
		return grouped, plain
	}
	gs.have.ihaveOn = true
	if g, p := kept(gs.seacastGossipCap(mids)); g != 10 || p != 4 {
		t.Fatalf("with bitmaps, kept %d grouped and %d plain ids; want 10 and 4", g, p)
	}
	// The plain ids kept are drawn: over 32 cuts, each of the six is kept at least once (a fixed cut
	// keeps the same four; a draw leaves one out of all 32 with odds of 6·(1/3)^32).
	drawn := map[string]bool{}
	for range 32 {
		for _, mid := range gs.seacastGossipCap(mids) {
			if strings.HasPrefix(mid, "plain-") {
				drawn[mid] = true
			}
		}
	}
	if len(drawn) != 6 {
		t.Fatalf("over 32 cuts, %d of the 6 plain ids were ever kept; want all 6, drawn", len(drawn))
	}
	gs.have.ihaveOn = false
	for range 32 {
		if g, p := kept(gs.seacastGossipCap(mids)); g+p != 4 {
			t.Fatalf("without bitmaps, kept %d grouped and %d plain ids; want 4 in all", g, p)
		}
	}
	for i := range mids {
		if mids[i] != in[i] {
			t.Fatalf("the ids handed in were changed at %d: %q", i, mids)
		}
	}
}

// TestSeacastGossipCapBeyondBitmap: with HAVE bitmaps announced, an id whose index is MAX_PLAIN_CHUNKS
// or more is not offered: no bitmap carries it, and a receiver's offer guard drops it as an id. Its
// group's ids below the bound are kept, and so is the id at the bound's last index.
func TestSeacastGossipCapBeyondBitmap(t *testing.T) {
	root := strings.Repeat("b", haveRootLen)
	byIndex := map[string]uint32{}
	id := func(i uint32) string {
		mid := fmt.Sprintf("%s/%d", root, i)
		byIndex[mid] = i
		return mid
	}
	index := func(mid string) (string, uint32, bool) {
		i, ok := byIndex[mid]
		return root, i, ok
	}
	gs := &GossipSubRouter{params: DefaultGossipSubParams(), have: newHaveState(index)}
	gs.have.ihaveOn = true
	last, at, past := id(core.MaxPlainChunks-1), id(core.MaxPlainChunks), id(core.MaxPlainChunks+808)
	out := gs.seacastGossipCap([]string{id(0), last, at, past, id(1)})
	if want := []string{id(0), last, id(1)}; fmt.Sprint(out) != fmt.Sprint(want) {
		t.Fatalf("kept %q; want %q", out, want)
	}
	var b haveBits
	for _, mid := range out {
		_, i, _ := index(mid)
		b.Set(i)
	}
	if b.Count() != len(out) {
		t.Fatalf("a bitmap of the kept ids holds %d indices; want %d, every kept id", b.Count(), len(out))
	}
}
