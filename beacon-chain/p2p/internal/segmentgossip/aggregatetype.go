package segmentgossip

import (
	"bytes"
	"cmp"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/OffchainLabs/prysm/v7/container/segments"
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
	// Rule is the rule the node holds groups back by (aggregaterule.go); empty is Silver's.
	Rule AggregateRule
	// CurrentSlot is the node's clock, which keys a group before the type's first advance; nil reads
	// slot 0.
	CurrentSlot func() uint64
}

const (
	// aggregatePutOffs is the most writes put off of a held group, as Silver's DEFERRED
	// (crates/gossip/src/handler/seacast/store.rs:34).
	aggregatePutOffs = 1024
	// aggregateFreedKeys is how many freed groups' keys the type keeps, so that a late chunk of one
	// opens nothing: Silver's freed ring, four slots of 64 groups (store.rs:280).
	aggregateFreedKeys = 4 * 64
	// aggregateNotedClaims is how many claims of groups without a record the type keeps, noted at
	// their copies' admission (SeacastAdmit): as many as the freed keys.
	aggregateNotedClaims = aggregateFreedKeys
	// MaxAggregateMessage bounds a decompressed message of the aggregate segment topic: the length
	// prefix, the largest attachment, and the largest attached frame. A larger one is no chunk.
	MaxAggregateMessage = 2 + MaxAttachment + segments.AttachedFixedLen + segments.MaxProofDepth*32 + segments.MaxWireSegmentSize
)

