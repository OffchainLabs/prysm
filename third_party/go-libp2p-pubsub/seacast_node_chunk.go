package pubsub

// A chunk's way through the router's pipeline under the node (the core's host pipeline): Admit
// before the seen check, Duplicate at it, Validated at each verdict, PreDeliver at the second
// admission, Delivered when the router publishes it; the node's own chunks through Publish.

import (
	"cmp"
	"iter"
	"slices"
	"time"

	core "github.com/cskiraly/seacast-go"
	"github.com/libp2p/go-libp2p/core/peer"
)

// nodeAttempt is a chunk's arrival as the node stamped it (Admit), kept with its message.
type nodeAttempt struct {
	a core.Attempt[peer.ID]
	c core.Chunk
}

// onPath says whether m travels on the path's topics.
func (b *nodeBinding) onPath(m *Message) bool { return b.gs.seacastType(m.GetTopic()) != nil }

// admit is the router's admission of m under the node (admitMsg): before the seen check, the
// type's admission where it has one (SeacastAdmitting), then Admit; once validated, PreDeliver. A
// message off the path, our own, or not a chunk passes.
func (b *nodeBinding) admit(m *Message, validated bool) bool {
	gs := b.gs
	if !b.onPath(m) || m.Local || m.ReceivedFrom == gs.p.host.ID() {
		return true
	}
	c, ok := gs.nodeChunkOf(m)
	if !ok {
		return true
	}
	if !validated {
		gs.nodeTold(c.Group, m.ReceivedFrom) // every copy, before the seen check
		if !gs.nodeAdmits(c.Group, m) {
			return false // the copy's id stays unseen
		}
	}
	now := time.Now()
	if validated {
		if m.node == nil {
			return true
		}
		ok := b.n.PreDeliver(now, m.node.a, c)
		b.after()
		return ok
	}
	var end core.End // a sender with no link: the node drops its copy
	if l, up := b.links[m.ReceivedFrom]; up {
		end = l.End()
	}
	adm, a := b.n.Admit(now, end, c, gs.p.idGen.ID(m))
	b.after()
	switch adm {
	case core.AdmitContinue:
		m.node = &nodeAttempt{a: a, c: c}
		return true
	case core.AdmitKept:
		m.node = &nodeAttempt{a: a, c: c}
		b.kept[a.ID] = m
	}
	return false
}

// resume is a gate's opening: the copies the node kept go back into the receive path after their
// admission (the seen check, Preprocess and validation), in the order they came, and the opening
// finishes. Router goroutine.
func (b *nodeBinding) resume(work core.GateWork[peer.ID]) {
	gs := b.gs
	for _, k := range work.Copies {
		m := b.kept[k.Attempt.ID]
		delete(b.kept, k.Attempt.ID)
		if m == nil {
			continue
		}
		m.node = &nodeAttempt{a: k.Attempt, c: k.Chunk}
		if gs.p.shouldPush(m) {
			gs.Preprocess(k.Attempt.Peer, []*Message{m})
			gs.p.pushMsg(m)
		}
	}
	b.n.FinishGate(time.Now(), work.Token)
	b.after()
}

// duplicate is the router's seen decision on a later copy m of a path chunk: the node's word
// (Duplicate). False for a message the node doesn't take, which the router acknowledges itself.
func (b *nodeBinding) duplicate(m *Message) bool {
	if m.node == nil || !b.onPath(m) {
		return false
	}
	b.n.Duplicate(time.Now(), m.node.a, m.node.c)
	b.after()
	return true
}

// validated is a verdict of the router's validation on a path chunk. A throttled copy's id is
// forgotten by the seen cache, so that a later copy is validated (the core's Validated).
func (b *nodeBinding) validated(m *Message, result ValidationResult) {
	if m.node == nil {
		return
	}
	var v core.ObservedVerdict
	switch result {
	case ValidationAccept:
		v = core.ObservedAccept
	case ValidationReject:
		v = core.ObservedReject
	case ValidationIgnore:
		v = core.ObservedIgnore
	case validationThrottled:
		v = core.ObservedThrottled
		if f, ok := b.gs.p.seenMessages.(interface{ Delete(string) }); ok {
			f.Delete(m.node.a.ID)
		}
	default:
		return
	}
	b.n.Validated(time.Now(), m.node.a, m.node.c, v)
	b.after()
}

