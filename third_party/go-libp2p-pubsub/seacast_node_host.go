package pubsub

// The node's host: where its notifications go (counters, the decode's result), a chunk's id, and
// the authorities the router keeps (the seen cache, the message cache, the store, the mesh, the
// draws, the serve policy and the decode worker). Every method runs on the router's goroutine,
// answers at once and never calls the node.

import (
	cryptorand "crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"math/rand"
	"slices"
	"sort"
	"sync/atomic"
	"time"

	core "github.com/cskiraly/seacast-go"
	"github.com/libp2p/go-libp2p/core/peer"
)

// nodeBinding is the node and what the router keeps beside it: the links by peer and end, the
// ids of the chunks by index, the counters, and the reports and timers that come back to the
// router's goroutine.
type nodeBinding struct {
	gs *GossipSubRouter
	n  *core.Node[peer.ID]
	w  *core.Writer

	links  map[peer.ID]core.Link
	peers  map[core.End]peer.ID
	queues map[peer.ID]nodeAttached

	// ids is the id of a chunk the node met, by group and index: the rank's key (phaseRank). A
	// group's ids go holdTTL heartbeats after the last was noted, as the HAVE state's learned ids do.
	// fwdID is the id of the copy whose forward the node is choosing, which a chunk accepted under a
	// second id ranks by.
	ids   map[core.GroupID]*nodeIDs
	fwdID string

	// fr is the frame open while the router handles an RPC's control, and committed the GRAFTs its
	// mesh accepted meanwhile (seacastJoinPush), for the frame's Relations.
	fr        *core.IncomingFrame[peer.ID]
	committed []core.RelationChange

	ctr      *SeacastCounters
	counters []*atomic.Int64 // by core.Counter

	orderKey   [32]byte // ownRank's secret
	decodeDone bool     // a decode's result installed, within Decoded

	// kept is each copy the node kept at its shut gate (AdmitKept), by id, until the gate's
	// opening resumes it or the node drops it (EventKeptDropped).
	kept map[string]*Message

	reports nodeMailbox
	timer   nodeTimer
}

// nodeAttached is a peer's queue as the node has it attached.
type nodeAttached struct {
	q   *nodeQueue
	ref core.QueueRef
}

// newNodeBinding is the node over gs's settings, as the router's options left them.
func newNodeBinding(gs *GossipSubRouter) (*nodeBinding, error) {
	T := gs.nodePayloadType()
	if T == nil {
		return nil, fmt.Errorf("the node runs one object type of the payload's id")
	}
	for _, t := range gs.nodeTypeIDs() {
		if gs.nodeObjectType(t) == nil {
			return nil, fmt.Errorf("the node runs one object type of each id, and has more of id %d", t)
		}
	}
	b := &nodeBinding{gs: gs, links: map[peer.ID]core.Link{}, peers: map[core.End]peer.ID{},
		queues: map[peer.ID]nodeAttached{}, ids: map[core.GroupID]*nodeIDs{}, ctr: gs.seacast.ctr,
		kept: map[string]*Message{}}
	if _, err := cryptorand.Read(b.orderKey[:]); err != nil {
		return nil, fmt.Errorf("own order: drawing the secret: %w", err)
	}
	b.counters = nodeCounters(b.ctr, nodeRouterCounters(gs))
	cfg, err := b.config(T)
	if err != nil {
		return nil, err
	}
	b.reports.start(b)
	b.timer.start(b)
	var room core.Room = nodeOpenRoom{}
	if gs.p.hose != nil {
		room = newNodeRoom(gs.p.hose)
	}
	b.w = core.NewWriter(room, time.Now, b.reports.post, b.writerConfig())
	b.n = core.NewNode[peer.ID](cfg, b, b.w, nodeRegistry{gs})
	return b, nil
}

