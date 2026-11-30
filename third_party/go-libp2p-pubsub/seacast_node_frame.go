package pubsub

// An RPC's control under the node: one frame per RPC, its stages in the order HandleRPC runs its
// handlers (the offers, the asks, the GRAFTs and PRUNEs, the holdings), and one reply. The stock
// topics' ids keep the router's own rules, charged against the node's IHAVE limits; what the
// router adds to the reply (its answers, the PRUNE refusing a GRAFT) rides in the frame's reply.

import (
	"fmt"
	"math/rand"
	"time"

	core "github.com/cskiraly/seacast-go"
	pb "github.com/libp2p/go-libp2p-pubsub/pb"
	"github.com/libp2p/go-libp2p/core/peer"
)

// handleControl is HandleRPC's control from p under the node. Router goroutine.
func (b *nodeBinding) handleControl(p peer.ID, ctl *pb.ControlMessage) {
	gs := b.gs
	var end core.End // a peer with no link: the frame does nothing, and the reply has no queue
	l, linked := b.links[p]
	if linked {
		end = l.End()
	}
	fr := b.n.Begin(time.Now(), end)
	b.fr, b.committed = fr, b.committed[:0]
	b.frameOffers(fr, p, ctl)
	answers := b.frameAsks(fr, p, ctl)
	prune := gs.handleGraft(p, ctl) // its GRAFTs accepted come back through seacastJoinPush
	gs.handlePrune(p, ctl)
	fr.Relations(b.committed)
	b.frameHoldings(fr, p, ctl)
	b.fr = nil
	var extra core.HostParts
	var parts []*RPC
	if len(answers) > 0 {
		a := rpcWithControl(answers, nil, nil, nil, nil, nil)
		a.solicited = true // an answer outranks rarity (HandleRPC's sendingSolicited)
		extra.Answers = []any{a}
		parts = append(parts, a)
	}
	if len(prune) > 0 {
		c := rpcWithControl(nil, nil, nil, nil, prune, nil)
		extra.Controls = []any{c}
		parts = append(parts, c)
	}
	fr.End(extra)
	if !linked {
		for _, r := range parts {
			gs.doDropRPC(r, p, "No send queue for peer. Can't send RPC")
		}
	}
	b.after()
}

// nodeCand is one candidate of a frame's offers: a stock id, or a chunk the node recorded.
type nodeCand struct {
	stock string
	chunk core.OfferCandidate
}

