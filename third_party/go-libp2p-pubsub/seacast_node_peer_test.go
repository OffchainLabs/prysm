package pubsub

import (
	"context"
	"testing"
	"time"

	"github.com/libp2p/go-libp2p/core/host"
)

// TestSeacastNodeFailedStreamOpen: a peer that doesn't speak pubsub is connected when the router
// starts, so the router makes its queue, and the stream's open then fails. The queue goes, and the
// node keeps no link to the peer.
func TestSeacastNodeFailedStreamOpen(t *testing.T) {
	synctestTest(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		hosts := getDefaultHosts(t, 2)
		plain := hosts[1].ID() // no pubsub on it
		connect(t, hosts[0], hosts[1])
		topic := "seg/col/0"
		ps := getGossipsubsOptFn(ctx, hosts[:1], func(int, host.Host) []Option {
			T := &testObjectType{name: "col", params: TypeParams{RNode: 2}, topics: []string{topic}, store: NewMapCellStore(),
				topicOf: func(root string) (string, bool) { return topic, len(root) == haveRootLen }}
			return []Option{
				WithMessageIdFn(seacastTestID),
				WithHaveBitmaps(seacastTestIndex),
				WithPhaseForwarding(func(string) bool { return false }, 2),
				WithSeacast([]ObjectType{T}, nil),
			}
		})[0]
		time.Sleep(time.Second)
		var node, queued, linked bool
		done := make(chan struct{})
		ps.eval <- func() {
			b := ps.rt.(*GossipSubRouter).node
			node = b != nil
			_, queued = ps.peers[plain]
			if b != nil {
				_, linked = b.links[plain]
			}
			close(done)
		}
		<-done
		if !node || queued || linked {
			t.Fatalf("after the failed open: node on %v, router's queue %v, node's link %v; want the node, no queue, no link", node, queued, linked)
		}
	})
}