// delivered is the router's Publish of a path chunk: into the message cache, then our own
// publication through the node's source, or a received copy through Delivered, which fills and
// forwards it. It says whether the message was the node's.
func (b *nodeBinding) delivered(m *Message) bool {
	gs := b.gs
	if !b.onPath(m) {
		return false
	}
	c, ok := gs.nodeChunkOf(m)
	if !ok {
		return false // a message of the path's topics that is no chunk: the router's own forward
	}
	id := gs.p.idGen.ID(m)
	gs.mcache.Put(m)
	b.ctr.Accepted.Add(1) // the fill at ACCEPT, our own publication's too
	if ownPublication(m, gs.p.host.ID()) {
		b.publish([]*Message{m}, nil)
		return true
	}
	if m.node == nil {
		return true // no attempt: the node's admission was not asked
	}
	b.noteID(c.Group, c.Index, id)
	b.ctr.Forwarded.Add(1)
	b.fwdID = id
	b.n.Delivered(time.Now(), m.node.a, c)
	b.fwdID = ""
	b.after()
	return true
}

// publish is the node's source over our own chunks msgs, of one group, by index, in the scheduler's
// order when one is given. It says how many peers the writer admitted an entry for. The node takes a
// group's chunks from index 0 on, one per index: any other set (one chunk past index 0, published
// alone, say) is refused, and only stored.
func (b *nodeBinding) publish(msgs []*Message, s RPCScheduler) int {
	gs := b.gs
	in := core.PublishInput{}
	for _, m := range msgs {
		c, ok := gs.nodeChunkOf(m)
		if !ok {
			continue
		}
		gs.mcache.Put(m)
		b.noteID(c.Group, c.Index, gs.p.idGen.ID(m))
		in.Shards = append(in.Shards, c)
	}
	if len(in.Shards) == 0 {
		return 0
	}
	slices.SortStableFunc(in.Shards, func(x, y core.Chunk) int { return cmp.Compare(x.Index, y.Index) })
	if s != nil {
		in.Scheduler = &nodeBatchScheduler{b: b, s: s, entries: map[*RPC]core.Entry{}}
	}
	r := b.n.Publish(time.Now(), in)
	b.after()
	if r.Refused {
		gs.logger.Warn("SEACAST: own chunks not a group's from index 0 on: stored, not published",
			"chunks", len(in.Shards), "first", in.Shards[0].Index)
		return 0
	}
	b.ctr.Forwarded.Add(int64(len(in.Shards))) // one per message dispatched, our own as well
	return r.PeersAdmitted
}

// nodeBatchScheduler is the router's RPC scheduler as the node's: each entry goes in as an RPC of
// its chunks, under the chunk's id, and comes out in the scheduler's order.
type nodeBatchScheduler struct {
	b       *nodeBinding
	s       RPCScheduler
	entries map[*RPC]core.Entry
}

func (s *nodeBatchScheduler) Add(end core.End, id string, e core.Entry) {
	p, ok := s.b.peers[end]
	if !ok {
		return
	}
	rpc := &RPC{}
	for _, it := range e.Items {
		if c, ok := it.Msg.(core.Chunk); ok {
			if m, ok := c.Ref.(*Message); ok {
				rpc.Publish = append(rpc.Publish, m.Message)
			}
		}
	}
	s.entries[rpc] = e
	s.s.AddRPC(p, id, rpc)
}

func (s *nodeBatchScheduler) All() iter.Seq2[core.End, core.Entry] {
	return func(yield func(core.End, core.Entry) bool) {
		for p, rpc := range s.s.All() {
			e, ok := s.entries[rpc]
			l, up := s.b.links[p]
			if !ok || !up {
				continue
			}
			if !yield(l.End(), e) {
				return
			}
		}
	}
}

// publishBatch is PublishBatch's path part under the node: each group's chunks through the node's
// source, the scheduler's order kept where the batch is all one group's. It returns the messages
// off the path, for the router's own publish, and how many peers the node admitted an entry for,
// summed over the groups.
func (b *nodeBinding) publishBatch(messages []*Message, s RPCScheduler) (rest []*Message, admitted int) {
	var groups []core.GroupID
	byGroup := map[core.GroupID][]*Message{}
	for _, m := range messages {
		if !b.onPath(m) {
			rest = append(rest, m)
			continue
		}
		c, ok := b.gs.nodeChunkOf(m)
		if !ok {
			rest = append(rest, m)
			continue
		}
		if _, seen := byGroup[c.Group]; !seen {
			groups = append(groups, c.Group)
		}
		byGroup[c.Group] = append(byGroup[c.Group], m)
	}
	if len(groups) == 1 && len(rest) == 0 {
		return nil, b.publish(byGroup[groups[0]], s)
	}
	for _, g := range groups {
		admitted += b.publish(byGroup[g], nil)
	}
	return rest, admitted
}
