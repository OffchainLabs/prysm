package pubsub

import (
	"context"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	core "github.com/cskiraly/seacast-go"
	pb "github.com/libp2p/go-libp2p-pubsub/pb"
	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/core/peer"
	"github.com/libp2p/go-libp2p/core/protocol"
)

// The node with a second object type beside the payload's: the aggregates', whose groups the node
// names by the binding's own type id (SeacastTypeAggregate). A group's chunks and offers take their
// type from the topic they travel on; a holding or a WANT, which names a root alone, takes it from
// the type that recorded the root, and a root no such type recorded stays the payload's.

const (
	typesPayloadTopic   = "seg/payload"
	typesAggregateTopic = "seg/aggregate"
)

// testAggregateType is a test type of the aggregates' type id. Its TopicOf answers only for the
// roots it recorded, as the aggregate type records a group at its first valid chunk, or its own
// group before it publishes.
type testAggregateType struct {
	testObjectType
	mu       sync.Mutex
	recorded map[string]bool
}

func newTestAggregateType() *testAggregateType {
	return &testAggregateType{
		testObjectType: testObjectType{name: "aggregate", params: TypeParams{RNode: 2}, topics: []string{typesAggregateTopic},
			store: NewMapCellStore(), indexCount: 4, threshold: 4},
		recorded: map[string]bool{},
	}
}

func (t *testAggregateType) SeacastTypeID() TypeID { return SeacastTypeAggregate }

func (t *testAggregateType) record(root string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.recorded[root] = true
}

func (t *testAggregateType) TopicOf(root string) (string, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.recorded[root] {
		return "", false
	}
	return typesAggregateTopic, true
}

// newTestPayloadType is the payload's test type: every root on its topic, as the payload type
// places a root it has not seen on the current topic.
func newTestPayloadType() *testObjectType {
	return &testObjectType{name: "payload", params: TypeParams{RNode: 2}, topics: []string{typesPayloadTopic},
		store: NewMapCellStore(), indexCount: 4, threshold: 4,
		topicOf: func(root string) (string, bool) { return typesPayloadTopic, len(root) == haveRootLen }}
}

// typesRoot is a test group's root, told apart by its first byte.
func typesRoot(b byte) string {
	root := make([]byte, haveRootLen)
	root[0], root[1] = 0xA6, b
	return string(root)
}

// typesChunk is chunk i of root in the tests' id form (seacastTestID): the root, the index, a body.
func typesChunk(root string, i int) []byte {
	return append([]byte(root+string(byte(i))), []byte(strings.Repeat("x", 64))...)
}

// typesOptions is a router's options with the payload's and the aggregates' types.
func typesOptions(P *testObjectType, A *testAggregateType, params GossipSubParams, extra ...Option) []Option {
	return append([]Option{
		WithGossipSubParams(params),
		WithMessageIdFn(seacastTestID),
		WithHaveBitmaps(seacastTestIndex),
		WithPhaseForwarding(func(string) bool { return false }, 2),
		WithSeacast([]ObjectType{P, A}, nil),
	}, extra...)
}

// publishGroup publishes root's chunks 0..n-1 in one batch on tp.
func publishGroup(t *testing.T, ctx context.Context, ps *PubSub, tp *Topic, root string, n int) {
	t.Helper()
	var batch MessageBatch
	for i := range n {
		if err := tp.AddToBatch(ctx, &batch, typesChunk(root, i)); err != nil {
			t.Fatal(err)
		}
	}
	if err := ps.PublishBatch(&batch); err != nil {
		t.Fatal(err)
	}
}

// countDeliveries counts what sub delivers, until ctx ends.
func countDeliveries(ctx context.Context, sub *Subscription, mu *sync.Mutex, n *int) {
	go func() {
		for {
			if _, err := sub.Next(ctx); err != nil {
				return
			}
			mu.Lock()
			*n++
			mu.Unlock()
		}
	}()
}