// frameOffers is handleIHave under the node. Below the gossip threshold, or parked, p's offers are
// ignored; otherwise the RPC counts once against p's offer-bearing frames. Each offer on a path
// topic is the node's (RecordOffer), a stock id the router's (considerAnnounced). A topic's ids are
// of its own form: any other id on a path topic, and an id of a path topic's form on another
// topic (pathForm), is ignored, counted as malformed. The candidates
// are drawn in one random order; over a limit all are held back, else the stock ids go through the
// router's allowance and request policies, then SelectOffers charges them and decides the chunks'.
func (b *nodeBinding) frameOffers(fr *core.IncomingFrame[peer.ID], p peer.ID, ctl *pb.ControlMessage) {
	gs := b.gs
	if score := gs.score.Score(p); score < gs.gossipThreshold {
		gs.logger.Debug("IHAVE: ignoring peer with score below threshold", "peer", p, "score", score)
		return
	}
	if gs.parkGroups == nil && gs.peerParked(p) {
		return
	}
	if len(ctl.GetIhave()) == 0 {
		return // not an offer-bearing RPC: nothing to count, nothing to ask
	}
	budget := fr.OfferLimits(true)
	iwant := make(map[string]string) // the stock ids' dedup set and topics
	var stock []string
	var cands []nodeCand
	for _, ihave := range ctl.GetIhave() {
		topic := ihave.GetTopicID()
		if _, ok := gs.mesh[topic]; !ok {
			continue
		}
		if !gs.p.peerFilter(p, topic) {
			continue
		}
		pathTopic := gs.seacastType(topic) != nil
		for k, mid := range ihave.GetMessageIDs() {
			if !pathTopic && k >= gs.params.MaxIHaveLength {
				gs.logger.Debug("IHAVE: peer has sent IHAVE on topic with too many messages; ignoring remaining msgs", "peer", p, "topic", topic, "messageCount", len(ihave.MessageIDs))
				break
			}
			if seacastPseudoUnknown(mid) || seacastIsV4Have(mid) {
				b.ctr.Malformed.Add(1) // an offer keeps version 1
				continue
			}
			if pathTopic {
				if o, ok := b.offerOf(topic, mid); ok {
					for _, c := range fr.RecordOffer(o) {
						cands = append(cands, nodeCand{chunk: c})
					}
				} else if o.Bitmap == nil {
					b.ctr.Malformed.Add(1) // no offer (a WANT's id, say): the path topic's ids are its own
				} // else a chunk's id past MAX_PLAIN_CHUNKS, or a holding the codec refuses
				continue
			}
			if b.pathForm(mid) {
				b.ctr.Malformed.Add(1) // a path topic's form on another topic: not this topic's id
				continue
			}
			n := len(stock)
			gs.considerAnnounced(p, topic, mid, iwant, &stock)
			if len(stock) > n {
				cands = append(cands, nodeCand{stock: mid})
			}
		}
	}
	if len(cands) == 0 {
		return
	}
	for i := range cands { // one draw over both kinds, as the router's shuffle of its candidates
		j := rand.Intn(i + 1)
		cands[i], cands[j] = cands[j], cands[i]
	}
	var drawnStock []string
	var drawnChunks []core.OfferCandidate
	for _, c := range cands {
		if c.stock != "" {
			drawnStock = append(drawnStock, c.stock)
		} else {
			drawnChunks = append(drawnChunks, c.chunk)
		}
	}
	if budget.Over {
		// Recorded as offers, and asked at the next heartbeat in the order held: the stock ids with
		// the router, the chunks with the node (SelectOffers holds each back over the limits).
		gs.seacastHoldBack(drawnStock, p)
		fr.SelectOffers(nil, drawnChunks)
		return
	}
	var selected []core.OfferCandidate
	if allowance := budget.Remaining; allowance <= 0 {
		gs.seacastHoldBack(drawnStock, p)
	} else if len(drawnStock) > 0 {
		if len(drawnStock) > allowance {
			gs.seacastHoldBack(drawnStock[allowance:], p) // over the ask limit: held back, not dropped
			drawnStock = drawnStock[:allowance]
		}
		for _, mid := range gs.selectIWants(drawnStock, p, allowance) {
			selected = append(selected, core.OfferCandidate{WireID: mid, Topic: core.Topic(iwant[mid]), Stock: true})
		}
	}
	fr.SelectOffers(selected, drawnChunks)
}

// pathForm says whether mid has the form of a path topic's id: a HAVE or WANT pseudo id of any
// version, or a chunk's id. Every other id on a stock topic is opaque to the binding. A v4 WANT is
// told by its magic and version, five bytes a stock id may begin with, so it has the form only at a
// WANT's own length.
func (b *nodeBinding) pathForm(mid string) bool {
	if _, isHave, _ := seacastHaveOf(mid, true); isHave {
		return true
	}
	if _, isWant, _ := seacastWantOf(mid); isWant {
		if _, _, _, _, v4, _ := decodeWantV2(mid); !v4 || len(mid) == seacastWantLen {
			return true
		}
	}
	root, _, isChunk := b.gs.have.index(mid)
	return isChunk && len(root) == haveRootLen
}

// offerOf reads an offer on a path topic: a holding's bitmap of version 1 (the group and indices
// offered), or a chunk's id (that one index, by its id). ok is false for an id that is no chunk's,
// with o.Bitmap nil, and for an offer the node ignores, with o.Bitmap set: a version the codec
// refuses (counted), or an index at or beyond MAX_PLAIN_CHUNKS.
func (b *nodeBinding) offerOf(topic, mid string) (o core.Offer, ok bool) {
	o.Topic = core.Topic(topic)
	groupOn := func(root string) (core.GroupID, bool) { return b.gs.nodeGroupOn(topic, root) }
	if h, isHave, malformed := seacastHaveOfBy(groupOn, mid, true); isHave {
		o.Bitmap = &h
		if malformed {
			b.ctr.Malformed.Add(1)
			return o, false
		}
		return o, true
	}
	root, index, isChunk := b.gs.have.index(mid)
	if !isChunk || len(root) != haveRootLen {
		return o, false
	}
	g, _ := groupOn(root)
	h := core.Have{Group: g, Offer: true}
	o.Bitmap = &h
	if index >= core.MaxPlainChunks {
		return o, false
	}
	h.Bits.Set(index)
	o.WireID = mid
	return o, true
}