// config is the node's Config from the router's options: the payload type's budgets and limits,
// the pull's window, promise and park, the gossip, and the switches the router's rules take.
func (b *nodeBinding) config(T ObjectType) (core.Config, error) {
	gs := b.gs
	p := T.Params()
	if gs.floodPublish {
		return core.Config{}, fmt.Errorf("flood publish takes the stock path at the source, which the node does not carry")
	}
	if gs.have == nil || gs.phaseForward == nil {
		return core.Config{}, fmt.Errorf("the node needs the HAVE bitmaps and phase forwarding")
	}
	hb := gs.params.HeartbeatInterval
	cfg := core.Config{
		Duty:           core.DutyForward,
		RNode:          p.RNode,
		SourceR:        p.RSource,
		ServeLimit:     p.ServeLimit,
		JoinPush:       gs.seacast.joinPush,
		Paced:          true,
		AskOnOffer:     true,
		Retry:          gs.offerTable != nil,
		LastResort:     gs.v05 != nil,
		IHaveLimits:    true,
		Gossip:         true,
		DLazy:          gs.params.Dlazy,
		GossipFactor:   gs.params.GossipFactor,
		GossipWindows:  gs.params.HistoryGossip,
		PacedGossip:    gs.paced != nil,
		GossipOneEntry: true,
		PaceSkipHeld:   gs.paced != nil && gs.paced.skipHeld,
		PendingPerPeer: gs.seacast.limits.PendingPerPeer,
		LiveWindow:     gs.seacast.limits.LiveWindow,
		HaveTTL:        gs.params.IDontWantMessageTTL,
		HoldTTL:        gs.have.holdTTL,
		PushTTL:        gs.have.pushTTL,
		HostHeartbeat:  true,

		MaxIHaveMessages: gs.params.MaxIHaveMessages,
		MaxIHaveLength:   gs.params.MaxIHaveLength,
		Retransmissions:  gs.params.GossipRetransmission,

		PushRebuilt:             true,
		DropTombstones:          true,
		ForwardPerID:            true,
		SenderInForward:         gs.phaseForward.senderInForward,
		OwnFirst:                gs.have.ownFirst,
		AckByHolding:            true,
		OutstandingBeforeParked: true,
		JoinedByLink:            true,
		DiscardHoldings:         true,
		OfferGroupsPerPeer:      offeredRootsPerPeer,
		OfferTTL:                offerTTL,

		Window:      gs.iwantWindow,
		RetrySlack:  retrySlack,
		Promise:     gs.parkPromise,
		ParkTTL:     gs.parkTTL,
		Heartbeat:   hb,
		DeferWindow: p.DeferWindow,

		Counted: b.count,
	}
	return cfg, nil
}

// writerConfig is the writer's cards from the HAVE dispatch's options: the cancel, the rarest
// first, and the projection by the type's fan-in; and each pop stamped on the asks' counter
// (nextAskSeq), as the router's queue stamped its pops, so a write report tells the asks it
// carried from newer ones (written).
func (b *nodeBinding) writerConfig() core.WriterConfig {
	h := b.gs.have
	wc := core.WriterConfig{Cancel: h.cancel, Rarest: h.rarest, Counted: b.count, PopStamp: nextAskSeq}
	if T := b.gs.nodePayloadType(); T != nil {
		if fan := T.Params().ProjectFanIn; fan > 0 {
			gs := b.gs
			wc.Project, wc.FanIn = true, fan
			wc.Need = func(g core.GroupID) int {
				if T := gs.nodeObjectType(g.Type()); T != nil {
					return nodeType{T}.Threshold(g)
				}
				return 0
			}
		}
	}
	return wc
}

// count is a rule the node applied, on the counter the router's metrics read for it.
func (b *nodeBinding) count(c core.Counter) {
	if int(c) < len(b.counters) {
		if f := b.counters[c]; f != nil {
			f.Add(1)
		}
	}
	// A copy deferred and not kept is refused: the node counts each deferral, then each kept copy.
	switch core.CounterName(c) {
	case "Defer":
		b.ctr.PendingRefused.Add(1)
	case "Kept":
		b.ctr.PendingRefused.Add(-1)
	}
}

