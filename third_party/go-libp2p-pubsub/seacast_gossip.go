package pubsub

// Typed gossip (seacast.md §4.8 on_heartbeat and send_gossip, §4.4's announce under
// ANNOUNCE_EXTRA). The draft selects the gossip peers once per
// heartbeat and announces to each the eligible groups of the types whose ANNOUNCE_EXTRA is SAMPLE,
// the payload's (§6.1) and, in this fork, every type's. The stock heartbeat gossips per topic, one paced job per selected peer and topic,
// which over the path's many topics (128 columns) would exhaust the pace budget and expire the
// later jobs; here the path's topics leave the per-topic loops and get one job per selected
// peer carrying every SAMPLE topic's ids the peer is joined to, released as several IHAVE
// entries in one RPC and filtered per topic at release (pacedgossip.go). The peers are the joined
// peers of the path's SAMPLE topics outside that topic's mesh (the mesh was pushed), direct peers
// and peers below the gossip threshold left out, max(D_lazy, GOSSIP_FACTOR × eligible) of them.

import (
	core "github.com/cskiraly/seacast-go"
)

// seacastEmitGossip is the heartbeat's gossip over the path's topics, once: the SAMPLE types'
// eligible ids per topic, the peers selected once over those topics, and one typed job per
// selected peer. Router goroutine, from the heartbeat after the per-topic loops.
func (gs *GossipSubRouter) seacastEmitGossip(topics []string) {
	if gs.node == nil {
		return
	}
	// The node's gossip; paced, its jobs follow the stock topics' at each tick (releaseGossip).
	gs.node.beat(core.BeatGossip)
	if gs.paced != nil {
		gs.startPacer()
	}
}