// TestSeacastNodeTwoTypesGroups: with both types, a root first met on the aggregate topic maps
// to GroupID(3, key, 0) and back, and a payload root still maps to GroupID(0, key, 0). A publishes a
// group of 4 chunks of each type; B, linked to A on both topics, receives both. B's node names the
// aggregate group by the aggregates' type and the payload group by the payload's, and stores each in
// its own type's store. By root alone, the aggregate root is the payload's until B's validator
// records it (as the aggregate type records a group at its first valid chunk), and the aggregates'
// after; the payload root is the payload's throughout.
func TestSeacastNodeTwoTypesGroups(t *testing.T) {
	synctestTest(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		hosts := getDefaultHosts(t, 2)
		Ps := []*testObjectType{newTestPayloadType(), newTestPayloadType()}
		As := []*testAggregateType{newTestAggregateType(), newTestAggregateType()}
		psubs := getGossipsubsOptFn(ctx, hosts, func(i int, _ host.Host) []Option {
			return typesOptions(Ps[i], As[i], DefaultGossipSubParams())
		})
		A, B := psubs[0], psubs[1]
		aggRoot, payRoot := typesRoot(1), typesRoot(2)
		recordedBefore := make(chan bool, 1)
		if err := B.RegisterTopicValidator(typesAggregateTopic, func(_ context.Context, _ peer.ID, m *Message) bool {
			As[1].mu.Lock()
			if len(recordedBefore) == 0 {
				recordedBefore <- As[1].recorded[aggRoot]
			}
			As[1].mu.Unlock()
			As[1].record(string(m.GetData()[:haveRootLen]))
			return true
		}); err != nil {
			t.Fatal(err)
		}
		var tps [2][2]*Topic // by host, then payload and aggregate
		var mu sync.Mutex
		var got [2]int // B's deliveries: payload, aggregate
		for i, ps := range psubs {
			for k, topic := range []string{typesPayloadTopic, typesAggregateTopic} {
				tp, err := ps.Join(topic)
				if err != nil {
					t.Fatal(err)
				}
				sub, err := tp.Subscribe()
				if err != nil {
					t.Fatal(err)
				}
				tps[i][k] = tp
				if i == 1 {
					countDeliveries(ctx, sub, &mu, &got[k])
				}
			}
		}
		connect(t, hosts[0], hosts[1])
		time.Sleep(2 * time.Second)

		// B's view of the aggregate root before any chunk of it: no type recorded it, and the payload's
		// places every root, so it is the payload's.
		var before core.GroupID
		joinPushRun(B, func(gs *GossipSubRouter) { before, _ = gs.nodeGroupOf(aggRoot) })
		if want := core.NewGroupID(core.TypePayload, [32]byte([]byte(aggRoot)), 0); before != want {
			t.Fatalf("an unrecorded root by itself: %x; want the payload's %x", before, want)
		}

		As[0].record(aggRoot) // A's own group, recorded before A publishes it
		publishGroup(t, ctx, A, tps[0][1], aggRoot, 4)
		publishGroup(t, ctx, A, tps[0][0], payRoot, 4)
		time.Sleep(2 * time.Second)

		mu.Lock()
		delivered := got
		mu.Unlock()
		if delivered != [2]int{4, 4} {
			t.Fatalf("B delivered %v (payload, aggregate); want [4 4]", delivered)
		}
		if was := <-recordedBefore; was {
			t.Fatalf("the aggregate root recorded at B before its first chunk was validated")
		}

		aggKey, payKey := [32]byte([]byte(aggRoot)), [32]byte([]byte(payRoot))
		gAgg := core.NewGroupID(SeacastTypeAggregate, aggKey, 0)
		gPay := core.NewGroupID(core.TypePayload, payKey, 0)
		if SeacastTypeAggregate != core.TypeID(3) {
			t.Fatalf("the aggregates' type id %d; want 3", SeacastTypeAggregate)
		}
		joinPushRun(B, func(gs *GossipSubRouter) {
			b := gs.node
			if b == nil {
				t.Fatalf("B runs no node with both types")
			}
			// The chunks' groups, as the node noted their ids.
			if b.ids[gAgg] == nil || b.ids[gPay] == nil {
				t.Errorf("B's node noted the aggregate group %v and the payload group %v; want both", b.ids[gAgg] != nil, b.ids[gPay] != nil)
			}
			if b.ids[core.NewGroupID(core.TypePayload, aggKey, 0)] != nil || b.ids[core.NewGroupID(SeacastTypeAggregate, payKey, 0)] != nil {
				t.Errorf("a group noted under the other type's id")
			}
			// Each type's store holds its own group's chunks, and none of the other's.
			for i := range uint32(4) {
				if _, ok := As[1].store.Get(aggRoot, i); !ok {
					t.Errorf("aggregate chunk %d not in the aggregates' store", i)
				}
				if _, ok := Ps[1].store.Get(payRoot, i); !ok {
					t.Errorf("payload chunk %d not in the payload's store", i)
				}
				if _, ok := As[1].store.Get(payRoot, i); ok {
					t.Errorf("payload chunk %d in the aggregates' store", i)
				}
				if _, ok := Ps[1].store.Get(aggRoot, i); ok {
					t.Errorf("aggregate chunk %d in the payload's store", i)
				}
			}
			// By root alone, once recorded: the aggregates'. The payload root stays the payload's.
			if g, ok := gs.nodeGroupOf(aggRoot); !ok || g != gAgg {
				t.Errorf("the recorded aggregate root maps to %x %v; want %x", g, ok, gAgg)
			}
			if g, ok := gs.nodeGroupOf(payRoot); !ok || g != gPay {
				t.Errorf("the payload root maps to %x %v; want %x", g, ok, gPay)
			}
		})
		// And back: each group's root, and its holding's id, name the root.
		for _, c := range []struct {
			g    core.GroupID
			root string
		}{{gAgg, aggRoot}, {gPay, payRoot}} {
			if r, ok := seacastRootOf(c.g); !ok || r != c.root {
				t.Fatalf("the root of %x: %x %v; want %x", c.g, r, ok, c.root)
			}
			h := core.Have{Group: c.g}
			h.Bits.Set(0)
			h.Bits.Set(3)
			id, ok := seacastHaveID(h)
			if want := encodeHaveV2(c.root, bitsOf(0, 3), false, false); !ok || id != want {
				t.Fatalf("the holding of %x as %x %v; want %x", c.g, id, ok, want)
			}
		}
		if _, ok := seacastRootOf(core.NewGroupID(core.TypeColumn, aggKey, 0)); ok {
			t.Fatalf("a column's group named by the binding")
		}
	})
}