// nodeCounterFields is the field of SeacastCounters each of the node's counters feeds, by the
// counter's name (core.CounterName); a counter without one feeds none.
var nodeCounterFields = map[string]func(*SeacastCounters) *atomic.Int64{
	"OriginAcked":      func(c *SeacastCounters) *atomic.Int64 { return &c.OriginAcked },
	"ExpiredDropped":   func(c *SeacastCounters) *atomic.Int64 { return &c.ExpiredDropped },
	"DupAcked":         func(c *SeacastCounters) *atomic.Int64 { return &c.DupAcked },
	"DupUnacked":       func(c *SeacastCounters) *atomic.Int64 { return &c.DupUnacked },
	"Rejected":         func(c *SeacastCounters) *atomic.Int64 { return &c.Rejected },
	"Ignored":          func(c *SeacastCounters) *atomic.Int64 { return &c.Ignored },
	"Tied":             func(c *SeacastCounters) *atomic.Int64 { return &c.Tied },
	"Released":         func(c *SeacastCounters) *atomic.Int64 { return &c.Released },
	"ClaimNoted":       func(c *SeacastCounters) *atomic.Int64 { return &c.ClaimsNoted },
	"ProbeAsked":       func(c *SeacastCounters) *atomic.Int64 { return &c.ProbesAsked },
	"ProbeNone":        func(c *SeacastCounters) *atomic.Int64 { return &c.ProbesNone },
	"ProbeRefused":     func(c *SeacastCounters) *atomic.Int64 { return &c.ProbesRefused },
	"ProbeNoVerdict":   func(c *SeacastCounters) *atomic.Int64 { return &c.ProbesNoVerdict },
	"VerdictPassed":    func(c *SeacastCounters) *atomic.Int64 { return &c.VerdictsPassed },
	"ClaimVerified":    func(c *SeacastCounters) *atomic.Int64 { return &c.ClaimsVerified },
	"ProbeKept":        func(c *SeacastCounters) *atomic.Int64 { return &c.ProbesKept },
	"ProbeServed":      func(c *SeacastCounters) *atomic.Int64 { return &c.ProbesServed },
	"SlotRegress":      func(c *SeacastCounters) *atomic.Int64 { return &c.SlotRegress },
	"WindowExpired":    func(c *SeacastCounters) *atomic.Int64 { return &c.WindowExpired },
	"Future":           func(c *SeacastCounters) *atomic.Int64 { return &c.Future },
	"RepairGroup":      func(c *SeacastCounters) *atomic.Int64 { return &c.RepairGroups },
	"RepairPush":       func(c *SeacastCounters) *atomic.Int64 { return &c.RepairPushes },
	"RepairNoInterest": func(c *SeacastCounters) *atomic.Int64 { return &c.RepairNoInterest },
	"RepairNotShort":   func(c *SeacastCounters) *atomic.Int64 { return &c.RepairNotShort },
	"HoldBack":         func(c *SeacastCounters) *atomic.Int64 { return &c.HeldBack },
	"HeldBackRetried":  func(c *SeacastCounters) *atomic.Int64 { return &c.HeldBackRetried },
	"StopPullDeclined": func(c *SeacastCounters) *atomic.Int64 { return &c.StopPullDeclined },
	"Kept":             func(c *SeacastCounters) *atomic.Int64 { return &c.Pending },
	"TieWait":          func(c *SeacastCounters) *atomic.Int64 { return &c.PendingDup },
	"ServeStore":       func(c *SeacastCounters) *atomic.Int64 { return &c.ServedFromStore },
	"JoinPush":         func(c *SeacastCounters) *atomic.Int64 { return &c.JoinPushGroups },
	"Forward":          func(c *SeacastCounters) *atomic.Int64 { return &c.Pushed },
	"ForwardRel":       func(c *SeacastCounters) *atomic.Int64 { return &c.Pushed },
	"ForwardBeyond":    func(c *SeacastCounters) *atomic.Int64 { return &c.Pushed },
	"SourcePlan":       func(c *SeacastCounters) *atomic.Int64 { return &c.Pushed },
	"Offer":            func(c *SeacastCounters) *atomic.Int64 { return &c.Offered },
	"PeerHas":          func(c *SeacastCounters) *atomic.Int64 { return &c.HoldingsV4 },
	"Gossip":           func(c *SeacastCounters) *atomic.Int64 { return &c.GossipJobs },

	"AskOutstanding":         func(c *SeacastCounters) *atomic.Int64 { return &c.AskOutstanding },
	"RetryDeferred":          func(c *SeacastCounters) *atomic.Int64 { return &c.RetryDeferred },
	"PromiseClosedWithOffer": func(c *SeacastCounters) *atomic.Int64 { return &c.F13Closed },
	"AskDroppedWithOffer":    func(c *SeacastCounters) *atomic.Int64 { return &c.F13AskDropped },
}