// frameAsks is handleIWant under the node: below the gossip threshold, nothing is answered. The asks
// of chunks are the node's (Asks); a stock id is served by the router's own rules, and its answers
// go back for the reply.
func (b *nodeBinding) frameAsks(fr *core.IncomingFrame[peer.ID], p peer.ID, ctl *pb.ControlMessage) []*pb.Message {
	gs := b.gs
	if score := gs.score.Score(p); score < gs.gossipThreshold {
		gs.logger.Debug("IWANT: ignoring peer with score below threshold", "peer", p, "score", score)
		return nil
	}
	if n := countIWantIDs(ctl); n > 0 {
		var inMesh int64
		for _, peers := range gs.mesh {
			if _, ok := peers[p]; ok {
				inMesh = n
				break
			}
		}
		gs.p.upload.noteAsksIn(n, inMesh)
	}
	var asks []core.WireAsk
	var stock map[string]*pb.Message
	for _, iwant := range ctl.GetIwant() {
		for _, mid := range iwant.GetMessageIDs() {
			a, path, drop := b.askOf(mid)
			if drop {
				continue
			}
			if path {
				asks = append(asks, a)
				continue
			}
			if msg := gs.serveStock(p, mid); msg != nil {
				if stock == nil {
					stock = map[string]*pb.Message{}
				}
				stock[mid] = msg
			}
		}
	}
	fr.Asks(asks)
	if len(stock) == 0 {
		return nil
	}
	msgs := make([]*pb.Message, 0, len(stock))
	for _, msg := range stock {
		msgs = append(msgs, msg)
	}
	if gs.withholdServe {
		return gs.withholdIWantServe(p, msgs)
	}
	return msgs
}

// askOf reads an ask's id: a WANT by index of version 4 (its probe flag kept) or 1, or a chunk's
// id, as the node's ask (path); any other id is the router's. drop says the id is done with: an
// unknown pseudo id, a malformed WANT, or a routed one, which the payload never takes (counted).
func (b *nodeBinding) askOf(mid string) (a core.WireAsk, path, drop bool) {
	if seacastPseudoUnknown(mid) {
		b.ctr.Malformed.Add(1)
		return a, false, true
	}
	if w, isWant, malformed := seacastWantOfBy(b.gs.nodeGroupOf, mid); isWant {
		if malformed || w.Hops > 0 {
			b.ctr.Malformed.Add(1)
			return a, false, true
		}
		if _, _, _, _, v4, _ := decodeWantV2(mid); v4 {
			b.ctr.WantsV4.Add(1)
			if w.Standing {
				b.ctr.WantsStanding.Add(1)
			}
		}
		idx := w.Bits.Indices()
		if len(idx) != 1 {
			b.ctr.Malformed.Add(1)
			return a, false, true
		}
		return core.WireAsk{ByIndex: true, Cell: core.Projection{Group: w.Group, Index: idx[0]},
			Flags: core.WantFlags{Probe: w.Probe}}, true, false
	}
	root, index, isChunk := b.gs.have.index(mid)
	if !isChunk || len(root) != haveRootLen {
		return a, false, false
	}
	g, _ := b.gs.nodeGroupOf(root)
	return core.WireAsk{WireID: mid, Cell: core.Projection{Group: g, Index: index}}, true, false
}

// serveStock is handleIWant's answer to p's ask of a stock id mid, or nil: unless p declined it,
// the message cache's copy, under the peer filter and the retransmission limit.
func (gs *GossipSubRouter) serveStock(p peer.ID, mid string) *pb.Message {
	if _, ok := gs.unwanted[p][computeChecksum(mid)]; ok {
		return nil
	}
	msg, count, ok := gs.mcache.GetForPeer(mid, p)
	if !ok {
		return nil
	}
	if !gs.p.peerFilter(p, msg.GetTopic()) {
		return nil
	}
	if count > gs.params.GossipRetransmission {
		gs.logger.Debug("IWANT: Peer has asked for message too many times; ignoring request", "peer", p, "messageID", mid)
		return nil
	}
	gs.rebuiltServed(mid)
	return msg.Message
}