// TestSeacastNodeTwoTypesAsks: a WANT for an unseen root that only the payload type places goes
// to the payload: as a v4 WANT, a v1 WANT and a chunk's id, it names the payload's group, whose store
// answers it. The control: once the aggregate type recorded a root, the same asks of it name the
// aggregates' group, answered from their store.
func TestSeacastNodeTwoTypesAsks(t *testing.T) {
	synctestTest(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		hosts := getDefaultHosts(t, 1)
		P, Agg := newTestPayloadType(), newTestAggregateType()
		ps := getGossipsubsOptFn(ctx, hosts, func(int, host.Host) []Option {
			return typesOptions(P, Agg, DefaultGossipSubParams())
		})[0]
		unseen, recorded := typesRoot(3), typesRoot(4)
		Agg.record(recorded)
		joinPushRun(ps, func(gs *GossipSubRouter) {
			b := gs.node
			if b == nil {
				t.Fatalf("no node with both types")
			}
			stored := map[string]*Message{}
			for _, c := range []struct {
				root  string
				topic string
				store *MapCellStore
			}{{unseen, typesPayloadTopic, P.store}, {recorded, typesAggregateTopic, Agg.store}} {
				topic := c.topic
				m := &Message{Message: newTestPBMessage(typesChunk(c.root, 3), topic)}
				c.store.Put(c.root, 3, m)
				stored[c.root] = m
			}
			for _, c := range []struct {
				root string
				t    core.TypeID
			}{{unseen, core.TypePayload}, {recorded, SeacastTypeAggregate}} {
				want := core.NewGroupID(c.t, [32]byte([]byte(c.root)), 0)
				for form, mid := range map[string]string{
					"v4 WANT":    encodeWantV2(c.root, 3, false, 0),
					"v1 WANT":    encodeWant(c.root, 3),
					"chunk's id": c.root + string([]byte{3}),
				} {
					a, path, drop := b.askOf(mid)
					if !path || drop || a.Cell.Group != want || a.Cell.Index != 3 {
						t.Errorf("%s of root %x: group %x index %d, path %v drop %v; want %x 3 true false",
							form, c.root[:2], a.Cell.Group, a.Cell.Index, path, drop, want)
						continue
					}
					chunk, ok := b.Get(a.Cell.Group, 3)
					if !ok || chunk.Ref != stored[c.root] || chunk.Group != want {
						t.Errorf("%s of root %x: the store's answer %v, its group %x; want the stored chunk of %x", form, c.root[:2], ok, chunk.Group, want)
					}
				}
			}
		})
	})
}

