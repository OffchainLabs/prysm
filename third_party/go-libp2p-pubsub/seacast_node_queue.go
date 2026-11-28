package pubsub

// A peer's queue under the node: the core's storage, one capacity over both lanes as the queue's
// (fullLocked), and the send path's steps before it (sendRPC, doSendRPC): the control and gossip
// that ride ahead, the size limit, the injected mute and class loss, and one frame per slot of
// the hose.

import (
	"fmt"
	"time"

	core "github.com/cskiraly/seacast-go"
	pb "github.com/libp2p/go-libp2p-pubsub/pb"
	"github.com/libp2p/go-libp2p/core/peer"
	"google.golang.org/protobuf/proto"
)

// nodeQueue is the core's Queue toward one peer, a FragmentPusher and an AskLoss.
type nodeQueue struct {
	core.Queue
	gs   *GossipSubRouter
	peer peer.ID
}

func newNodeQueue(gs *GossipSubRouter, p peer.ID, capacity int) *nodeQueue {
	return &nodeQueue{Queue: core.NewQueue(capacity, nil), gs: gs, peer: p}
}

// LoseAsk is an ask's injected loss at its pop, where its promise starts at its write (askLoss):
// the loss stands for the wire, after the window and the queue.
func (q *nodeQueue) LoseAsk(_ core.End, a core.AskItem) bool {
	gs := q.gs
	if gs.lossClass != lossClassIWant || !gs.v05PromiseAtWrite() {
		return false
	}
	id, ok := gs.nodeAskID(a.Ask)
	if !ok || !gs.lossDecide(id, q.peer) {
		return false
	}
	gs.v05Ctr().AsksLost.Add(1)
	if gs.lossDropped != nil {
		gs.lossDropped.Add(1)
	}
	return true
}

// nodeUnitKind is the kind of one part of an RPC.
type nodeUnitKind uint8

const (
	unitPublish nodeUnitKind = iota
	unitSub
	unitGraft
	unitPrune
	unitIHave
	unitIWant
	unitIDontWant
	unitOpaque // a partial message, a test extension or a control extension: never split
)

// nodeUnit is one part of an entry's RPC, and the item it came from.
type nodeUnit struct {
	item  int
	kind  nodeUnitKind
	msg   *pb.Message
	sub   *pb.RPC_SubOpts
	graft *pb.ControlGraft
	prune *pb.ControlPrune
	topic string
	id    string
	src   *RPC // unitOpaque's RPC
}

func (u nodeUnit) control() bool {
	switch u.kind {
	case unitGraft, unitPrune, unitIHave, unitIWant, unitIDontWant:
		return true
	}
	return false
}

// nodeUnits is the parts of items' RPC, each with its item, and the items that have none (a
// message the codec does not write), which ride on the first fragment.
func (gs *GossipSubRouter) nodeUnits(items []core.EntryItem) (units []nodeUnit, bare []int) {
	for k, it := range items {
		if w, ok := it.Wire.(*RPC); ok {
			units = append(units, wireUnits(k, w)...)
			continue
		}
		u, ok := gs.nodeUnit(k, it)
		if !ok {
			bare = append(bare, k)
			continue
		}
		units = append(units, u)
	}
	return units, bare
}

// wireUnits is the parts of a router's own RPC.
func wireUnits(k int, w *RPC) []nodeUnit {
	var out []nodeUnit
	for _, s := range w.Subscriptions {
		out = append(out, nodeUnit{item: k, kind: unitSub, sub: s})
	}
	for _, m := range w.Publish {
		out = append(out, nodeUnit{item: k, kind: unitPublish, msg: m})
	}
	c := w.GetControl()
	for _, g := range c.GetGraft() {
		out = append(out, nodeUnit{item: k, kind: unitGraft, graft: g})
	}
	for _, p := range c.GetPrune() {
		out = append(out, nodeUnit{item: k, kind: unitPrune, prune: p})
	}
	for _, ih := range c.GetIhave() {
		for _, id := range ih.GetMessageIDs() {
			out = append(out, nodeUnit{item: k, kind: unitIHave, topic: ih.GetTopicID(), id: id})
		}
	}
	for _, iw := range c.GetIwant() {
		for _, id := range iw.GetMessageIDs() {
			out = append(out, nodeUnit{item: k, kind: unitIWant, id: id})
		}
	}
	for _, d := range c.GetIdontwant() {
		for _, id := range d.GetMessageIDs() {
			out = append(out, nodeUnit{item: k, kind: unitIDontWant, id: id})
		}
	}
	if w.Partial != nil || w.TestExtension != nil || c.GetExtensions() != nil {
		out = append(out, nodeUnit{item: k, kind: unitOpaque, src: w})
	}
	return out
}

