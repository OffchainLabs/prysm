package pubsub

// The accepted-chunk path's hooks (seacast.md §4.2): on the path's topics a chunk's effects wait
// for its verdict, and the node (seacast_node_*.go) keeps that state. Here, for an owned topic:
//
//   - Preprocess only counts the path's messages and does nothing else with them.
//   - Admission, before the seen check and again once validation finishes, is the node's: a chunk
//     of a group whose gate is closed is kept, per peer and bounded, and enters nothing.
//   - The validation's verdict goes to the node.
//   - A seen id's later copy the node does not take is acknowledged only for an id the path
//     accepted.
//   - The application's words go to the node: SeacastHeaderValidated opens the groups' gates,
//     SeacastExpire ends their active lifetime, and SeacastPending counts the copies kept.
//
// The path's limits (WithSeacastLimits) are set here too.

import (
	"fmt"

	core "github.com/cskiraly/seacast-go"

	pb "github.com/libp2p/go-libp2p-pubsub/pb"
	"github.com/libp2p/go-libp2p/core/peer"
)

// SeacastLimits bounds the path's state (X6: limits before state): the core's Limits.
type SeacastLimits = core.Limits

// DefaultSeacastLimits is the toy's (core.DefaultLimits).
var DefaultSeacastLimits = core.DefaultLimits

// WithSeacastLimits sets the path's limits (after WithSeacast): the harness's cells set the live
// window from their configuration.
func WithSeacastLimits(limits SeacastLimits) Option {
	return func(ps *PubSub) error {
		gs, ok := ps.rt.(*GossipSubRouter)
		if !ok || gs.seacast == nil {
			return fmt.Errorf("seacast limits need WithSeacast before them")
		}
		if limits.PendingPerPeer <= 0 || limits.LiveWindow == 0 {
			return fmt.Errorf("seacast limits: pending per peer %d and live window %d must be positive", limits.PendingPerPeer, limits.LiveWindow)
		}
		gs.seacast.limits = limits
		return nil
	}
}

// seacastPreprocess is the path's part of Preprocess for one message: true when the message is
// the path's and Preprocess is to do nothing else with it (its effects wait for the verdict).
func (gs *GossipSubRouter) seacastPreprocess(from peer.ID, msg *Message) bool {
	if gs.seacastType(msg.GetTopic()) == nil {
		return false
	}
	if msg.Local || from == gs.p.host.ID() {
		gs.seacast.ctr.Own.Add(1) // the node's own publication passing Preprocess (§4.7), not an arrival
	} else {
		gs.seacast.ctr.Arrived.Add(1)
	}
	return true
}

// seacastAdmit is the path's gate at admission (handleIncomingRPC, before the seen check and
// validation; and again once validation finishes, validated): false keeps the message out, in the
// deferred store while its group's header is not validated (core.Pending.Defer), or dropped as a
// second copy of a kept id or over the per-peer bound, its sender tied either way. Off the path's
// topics, true.
func (gs *GossipSubRouter) seacastAdmit(msg *Message, validated bool) bool {
	if gs.node == nil {
		return true
	}
	return gs.node.admit(msg, validated)
}

// seacastVerdict is the validation's hook: the verdict of a message on the path's topics.
// Router goroutine (through eval); a REJECT marks the id so its copies are never acknowledged.
func (gs *GossipSubRouter) seacastVerdict(src peer.ID, msg *Message, result ValidationResult) {
	if gs.node == nil || gs.seacastType(msg.GetTopic()) == nil {
		return
	}
	gs.node.validated(msg, result)
}

// seacastAckDuplicate acknowledges a later copy of a seen id ([c14]: duplicates are acknowledged
// too, draft §4.2 and §4.10): off the path the hose's acknowledgement as today; on the path, for an
// id the path accepted (seacastAckAllowed), the hose's stamped acknowledgement where the hose runs
// and the plain v4 holding otherwise, as the first acceptance sends it, so the
// sender always hears it. DupAcked counts at the send. processLoop goroutine, from shouldPush.
func (gs *GossipSubRouter) seacastAckDuplicate(mid string, from peer.ID) {
	if !gs.seacastAckAllowed(mid) {
		return
	}
	onPath := false
	if gs.seacast != nil && gs.have != nil {
		if root, _, ok := gs.have.index(mid); ok && len(root) == haveRootLen && gs.seacastRootType(root) != nil {
			onPath = true
		}
	}
	if !onPath || gs.hoseAck {
		if gs.hoseAckDuplicate(mid, from) && onPath {
			gs.seacast.ctr.DupAcked.Add(1)
		}
		return
	}
	if from == gs.p.host.ID() || !gs.feature(GossipSubFeatureIdontwant, gs.peers[from]) {
		return
	}
	ids := gs.haveIDontWantIDs([]string{mid})
	if len(ids) == 0 {
		return
	}
	gs.sendRPC(from, rpcWithControl(nil, nil, nil, nil, nil, []*pb.ControlIDontWant{{MessageIDs: ids}}), true)
	gs.seacast.ctr.DupAcked.Add(1)
}

// seacastAckAllowed says whether a seen id's later copy may be acknowledged: off the path always;
// on the path only for an id the path accepted, never for a pending or rejected one.
func (gs *GossipSubRouter) seacastAckAllowed(mid string) bool {
	sc := gs.seacast
	if sc == nil {
		return true
	}
	if gs.have != nil {
		if root, index, ok := gs.have.index(mid); ok && len(root) == haveRootLen {
			if gs.seacastRootType(root) != nil {
				if m := gs.have.mine[seacastGID(root)]; m == nil || !m.Bits.Has(index) {
					sc.ctr.DupUnacked.Add(1)
					return false
				}
			}
		}
	}
	return true
}

// seacastExpire ends the given groups' active lifetime (the application's word), in the node
// (Expire): each leaves a tombstone, and its kept copies, ties and pull state go.
func (gs *GossipSubRouter) seacastExpire(roots []string) {
	if gs.node == nil {
		return
	}
	gs.node.expire(roots)
}

// SeacastHeaderValidated tells the path that the application validated the header of the groups
// named: drop_beyond, then the gate's opening for each (on_header_validated): its kept copies are
// validated now, its ties release and its ledger is retried. Any goroutine.
func (p *PubSub) SeacastHeaderValidated(roots []string) {
	gs, ok := p.rt.(*GossipSubRouter)
	if !ok || gs.node == nil {
		return
	}
	select {
	case p.eval <- func() {
		gs.node.groupsKnown(roots) // the count known: drop_beyond, then the gate's opening
	}:
	case <-p.ctx.Done():
	}
}

// SeacastExpire tells the path that the groups named expired: their pending copies are dropped.
func (p *PubSub) SeacastExpire(roots []string) {
	gs, ok := p.rt.(*GossipSubRouter)
	if !ok || gs.seacast == nil {
		return
	}
	select {
	case p.eval <- func() { gs.seacastExpire(roots) }:
	case <-p.ctx.Done():
	}
}

// SeacastPending is the pending copies held, those the node keeps until their group's gate opens,
// for the harness's lines and the fixtures.
func (p *PubSub) SeacastPending() int {
	gs, ok := p.rt.(*GossipSubRouter)
	if !ok || gs.node == nil {
		return 0
	}
	done := make(chan int, 1)
	select {
	case p.eval <- func() { done <- len(gs.node.kept) }:
	case <-p.ctx.Done():
		return 0
	}
	select {
	case n := <-done:
		return n
	case <-p.ctx.Done():
		return 0
	}
}
