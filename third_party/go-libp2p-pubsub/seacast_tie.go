package pubsub

import (
	"github.com/libp2p/go-libp2p/core/peer"
)

// seacastPeerGone drops a connection's queued asks' records and its admission registrations
// (per-connection state goes with the connection, v0.3 §8.1). Router goroutine, from RemovePeer.
func (gs *GossipSubRouter) seacastPeerGone(p peer.ID) {
	sc := gs.seacast
	if sc == nil {
		return
	}
	for mid, peers := range sc.askQueued {
		delete(peers, p)
		if len(peers) == 0 {
			delete(sc.askQueued, mid)
			gs.pullAskFormGone(mid)
		}
	}
	for root, g := range sc.asked {
		for index, peers := range g {
			delete(peers, p)
			if len(peers) == 0 {
				delete(g, index)
			}
		}
		if len(g) == 0 {
			delete(sc.asked, root)
		}
	}
}
