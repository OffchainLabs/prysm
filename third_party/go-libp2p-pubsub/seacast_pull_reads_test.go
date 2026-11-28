package pubsub

import (
	"github.com/libp2p/go-libp2p/core/peer"
)

// The tests' reads of a chunk's pull state, which is in the core's tables (seacast_pull.go), by the id a
// test names the chunk by: its own id or an ask by index. Each is false for an id the core does not pull.
// Router goroutine.

// pullOffered says whether p's offer of mid's chunk is kept.
func (gs *GossipSubRouter) pullOffered(p peer.ID, mid string) bool {
	_, g, i, ok := gs.pullChunk(mid)
	return ok && gs.pull.offers.Offered(p, g, i)
}

// pullPromised says whether p's promise of mid's chunk is open.
func (gs *GossipSubRouter) pullPromised(p peer.ID, mid string) bool {
	_, g, i, ok := gs.pullChunk(mid)
	return ok && gs.pull.promises.Promised(p, g, i)
}
