package pubsub

// Gossipsub's two IHAVE limits as written (seacast.md §4.3 and §4.8, seacast-lite.md §4.4 v0.7).
// With the path installed, MaxIHaveMessages counts the offer-bearing RPCs from a peer within a
// heartbeat and MaxIHaveLength the asks made of it in reply to its offers, in the core's counts
// (core.IHaveLimits), which a connection's close drops. Each candidate an offer makes, in a drawn
// order, is held back to the next heartbeat while the peer is over either limit, and is otherwise
// asked if the request policies allow it; only the asks made count. The heartbeat
// starts the limits again and then retries what they held back, a chunk's in the order held
// (core.HeartbeatLimits). The retry's and the last resort's asks don't count. The limits delay asks
// and lose no offer.

import (
	"sort"

	core "github.com/cskiraly/seacast-go"
	pb "github.com/libp2p/go-libp2p-pubsub/pb"
	"github.com/libp2p/go-libp2p/core/peer"
)

// seacastHoldBack keeps the asks a limit held back: a chunk's in the pull's held_back, and any other
// id's with the peer that offered it (empty for a re-drive without one). Router goroutine.
func (gs *GossipSubRouter) seacastHoldBack(mids []string, p peer.ID) {
	sc := gs.seacast
	if sc == nil || len(mids) == 0 {
		return
	}
	for _, mid := range mids {
		if _, g, i, ok := gs.pullChunk(mid); ok {
			if !gs.pull.held.Holds(g, i) {
				gs.pull.held.Hold(g, i)
				sc.ctr.HeldBack.Add(1)
			}
			continue
		}
		if sc.heldBack == nil {
			sc.heldBack = map[string]map[peer.ID]struct{}{}
		}
		peers, held := sc.heldBack[mid]
		if !held {
			peers = map[peer.ID]struct{}{}
			sc.heldBack[mid] = peers
			sc.ctr.HeldBack.Add(1)
		}
		if p != "" {
			peers[p] = struct{}{}
		}
	}
}

// seacastHeartbeatLimits is on_heartbeat's first lines (seacast-lite.md §6.4): the IHAVE limits start
// again, and the retry runs for what they held back, a chunk's in the order held, then any other id's.
// Router goroutine, from clearIHaveCounters.
func (gs *GossipSubRouter) seacastHeartbeatLimits() {
	sc := gs.seacast
	if sc == nil || gs.node == nil {
		return
	}
	gs.node.beat(core.BeatLimits) // the node's limits, its held-back chunks, its stale waits
	// The pull's held-back chunks (seacastHoldBack: an id of a chunk's shape offered on a topic not the
	// path's) are retried in the order held, and clear. The node keeps the limits, so the ones passed
	// here are a throwaway.
	core.HeartbeatLimits(&core.IHaveLimits[peer.ID]{}, &gs.pull.held, func(g core.GroupID, i uint32) {
		sc.ctr.HeldBackRetried.Add(1)
		gs.pullRetry(g, i) // the retry's own checks: held, expiry (seacast_pull.go)
	})
	held := sc.heldBack
	sc.heldBack = nil
	for mid, peers := range held {
		if gs.haveSeen(mid) {
			continue
		}
		if gs.expiredID(mid) {
			// The retry's own check, made here as well, since the ask below doesn't make it: the
			// group passed its lifetime.
			continue
		}
		sc.ctr.HeldBackRetried.Add(1)
		if _, sent := gs.retryOfferedPull(mid); !sent && len(peers) > 0 {
			// The offer table, bounded per peer, kept no entry for it (offers can run past the
			// bound): one of the announcers kept here is asked, under the retry's checks.
			gs.seacastAskAnnouncer(mid, peers)
		}
	}
}

// seacastAskAnnouncer asks one of the announcers kept for mid, under the retry's checks (connected,
// not parked for the group, no ask of the chunk outstanding to it, the pull discipline's window).
// The announcers are ranked per chunk (phaseRank, as the pushes are), so a group's asks spread over
// its announcers instead of piling on one. The ask is a retry's, not counted against the IHAVE
// limits. Router goroutine, from seacastHeartbeatLimits.
func (gs *GossipSubRouter) seacastAskAnnouncer(mid string, peers map[peer.ID]struct{}) {
	cands := make([]peer.ID, 0, len(peers))
	for p := range peers {
		if _, connected := gs.peers[p]; !connected {
			continue
		}
		if gs.peerParkedFor(p, mid) || gs.seacastAskOutstanding(p, mid) {
			continue
		}
		cands = append(cands, p)
	}
	if len(cands) == 0 {
		return
	}
	sort.Slice(cands, func(i, j int) bool {
		ri, rj := phaseRank(mid, cands[i]), phaseRank(mid, cands[j])
		if ri != rj {
			return ri > rj
		}
		return cands[i] < cands[j]
	})
	pick := cands[0]
	if !gs.iwantAllowed(mid, pick) {
		return
	}
	gs.gossipTracer.AddPromise(pick, []string{mid})
	gs.noteIWantSent(pick, []string{mid})
	gs.sendRPC(pick, rpcWithControl(nil, nil, []*pb.ControlIWant{{MessageIDs: []string{mid}}}, nil, nil, nil), false)
}