// TestSeacastNodeTwoTypesGossipTargets: a gossip offer of an aggregate group reaches only a peer
// on the aggregate topic that is outside its mesh. The binding's view: the core draws every type's
// gossip from Eligible(TypePayload), which names the peers eligible on either type's topic, and
// offers each drawn peer a group only where it is eligible on the group's topic (GossipTo). Peers
// put in A's tables: one on the aggregate topic outside its mesh, one in it, one on the payload topic
// alone. On the wire: A, with no mesh on either topic, publishes a group of each type; B, on the
// aggregate topic alone, is offered the aggregate group and not the payload's, and C, on the
// payload topic alone, the payload group and not the aggregate's.
func TestSeacastNodeTwoTypesGossipTargets(t *testing.T) {
	synctestTest(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		hosts := getDefaultHosts(t, 3)
		recs := []*offerRec{nil, {}, {}}
		Ps := []*testObjectType{newTestPayloadType(), newTestPayloadType(), newTestPayloadType()}
		As := []*testAggregateType{newTestAggregateType(), newTestAggregateType(), newTestAggregateType()}
		psubs := getGossipsubsOptFn(ctx, hosts, func(i int, _ host.Host) []Option {
			params := DefaultGossipSubParams()
			params.D, params.Dlo, params.Dhi, params.Dout, params.Dscore = 0, 0, 0, 0, 0 // no mesh: every peer outside it
			params.HeartbeatInterval = time.Second
			var extra []Option
			if recs[i] != nil {
				extra = append(extra, WithRawTracer(recs[i]))
			}
			return typesOptions(Ps[i], As[i], params, extra...)
		})
		A := psubs[0]
		var tpsA [2]*Topic
		for k, topic := range []string{typesPayloadTopic, typesAggregateTopic} {
			tp, err := A.Join(topic)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := tp.Subscribe(); err != nil {
				t.Fatal(err)
			}
			tpsA[k] = tp
		}
		for i, topic := range map[int]string{1: typesAggregateTopic, 2: typesPayloadTopic} {
			if _, err := psubs[i].Subscribe(topic); err != nil {
				t.Fatal(err)
			}
		}
		connect(t, hosts[0], hosts[1])
		connect(t, hosts[0], hosts[2])
		time.Sleep(2 * time.Second)

		aggRoot, payRoot := typesRoot(5), typesRoot(6)
		As[0].record(aggRoot)
		gAgg := core.NewGroupID(SeacastTypeAggregate, [32]byte([]byte(aggRoot)), 0)
		gPay := core.NewGroupID(core.TypePayload, [32]byte([]byte(payRoot)), 0)

		// The binding's view, over peers put in A's tables.
		pAgg, pAggMesh, pPay := peer.ID("t-agg-outside"), peer.ID("t-agg-mesh"), peer.ID("t-payload-outside")
		joinPushRun(A, func(gs *GossipSubRouter) {
			b := gs.node
			if b == nil {
				t.Fatalf("no node with both types")
			}
			put := func(p peer.ID, topic string, mesh bool) {
				gs.peers[p] = protocol.ID(GossipSubID_v12)
				if gs.p.topics[topic] == nil {
					gs.p.topics[topic] = map[peer.ID]peerTopicState{}
				}
				gs.p.topics[topic][p] = peerTopicState{}
				if mesh {
					gs.mesh[topic][p] = struct{}{}
				}
			}
			put(pAgg, typesAggregateTopic, false)
			put(pAggMesh, typesAggregateTopic, true)
			put(pPay, typesPayloadTopic, false)
			defer func() {
				for _, p := range []peer.ID{pAgg, pAggMesh, pPay} {
					delete(gs.peers, p)
					delete(gs.p.topics[typesAggregateTopic], p)
					delete(gs.p.topics[typesPayloadTopic], p)
					delete(gs.mesh[typesAggregateTopic], p)
				}
			}()
			all := b.Eligible(core.TypePayload)
			for _, p := range []peer.ID{pAgg, pPay} {
				if !slices.Contains(all, p) {
					t.Errorf("Eligible(payload) %v lacks %s", all, p)
				}
			}
			if slices.Contains(all, pAggMesh) {
				t.Errorf("Eligible(payload) %v names a mesh peer", all)
			}
			if aggs := b.Eligible(SeacastTypeAggregate); !slices.Contains(aggs, pAgg) || slices.Contains(aggs, pPay) || slices.Contains(aggs, pAggMesh) {
				t.Errorf("Eligible(aggregate) %v; want %s and no peer off the topic or in its mesh", aggs, pAgg)
			}
			for _, c := range []struct {
				p    peer.ID
				g    core.GroupID
				want bool
			}{
				{pAgg, gAgg, true}, {pAggMesh, gAgg, false}, {pPay, gAgg, false},
				{pPay, gPay, true}, {pAgg, gPay, false},
			} {
				if got := b.GossipTo(c.p, c.g); got != c.want {
					t.Errorf("GossipTo(%s, %x) %v; want %v", c.p, c.g, got, c.want)
				}
			}
		})

		// On the wire.
		publishGroup(t, ctx, A, tpsA[1], aggRoot, 4)
		publishGroup(t, ctx, A, tpsA[0], payRoot, 4)
		time.Sleep(4 * time.Second)
		for i, c := range []struct {
			name         string
			offered      string
			notOffered   string
			offeredTopic string
		}{1: {"B", aggRoot, payRoot, typesAggregateTopic}, 2: {"C", payRoot, aggRoot, typesPayloadTopic}} {
			if i == 0 {
				continue
			}
			got := recs[i].roots()
			if !got[offerKey{c.offeredTopic, c.offered}] {
				t.Errorf("%s was not offered its topic's group: %v", c.name, got)
			}
			for k := range got {
				if k.root == c.notOffered {
					t.Errorf("%s was offered the other type's group on %s", c.name, k.topic)
				}
			}
		}
	})
}

