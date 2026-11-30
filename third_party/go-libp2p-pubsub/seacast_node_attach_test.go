package pubsub

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	core "github.com/cskiraly/seacast-go"
	pb "github.com/libp2p/go-libp2p-pubsub/pb"
	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/core/peer"
	"github.com/libp2p/go-libp2p/core/protocol"
	"google.golang.org/protobuf/proto"
)

// The write-time hook (SeacastAttaching): the node writes each chunk of an attaching type to a peer
// in the form the type gives at the write, leaves out a write the type puts off and an offer of a
// group the type holds, tells the type of each peer that sent a chunk or a holding of a group, and
// splits an RPC the forms push over the size limit.

// testAttachingType is the aggregates' test type with the hook. A chunk's forms keep the stored
// message's first base bytes (its id's bytes and body) and add the claim to a peer not yet told of
// the group, which a claim's write or the node's word (SeacastTold) tells; a held group's writes are
// put off.
type testAttachingType struct {
	*testAggregateType
	base  int
	claim []byte

	amu     sync.Mutex
	told    map[string]map[peer.ID]bool // by the node's word or a claim written
	toldBy  map[string]map[peer.ID]bool // by the node's word alone
	held    map[string]bool
	claims  map[peer.ID]int // claimed forms given, by peer
	putOffs []string        // "root index peer" of each write put off
}

func newTestAttachingType(claim []byte) *testAttachingType {
	return &testAttachingType{testAggregateType: newTestAggregateType(), base: haveRootLen + 1 + 64, claim: claim,
		told: map[string]map[peer.ID]bool{}, toldBy: map[string]map[peer.ID]bool{}, held: map[string]bool{},
		claims: map[peer.ID]int{}}
}

func (t *testAttachingType) SeacastWrite(root string, index uint32, m *Message, p peer.ID) *pb.Message {
	t.amu.Lock()
	defer t.amu.Unlock()
	if t.held[root] {
		t.putOffs = append(t.putOffs, fmt.Sprintf("%x %d %s", root[:2], index, p))
		return nil
	}
	base := m.GetData()[:t.base]
	data := bytes.Clone(base)
	if !t.told[root][p] {
		if t.told[root] == nil {
			t.told[root] = map[peer.ID]bool{}
		}
		t.told[root][p] = true
		t.claims[p]++
		data = append(data, t.claim...)
	}
	topic := m.GetTopic()
	return &pb.Message{Data: data, Topic: &topic}
}

func (t *testAttachingType) SeacastOfferable(root string) bool {
	t.amu.Lock()
	defer t.amu.Unlock()
	return !t.held[root]
}

func (t *testAttachingType) SeacastTold(root string, p peer.ID) {
	t.amu.Lock()
	defer t.amu.Unlock()
	for _, m := range []map[string]map[peer.ID]bool{t.told, t.toldBy} {
		if m[root] == nil {
			m[root] = map[peer.ID]bool{}
		}
		m[root][p] = true
	}
}

// claimed says whether a written message carries the claim.
func (t *testAttachingType) claimed(m *pb.Message) bool { return len(m.GetData()) > t.base }

// toldSet is the peers the node told the type of, for root.
func (t *testAttachingType) toldSet(root string) map[peer.ID]bool {
	t.amu.Lock()
	defer t.amu.Unlock()
	out := map[peer.ID]bool{}
	for p := range t.toldBy[root] {
		out[p] = true
	}
	return out
}

// chunkItem is chunk index of g, stored as a message of data on topic, as the node's entry carries it.
func chunkItem(g core.GroupID, index uint32, data []byte, topic string) (core.EntryItem, *Message) {
	m := &Message{Message: &pb.Message{Data: data, Topic: &topic}}
	return core.EntryItem{Msg: core.Chunk{Group: g, Index: index, Data: data, Ref: m}}, m
}

func offerItem(g core.GroupID, index uint32) core.EntryItem {
	h := core.Have{Group: g, Offer: true}
	h.Bits.Set(index)
	return core.EntryItem{Msg: h}
}