// nodeUnit is the one part a node item takes on the wire, as nodeEncode writes it.
// nodeAskIDs is the wire ids of items' asks, in order, and those of stock messages among them.
func (gs *GossipSubRouter) nodeAskIDs(items []core.EntryItem) (ids, stock []string) {
	for _, it := range items {
		if it.Ask == nil {
			continue
		}
		if id, ok := gs.nodeAskID(it.Ask.Ask); ok {
			ids = append(ids, id)
			if it.Ask.Ask.Stock {
				stock = append(stock, id)
			}
		}
	}
	return ids, stock
}

func (gs *GossipSubRouter) nodeUnit(k int, it core.EntryItem) (nodeUnit, bool) {
	if a := it.Ask; a != nil {
		id, ok := gs.nodeAskID(a.Ask)
		return nodeUnit{item: k, kind: unitIWant, id: id}, ok
	}
	switch m := it.Msg.(type) {
	case core.Chunk:
		msg, ok := m.Ref.(*Message)
		if !ok || msg == nil {
			return nodeUnit{}, false
		}
		return nodeUnit{item: k, kind: unitPublish, msg: msg.Message}, true
	case core.Have:
		root, mapped := seacastRootOf(m.Group)
		if !mapped {
			return nodeUnit{}, false
		}
		if m.Offer {
			topic, ok := gs.nodeTopicOf(root)
			id, encoded := seacastHaveID(m)
			return nodeUnit{item: k, kind: unitIHave, topic: topic, id: id}, ok && encoded
		}
		id, ok := gs.nodeHoldingID(root, m)
		return nodeUnit{item: k, kind: unitIDontWant, id: id}, ok
	}
	return nodeUnit{}, false
}

// unitsRPC is the RPC of units, in the order of their kinds and, within a kind, of the units.
func unitsRPC(units []nodeUnit, flags *RPC) *RPC {
	out := &RPC{}
	if flags != nil {
		out.solicited, out.own, out.repair = flags.solicited, flags.own, flags.repair
	}
	var ctl *pb.ControlMessage
	control := func() *pb.ControlMessage {
		if ctl == nil {
			ctl = &pb.ControlMessage{}
		}
		return ctl
	}
	ihaveAt := map[string]int{}
	var iwant, idontwant []string
	for _, u := range units {
		switch u.kind {
		case unitSub:
			out.Subscriptions = append(out.Subscriptions, u.sub)
		case unitPublish:
			out.Publish = append(out.Publish, u.msg)
		case unitGraft:
			control().Graft = append(control().Graft, u.graft)
		case unitPrune:
			control().Prune = append(control().Prune, u.prune)
		case unitIHave:
			c := control()
			k, seen := ihaveAt[u.topic]
			if !seen {
				t := u.topic
				k = len(c.Ihave)
				ihaveAt[u.topic] = k
				c.Ihave = append(c.Ihave, &pb.ControlIHave{TopicID: &t})
			}
			c.Ihave[k].MessageIDs = append(c.Ihave[k].MessageIDs, u.id)
		case unitIWant:
			iwant = append(iwant, u.id)
		case unitIDontWant:
			idontwant = append(idontwant, u.id)
		case unitOpaque:
			if u.src.Partial != nil {
				out.Partial = u.src.Partial
			}
			if u.src.TestExtension != nil {
				out.TestExtension = u.src.TestExtension
			}
			if x := u.src.GetControl().GetExtensions(); x != nil {
				control().Extensions = x
			}
		}
	}
	if len(iwant) > 0 {
		control().Iwant = []*pb.ControlIWant{{MessageIDs: iwant}}
	}
	if len(idontwant) > 0 {
		control().Idontwant = []*pb.ControlIDontWant{{MessageIDs: idontwant}}
	}
	out.Control = ctl
	return out
}

// nodeUnitKey finds a control id's unit again in a part of a split.
type nodeUnitKey struct {
	kind      nodeUnitKind
	topic, id string
}

