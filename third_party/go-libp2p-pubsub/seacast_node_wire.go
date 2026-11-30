package pubsub

// The node's entries as the router's RPCs: what a batch carries, encoded as the path encodes it.

import (
	core "github.com/cskiraly/seacast-go"
	pb "github.com/libp2p/go-libp2p-pubsub/pb"
	"github.com/libp2p/go-libp2p/core/peer"
)

// nodeEncode is the RPC of items to p, in their order: each chunk as its message, the holdings in
// one IDONTWANT, the offers in an IHAVE per topic in the order first named, the asks in one IWANT,
// and the router's own parts (an item's Wire, an *RPC) merged in. A chunk's marks become the
// RPC's: an answer is solicited, our own chunk own, a rebuilt one repair. A chunk of an attaching
// type goes in the form its type gives for p, or not at all when the type puts the write off; an
// offer of a group the type holds is left out. nil when nothing is left to write. p's send loop.
func (gs *GossipSubRouter) nodeEncode(p peer.ID, items []core.EntryItem) *RPC {
	out := &RPC{}
	var holdings, wants []string
	var offers []*pb.ControlIHave
	offerAt := map[string]int{}
	var ctl *pb.ControlMessage
	control := func() *pb.ControlMessage {
		if ctl == nil {
			ctl = &pb.ControlMessage{}
		}
		return ctl
	}
	for _, it := range items {
		if w, ok := it.Wire.(*RPC); ok {
			out.Subscriptions = append(out.Subscriptions, w.Subscriptions...)
			out.Publish = append(out.Publish, w.Publish...)
			if w.Partial != nil { // an opaque part rides alone in its fragment (unitOpaque)
				out.Partial = w.Partial
			}
			if w.TestExtension != nil {
				out.TestExtension = w.TestExtension
			}
			if c := w.GetControl(); c != nil {
				x := control()
				x.Ihave = append(x.Ihave, c.Ihave...)
				x.Iwant = append(x.Iwant, c.Iwant...)
				x.Graft = append(x.Graft, c.Graft...)
				x.Prune = append(x.Prune, c.Prune...)
				x.Idontwant = append(x.Idontwant, c.Idontwant...)
				if c.Extensions != nil {
					x.Extensions = c.Extensions
				}
			}
			out.solicited = out.solicited || w.solicited
			out.own = out.own || w.own
			out.repair = out.repair || w.repair
			continue
		}
		if a := it.Ask; a != nil {
			if id, ok := gs.nodeAskID(a.Ask); ok {
				wants = append(wants, id)
			}
			continue
		}
		switch m := it.Msg.(type) {
		case core.Chunk:
			msg, ok := m.Ref.(*Message)
			if !ok || msg == nil {
				continue
			}
			wire := msg.Message
			if A, root := gs.nodeAttaching(m.Group); A != nil {
				if wire = A.SeacastWrite(root, m.Index, msg, p); wire == nil {
					continue // put off: the type gives the write back when it lets the group go
				}
			}
			out.Publish = append(out.Publish, wire)
			out.solicited = out.solicited || it.Marks&core.MarkSolicited != 0
			out.own = out.own || (it.Marks&core.MarkOwn != 0 && it.Marks&core.MarkSolicited == 0)
			out.repair = out.repair || it.Marks&core.MarkRepair != 0
		case core.Have:
			root, mapped := seacastRootOf(m.Group)
			if !mapped {
				continue
			}
			if m.Offer {
				if A, root := gs.nodeAttaching(m.Group); A != nil && !A.SeacastOfferable(root) {
					continue // a held group is not offered
				}
				topic, ok := gs.nodeTopicOf(m.Group)
				id, encoded := seacastHaveID(m)
				if !ok || !encoded {
					continue
				}
				k, seen := offerAt[topic]
				if !seen {
					t := topic
					k = len(offers)
					offerAt[topic] = k
					offers = append(offers, &pb.ControlIHave{TopicID: &t})
				}
				offers[k].MessageIDs = append(offers[k].MessageIDs, id)
				continue
			}
			if id, ok := gs.nodeHoldingID(root, m); ok {
				holdings = append(holdings, id)
			}
		}
	}
	if len(holdings) > 0 {
		control().Idontwant = append(control().Idontwant, &pb.ControlIDontWant{MessageIDs: holdings})
	}
	if len(offers) > 0 {
		control().Ihave = append(control().Ihave, offers...)
	}
	if len(wants) > 0 {
		control().Iwant = append(control().Iwant, &pb.ControlIWant{MessageIDs: wants})
	}
	out.Control = ctl
	if len(out.Publish) == 0 && len(out.Subscriptions) == 0 && ctl == nil && out.Partial == nil && out.TestExtension == nil {
		return nil
	}
	return out
}

// nodeTopicOf is the topic g's chunks and offers travel on: the one g's type answers for its root.
func (gs *GossipSubRouter) nodeTopicOf(g core.GroupID) (string, bool) {
	root, ok := seacastRootOf(g)
	if !ok {
		return "", false
	}
	if T := gs.nodeObjectType(g.Type()); T != nil {
		return T.TopicOf(root)
	}
	return "", false
}

// nodeHoldingID is the holding h of root as the path writes it: version 4 with the node's claims,
// or, under the claim fault, every index claimed (seacastEncodeHave).
func (gs *GossipSubRouter) nodeHoldingID(root string, h core.Have) (string, bool) {
	if sc := gs.seacast; sc != nil && sc.fault == seacastFaultClaim {
		if T := gs.seacastRootType(root); T != nil && T.Threshold(root) < T.IndexCount(root) {
			if want := gs.seacastInterestOfPeer(gs.p.host.ID(), root); want != nil && want.Count() > 0 {
				full := fullHaveBits(uint32(T.IndexCount(root))) // lint:ignore uintcast -- an index count.
				return encodeHaveV2(root, full, true, true), true
			}
		}
	}
	return seacastHaveID(h)
}

// nodeAskID is an ask's id on the wire: a stock message's own id; a chunk by the id the node
// asks it by; a probe as version 4 with its flag; otherwise by index as version 1 (encodeWant),
// whose answer the asker's offer promise waits for.
func (gs *GossipSubRouter) nodeAskID(a core.WireAsk) (string, bool) {
	if a.Stock || !a.ByIndex {
		return a.WireID, a.WireID != ""
	}
	root, mapped := seacastRootOf(a.Cell.Group)
	if !mapped {
		return "", false
	}
	if a.Flags.Probe {
		return encodeWantV2Probe(root, a.Cell.Index), true
	}
	return encodeWant(root, a.Cell.Index), true
}
