package segmentgossip

import (
	"bytes"
	"encoding/binary"
	"sync"
	"sync/atomic"

	"github.com/golang/snappy"
	pubsub "github.com/libp2p/go-libp2p-pubsub"
	pubsubpb "github.com/libp2p/go-libp2p-pubsub/pb"
	"github.com/libp2p/go-libp2p/core/peer"
)

// AggregateTypeName is the aggregates' object type on SEACAST's path, and its one family.
const AggregateTypeName = "aggregate"

// AggregateConfig is what the aggregates' type needs from the node.
type AggregateConfig struct {
	// Topics is the aggregate segment topic at every fork digest the node can run.
	Topics []string
	// UplinkMbps is the node's configured uplink, which sets the push budget.
	UplinkMbps int
}

// aggregateGroup is the record of a group the node met: its claim, topic, count, threshold and
// slot, the peers told of it, and its chunks' written forms.
type aggregateGroup struct {
	claim []byte
	topic string
	n, k  int
	slot  uint64
	// told is the peers known to have the claim: the sender of the chunk that opened the record, the
	// peers that sent a chunk or a holding of the group (SeacastTold), and those written the claim.
	told   map[peer.ID]struct{}
	chunks map[uint32]*aggregateChunk
}

// aggregateChunk is a chunk's two written forms, each compressed once, when it is first written:
// the message with the group's claim and the message with an empty attachment. Both carry the
// chunk's frame, which their id hashes, so they have one id.
type aggregateChunk struct {
	mu             sync.Mutex
	frame          []byte
	claimed, plain *pubsubpb.Message
}

// AggregateType is the PQ aggregates on SEACAST's path, as pq-silver f06eaec1c2 sends them: one
// coded group per aggregate, keyed by its group key (sha256(0x03 || group_id)), each chunk in
// Silver's Attached layout. A chunk goes to a peer with the group's claim when the peer is not yet
// told of the group, and with an empty attachment otherwise (SeacastWrite).
//
// A group's record is opened by Open: when the group's first chunk passes validation, or at the
// source before it publishes the group. The binding asks the type for a group's topic by its root
// (TopicOf), and the type answers only for the roots it recorded, so that a root it never met stays
// the payload's.
//
// It implements pubsub.ObjectType, pubsub.SeacastTyped and pubsub.SeacastAttaching.
type AggregateType struct {
	cfg    AggregateConfig
	params pubsub.TypeParams
	store  *pubsub.MapCellStore
	// compressions counts the chunk forms compressed.
	compressions atomic.Int64

	mu     sync.Mutex
	groups map[string]*aggregateGroup
}

var (
	_ pubsub.ObjectType       = (*AggregateType)(nil)
	_ pubsub.SeacastTyped     = (*AggregateType)(nil)
	_ pubsub.SeacastAttaching = (*AggregateType)(nil)
)

// NewAggregateType makes the aggregates' type for a node.
func NewAggregateType(cfg AggregateConfig) *AggregateType {
	return &AggregateType{
		cfg:    cfg,
		params: PayloadParams(cfg.UplinkMbps),
		store:  pubsub.NewMapCellStore(),
		groups: map[string]*aggregateGroup{},
	}
}