// nodeRouterCounters is the router's counter each of the node's counters of the pull and the writer
// feeds, by the counter's name: the v0.5 rules' (SpecV05Counters), the commitment park's and the
// offer table's, nil where the router counts none.
func nodeRouterCounters(gs *GossipSubRouter) map[string]*atomic.Int64 {
	v := gs.v05Ctr()
	return map[string]*atomic.Int64{
		"PromiseOpened":         &v.PromisesAtWrite,
		"PromiseBroken":         gs.parkBreaksCtr,
		"Parked":                gs.parksCtr,
		"LastResortArmed":       &v.LastResortsArmed,
		"LastResortDeferred":    &v.LastResortsDeferred,
		"LastResortAsk":         &v.LastResortAsks,
		"ParkedAsked":           &v.ParkedAsked,
		"BeyondList":            &v.BeyondList,
		"OfferRetry":            gs.offerRetryCtr,
		"PromiseClosedWithConn": &v.ClosedPromises,
		"Unpushed":              &v.Unpushed,
		"OfferOwed":             &v.OffersOwed,
		"AnswerOwed":            &v.AnswersOwed,
		"OwedSent":              &v.OwedSent,
		"ExpiredDiscard":        &v.ExpiredDiscards,
	}
}

// nodeCounters is the counters by the node's counter: of ctr (nodeCounterFields), or of the
// router's (nodeRouterCounters).
func nodeCounters(ctr *SeacastCounters, router map[string]*atomic.Int64) []*atomic.Int64 {
	out := make([]*atomic.Int64, core.Counters)
	for c := range core.Counters {
		name := core.CounterName(core.Counter(c))
		if f, ok := nodeCounterFields[name]; ok {
			out[c] = f(ctr)
		} else if r := router[name]; r != nil {
			out[c] = r
		}
	}
	return out
}

// Event is a notification of the node's: a group's event, a fault, a relation a queue evicted, a
// group decoded.
func (b *nodeBinding) Event(e core.NodeEvent) {
	ctr := b.ctr
	switch e.Kind {
	case core.EventGroup:
		switch e.Event {
		case core.EvCompleted:
			ctr.GroupsCompleted.Add(1)
			b.closeScorePromises(e.Group)
		case core.EvArmed:
			ctr.DutiesArmed.Add(1)
		case core.EvDutyCancelled:
			ctr.DutiesCancelled.Add(1)
		case core.EvLateDecode:
			ctr.LateDecodes.Add(1)
		case core.EvDecodeStarted:
			ctr.DecodesStarted.Add(1)
		case core.EvDecodeStale:
			ctr.DecodesStale.Add(1)
		case core.EvDecodeFailed:
			ctr.DecodesFailed.Add(1)
			b.closeScorePromises(e.Group)
		case core.EvDecodeDone:
			ctr.DecodesDone.Add(1)
			b.decodeDone = true
		}
	case core.EventFault:
		// No score: the router's SEACAST faults are counted, as before the node.
		switch e.Fault {
		case core.FaultProbeFailed:
			ctr.Penalties.Add(1)
		case core.FaultInvalidHolding, core.FaultInvalidOffer:
			ctr.Malformed.Add(1)
		}
	case core.EventRelationEvicted:
		if p, ok := b.peers[e.End]; ok {
			b.gs.logger.Debug("a queue evicted a relation message", "peer", p)
		}
	case core.EventDecoded:
		// The application has the object from its own decode.
	case core.EventKeptDropped:
		if _, ok := b.kept[e.ID]; ok {
			delete(b.kept, e.ID)
			ctr.Expired.Add(1)
		}
	case core.EventExpired:
		b.gs.v05Ctr().Expired.Add(1)
		b.closeScorePromises(e.Group)
	}
}

