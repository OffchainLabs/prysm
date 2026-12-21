package sync

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/OffchainLabs/prysm/v7/container/slice"
	"github.com/sirupsen/logrus"
)

const (
	subscribedAction   = "Subscribed to"     // Log message prefix for new subscriptions.
	unsubscribedAction = "Unsubscribed from" // Log message prefix for removed subscriptions.

	unsubscribedAllSubnetsMessage = "Unsubscribed from all subnet topics" // Log message when a subnet family has no subnet left.
)

type (
	// parsedTopic is a gossip topic split into the parts used for aggregated logging.
	parsedTopic struct {
		digest   string // Hex encoded fork digest, without the 0x prefix.
		name     string // Topic name, without the subnet index for subnet topics.
		subnet   uint64 // Subnet index, only meaningful when isSubnet is true.
		isSubnet bool   // Whether the topic is a subnet topic (name ending with `_<index>`).
	}

	// digestTopics holds the topics of a single fork digest, grouped for logging.
	digestTopics struct {
		globals []string            // Names of the global (non-subnet) topics.
		subnets map[string][]uint64 // Subnet indices, keyed by subnet topic name.
	}
)

// parseGossipTopic splits a full gossip topic such as `/eth2/c6ecb76c/data_column_sidecar_29/ssz_snappy`
// into its digest, name and optional subnet index.
func parseGossipTopic(topic string) (parsedTopic, bool) {
	parts := strings.Split(topic, "/")
	if len(parts) < 4 || parts[0] != "" || parts[2] == "" || parts[3] == "" {
		return parsedTopic{}, false
	}

	parsed := parsedTopic{digest: parts[2], name: parts[3]}

	underscore := strings.LastIndex(parsed.name, "_")
	if underscore <= 0 || underscore == len(parsed.name)-1 {
		return parsed, true
	}

	subnet, err := strconv.ParseUint(parsed.name[underscore+1:], 10, 64)
	if err != nil {
		return parsed, true
	}

	parsed.name = parsed.name[:underscore]
	parsed.subnet = subnet
	parsed.isSubnet = true
	return parsed, true
}

// formatSubnets returns the sorted subnet indices, with consecutive indices collapsed into ranges.
// For example, [5, 0, 1, 2, 8] becomes "0-2,5,8".
func formatSubnets(subnets []uint64) string {
	sorted := slices.Clone(subnets)
	slices.Sort(sorted)

	return slice.PrettySlice(sorted)
}

// groupTopicsByDigest groups full gossip topics by fork digest, then by global topic or subnet family.
// Topics that cannot be parsed are returned as is.
func groupTopicsByDigest(topics []string) (map[string]*digestTopics, []string) {
	groups := make(map[string]*digestTopics)
	unparsed := make([]string, 0)

	for _, topic := range topics {
		parsed, ok := parseGossipTopic(topic)
		if !ok {
			unparsed = append(unparsed, topic)
			continue
		}

		group, ok := groups[parsed.digest]
		if !ok {
			group = &digestTopics{subnets: make(map[string][]uint64)}
			groups[parsed.digest] = group
		}

		if parsed.isSubnet {
			group.subnets[parsed.name] = append(group.subnets[parsed.name], parsed.subnet)
			continue
		}

		group.globals = append(group.globals, parsed.name)
	}

	return groups, unparsed
}

// logTopicChanges logs the given full gossip topics in an aggregated way: one line for the global
// topics and one line per subnet family, for each fork digest. The action is the message prefix,
// either subscribedAction or unsubscribedAction.
func logTopicChanges(action string, topics []string) {
	if len(topics) == 0 {
		return
	}

	groups, unparsed := groupTopicsByDigest(topics)

	digests := make([]string, 0, len(groups))
	for digest := range groups {
		digests = append(digests, digest)
	}
	slices.Sort(digests)

	for _, digest := range digests {
		group := groups[digest]

		if len(group.globals) > 0 {
			slices.Sort(group.globals)
			log.WithFields(logrus.Fields{
				"digest": digest,
				"topics": strings.Join(group.globals, ","),
			}).Info(action + " topics")
		}

		names := make([]string, 0, len(group.subnets))
		for name := range group.subnets {
			names = append(names, name)
		}
		slices.Sort(names)

		for _, name := range names {
			subnets := group.subnets[name]
			fields := logrus.Fields{
				"digest": digest,
				"topic":  name,
			}

			// Use the same shape as logSubnetChanges. The given topics are the whole
			// change for the family: all of them were added, or all of them were removed.
			if action == unsubscribedAction {
				fields["removed"] = formatSubnets(subnets)
				log.WithFields(fields).Info(unsubscribedAllSubnetsMessage)
				continue
			}

			fields["added"] = formatSubnets(subnets)
			fields["current"] = formatSubnets(subnets)
			log.WithFields(fields).Info(action + " subnet topics")
		}
	}

	for _, topic := range unparsed {
		log.WithField("topic", topic).Info(action + " topic")
	}
}

// logSubnetChanges logs, in a single line, the subnets of a subnet family that were joined and left
// during one subscription pass. The current subnets are the ones held after the pass.
func logSubnetChanges(p subscribeParameters, added, removed, current []uint64) {
	if len(added) == 0 && len(removed) == 0 {
		return
	}

	digest := fmt.Sprintf("%x", p.nse.ForkDigest)
	name := strings.TrimSuffix(p.topicFormat, "_%d")
	if parsed, ok := parseGossipTopic(fmt.Sprintf(name, p.nse.ForkDigest)); ok {
		name = parsed.name
	}

	switch {
	case len(removed) == 0:
		log.WithFields(logrus.Fields{
			"digest":  digest,
			"topic":   name,
			"added":   formatSubnets(added),
			"current": formatSubnets(current),
		}).Info(subscribedAction + " subnet topics")

	case len(added) == 0 && len(current) == 0:
		log.WithFields(logrus.Fields{
			"digest":  digest,
			"topic":   name,
			"removed": formatSubnets(removed),
		}).Info(unsubscribedAllSubnetsMessage)

	case len(added) == 0:
		log.WithFields(logrus.Fields{
			"digest":  digest,
			"topic":   name,
			"removed": formatSubnets(removed),
			"current": formatSubnets(current),
		}).Info(unsubscribedAction + " subnet topics")

	default:
		log.WithFields(logrus.Fields{
			"digest":  digest,
			"topic":   name,
			"added":   formatSubnets(added),
			"removed": formatSubnets(removed),
			"current": formatSubnets(current),
		}).Info("Updated subnet topics")
	}
}
