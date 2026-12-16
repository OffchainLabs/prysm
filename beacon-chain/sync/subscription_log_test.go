package sync

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/p2p"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	logTest "github.com/sirupsen/logrus/hooks/test"
)

func TestParseGossipTopic(t *testing.T) {
	t.Run("subnet topic", func(t *testing.T) {
		parsed, ok := parseGossipTopic("/eth2/c6ecb76c/data_column_sidecar_29/ssz_snappy")
		require.Equal(t, true, ok)
		require.Equal(t, parsedTopic{digest: "c6ecb76c", name: "data_column_sidecar", subnet: 29, isSubnet: true}, parsed)
	})

	t.Run("global topic", func(t *testing.T) {
		parsed, ok := parseGossipTopic("/eth2/c6ecb76c/sync_committee_contribution_and_proof/ssz_snappy")
		require.Equal(t, true, ok)
		require.Equal(t, parsedTopic{digest: "c6ecb76c", name: "sync_committee_contribution_and_proof"}, parsed)
	})

	t.Run("no encoding suffix", func(t *testing.T) {
		parsed, ok := parseGossipTopic("/eth2/c6ecb76c/beacon_attestation_5")
		require.Equal(t, true, ok)
		require.Equal(t, parsedTopic{digest: "c6ecb76c", name: "beacon_attestation", subnet: 5, isSubnet: true}, parsed)
	})

	t.Run("invalid topic", func(t *testing.T) {
		for _, topic := range []string{"", "beacon_block", "/eth2/c6ecb76c", "/eth2//beacon_block/ssz_snappy"} {
			_, ok := parseGossipTopic(topic)
			require.Equal(t, false, ok, topic)
		}
	})
}

func TestFormatSubnets(t *testing.T) {
	testCases := []struct {
		name     string
		subnets  []uint64
		expected string
	}{
		{name: "empty", subnets: nil, expected: ""},
		{name: "single", subnets: []uint64{7}, expected: "7"},
		{name: "full range", subnets: []uint64{3, 0, 2, 1}, expected: "0-3"},
		{name: "mixed", subnets: []uint64{127, 5, 0, 1, 2, 8, 9, 42}, expected: "0-2,5,8-9,42,127"},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.expected, formatSubnets(tc.subnets))
		})
	}
}

func TestLogTopicChanges(t *testing.T) {
	t.Run("groups by digest and subnet family", func(t *testing.T) {
		hook := logTest.NewGlobal()
		topics := []string{
			"/eth2/c6ecb76c/voluntary_exit/ssz_snappy",
			"/eth2/c6ecb76c/data_column_sidecar_2/ssz_snappy",
			"/eth2/c6ecb76c/beacon_block/ssz_snappy",
			"/eth2/c6ecb76c/data_column_sidecar_0/ssz_snappy",
			"/eth2/c6ecb76c/data_column_sidecar_1/ssz_snappy",
			"/eth2/a1b2c3d4/beacon_block/ssz_snappy",
			"not-a-topic",
		}

		logTopicChanges(subscribedAction, topics)

		entries := hook.AllEntries()
		require.Equal(t, 4, len(entries))

		require.Equal(t, "Subscribed to topics", entries[0].Message)
		require.Equal(t, "a1b2c3d4", entries[0].Data["digest"])
		require.Equal(t, "beacon_block", entries[0].Data["topics"])

		require.Equal(t, "Subscribed to topics", entries[1].Message)
		require.Equal(t, "c6ecb76c", entries[1].Data["digest"])
		require.Equal(t, "beacon_block,voluntary_exit", entries[1].Data["topics"])

		require.Equal(t, "Subscribed to subnet topics", entries[2].Message)
		require.Equal(t, "data_column_sidecar", entries[2].Data["topic"])
		require.Equal(t, "0-2", entries[2].Data["added"])
		require.Equal(t, "0-2", entries[2].Data["current"])

		require.Equal(t, "Subscribed to topic", entries[3].Message)
		require.Equal(t, "not-a-topic", entries[3].Data["topic"])
	})

	t.Run("unsubscription", func(t *testing.T) {
		hook := logTest.NewGlobal()
		topics := []string{
			"/eth2/a1b2c3d4/data_column_sidecar_0/ssz_snappy",
			"/eth2/a1b2c3d4/data_column_sidecar_1/ssz_snappy",
		}

		logTopicChanges(unsubscribedAction, topics)

		entry := hook.LastEntry()
		require.Equal(t, "Unsubscribed from all subnet topics", entry.Message)
		require.Equal(t, "a1b2c3d4", entry.Data["digest"])
		require.Equal(t, "data_column_sidecar", entry.Data["topic"])
		require.Equal(t, "0-1", entry.Data["removed"])
		_, ok := entry.Data["current"]
		require.Equal(t, false, ok)
	})

	t.Run("no topics", func(t *testing.T) {
		hook := logTest.NewGlobal()
		logTopicChanges(unsubscribedAction, nil)
		require.Equal(t, 0, len(hook.AllEntries()))
	})
}

