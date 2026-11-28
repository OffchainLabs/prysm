package pubsub

import (
	"github.com/libp2p/go-libp2p/core/peer"
)

// seacastSourcePool is source_pool (seacast.md §4.7): the relation peers, on v0.3's wire the topic's mesh,
// or, with none, the topic's links (gossipsub's fanout's candidates). Router goroutine.
func (gs *GossipSubRouter) seacastSourcePool(topic string) []peer.ID {
	var pool []peer.ID
	for p := range gs.mesh[topic] {
		pool = append(pool, p)
	}
	if len(pool) == 0 {
		for p := range gs.p.topics[topic] {
			pool = append(pool, p)
		}
	}
	return pool
}