// closeScorePromises closes the score's promises of g's asks, as the node's own close (the group
// machine's close_promises_of_group, at its completion and at a failed decode; its expiry): an
// answer that comes after is not taken, and the peer asked owes nothing more.
func (b *nodeBinding) closeScorePromises(g core.GroupID) {
	gs := b.gs
	root, ok := seacastRootOf(g)
	if gs.gossipTracer == nil || !ok {
		return
	}
	gs.gossipTracer.fulfillPromisesWhere(func(mid string) bool { return gs.seacastAskRoot(mid) == root })
}

// ChunkID is c's message id: the router's for the message c came as.
func (b *nodeBinding) ChunkID(c core.Chunk) string {
	if m, ok := c.Ref.(*Message); ok {
		return b.gs.p.idGen.ID(m)
	}
	return ""
}

// nodeIDs is a group's chunk ids by index, and the heartbeats they have left.
type nodeIDs struct {
	ttl int
	at  map[uint32]string
}

// noteID records id as the id of chunk i of g, and renews g's ids.
func (b *nodeBinding) noteID(g core.GroupID, i uint32, id string) {
	m := b.ids[g]
	if m == nil {
		m = &nodeIDs{at: map[uint32]string{}}
		b.ids[g] = m
	}
	m.at[i] = id
	m.ttl = b.gs.have.holdTTL
}

// idOf is the id of chunk i of g the node met, if any.
func (b *nodeBinding) idOf(g core.GroupID, i uint32) (string, bool) {
	m := b.ids[g]
	if m == nil {
		return "", false
	}
	id, ok := m.at[i]
	return id, ok
}

// ageIDs takes a heartbeat from each group's ids; those at zero go.
func (b *nodeBinding) ageIDs() {
	for g, m := range b.ids {
		if m.ttl--; m.ttl <= 0 {
			delete(b.ids, g)
		}
	}
}

// --- SeenCache: the router's seen cache, which the router marks itself ---

func (b *nodeBinding) Seen(id string) bool { return b.gs.p.seenMessage(id) }
func (b *nodeBinding) MarkSeen(string)     {}

// --- ChunkStore: the type's store, whose lifetime is the application's ---

func (b *nodeBinding) Put(g core.GroupID, i uint32, c core.Chunk) {
	m, ok := c.Ref.(*Message)
	if !ok {
		return
	}
	root, ok := seacastRootOf(g)
	if !ok {
		return
	}
	if T := b.gs.nodeObjectType(g.Type()); T != nil {
		if st := T.Store(); st != nil {
			st.Put(root, i, m)
			b.ctr.Stored.Add(1)
		}
	}
}

func (b *nodeBinding) Get(g core.GroupID, i uint32) (core.Chunk, bool) {
	root, ok := seacastRootOf(g)
	if !ok {
		return core.Chunk{}, false
	}
	T := b.gs.nodeObjectType(g.Type())
	if T == nil || T.Store() == nil {
		return core.Chunk{}, false
	}
	m, ok := T.Store().Get(root, i)
	if !ok {
		return core.Chunk{}, false
	}
	return b.gs.nodeChunkOf(m)
}

// Drop leaves the store as it is: the application drops a group's cells (PayloadType).
func (b *nodeBinding) Drop(core.GroupID) {}

// --- MessageCache, WireTopics, ServePolicy, RequestPolicy ---

