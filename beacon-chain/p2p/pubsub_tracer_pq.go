package p2p

import (
	"strings"

	"github.com/OffchainLabs/prysm/v7/config/params"
	pqtel "github.com/OffchainLabs/prysm/v7/monitoring/telemetry/pq"
	pubsub "github.com/libp2p/go-libp2p-pubsub"
)

func isPQAggregateTopic(topic string) bool {
	if !strings.Contains(topic, GossipAggregateAndProofMessage) {
		return false
	}
	digest, err := ExtractGossipDigest(topic)
	if err != nil {
		return false
	}
	_, epoch, err := params.ForkDataFromDigest(digest)
	return err == nil && epoch >= params.BeaconConfig().PQForkEpoch
}

func tracePQAggregateTraffic(rpc *pubsub.RPC, observe func(topic string, payload int)) {
	if !pqtel.Enabled() {
		return
	}
	for _, msg := range rpc.Publish {
		if topic := msg.GetTopic(); isPQAggregateTopic(topic) {
			observe(topic, len(msg.Data))
		}
	}
}