// claim is the units of units (by their indices in it) that sub, a part of their RPC's split,
// carries, each claimed once.
func claim(units []nodeUnit, taken []bool, sub *RPC) []int {
	pubs := map[*pb.Message][]int{}
	ids := map[nodeUnitKey][]int{}
	subs := map[*pb.RPC_SubOpts][]int{}
	grafts := map[*pb.ControlGraft][]int{}
	prunes := map[*pb.ControlPrune][]int{}
	for i, u := range units {
		if taken[i] {
			continue
		}
		switch u.kind {
		case unitPublish:
			pubs[u.msg] = append(pubs[u.msg], i)
		case unitSub:
			subs[u.sub] = append(subs[u.sub], i)
		case unitGraft:
			grafts[u.graft] = append(grafts[u.graft], i)
		case unitPrune:
			prunes[u.prune] = append(prunes[u.prune], i)
		case unitIHave, unitIWant, unitIDontWant:
			key := nodeUnitKey{kind: u.kind, topic: u.topic, id: u.id}
			ids[key] = append(ids[key], i)
		}
	}
	var out []int
	take := func(l []int) []int {
		if len(l) == 0 {
			return l
		}
		taken[l[0]] = true
		out = append(out, l[0])
		return l[1:]
	}
	for _, s := range sub.Subscriptions {
		subs[s] = take(subs[s])
	}
	for _, m := range sub.Publish {
		pubs[m] = take(pubs[m])
	}
	c := sub.GetControl()
	for _, g := range c.GetGraft() {
		grafts[g] = take(grafts[g])
	}
	for _, p := range c.GetPrune() {
		prunes[p] = take(prunes[p])
	}
	for _, ih := range c.GetIhave() {
		for _, id := range ih.GetMessageIDs() {
			key := nodeUnitKey{kind: unitIHave, topic: ih.GetTopicID(), id: id}
			ids[key] = take(ids[key])
		}
	}
	for _, iw := range c.GetIwant() {
		for _, id := range iw.GetMessageIDs() {
			key := nodeUnitKey{kind: unitIWant, id: id}
			ids[key] = take(ids[key])
		}
	}
	for _, d := range c.GetIdontwant() {
		for _, id := range d.GetMessageIDs() {
			key := nodeUnitKey{kind: unitIDontWant, id: id}
			ids[key] = take(ids[key])
		}
	}
	if sub.Partial != nil || sub.TestExtension != nil || c.GetExtensions() != nil {
		for i, u := range units {
			if !taken[i] && u.kind == unitOpaque {
				taken[i] = true
				out = append(out, i)
			}
		}
	}
	return out
}

// nodeSend is one entry's way through the send path: its units, the receipts of its items, and
// whether the RPC it stands for was admitted.
type nodeSend struct {
	q      *nodeQueue
	e      core.Entry
	units  []nodeUnit
	bare   []int
	put    func(core.Entry) core.Admitted
	out    core.Admitted
	urgent bool
	first  bool // no fragment put yet
	ok     bool
}

// PushParts is sendRPC and doSendRPC for one entry (pushParts). The source's lead holding, ahead of
// a peer's first chunk in one entry, goes first in an urgent RPC of its own, as the router's
// seacastOriginLead sends it; the entry's RPC is admitted when the chunk's is.
func (q *nodeQueue) PushParts(e core.Entry, put func(core.Entry) core.Admitted) core.Admitted {
	lead, rest, ok := splitLead(e)
	if !ok {
		return q.pushParts(e, put)
	}
	a, b := q.pushParts(lead, put), q.pushParts(rest, put)
	return core.Admitted{Items: append(a.Items, b.Items...), RPCOK: b.RPCOK,
		Simulated: append(a.Simulated, b.Simulated...)}
}

// splitLead splits off e's first item when it is a holding ahead of a chunk on the normal lane (the
// source's lead, which the core puts in the entry of the peer's first chunk), as an urgent entry.
func splitLead(e core.Entry) (lead, rest core.Entry, ok bool) {
	if e.Lane != core.LaneNormal || len(e.Items) < 2 {
		return lead, rest, false
	}
	if h, isHave := e.Items[0].Msg.(core.Have); !isHave || h.Offer {
		return lead, rest, false
	}
	if _, isChunk := e.Items[1].Msg.(core.Chunk); !isChunk {
		return lead, rest, false
	}
	lead = core.Entry{ID: e.ID, Lane: core.LaneUrgent, Items: e.Items[:1]}
	rest = core.Entry{ID: e.ID, Lane: e.Lane, Items: e.Items[1:]}
	return lead, rest, true
}