// GetForPeer is the message cache's copy of id and its count for end's peer, this one counted.
func (b *nodeBinding) GetForPeer(end core.End, id string) (core.Chunk, int, bool) {
	p, ok := b.peers[end]
	if !ok {
		return core.Chunk{}, 0, false
	}
	m, count, ok := b.gs.mcache.GetForPeer(id, p)
	if !ok {
		return core.Chunk{}, 0, false
	}
	c, ok := b.gs.nodeChunkOf(m)
	return c, count, ok
}

// WireTopic is the topic of the message c came as.
func (b *nodeBinding) WireTopic(c core.Chunk) core.Topic {
	if m, ok := c.Ref.(*Message); ok {
		return core.Topic(m.GetTopic())
	}
	return ""
}

// AllowServe is the router's peer filter.
func (b *nodeBinding) AllowServe(end core.End, topic core.Topic) bool {
	p, ok := b.peers[end]
	return ok && b.gs.p.peerFilter(p, string(topic))
}

// AllowPull lets every ask the node's rules let: the router installs no request gate.
func (b *nodeBinding) AllowPull(core.End, core.OfferCandidate) bool { return true }

// --- Mesh ---

// nodeTopic is the topic of g's chunks.
func (b *nodeBinding) nodeTopic(g core.GroupID) (string, bool) { return b.gs.nodeTopicOf(g) }

// Scope is the mesh of g's topic.
func (b *nodeBinding) Scope(g core.GroupID) []peer.ID {
	topic, ok := b.nodeTopic(g)
	if !ok {
		return nil
	}
	return nodeSortedPeers(b.gs.mesh[topic])
}

// Pool is the peers the node may push chunk q.Index of q.Group to:
//   - a relay's: the topic's mesh, or its fanout when the node is not in the mesh;
//   - the source's: the same, or with the source's wide first hop every mesh-capable topic peer
//     above the publish threshold;
//   - the source's offers' (seacastSourcePool): the mesh, else every topic peer;
//   - the repair's: the mesh.
func (b *nodeBinding) Pool(q core.PushQuery) []peer.ID {
	gs := b.gs
	topic, ok := b.nodeTopic(q.Group)
	if !ok {
		return nil
	}
	var pool map[peer.ID]struct{}
	switch {
	case q.Repair:
		pool = gs.mesh[topic]
	case q.Source && q.Offer:
		pool = peerSet(gs.seacastSourcePool(topic))
	case q.Source && gs.phaseForward.srcConnections:
		pool = map[peer.ID]struct{}{}
		for p := range gs.p.topics[topic] {
			if gs.feature(GossipSubFeatureMesh, gs.peers[p]) && gs.score.Score(p) >= gs.publishThreshold {
				pool[p] = struct{}{}
			}
		}
	default:
		pool = b.meshOrFanout(topic)
	}
	return b.unlessPartial(topic, nodeSortedPeers(pool))
}

// meshOrFanout is the topic's mesh, or its fanout for publishing when the node is not in it.
func (b *nodeBinding) meshOrFanout(topic string) map[peer.ID]struct{} {
	if m, ok := b.gs.mesh[topic]; ok {
		return m
	}
	return b.gs.getFanoutPeersForPublishing(topic)
}

// Beyond is the topic's direct peers and its floodsub peers above the publish threshold, which
// gossipsub sends every message, less a wide source's candidates.
func (b *nodeBinding) Beyond(q core.PushQuery) []peer.ID {
	gs := b.gs
	topic, ok := b.nodeTopic(q.Group)
	if !ok {
		return nil
	}
	tmap := gs.p.topics[topic]
	out := map[peer.ID]struct{}{}
	for p := range gs.direct {
		if _, in := tmap[p]; in {
			out[p] = struct{}{}
		}
	}
	for p := range tmap {
		if !gs.feature(GossipSubFeatureMesh, gs.peers[p]) && gs.score.Score(p) >= gs.publishThreshold {
			out[p] = struct{}{}
		}
	}
	m, _ := b.meshOrFanoutNoSideEffect(topic)
	if q.Source && gs.phaseForward.srcConnections {
		// The wide first hop's candidates are the mesh-capable topic peers above the publish
		// threshold; a mesh peer outside them is sent the chunk as a direct peer is.
		for p := range m {
			out[p] = struct{}{}
		}
		for p := range out {
			if gs.feature(GossipSubFeatureMesh, gs.peers[p]) && gs.score.Score(p) >= gs.publishThreshold {
				delete(out, p)
			}
		}
	} else {
		for p := range m {
			delete(out, p) // a mesh peer is a candidate
		}
	}
	return b.unlessPartial(topic, nodeSortedPeers(out))
}