// typesChunkOf is chunk i of root with a body of n bytes, in the tests' id form.
func typesChunkOf(root string, i, n int) []byte {
	return append([]byte(root+string(byte(i))), []byte(strings.Repeat("y", n))...)
}

// attachOptions is a router's options with the payload's type and an attaching aggregates' type.
func attachOptions(P *testObjectType, A *testAttachingType, params GossipSubParams, extra ...Option) []Option {
	return append([]Option{
		WithGossipSubParams(params),
		WithMessageIdFn(seacastTestID),
		WithHaveBitmaps(seacastTestIndex),
		WithPhaseForwarding(func(string) bool { return false }, 2),
		WithSeacast([]ObjectType{P, A}, nil),
	}, extra...)
}

// TestSeacastNodeAttachWrites (the binding's part): the RPC written to a peer carries each chunk
// of an attaching type in the form the type gives for that peer: the first with the claim, the next
// without; a held group's chunk and its offer are left out, and the payload's chunk and offer go as
// before. To another peer the claim goes again, with its first chunk.
func TestSeacastNodeAttachWrites(t *testing.T) {
	synctestTest(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		hosts := getDefaultHosts(t, 1)
		P, Agg := newTestPayloadType(), newTestAttachingType(bytes.Repeat([]byte{0xC1}, 40))
		ps := getGossipsubsOptFn(ctx, hosts, func(int, host.Host) []Option {
			return attachOptions(P, Agg, DefaultGossipSubParams())
		})[0]
		aggRoot, heldRoot, payRoot := typesRoot(7), typesRoot(8), typesRoot(9)
		Agg.record(aggRoot)
		Agg.record(heldRoot)
		Agg.held[heldRoot] = true
		g := core.NewGroupID(SeacastTypeAggregate, [32]byte([]byte(aggRoot)), 0)
		gh := core.NewGroupID(SeacastTypeAggregate, [32]byte([]byte(heldRoot)), 0)
		gp := core.NewGroupID(core.TypePayload, [32]byte([]byte(payRoot)), 0)
		p, q := peer.ID("t-peer-p"), peer.ID("t-peer-q")
		joinPushRun(ps, func(gs *GossipSubRouter) {
			c0, m0 := chunkItem(g, 0, typesChunk(aggRoot, 0), typesAggregateTopic)
			c1, m1 := chunkItem(g, 1, typesChunk(aggRoot, 1), typesAggregateTopic)
			ch, _ := chunkItem(gh, 0, typesChunk(heldRoot, 0), typesAggregateTopic)
			cp, mp := chunkItem(gp, 0, typesChunk(payRoot, 0), typesPayloadTopic)
			items := []core.EntryItem{c0, c1, ch, cp, offerItem(g, 2), offerItem(gh, 1), offerItem(gp, 3)}
			rpcs := gs.nodeEncodeBatch(p, items)
			if len(rpcs) != 1 {
				t.Fatalf("%d RPCs to p; want 1", len(rpcs))
			}
			pub := rpcs[0].GetPublish()
			if len(pub) != 3 {
				t.Fatalf("%d messages to p; want 3 (the aggregate's two, the payload's one)", len(pub))
			}
			if !Agg.claimed(pub[0]) || !bytes.Equal(pub[0].GetData(), append(bytes.Clone(m0.GetData()), Agg.claim...)) {
				t.Errorf("p's first aggregate chunk %x; want the stored chunk with the claim", pub[0].GetData())
			}
			if Agg.claimed(pub[1]) || !bytes.Equal(pub[1].GetData(), m1.GetData()) {
				t.Errorf("p's second aggregate chunk %x; want the stored chunk without the claim", pub[1].GetData())
			}
			if pub[2] != mp.Message {
				t.Errorf("the payload's chunk not written as stored")
			}
			var offered []string
			for _, ih := range rpcs[0].GetControl().GetIhave() {
				for _, id := range ih.GetMessageIDs() {
					root, _, _ := decodeHave(id)
					offered = append(offered, ih.GetTopicID()+" "+fmt.Sprintf("%x", root[:2]))
				}
			}
			want := []string{typesAggregateTopic + " " + fmt.Sprintf("%x", aggRoot[:2]), typesPayloadTopic + " " + fmt.Sprintf("%x", payRoot[:2])}
			if strings.Join(offered, ",") != strings.Join(want, ",") {
				t.Errorf("offers to p %v; want %v (none of the held group)", offered, want)
			}
			if len(Agg.putOffs) != 1 || Agg.putOffs[0] != fmt.Sprintf("%x 0 %s", heldRoot[:2], p) {
				t.Errorf("writes put off %v; want the held group's chunk 0 to p", Agg.putOffs)
			}
			// To q, the claim goes with q's first chunk of the group.
			rpcs = gs.nodeEncodeBatch(q, []core.EntryItem{c1})
			if len(rpcs) != 1 || len(rpcs[0].GetPublish()) != 1 || !Agg.claimed(rpcs[0].GetPublish()[0]) {
				t.Errorf("q's first chunk of the group not claimed")
			}
		})
	})
}