// pushParts is sendRPC and doSendRPC for one entry: the control and gossip owed to the peer go
// first, in an RPC of their own; then the entry's RPC, split at the size limit (a part over it
// dropped, the RPC then not admitted); each part muted and shed by the class loss, then pushed
// whole, or one frame per hose slot when it is not urgent and carries more than one message. The
// entry's RPC is admitted when every part was; a part the loss took entirely was not.
func (q *nodeQueue) pushParts(e core.Entry, put func(core.Entry) core.Admitted) core.Admitted {
	if len(e.Items) == 1 {
		if _, plain := e.Items[0].Wire.(nodeWirePlain); plain {
			return put(e) // a direct push: as it is, its caller tracing it
		}
	}
	gs := q.gs
	if ids, stock := gs.nodeAskIDs(e.Items); len(ids) > 0 {
		// The score's promise of the entry's asks, one per entry as one per IWANT (askedIWant): pending
		// its write where promises open at the write (gossip_tracer.go), refused with a refused part
		// (doDropRPC). The stock ids are the router's asks too: queued until written, dropped or
		// closed (noteIWantSent).
		gs.gossipTracer.AddPromise(q.peer, ids)
		if len(stock) > 0 {
			gs.noteIWantSent(q.peer, stock)
		}
	}
	for _, it := range e.Items {
		// The path's write, apart (the reporting path): each chunk as the RPC that carries it alone.
		if c, ok := it.Msg.(core.Chunk); ok {
			if m, ok := c.Ref.(*Message); ok && m != nil {
				gs.seacast.ctr.WriteBytes.Add(int64(proto.Size(&pb.RPC{Publish: []*pb.Message{m.Message}})))
			}
		}
	}
	urgent := e.Lane == core.LaneUrgent
	q.piggyback(urgent, put)
	units, bare := gs.nodeUnits(e.Items)
	s := &nodeSend{q: q, e: e, units: units, bare: bare, put: put, urgent: urgent, first: true, ok: true,
		out: core.Admitted{Items: make([]core.ItemReceipt, len(e.Items))}}
	for k, it := range e.Items {
		s.out.Items[k].Item = it.ID
	}
	all := make([]int, len(units))
	for i := range all {
		all[i] = i
	}
	limit, climit := gs.p.maxMessageSize, gs.p.maxControlMessageSize
	rpc := unitsRPC(units, s.flags(all))
	if !rpc.exceedsSizeLimits(limit, climit) {
		s.ok = s.send(all)
	} else {
		taken := make([]bool, len(units))
		for sub := range rpc.split(limit, climit) {
			idx := claim(units, taken, sub)
			if sub.exceedsSizeLimits(limit, climit) {
				s.oversize(idx, sub)
				s.ok = false
				continue
			}
			if !s.send(idx) {
				s.ok = false
			}
		}
	}
	if s.first && len(bare) > 0 {
		s.push(nil) // the items with no part of their own, alone
	}
	s.out.RPCOK = s.ok
	return s.out
}

// flags is the router's marks of the RPC idx's units come from: those of their items' own RPCs.
func (s *nodeSend) flags(idx []int) *RPC {
	f := &RPC{}
	for _, i := range idx {
		if w, ok := s.e.Items[s.units[i].item].Wire.(*RPC); ok {
			f.solicited = f.solicited || w.solicited
			f.own = f.own || w.own
			f.repair = f.repair || w.repair
		}
	}
	return f
}