// aggregateGroup is the record of a group the node met: its claim, topic, count, threshold and
// slot, the peers told of it, its chunks' written forms, and its place under the rule.
type aggregateGroup struct {
	root  string
	claim []byte
	topic string
	n, k  int
	slot  uint64
	// told is the peers known to have the claim: the sender of the chunk that opened the record, the
	// peers that sent a chunk or a holding of the group (SeacastTold), and those written the claim.
	told   map[peer.ID]struct{}
	chunks map[uint32]*aggregateChunk

	// rank is the claim's rank key, and votes its votes (AggregateVotes).
	rank  []byte
	votes int
	// seq orders the records as they were opened.
	seq uint64
	// held is the rule's word that the group is not forwarded: its chunks are not written to peers,
	// and it is not offered. settled is that its level 2 ran, or that it is our own.
	held, settled bool
	// putOff is the writes put off while the group is held before its level 2, at most
	// aggregatePutOffs, given back when the rule lets the group go.
	putOff []pubsub.SeacastPutOff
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
// The type's rule (aggregaterule.go) holds back the groups it does not forward: a held group's writes
// are put off, and its offers left out, until its level 2 (Decode) or another group's lets it go.
//
// It implements pubsub.ObjectType, pubsub.SeacastTyped, pubsub.SeacastAttaching,
// pubsub.SeacastAdmitting, pubsub.SeacastReleasing and pubsub.Decoder.
type AggregateType struct {
	cfg    AggregateConfig
	params pubsub.TypeParams
	store  *pubsub.MapCellStore
	rule   aggregateRule
	// compressions counts the chunk forms compressed.
	compressions atomic.Int64

	mu     sync.Mutex
	groups map[string]*aggregateGroup
	seq    uint64
	// released is the put-off writes of the groups let go, until SeacastReleased takes them.
	released []pubsub.SeacastPutOff
	// slot is the slot of the type's last advance, once slotKnown; a group opens at it.
	slot      uint64
	slotKnown bool
	// freed is a ring of the keys of the groups freed last, freedAt its next place.
	freed   [aggregateFreedKeys]string
	freedAt int
	// noted is the claims of groups without a record that a copy of their chunk carried at its
	// admission, the first for each group; notedKeys is a ring of their keys, notedAt its next place.
	noted     map[string][]byte
	notedKeys [aggregateNotedClaims]string
	notedAt   int
}

var (
	_ pubsub.ObjectType       = (*AggregateType)(nil)
	_ pubsub.SeacastTyped     = (*AggregateType)(nil)
	_ pubsub.SeacastAttaching = (*AggregateType)(nil)
	_ pubsub.SeacastAdmitting = (*AggregateType)(nil)
	_ pubsub.SeacastReleasing = (*AggregateType)(nil)
	_ pubsub.Decoder          = (*AggregateType)(nil)
)

// NewAggregateType makes the aggregates' type for a node.
func NewAggregateType(cfg AggregateConfig) *AggregateType {
	t := &AggregateType{
		cfg:    cfg,
		params: PayloadParams(cfg.UplinkMbps),
		store:  pubsub.NewMapCellStore(),
		rule:   newAggregateRule(cfg.Rule),
		groups: map[string]*aggregateGroup{},
		noted:  map[string][]byte{},
	}
	// Silver decodes every group as it completes (seacast-rs's decode_at_k): its level 2 settles the
	// group under the rule.
	t.params.DecodeAtK = t.recorded
	return t
}

// recorded says whether the type has a record of root's group.
func (t *AggregateType) recorded(root string) bool { return t.record(root) != nil }

// Open records a group: its claim, the topic its chunks travel on, its count n and threshold k, and
// the peer whose chunk opened it, which is told of it ("" at the source). The group's slot is the
// wall slot of its first chunk, as Silver opens a group (mod.rs:579): the type's slot, or the clock's
// before the type's first advance. A group opened from a peer is ranked at once; our own is settled
// and goes out whatever its votes, as Silver's settle_ours has it. It reports whether the record is
// new; a standing record is kept, and the peer is told of it. Without a claim (nil), the group opens
// with the claim noted at a copy's admission (SeacastAdmit), if any. A root, claim or shape the type
// cannot hold opens nothing, nor does the key of a group freed lately (Freed).
func (t *AggregateType) Open(root, topic string, claim []byte, n, k int, from peer.ID) bool {
	if len(root) != 32 || k <= 0 || n < k {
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
	if t.freedLocked(root) {
		return false
	}
	if claim == nil {
		claim = t.noted[root]
	}
	if len(claim) != AggregateClaimLen() {
		return false
	}
	delete(t.noted, root)
	slot := t.slot
	if !t.slotKnown && t.cfg.CurrentSlot != nil {
		slot = t.cfg.CurrentSlot()
	}
	g := &aggregateGroup{
		root:   root,
		claim:  bytes.Clone(claim),
		topic:  topic,
		n:      n,
		k:      k,
		slot:   slot,
		told:   map[peer.ID]struct{}{},
		chunks: map[uint32]*aggregateChunk{},
	}
	g.rank = AggregateRankKey(g.claim)
	g.votes = AggregateVotes(g.rank)
	t.seq++
	g.seq = t.seq
	t.groups[root] = g
	if from == "" {
		g.settled = true
		return true
	}
	g.told[from] = struct{}{}
	t.rule.rank(t.groups, g)
	return true
}

// Freed says whether root's group was freed lately: its key is in the ring of freed keys, and opens
// nothing.
func (t *AggregateType) Freed(root string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.freedLocked(root)
}

func (t *AggregateType) freedLocked(root string) bool {
	return slices.Contains(t.freed[:], root) && root != ""
}

// Ending is the groups due at an advance to slot: those whose slot is before it, which end with
// their slot (Silver's expire, store.rs:600-617), in the order opened. The caller ends their active
// lifetime in the router (SeacastExpire) while the type still places them, then frees them
// (Advance).
func (t *AggregateType) Ending(slot uint64) []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	var due []*aggregateGroup
	for _, g := range t.groups {
		if g.slot < slot {
			due = append(due, g)
		}
	}
	slices.SortFunc(due, func(a, b *aggregateGroup) int { return cmp.Compare(a.seq, b.seq) })
	roots := make([]string, 0, len(due))
	for _, g := range due {
		roots = append(roots, g.root)
	}
	return roots
}

// Advance takes the slot of the node's clock (a lower one is ignored), and frees the groups of ended
// (Ending's, for this slot) whose slot is before it: their records, chunks and writes go, put off or
// given back but not yet taken, and their keys go into the ring of freed keys. A group due and not
// named stays, until an advance names it.
func (t *AggregateType) Advance(slot uint64, ended []string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.slotKnown && slot < t.slot {
		return
	}
	t.slot, t.slotKnown = slot, true
	gone := map[string]bool{}
	for _, root := range ended {
		g, ok := t.groups[root]
		if !ok || g.slot >= slot {
			continue
		}
		delete(t.groups, root)
		t.store.Drop(root)
		t.freed[t.freedAt] = root
		t.freedAt = (t.freedAt + 1) % len(t.freed)
		gone[root] = true
	}
	if len(gone) > 0 {
		t.released = slices.DeleteFunc(t.released, func(w pubsub.SeacastPutOff) bool { return gone[w.Root] })
	}
}

// Held says whether the rule holds root's group; the second result is false without a record.
func (t *AggregateType) Held(root string) (held, ok bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	g, ok := t.groups[root]
	return ok && g.held, ok
}

// Settle is root's level 2, passed or failed, under the rule (Silver's settle, mod.rs:823-837):
// passed, the group is forwarded unless a group that passed before has its votes; failed, it is held,
// and the next best held group of its slot and committee may go in its place. A group that settles
// held drops its put-off writes; every group let go gives its writes back (SeacastReleased).
func (t *AggregateType) Settle(root string, passed bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	g, ok := t.groups[root]
	if !ok {
		return
	}
	t.rule.settle(t.groups, g, passed)
	if g.held {
		g.putOff = nil
	}
	if !passed {
		t.rule.promote(t.groups, g)
	}
	var free []*aggregateGroup
	for _, o := range t.groups {
		if !o.held && len(o.putOff) > 0 {
			free = append(free, o)
		}
	}
	slices.SortFunc(free, func(a, b *aggregateGroup) int { return cmp.Compare(a.seq, b.seq) })
	for _, o := range free {
		t.released = append(t.released, o.putOff...)
		o.putOff = nil
	}
}

// Covered says whether a group that passed its level 2 has every vote of claim: our own aggregate
// of that claim then goes whole, not as chunks (Silver's publish, mod.rs:904-908). A claim not of the
// preset's length is covered by nothing.
func (t *AggregateType) Covered(claim []byte) bool {
	if len(claim) != AggregateClaimLen() {
		return false
	}
	rank := AggregateRankKey(claim)
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.rule.covered(t.groups, rank)
}

// SeacastReleased is the writes put off of the groups let go since the last call, each once, in the
// order put off within a group (Silver's pop_deferred gives a group's last first).
func (t *AggregateType) SeacastReleased() []pubsub.SeacastPutOff {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := t.released
	t.released = nil
	return out
}

// Compressions is the number of chunk forms the type compressed: at most two per chunk.
func (t *AggregateType) Compressions() int64 { return t.compressions.Load() }

// SeacastWrite is chunk index of root's group, stored as m, as written to p: with the group's claim
// when p is not yet told of the group, which it then is, and with an empty attachment otherwise. A
// chunk of a group the rule holds is not written (nil): the write is put off while the group's level
// 2 is to come, and dropped after, as Silver's defer has it (store.rs:526-532). Nor is a chunk of a
// group freed since it was queued (Silver's live check, wire.rs:177-180). A chunk of a group the
// type never recorded goes as stored, and so does a stored message that is no attached message.
func (t *AggregateType) SeacastWrite(root string, index uint32, m *pubsub.Message, p peer.ID) *pubsubpb.Message {
	t.mu.Lock()
	g, ok := t.groups[root]
	if !ok {
		freed := t.freedLocked(root)
		t.mu.Unlock()
		if freed {
			return nil
		}
		return m.Message
	}
	if g.held {
		if !g.settled && len(g.putOff) < aggregatePutOffs {
			g.putOff = append(g.putOff, pubsub.SeacastPutOff{Root: root, Index: index, Peer: p})
		}
		t.mu.Unlock()
		return nil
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

// SeacastOfferable says whether an offer of root's group may go out: not while the rule holds the
// group (Silver's ihave, wire.rs:185-198).
func (t *AggregateType) SeacastOfferable(root string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	g, ok := t.groups[root]
	return !ok || !g.held
}

// SeacastAdmit is the admission of a received copy m of a chunk of root's group, before the seen
// check, as Silver takes a chunk (read_chunk, mod.rs:579-591): a group without a record opens only
// with its claim, and a chunk without one is of a sender that took this node to have it, so it is not
// taken, with no fault of the sender. A copy refused here keeps its id unseen, so a later copy with
// the claim can open the group. A freed group's copies are refused, claim or not.
//
// Silver reads a chunk to its end before it takes the next. Prysm validates off the router's
// goroutine, after the router admitted every message of an RPC, so a group's record may open only
// after a claimless copy of it was admitted: the claim a copy carries is noted here, and a claimless
// copy of a noted group is taken; the record then opens with the noted claim (Open). The first claim
// noted stands, and the type keeps the last aggregateNotedClaims groups' claims. A message that is no
// attached message is taken, for validation to reject. Router goroutine.
func (t *AggregateType) SeacastAdmit(root string, m *pubsub.Message) bool {
	t.mu.Lock()
	freed, known := t.freedLocked(root), t.groups[root] != nil || t.noted[root] != nil
	t.mu.Unlock()
	if freed {
		return false
	}
	if known {
		return true
	}
	data := m.GetData()
	if n, err := snappy.DecodedLen(data); err != nil || n > MaxAggregateMessage {
		return true
	}
	decoded, err := snappy.Decode(nil, data)
	if err != nil {
		return true
	}
	attachment, _, ok := SplitAttached(decoded)
	if !ok {
		return true
	}
	claim, ok := ReadAggregateClaim(attachment)
	if !ok {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.freedLocked(root) {
		return false
	}
	if t.groups[root] == nil && t.noted[root] == nil {
		if old := t.notedKeys[t.notedAt]; old != "" {
			delete(t.noted, old)
		}
		t.noted[root] = bytes.Clone(claim)
		t.notedKeys[t.notedAt] = root
		t.notedAt = (t.notedAt + 1) % len(t.notedKeys)
	}
	return true
}

// Openable says whether a chunk of root's group that passed level 1 may join the group's record or
// open it, claim being the claim its copy carried (nil for none): a group freed lately takes no chunk;
// one with a record, or with a claim noted at a copy's admission (SeacastAdmit), takes any; another
// needs a version-1 claim, as Silver's read_chunk has it (mod.rs:579-591).
func (t *AggregateType) Openable(root string, claim []byte) bool {
	t.mu.Lock()
	freed, known := t.freedLocked(root), t.groups[root] != nil || t.noted[root] != nil
	t.mu.Unlock()
	if freed {
		return false
	}
	if known {
		return true
	}
	_, ok := ReadAggregateClaim(claim)
	return ok
}

// Votes is the votes of the recorded group's claim (AggregateVotes); false without a record.
func (t *AggregateType) Votes(root string) (int, bool) {
	if g := t.record(root); g != nil {
		return g.votes, true
	}
	return 0, false
}

// Rule is the rule the type holds groups back by.
func (t *AggregateType) Rule() AggregateRule {
	if t.cfg.Rule == "" {
		return AggregateRuleSilver
	}
	return t.cfg.Rule
}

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

// SlotOf is the wall slot of the group's first chunk, once recorded.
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