// unlessPartial is ps without the peers that requested partial messages on topic, where the node
// sends them: the router sends those no full message.
func (b *nodeBinding) unlessPartial(topic string, ps []peer.ID) []peer.ID {
	if !b.gs.iSupportSendingPartial(topic) {
		return ps
	}
	return slices.DeleteFunc(ps, func(p peer.ID) bool { return b.gs.peerRequestsPartial(p, topic) })
}

// meshOrFanoutNoSideEffect is the topic's mesh or its current fanout, without making one.
func (b *nodeBinding) meshOrFanoutNoSideEffect(topic string) (map[peer.ID]struct{}, bool) {
	if m, ok := b.gs.mesh[topic]; ok {
		return m, true
	}
	m, ok := b.gs.fanout[topic]
	return m, ok
}

// Eligible is the peers the heartbeat's gossip of t may go to: joined to the topics of a type of
// id t, outside their mesh and fanout, not direct, mesh-capable and above the gossip threshold.
// The core draws every type's gossip from Eligible(TypePayload) (seacast-go nodeenv.go:588) and
// offers each peer it draws only the groups GossipTo allows, so for the payload's id the peers are
// those eligible on any of the path's topics; with the payload's type alone, its topics'.
func (b *nodeBinding) Eligible(t core.TypeID) []peer.ID {
	gs := b.gs
	if gs.nodeObjectType(t) == nil {
		return nil
	}
	out := map[peer.ID]struct{}{}
	for topic, T := range gs.seacast.types {
		if t != core.TypePayload && nodeTypeID(T) != t {
			continue
		}
		for p := range gs.p.topics[topic] {
			if b.gossipEligibleOn(p, topic) {
				out[p] = struct{}{}
			}
		}
	}
	return nodeSortedPeers(out)
}

// gossipEligibleOn says whether p may get the heartbeat's gossip of topic: joined to it, outside its
// mesh and fanout, not direct, mesh-capable and above the gossip threshold.
func (b *nodeBinding) gossipEligibleOn(p peer.ID, topic string) bool {
	gs := b.gs
	if _, joined := gs.p.topics[topic][p]; !joined {
		return false
	}
	if _, in := gs.mesh[topic][p]; in {
		return false
	}
	if _, in := gs.fanout[topic][p]; in {
		return false
	}
	if _, direct := gs.direct[p]; direct {
		return false
	}
	return gs.feature(GossipSubFeatureMesh, gs.peers[p]) && gs.score.Score(p) >= gs.gossipThreshold
}

// GossipTo says whether the heartbeat's gossip may offer p group g: p is eligible on g's topic, as
// the router built a peer's IHAVEs from the topics it was eligible on.
func (b *nodeBinding) GossipTo(p peer.ID, g core.GroupID) bool {
	topic, ok := b.nodeTopic(g)
	return ok && b.gossipEligibleOn(p, topic)
}

// --- Draws ---

