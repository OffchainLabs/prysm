package pubsub

import (
	"context"
	"testing"

	core "github.com/cskiraly/seacast-go"
	"github.com/libp2p/go-libp2p/core/host"
)

// seacastNodeRouters are routers on hosts with the SEACAST node, one path topic, seg/col/0.
func seacastNodeRouters(ctx context.Context, hosts []host.Host) []*PubSub {
	topic := "seg/col/0"
	return getGossipsubsOptFn(ctx, hosts, func(int, host.Host) []Option {
		T := &testObjectType{name: "col", params: TypeParams{RNode: 2}, topics: []string{topic}, store: NewMapCellStore(),
			topicOf: func(root string) (string, bool) { return topic, len(root) == haveRootLen }}
		return []Option{
			WithMessageIdFn(seacastTestID),
			WithHaveBitmaps(seacastTestIndex),
			WithPhaseForwarding(func(string) bool { return false }, 2),
			WithSeacast([]ObjectType{T}, nil),
		}
	})
}

// TestSeacastNodeConfigRules: the node's config takes the router's own rules where the core's
// default differs: a dropped group's queued holdings leave the queues with it.
func TestSeacastNodeConfigRules(t *testing.T) {
	synctestTest(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		ps := seacastNodeRouters(ctx, getDefaultHosts(t, 1))[0]
		var cfg core.Config
		var err error
		joinPushRun(ps, func(gs *GossipSubRouter) { cfg, err = gs.node.config(gs.nodePayloadType()) })
		if err != nil {
			t.Fatal(err)
		}
		if !cfg.DiscardHoldings {
			t.Errorf("DiscardHoldings %v, want true", cfg.DiscardHoldings)
		}
	})
}
