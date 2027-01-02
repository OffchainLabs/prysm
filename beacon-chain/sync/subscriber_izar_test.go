package sync

import (
	"context"
	"fmt"
	"maps"
	"sync"
	"testing"
	"time"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/cache"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/p2p"
	p2ptest "github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/testing"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/genesis"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/time/slots"
)

type subnetSearchRecorder struct {
	*p2ptest.TestP2P
	mu       sync.Mutex
	searched map[string]map[uint64]bool
}

func (r *subnetSearchRecorder) FindAndDialPeersWithSubnets(_ context.Context, topicFormat string, _ [fieldparams.VersionLength]byte, _ int, subnets map[uint64]bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.searched[topicFormat] = maps.Clone(subnets)
	return nil
}

func (r *subnetSearchRecorder) attestationSubnets() map[uint64]bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.searched[p2p.AttestationSubnetTopicFormat]
}

func TestRegisterSubscribers_IzarTopics(t *testing.T) {
	cfg := izarGossipConfig(t)
	genesis.StoreEmbeddedDuringTest(t, cfg.ConfigName)
	fork := cfg.IzarForkEpoch

	removed := []string{
		p2p.AggregateAndProofSubnetTopicFormat,
		p2p.ExitSubnetTopicFormat,
		p2p.SyncContributionAndProofSubnetTopicFormat,
		p2p.BlsToExecutionChangeSubnetTopicFormat,
	}
	kept := []string{
		p2p.PayloadAttestationMessageTopicFormat,
		p2p.ExecutionPayloadEnvelopeTopicFormat,
	}
	notYetValidated := []string{
		p2p.ProposerSlashingSubnetTopicFormat,
		p2p.AttesterSlashingSubnetTopicFormat,
		p2p.ExecutionPayloadBidTopicFormat,
		p2p.SignedProposerPreferencesTopicFormat,
	}

	// The node attests on subnet 17 in the current epoch.
	register := func(t *testing.T, current, digestEpoch primitives.Epoch) (*subnetSearchRecorder, func(format string, args ...any) bool) {
		t.Cleanup(cache.SubnetIDs.EmptyAllCaches)
		cache.SubnetIDs.AddAttesterSubnetID(slots.UnsafeEpochStart(current), 17)
		s := testForkWatcherService(t, current)
		recorder := &subnetSearchRecorder{TestP2P: s.cfg.p2p.(*p2ptest.TestP2P), searched: make(map[string]map[uint64]bool)}
		s.cfg.p2p = recorder
		nse := params.GetNetworkScheduleEntry(digestEpoch)
		wg := attachSpawner(s)
		require.Equal(t, true, s.registerSubscribers(nse))
		done := make(chan struct{})
		go func() { wg.Wait(); close(done) }()
		select {
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for subscriptions to be registered")
		case <-done:
		}
		return recorder, func(format string, args ...any) bool {
			args = append([]any{nse.ForkDigest}, args...)
			return s.subHandler.topicExists(fmt.Sprintf(format, args...) + s.cfg.p2p.Encoding().ProtocolSuffix())
		}
	}

	for _, tt := range []struct {
		name    string
		current primitives.Epoch
	}{
		{"joined one epoch ahead of the upgrade", fork - 1},
		{"joined at the upgrade", fork},
	} {
		t.Run(tt.name, func(t *testing.T) {
			recorder, subscribed := register(t, tt.current, fork)
			require.Equal(t, true, subscribed(p2p.BlockSubnetTopicFormat))
			require.Equal(t, true, subscribed(p2p.AttestationSubnetTopicFormat, 0))
			require.DeepEqual(t, map[uint64]bool{0: true}, recorder.attestationSubnets())
			for subnet := uint64(1); subnet < cfg.AttestationSubnetCount; subnet++ {
				require.Equal(t, false, subscribed(p2p.AttestationSubnetTopicFormat, subnet), "attestation subnet %d", subnet)
			}
			for _, topic := range kept {
				require.Equal(t, true, subscribed(topic), topic)
			}
			for _, topic := range append(removed, notYetValidated...) {
				require.Equal(t, false, subscribed(topic), topic)
			}
		})
	}

	t.Run("the digest before the upgrade keeps its topics", func(t *testing.T) {
		recorder, subscribed := register(t, cfg.HezeForkEpoch, cfg.HezeForkEpoch)
		require.Equal(t, true, subscribed(p2p.BlockSubnetTopicFormat))
		require.DeepEqual(t, map[uint64]bool{17: true}, recorder.attestationSubnets())
		for _, topic := range append(append(removed, notYetValidated...), kept...) {
			require.Equal(t, true, subscribed(topic), topic)
		}
	})
}