// newTestPBMessage is a message of data on topic, as a store keeps it.
func newTestPBMessage(data []byte, topic string) *pb.Message {
	return &pb.Message{Data: data, Topic: &topic}
}

// offerKey is an offer a peer received: the IHAVE's topic and the group's root.
type offerKey struct{ topic, root string }

// offerRec records the groups a peer is offered: each IHAVE id it receives, read as a holding's offer
// or a chunk's id, by its topic.
type offerRec struct {
	mu  sync.Mutex
	got map[offerKey]bool
}

func (r *offerRec) roots() map[offerKey]bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return maps.Clone(r.got)
}

func (r *offerRec) RecvRPC(rpc *RPC) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, ih := range rpc.GetControl().GetIhave() {
		for _, mid := range ih.GetMessageIDs() {
			root, _, ok := decodeHave(mid)
			if !ok {
				root, _, ok = seacastTestIndex(mid)
			}
			if !ok {
				continue
			}
			if r.got == nil {
				r.got = map[offerKey]bool{}
			}
			r.got[offerKey{ih.GetTopicID(), root}] = true
		}
	}
}

func (*offerRec) OnNewOutboundStream(peer.ID, protocol.ID)      {}
func (*offerRec) OnClosedOutboundStream(peer.ID)                {}
func (*offerRec) Join(string)                                   {}
func (*offerRec) Leave(string)                                  {}
func (*offerRec) Graft(peer.ID, string)                         {}
func (*offerRec) Prune(peer.ID, string)                         {}
func (*offerRec) ValidateMessage(*Message)                      {}
func (*offerRec) DeliverMessage(*Message)                       {}
func (*offerRec) RejectMessage(*Message, string)                {}
func (*offerRec) DuplicateMessage(*Message)                     {}
func (*offerRec) ThrottlePeer(peer.ID)                          {}
func (*offerRec) SendRPC(*RPC, peer.ID)                         {}
func (*offerRec) SendRPCCompleted(*RPC, peer.ID, time.Duration) {}
func (*offerRec) DropRPC(*RPC, peer.ID)                         {}
func (*offerRec) UndeliverableMessage(*Message)                 {}