// frameHoldings is handleIDontWant under the node: the flood limits as before, each holding to the
// node (Holdings), each other id to the peer's unwanted set.
func (b *nodeBinding) frameHoldings(fr *core.IncomingFrame[peer.ID], p peer.ID, ctl *pb.ControlMessage) {
	gs := b.gs
	idontwants := ctl.GetIdontwant()
	if len(idontwants) == 0 {
		return
	}
	if gs.peerdontwant[p] >= gs.params.MaxIDontWantMessages {
		gs.logger.Debug("IDONWANT: peer has advertised too many times within this heartbeat interval; ignoring", "peer", p, "count", gs.peerdontwant[p])
		return
	}
	gs.peerdontwant[p]++
	total := 0
	var holdings []core.Have
	var unwanted map[checksum]int
loop:
	for _, idontwant := range idontwants {
		for _, mid := range idontwant.GetMessageIDs() {
			if total >= gs.params.MaxIDontWantLength {
				gs.logger.Debug("IDONWANT: peer has advertised too many ids within this message; ignoring", "peer", p, "idCount", total)
				break loop
			}
			total++
			if h, isHave, malformed := seacastHaveOfBy(gs.nodeGroupOf, mid, false); isHave {
				if malformed {
					b.ctr.Malformed.Add(1)
				} else {
					holdings = append(holdings, h)
					gs.nodeTold(h.Group, p)
				}
				continue
			}
			if unwanted == nil {
				unwanted = gs.unwanted[p]
				if unwanted == nil {
					unwanted = make(map[checksum]int)
					gs.unwanted[p] = unwanted
				}
			}
			unwanted[computeChecksum(mid)] = gs.params.IDontWantMessageTTL
		}
	}
	fr.Holdings(holdings)
}

// joinPush is a relation the router's mesh opened with p on topic: within a frame, a GRAFT the
// mesh accepted, committed in the frame's Relations; otherwise our own GRAFT, at once on
// gossipsub's wires (RelationOpened). Either runs join_push.
func (b *nodeBinding) joinPush(p peer.ID, topic string, own bool) {
	T := b.gs.seacastType(topic)
	if T == nil {
		return
	}
	t := nodeTypeID(T)
	key := core.RelationKey{Topic: core.Topic(topic), Type: t}
	if !own && b.fr != nil {
		b.committed = append(b.committed, core.RelationChange{Key: key,
			Message: core.Graft{ObjectType: t}, Committed: true})
		return
	}
	l, up := b.links[p]
	if !up {
		return
	}
	b.n.RelationOpened(time.Now(), l, key, core.OpenHeartbeat)
	b.after()
}

// beat runs one phase of the node's heartbeat. Router goroutine, from the router's heartbeat.
func (b *nodeBinding) beat(phase core.HeartbeatPhase) {
	b.n.Heartbeat(time.Now(), phase)
	if phase == core.BeatAge {
		b.ageIDs()
	}
	b.after()
}

// subscribe gives the node, on l, the JOIN of each of the path's types, with interest ALL: on
// Prysm's paths every peer's interest is the whole of each (its role table), so the node pushes and
// offers to every related peer as the router did. The payload's JOIN is under the empty topic, as
// it was alone; another type's under its type id's own key, since the node keeps a peer's JOINs
// by topic.
func (b *nodeBinding) subscribe(l core.Link) {
	for _, t := range b.gs.nodeTypeIDs() {
		b.n.Subscribed(time.Now(), l, core.Subscription{Topic: nodeJoinKey(t), On: true,
			Join: core.Join{ObjectType: t, Interest: core.InterestAll, Duty: core.DutyForward}})
	}
}

// nodeJoinKey is the key a peer's JOIN of type t is kept under: none for the payload's.
func nodeJoinKey(t core.TypeID) core.Topic {
	if t == core.TypePayload {
		return ""
	}
	return core.Topic(fmt.Sprintf("seacast-type-%d", t))
}

// advance is the node's slot moved to slot (AdvanceSlot); false for a lower slot.
func (b *nodeBinding) advance(slot uint64) bool {
	moved := b.n.AdvanceSlot(time.Now(), slot)
	b.after()
	return moved
}

// groupsKnown is each root's count known (the application noted its group): what named an index
// beyond it goes, and the gate's opening resumes the copies the node kept (GroupKnown).
func (b *nodeBinding) groupsKnown(roots []string) {
	for _, r := range roots {
		if g, ok := b.gs.nodeGroupOf(r); ok {
			b.resume(b.n.GroupKnown(time.Now(), g))
		}
	}
}

// expire ends each root's group (Expire), as the application asked.
func (b *nodeBinding) expire(roots []string) {
	for _, r := range roots {
		if g, ok := b.gs.nodeGroupOf(r); ok {
			b.n.Expire(time.Now(), g)
		}
	}
	b.after()
}

// known is each root's group known to the application (Known).
func (b *nodeBinding) known(roots []string) {
	for _, r := range roots {
		if g, ok := b.gs.nodeGroupOf(r); ok {
			b.n.Known(time.Now(), g)
		}
	}
	b.after()
}