// TestSeacastNodeAttachTold (the binding's part): the node tells the type of each peer that
// sent it a chunk of a group, or a holding of it, so that the type never writes the claim to such a
// peer. A publishes a group of 4 chunks to B and C, which hold and forward among themselves. At each
// node, the peers the node told the type of are those it received a chunk or a holding of the
// group from, as its RPCs show; and each node received the claim at most once from each sender.
func TestSeacastNodeAttachTold(t *testing.T) {
	synctestTest(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		hosts := getDefaultHosts(t, 3)
		claim := bytes.Repeat([]byte{0xC2}, 40)
		Ps := []*testObjectType{newTestPayloadType(), newTestPayloadType(), newTestPayloadType()}
		As := []*testAttachingType{newTestAttachingType(claim), newTestAttachingType(claim), newTestAttachingType(claim)}
		recs := []*chunkRec{{base: As[0].base}, {base: As[1].base}, {base: As[2].base}}
		psubs := getGossipsubsOptFn(ctx, hosts, func(i int, _ host.Host) []Option {
			return attachOptions(Ps[i], As[i], DefaultGossipSubParams(), WithRawTracer(recs[i]))
		})
		root := typesRoot(10)
		var tps []*Topic
		for i, ps := range psubs {
			if i > 0 {
				A := As[i]
				if err := ps.RegisterTopicValidator(typesAggregateTopic, func(_ context.Context, _ peer.ID, m *Message) bool {
					A.record(string(m.GetData()[:haveRootLen]))
					return true
				}); err != nil {
					t.Fatal(err)
				}
			}
			tp, err := ps.Join(typesAggregateTopic)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := tp.Subscribe(); err != nil {
				t.Fatal(err)
			}
			tps = append(tps, tp)
		}
		connect(t, hosts[0], hosts[1])
		connect(t, hosts[0], hosts[2])
		connect(t, hosts[1], hosts[2])
		time.Sleep(2 * time.Second)
		As[0].record(root)
		publishGroup(t, ctx, psubs[0], tps[0], root, 4)
		time.Sleep(3 * time.Second)

		ids := []peer.ID{hosts[0].ID(), hosts[1].ID(), hosts[2].ID()}
		for i := range psubs {
			got, sent := As[i].toldSet(root), recs[i].senders(root)
			if len(sent) == 0 && i > 0 {
				t.Errorf("node %d received nothing of the group", i)
			}
			for p := range sent {
				if !got[p] {
					t.Errorf("node %d received a chunk or holding from %s and did not tell the type", i, p)
				}
			}
			for p := range got {
				if !sent[p] {
					t.Errorf("node %d told the type of %s, which sent it nothing of the group", i, p)
				}
			}
			for p, n := range recs[i].claimsFrom(root) {
				if n > 1 {
					t.Errorf("node %d received the claim %d times from %s; want at most once", i, n, p)
				}
			}
		}
		if n := recs[1].claimsFrom(root)[ids[0]]; n != 1 {
			t.Errorf("B received the claim %d times from A, the source; want once", n)
		}
	})
}