// piggyback sends the control and the gossip owed to the peer, ahead of the entry, in RPCs of their
// own (sendRPC's piggyback): they are the router's, so no item of the entry answers for them.
func (q *nodeQueue) piggyback(urgent bool, put func(core.Entry) core.Admitted) {
	gs, p := q.gs, q.peer
	var c RPC
	if ctl, ok := gs.control[p]; ok {
		gs.piggybackControl(p, &c, ctl)
		delete(gs.control, p)
	}
	if ihave, ok := gs.gossip[p]; ok {
		gs.piggybackGossip(p, &c, ihave)
		delete(gs.gossip, p)
	}
	if proto.Size(&c.RPC) == 0 {
		return
	}
	limit, climit := gs.p.maxMessageSize, gs.p.maxControlMessageSize
	send := func(rpc *RPC) {
		units := wireUnits(0, rpc)
		e := core.Entry{Lane: core.LaneNormal, Items: []core.EntryItem{{Wire: rpc}}}
		if urgent {
			e.Lane = core.LaneUrgent
		}
		s := &nodeSend{q: q, e: e, units: units, put: put, urgent: urgent, first: true, ok: true,
			out: core.Admitted{Items: make([]core.ItemReceipt, 1)}}
		all := make([]int, len(units))
		for i := range all {
			all[i] = i
		}
		s.send(all)
	}
	if !c.exceedsSizeLimits(limit, climit) {
		send(&c)
		return
	}
	for rpc := range c.split(limit, climit) {
		if rpc.exceedsSizeLimits(limit, climit) {
			gs.doDropRPC(rpc, p, fmt.Sprintf("Dropping oversized RPC. Size: %d, limit: %d. Control size: %d, control limit: %d",
				proto.Size(&rpc.RPC), limit, controlRPCSize(rpc), climit))
			continue
		}
		send(rpc)
	}
}

// oversize drops a part over the size limit: its items are not queued, and what the router's own
// parts carried is dropped as the router drops it (doDropRPC).
func (s *nodeSend) oversize(idx []int, sub *RPC) {
	gs := s.q.gs
	for _, i := range idx {
		if k := s.units[i].item; s.e.Items[k].Wire == nil {
			s.out.Items[k].QueueResult = core.QueueResult{Fate: core.Discarded, Cause: core.CauseOversize}
		}
	}
	gs.doDropRPC(sub, s.q.peer, fmt.Sprintf("Dropping oversized RPC. Size: %d, limit: %d. Control size: %d, control limit: %d",
		proto.Size(&sub.RPC), gs.p.maxMessageSize, controlRPCSize(sub), gs.p.maxControlMessageSize))
}

// send is doSendRPC for the units idx: the mute, the class loss, then the push, one frame per slot
// where the hose counts frames. False when nothing was left to push, or a push was refused.
func (s *nodeSend) send(idx []int) bool {
	idx, ok := s.mute(idx)
	if !ok {
		return false
	}
	if idx, ok = s.lose(idx); !ok {
		return false
	}
	var pubs, rest []int
	for _, i := range idx {
		if s.units[i].kind == unitPublish {
			pubs = append(pubs, i)
		} else {
			rest = append(rest, i)
		}
	}
	if h := s.q.gs.p.hose; h != nil && h.cfg.FrameSlots && !s.urgent && len(pubs) > 1 {
		// One RPC per frame, the rest riding on the first (sendFrameByFrame).
		ok := true
		for j, i := range pubs {
			part := []int{i}
			if j == 0 {
				part = append(part, rest...)
			}
			ok = s.push(part) && ok
		}
		return ok
	}
	return s.push(idx)
}

// mute is the injected control mute (applyControlMute): no IDONTWANT goes to anyone. False when
// nothing else was left.
func (s *nodeSend) mute(idx []int) ([]int, bool) {
	gs := s.q.gs
	if !gs.controlMute {
		return idx, true
	}
	kept := idx[:0:0]
	n := 0
	for _, i := range idx {
		if s.units[i].kind == unitIDontWant {
			n++
			s.lost(i)
			continue
		}
		kept = append(kept, i)
	}
	if n == 0 {
		return idx, true
	}
	if gs.controlMuted != nil {
		gs.controlMuted.Add(int64(n))
	}
	return kept, len(kept) > 0
}