// Open records a group: its claim, the topic its chunks travel on, its count n and threshold k, and
// the peer whose chunk opened it, which is told of it ("" at the source). The group's slot is its
// claim's. It reports whether the record is new; a standing record is kept, and the peer is told of
// it. A root, claim or shape the type cannot hold opens nothing.
func (t *AggregateType) Open(root, topic string, claim []byte, n, k int, from peer.ID) bool {
	if len(root) != 32 || len(claim) != AggregateClaimLen() || k <= 0 || n < k {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if g, ok := t.groups[root]; ok {
		if from != "" {
			g.told[from] = struct{}{}
		}
		return false
	}
	g := &aggregateGroup{
		claim:  bytes.Clone(claim),
		topic:  topic,
		n:      n,
		k:      k,
		slot:   binary.LittleEndian.Uint64(claim[aggregateClaimData : aggregateClaimData+8]),
		told:   map[peer.ID]struct{}{},
		chunks: map[uint32]*aggregateChunk{},
	}
	if from != "" {
		g.told[from] = struct{}{}
	}
	t.groups[root] = g
	return true
}

// Compressions is the number of chunk forms the type compressed: at most two per chunk.
func (t *AggregateType) Compressions() int64 { return t.compressions.Load() }

// SeacastWrite is chunk index of root's group, stored as m, as written to p: with the group's claim
// when p is not yet told of the group, which it then is, and with an empty attachment otherwise. A
// chunk of a group the type has no record of goes as stored, and so does a stored message that is no
// attached message.
func (t *AggregateType) SeacastWrite(root string, index uint32, m *pubsub.Message, p peer.ID) *pubsubpb.Message {
	t.mu.Lock()
	g, ok := t.groups[root]
	if !ok {
		t.mu.Unlock()
		return m.Message
	}
	_, told := g.told[p]
	if !told {
		g.told[p] = struct{}{}
	}
	c := g.chunks[index]
	if c == nil {
		c = &aggregateChunk{}
		g.chunks[index] = c
	}
	claim := g.claim
	t.mu.Unlock()

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.frame == nil {
		decoded, err := snappy.Decode(nil, m.GetData())
		if err != nil {
			return m.Message
		}
		_, frame, ok := SplitAttached(decoded)
		if !ok {
			return m.Message
		}
		c.frame = frame
	}
	form, attachment := &c.plain, []byte(nil)
	if !told {
		form, attachment = &c.claimed, claim
	}
	if *form == nil {
		t.compressions.Add(1)
		*form = wireForm(m.Message, snappy.Encode(nil, Attach(attachment, c.frame)))
	}
	return *form
}

// wireForm is m with data in its place.
func wireForm(m *pubsubpb.Message, data []byte) *pubsubpb.Message {
	return &pubsubpb.Message{From: m.From, Data: data, Seqno: m.Seqno, Topic: m.Topic, Signature: m.Signature, Key: m.Key}
}

// SeacastOfferable says whether an offer of root's group may go out: always, while no group is held.
func (*AggregateType) SeacastOfferable(string) bool { return true }

// SeacastTold records that p has root's group. Nothing for a group the type has no record of.
func (t *AggregateType) SeacastTold(root string, p peer.ID) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if g, ok := t.groups[root]; ok {
		g.told[p] = struct{}{}
	}
}

// SeacastTypeID is the node's id of the aggregates' groups.
func (*AggregateType) SeacastTypeID() pubsub.TypeID { return pubsub.SeacastTypeAggregate }

func (*AggregateType) Name() string { return AggregateTypeName }

func (t *AggregateType) Params() pubsub.TypeParams { return t.params }

func (t *AggregateType) Topics() []string { return t.cfg.Topics }

// HeaderKnown is true: an aggregate's chunks carry their own header (the descriptor and the group
// key), checked at validation.
func (*AggregateType) HeaderKnown(string) bool { return true }

// record is root's record, nil without one.
func (t *AggregateType) record(root string) *aggregateGroup {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.groups[root]
}

// IndexCount is the group's count, MaxPlainChunks before its record.
func (t *AggregateType) IndexCount(root string) int {
	if g := t.record(root); g != nil {
		return g.n
	}
	return MaxPlainChunks
}

// Threshold is the group's K, MaxPlainChunks before its record.
func (t *AggregateType) Threshold(root string) int {
	if g := t.record(root); g != nil {
		return g.k
	}
	return MaxPlainChunks
}

func (t *AggregateType) Store() pubsub.CellStore { return t.store }

func (*AggregateType) DerivedInterest(string, pubsub.NodeID, pubsub.Join) ([]uint32, bool) {
	return nil, false
}

// SlotOf is the slot of the group's claim, once recorded.
func (t *AggregateType) SlotOf(root string) (uint64, bool) {
	if g := t.record(root); g != nil {
		return g.slot, true
	}
	return 0, false
}

// TopicOf is the recorded group's topic. A root the type never recorded has none: the binding then
// takes it for the payload's (pubsub.SeacastTyped).
func (t *AggregateType) TopicOf(root string) (string, bool) {
	if g := t.record(root); g != nil {
		return g.topic, true
	}
	return "", false
}

func (*AggregateType) Cross(string, uint32) (pubsub.GroupIndex, string, bool) {
	return pubsub.GroupIndex{}, "", false
}

func (*AggregateType) Family(string) string { return AggregateTypeName }