func TestLogSubnetChanges(t *testing.T) {
	p := subscribeParameters{
		topicFormat: p2p.AttestationSubnetTopicFormat,
		nse:         params.NetworkScheduleEntry{ForkDigest: [4]byte{0xc6, 0xec, 0xb7, 0x6c}},
	}

	t.Run("no change", func(t *testing.T) {
		hook := logTest.NewGlobal()
		logSubnetChanges(p, nil, nil, []uint64{1})
		require.Equal(t, 0, len(hook.AllEntries()))
	})

	t.Run("initial subscription", func(t *testing.T) {
		hook := logTest.NewGlobal()
		logSubnetChanges(p, []uint64{0, 1, 2}, nil, []uint64{0, 1, 2})
		entry := hook.LastEntry()
		require.Equal(t, "Subscribed to subnet topics", entry.Message)
		require.Equal(t, "c6ecb76c", entry.Data["digest"])
		require.Equal(t, "beacon_attestation", entry.Data["topic"])
		require.Equal(t, "0-2", entry.Data["added"])
		require.Equal(t, "0-2", entry.Data["current"])
	})

	t.Run("additional subscription", func(t *testing.T) {
		hook := logTest.NewGlobal()
		logSubnetChanges(p, []uint64{5}, nil, []uint64{1, 5})
		entry := hook.LastEntry()
		require.Equal(t, "Subscribed to subnet topics", entry.Message)
		require.Equal(t, "5", entry.Data["added"])
		require.Equal(t, "1,5", entry.Data["current"])
	})

	t.Run("unsubscription", func(t *testing.T) {
		hook := logTest.NewGlobal()
		logSubnetChanges(p, nil, []uint64{3, 40}, []uint64{5, 12})
		entry := hook.LastEntry()
		require.Equal(t, "Unsubscribed from subnet topics", entry.Message)
		require.Equal(t, "3,40", entry.Data["removed"])
		require.Equal(t, "5,12", entry.Data["current"])
	})

	t.Run("unsubscription from all subnets", func(t *testing.T) {
		hook := logTest.NewGlobal()
		logSubnetChanges(p, nil, []uint64{3, 40}, nil)
		entry := hook.LastEntry()
		require.Equal(t, "Unsubscribed from all subnet topics", entry.Message)
		require.Equal(t, "3,40", entry.Data["removed"])
		_, ok := entry.Data["current"]
		require.Equal(t, false, ok)
	})

	t.Run("update", func(t *testing.T) {
		hook := logTest.NewGlobal()
		logSubnetChanges(p, []uint64{12, 5}, []uint64{3}, []uint64{5, 12, 40})
		entry := hook.LastEntry()
		require.Equal(t, "Updated subnet topics", entry.Message)
		require.Equal(t, "5,12", entry.Data["added"])
		require.Equal(t, "3", entry.Data["removed"])
		require.Equal(t, "5,12,40", entry.Data["current"])
	})
}