// chunkRec records, at a node, the chunks and holdings of each group it receives, by sender, and the
// claimed chunks among them.
type chunkRec struct {
	base   int
	mu     sync.Mutex
	from   map[string]map[peer.ID]bool
	claims map[string]map[peer.ID]int
}

func (r *chunkRec) note(root string, p peer.ID, claimed bool) {
	if r.from == nil {
		r.from, r.claims = map[string]map[peer.ID]bool{}, map[string]map[peer.ID]int{}
	}
	if r.from[root] == nil {
		r.from[root], r.claims[root] = map[peer.ID]bool{}, map[peer.ID]int{}
	}
	r.from[root][p] = true
	if claimed {
		r.claims[root][p]++
	}
}

func (r *chunkRec) senders(root string) map[peer.ID]bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := map[peer.ID]bool{}
	for p := range r.from[root] {
		out[p] = true
	}
	return out
}

func (r *chunkRec) claimsFrom(root string) map[peer.ID]int {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := map[peer.ID]int{}
	for p, n := range r.claims[root] {
		out[p] = n
	}
	return out
}

func (r *chunkRec) RecvRPC(rpc *RPC) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, m := range rpc.GetPublish() {
		if m.GetTopic() == typesAggregateTopic && len(m.GetData()) >= haveRootLen {
			r.note(string(m.GetData()[:haveRootLen]), rpc.from, len(m.GetData()) > r.base)
		}
	}
	for _, idw := range rpc.GetControl().GetIdontwant() {
		for _, mid := range idw.GetMessageIDs() {
			if root, _, _, _, ok, mal := decodeHaveV2(mid); ok && !mal {
				r.note(root, rpc.from, false)
			} else if root, _, ok := decodeHave(mid); ok {
				r.note(root, rpc.from, false)
			}
		}
	}
}

func (*chunkRec) OnNewOutboundStream(peer.ID, protocol.ID)      {}
func (*chunkRec) OnClosedOutboundStream(peer.ID)                {}
func (*chunkRec) Join(string)                                   {}
func (*chunkRec) Leave(string)                                  {}
func (*chunkRec) Graft(peer.ID, string)                         {}
func (*chunkRec) Prune(peer.ID, string)                         {}
func (*chunkRec) ValidateMessage(*Message)                      {}
func (*chunkRec) DeliverMessage(*Message)                       {}
func (*chunkRec) RejectMessage(*Message, string)                {}
func (*chunkRec) DuplicateMessage(*Message)                     {}
func (*chunkRec) ThrottlePeer(peer.ID)                          {}
func (*chunkRec) SendRPC(*RPC, peer.ID)                         {}
func (*chunkRec) SendRPCCompleted(*RPC, peer.ID, time.Duration) {}
func (*chunkRec) DropRPC(*RPC, peer.ID)                         {}
func (*chunkRec) UndeliverableMessage(*Message)                 {}