// lose is the injected class loss (applyClassLoss): each unit of the class dropped by its stateless
// draw. An ask lost on the pull's path was written, as far as the node can tell (Simulated). False
// when the loss took everything the part carried but its subscriptions.
func (s *nodeSend) lose(idx []int) ([]int, bool) {
	gs, p := s.q.gs, s.q.peer
	class := gs.lossClass
	if class == lossClassNone || (class == lossClassIWant && gs.v05PromiseAtWrite()) {
		return idx, true
	}
	var kind nodeUnitKind
	switch class {
	case lossClassData:
		kind = unitPublish
	case lossClassIHave:
		kind = unitIHave
	case lossClassIWant:
		kind = unitIWant
	case lossClassIDontWant:
		kind = unitIDontWant
	default:
		return idx, true
	}
	kept := idx[:0:0]
	var asks []core.AskItem
	hadControl := false
	for _, i := range idx {
		u := s.units[i]
		hadControl = hadControl || u.control()
		if u.kind != kind {
			kept = append(kept, i)
			continue
		}
		id := u.id
		if kind == unitPublish {
			id = gs.p.idGen.ID(&Message{Message: u.msg})
		}
		if !gs.lossDecide(id, p) {
			kept = append(kept, i)
			continue
		}
		s.lost(i)
		if it := s.e.Items[u.item]; it.Ask != nil && kind == unitIWant && gs.pullOn() {
			asks = append(asks, *it.Ask)
		}
	}
	dropped := len(idx) - len(kept)
	if dropped == 0 {
		return idx, true
	}
	if len(asks) > 0 {
		s.out.Simulated = append(s.out.Simulated, core.LocalWrite{At: time.Now(), Asks: asks})
	}
	if gs.lossDropped != nil {
		gs.lossDropped.Add(int64(dropped))
	}
	publish, control := false, false
	for _, i := range kept {
		switch u := s.units[i]; {
		case u.kind == unitPublish:
			publish = true
		case u.control():
			control = true
		}
	}
	if !publish && hadControl && !control {
		for _, i := range kept {
			s.lost(i)
		}
		return nil, false
	}
	return kept, true
}

// lost answers the item of unit i as taken by the injected loss, unless it is the router's own.
func (s *nodeSend) lost(i int) {
	if k := s.units[i].item; k < len(s.e.Items) && s.e.Items[k].Wire == nil {
		s.out.Items[k].QueueResult = core.QueueResult{Fate: core.Discarded, Cause: core.CauseLoss}
	}
}

// push puts the units idx as one fragment: the node's items as they are, the router's parts as one
// item of their own; the entry's items with no part ride on the first. The receipts go to the
// items; what a refusal took of the router's parts is dropped as the router drops it (doDropRPC).
func (s *nodeSend) push(idx []int) bool {
	gs, p := s.q.gs, s.q.peer
	f := core.Entry{Lane: s.e.Lane}
	var pos []int // the entry's item of each of f's items; -1 for the router's parts
	var wire []nodeUnit
	seen := map[int]bool{}
	for _, i := range idx {
		u := s.units[i]
		it := s.e.Items[u.item]
		if it.Wire != nil {
			wire = append(wire, u)
			continue
		}
		if !seen[u.item] {
			seen[u.item] = true
			f.Items = append(f.Items, it)
			pos = append(pos, u.item)
		}
	}
	if s.first {
		for _, k := range s.bare {
			f.Items = append(f.Items, s.e.Items[k])
			pos = append(pos, k)
		}
	}
	var wireRPC *RPC
	var wireItems []int
	if len(wire) > 0 {
		flags := &RPC{}
		owners := map[int]bool{}
		for _, u := range wire {
			if !owners[u.item] {
				owners[u.item] = true
				wireItems = append(wireItems, u.item)
				w := s.e.Items[u.item].Wire.(*RPC)
				flags.solicited = flags.solicited || w.solicited
				flags.own = flags.own || w.own
				flags.repair = flags.repair || w.repair
			}
		}
		wireRPC = unitsRPC(wire, flags)
		var marks core.ChunkMarks
		if len(wireRPC.Publish) > 0 {
			marks = core.MarkData
		}
		f.Items = append(f.Items, core.EntryItem{ID: s.e.Items[wireItems[0]].ID, Wire: wireRPC, Marks: marks})
		pos = append(pos, -1)
	}
	s.first = false
	got := s.put(f)
	var wireRec core.ItemReceipt
	for j, rec := range got.Items {
		if pos[j] < 0 {
			wireRec = rec
			continue
		}
		s.out.Items[pos[j]] = rec
	}
	for _, k := range wireItems {
		if s.out.Items[k].Fate == 0 || s.out.Items[k].Fate == core.Queued {
			s.out.Items[k].QueueResult = wireRec.QueueResult
			s.out.Items[k].Fragment = wireRec.Fragment
		}
	}
	all := unitsRPC(unitsOf(s.units, idx), s.flags(idx))
	if got.RPCOK {
		gs.tracer.SendRPC(all, p)
	} else {
		gs.doDropRPC(all, p, "queue full")
	}
	return got.RPCOK
}

// unitsOf is the units idx names.
func unitsOf(units []nodeUnit, idx []int) []nodeUnit {
	out := make([]nodeUnit, len(idx))
	for j, i := range idx {
		out[j] = units[i]
	}
	return out
}