// PushChoice is choose_push's settings for chunk i of g: the rank by the chunk's id (phaseRank),
// math/rand's draw, and the proof guard.
func (b *nodeBinding) PushChoice(g core.GroupID, i uint32) core.PushChoice[peer.ID] {
	pf := b.gs.phaseForward
	mid := b.fwdID
	if mid == "" {
		mid, _ = b.idOf(g, i)
	}
	c := core.PushChoice[peer.ID]{
		Rank:        func(p peer.ID) uint64 { return phaseRank(mid, p) },
		Intn:        rand.Intn,
		GuardGrace:  pf.selGrace,
		GuardPushes: pf.degree,
	}
	if pf.selGrace > 0 {
		c.Now = time.Now()
	}
	if pf.selDemoted != nil {
		root, _ := seacastRootOf(g)
		c.Demoted = func(p peer.ID) { pf.selDemoted(p, root) }
	}
	return c
}

func (b *nodeBinding) OfferDraw(n int) int { return rand.Intn(n) }

// GossipSample is k of ps, shuffled as the router shuffles its gossip's peers.
func (b *nodeBinding) GossipSample(ps []peer.ID, k int) []peer.ID {
	out := slices.Clone(ps)
	if k < len(out) {
		shufflePeers(out)
		out = out[:k]
	}
	return out
}

func (b *nodeBinding) RelationSample(ps []peer.ID, k int) []peer.ID { return b.GossipSample(ps, k) }

// AnnouncerRank is the rank of p as an announcer of chunk i of g: a keyed hash of the three, the
// key drawn once (ownRank).
func (b *nodeBinding) AnnouncerRank(g core.GroupID, i uint32, p peer.ID) uint64 {
	root, _ := seacastRootOf(g)
	h := sha256.New()
	h.Write(b.orderKey[:])
	h.Write([]byte(root))
	var ix [4]byte
	binary.BigEndian.PutUint32(ix[:], i)
	h.Write(ix[:])
	h.Write([]byte(p))
	return binary.BigEndian.Uint64(h.Sum(nil)[:8])
}

// --- DecodeWorker ---

// Decode runs the job's work off the router's goroutine and hands the result to the node.
func (b *nodeBinding) Decode(tok core.Token, job core.DecodeJob) {
	gs := b.gs
	go func() {
		chunks, ok := job.Work()
		res := core.DecodeResult{Status: core.DecodeFailed}
		if ok {
			res.Status = core.DecodeDone
			idx := make([]uint32, 0, len(chunks))
			for i := range chunks {
				idx = append(idx, i)
			}
			slices.Sort(idx)
			for _, i := range idx {
				res.Cells = append(res.Cells, core.IndexedChunk{Index: i, Chunk: chunks[i]})
			}
		}
		select {
		case gs.p.eval <- func() { b.decoded(tok, res) }:
		case <-gs.p.ctx.Done():
		}
	}()
}

// decoded is a decode's result, on the router's goroutine: the rebuilt chunks' ids noted, then the
// node.
func (b *nodeBinding) decoded(tok core.Token, res core.DecodeResult) {
	rebuilt := 0
	for _, ic := range res.Cells {
		if _, held := b.Get(ic.Chunk.Group, ic.Index); !held && res.Status == core.DecodeDone {
			rebuilt++ // the node stores the chunks it doesn't hold, as rebuilt
		}
		if id := b.ChunkID(ic.Chunk); id != "" {
			b.noteID(ic.Chunk.Group, ic.Index, id)
		}
	}
	b.decodeDone = false
	b.n.Decoded(time.Now(), tok, res)
	if b.decodeDone { // installed, not stale (EvDecodeDone)
		b.ctr.CellsRebuilt.Add(int64(rebuilt))
	}
	b.release() // the writes put off of the groups the decode let go (SeacastReleasing)
	b.after()
}

// --- helpers ---

// nodeSortedPeers is a peer set in order.
func nodeSortedPeers(m map[peer.ID]struct{}) []peer.ID {
	out := make([]peer.ID, 0, len(m))
	for p := range m {
		out = append(out, p)
	}
	sort.Slice(out, func(a, c int) bool { return out[a] < out[c] })
	return out
}

// peerSet is ps as a set.
func peerSet(ps []peer.ID) map[peer.ID]struct{} {
	out := make(map[peer.ID]struct{}, len(ps))
	for _, p := range ps {
		out[p] = struct{}{}
	}
	return out
}