// TestSeacastNodeAttachSplit: an RPC that the claim pushes over the size limit goes out in two,
// each under it. Two chunks of 1,234 bytes fit one RPC under a limit of 3,000 bytes; with a claim of
// 1,000 bytes on the first they don't, and the write is two RPCs, each under the limit, with the
// chunks in their order. The control: to a peer already told, one RPC.
func TestSeacastNodeAttachSplit(t *testing.T) {
	synctestTest(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		hosts := getDefaultHosts(t, 1)
		P, Agg := newTestPayloadType(), newTestAttachingType(bytes.Repeat([]byte{0xC3}, 1000))
		Agg.base = haveRootLen + 1 + 1234
		ps := getGossipsubsOptFn(ctx, hosts, func(int, host.Host) []Option {
			return attachOptions(P, Agg, DefaultGossipSubParams())
		})[0]
		root := typesRoot(11)
		Agg.record(root)
		g := core.NewGroupID(SeacastTypeAggregate, [32]byte([]byte(root)), 0)
		p, told := peer.ID("t-peer-p"), peer.ID("t-peer-told")
		Agg.SeacastTold(root, told)
		const limit = 3000
		joinPushRun(ps, func(gs *GossipSubRouter) {
			old := gs.p.maxMessageSize
			gs.p.maxMessageSize = limit
			defer func() { gs.p.maxMessageSize = old }()
			c0, _ := chunkItem(g, 0, typesChunkOf(root, 0, 1234), typesAggregateTopic)
			c1, _ := chunkItem(g, 1, typesChunkOf(root, 1, 1234), typesAggregateTopic)
			stored := &RPC{RPC: pb.RPC{Publish: []*pb.Message{c0.Msg.(core.Chunk).Ref.(*Message).Message, c1.Msg.(core.Chunk).Ref.(*Message).Message}}}
			if n := proto.Size(&stored.RPC); n > limit {
				t.Fatalf("the stored chunks' RPC is %d bytes, over the limit %d: the scene is wrong", n, limit)
			}
			rpcs := gs.nodeEncodeBatch(p, []core.EntryItem{c0, c1})
			if len(rpcs) != 2 {
				t.Fatalf("%d RPCs with the claim; want 2", len(rpcs))
			}
			for k, rpc := range rpcs {
				if n := proto.Size(&rpc.RPC); n > limit || len(rpc.GetPublish()) != 1 {
					t.Errorf("RPC %d: %d bytes, %d messages; want under %d, one", k, n, len(rpc.GetPublish()), limit)
				}
			}
			if !Agg.claimed(rpcs[0].GetPublish()[0]) || rpcs[1].GetPublish()[0].GetData()[haveRootLen] != 1 {
				t.Errorf("the split RPCs do not carry the claimed chunk 0, then chunk 1")
			}
			if rpcs := gs.nodeEncodeBatch(told, []core.EntryItem{c0, c1}); len(rpcs) != 1 || len(rpcs[0].GetPublish()) != 2 {
				t.Errorf("to a peer told: %d RPCs; want one with both chunks", len(rpcs))
			}
		})
	})
}

// TestSeacastNodeAttachConcurrentWrites: encodes for 8 peers run at once, as their send loops
// run them, while the router's goroutine tells the type of peers; go test -race with GOMAXPROCS 2
// finds no race, and no peer gets the claim twice. The router is built without a host, so that the
// goroutines run in parallel (a synctest bubble under the race detector runs on one).
func TestSeacastNodeAttachConcurrentWrites(t *testing.T) {
	P, Agg := newTestPayloadType(), newTestAttachingType(bytes.Repeat([]byte{0xC4}, 40))
	gs := &GossipSubRouter{}
	ps := &PubSub{rt: gs, maxMessageSize: DefaultMaxMessageSize, maxControlMessageSize: DefaultMaxControlMessageSize}
	for _, o := range attachOptions(P, Agg, DefaultGossipSubParams())[2:] { // the HAVE machinery, phase path, types
		if err := o(ps); err != nil {
			t.Fatal(err)
		}
	}
	gs.p = ps
	root := typesRoot(12)
	Agg.record(root)
	g := core.NewGroupID(SeacastTypeAggregate, [32]byte([]byte(root)), 0)
	var items []core.EntryItem
	for i := range uint32(4) {
		c, _ := chunkItem(g, i, typesChunk(root, int(i)), typesAggregateTopic)
		items = append(items, c)
	}
	items = append(items, offerItem(g, 5))
	var wg sync.WaitGroup
	peers := make([]peer.ID, 8)
	for k := range peers {
		peers[k] = peer.ID(fmt.Sprintf("t-loop-%d", k))
	}
	for _, p := range peers {
		wg.Go(func() {
			for range 200 {
				for _, rpc := range gs.nodeEncodeBatch(p, items) {
					_ = proto.Size(&rpc.RPC)
				}
			}
		})
	}
	wg.Go(func() {
		for k := range 400 {
			Agg.SeacastTold(root, peers[k%len(peers)])
			_, _ = Agg.TopicOf(root)
		}
	})
	wg.Wait()
	for _, p := range peers {
		if n := Agg.claims[p]; n > 1 {
			t.Errorf("%s got the claim %d times", p, n)
		}
	}
}
