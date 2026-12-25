package initialsync

import (
	"context"
	"fmt"
	"math"
	"sync"
	"time"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/peers"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/peers/scorers"
	"github.com/OffchainLabs/prysm/v7/cmd/beacon-chain/flags"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/monitoring/tracing/trace"
	prysmTime "github.com/OffchainLabs/prysm/v7/time"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"github.com/libp2p/go-libp2p/core/peer"
	"github.com/sirupsen/logrus"
)

// peerLock returns peer lock for a given peer. If lock is not found, it is created.
func (f *blocksFetcher) peerLock(pid peer.ID) *peerLock {
	f.Lock()
	defer f.Unlock()
	if lock, ok := f.peerLocks[pid]; ok && lock != nil {
		lock.accessed = prysmTime.Now()
		return lock
	}
	f.peerLocks[pid] = &peerLock{
		Mutex:    sync.Mutex{},
		accessed: prysmTime.Now(),
	}
	return f.peerLocks[pid]
}

// removeStalePeerLocks is a cleanup procedure which removes stale locks.
func (f *blocksFetcher) removeStalePeerLocks(age time.Duration) {
	f.Lock()
	defer f.Unlock()
	for peerID, lock := range f.peerLocks {
		if time.Since(lock.accessed) >= age {
			lock.Lock()
			delete(f.peerLocks, peerID)
			lock.Unlock()
		}
	}
}

// waitForMinimumPeers waits until enough peers are available.
func (f *blocksFetcher) waitForMinimumPeers(ctx context.Context) ([]peer.ID, error) {
	return waitForSuitablePeers(ctx, f.p2p.Peers(), func() []peer.ID {
		if f.mode == modeStopOnFinalizedEpoch {
			_, peers := f.p2p.Peers().BestFinalized(f.chain.FinalizedCheckpt().Epoch)
			if len(peers) > params.BeaconConfig().MaxPeersToSync {
				peers = peers[:params.BeaconConfig().MaxPeersToSync]
			}
			return peers
		}

		headEpoch := slots.ToEpoch(f.chain.HeadSlot())
		_, peers := f.p2p.Peers().BestNonFinalized(flags.Get().MinimumSyncPeers, headEpoch)
		return peers
	})
}

// waitForSuitablePeers waits until suitablePeers returns enough peers to sync, or until the context is done.
// It calls suitablePeers again each time the status of a peer is updated.
func waitForSuitablePeers(ctx context.Context, status *peers.Status, suitablePeers func() []peer.ID) ([]peer.ID, error) {
	required := min(flags.Get().MinimumSyncPeers, params.BeaconConfig().MaxPeersToSync)

	ticker := time.NewTicker(waitingForPeersLogInterval)
	defer ticker.Stop()

	waited, shouldLog := false, true
	for {
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("context done: %w", err)
		}

		// Get the channel before reading the peers, to not miss an update in between.
		updated := status.Updated()

		suitable := suitablePeers()
		log := log.WithFields(logrus.Fields{
			"suitable": len(suitable),
			"required": required,
		})

		if len(suitable) >= required {
			if waited {
				log.Info("Found enough suitable peers, syncing")
			}

			return suitable, nil
		}

		waited = true
		if shouldLog {
			shouldLog = false
			log.Info("Waiting for enough suitable peers before syncing")
		}

		select {
		case <-ctx.Done():
		case <-updated:
		case <-ticker.C:
			shouldLog = true
		}
	}
}

// filterPeers returns transformed list of peers able to serve a by range request starting at `start`,
// weight sorted by scores and capacity remaining.
// List can be further constrained using peersPercentage, where only percentage of peers are returned.
func (f *blocksFetcher) filterPeers(ctx context.Context, peers []peer.ID, start primitives.Slot, peersPercentage float64) []peer.ID {
	_, span := trace.StartSpan(ctx, "initialsync.filterPeers")
	defer span.End()

	// Drop peers unable to serve the request before trimming, so they do not take the place of peers that can.
	peers = f.peersServingFrom(peers, start)
	if len(peers) == 0 {
		return peers
	}

	// Sort peers using both block provider score and, custom, capacity based score (see
	// peerFilterCapacityWeight if you want to give different weights to provider's and capacity
	// scores).
	// Scores produced are used as weights, so peers are ordered probabilistically i.e. peer with
	// a higher score has higher chance to end up higher in the list.
	scorer := f.p2p.Peers().Scorers().BlockProviderScorer()
	peers = scorer.WeightSorted(f.rand, peers, func(peerID peer.ID, blockProviderScore float64) float64 {
		remaining, capacity := float64(f.rateLimiter.Remaining(peerID.String())), float64(f.rateLimiter.Capacity())
		// When capacity is close to exhaustion, allow less performant peer to take a chance.
		// Otherwise, there's a good chance system will be forced to wait for rate limiter.
		if remaining < float64(f.blocksPerPeriod) {
			return 0.0
		}
		capScore := remaining / capacity
		overallScore := blockProviderScore*(1.0-f.capacityWeight) + capScore*f.capacityWeight
		return math.Round(overallScore*scorers.ScoreRoundingFactor) / scorers.ScoreRoundingFactor
	})

	return trimPeers(peers, peersPercentage)
}

// peersServingFrom returns, in the same order, the peers able to serve a by range request starting at `start`,
// according to their advertised earliest available slot.
func (f *blocksFetcher) peersServingFrom(peers []peer.ID, start primitives.Slot) []peer.ID {
	filtered := f.p2p.Peers().FilterByEarliestAvailableSlot(peers, start)
	if len(peers) > 0 && len(filtered) == 0 {
		log.WithFields(logrus.Fields{
			"startSlot": start,
			"peers":     len(peers),
		}).Debug("No peer advertises an earliest available slot low enough to serve the request")
	}

	return filtered
}

// trimPeers limits peer list, returning only specified percentage of peers.
// Takes system constraints into account (min/max peers to sync).
func trimPeers(peers []peer.ID, peersPercentage float64) []peer.ID {
	required := min(flags.Get().MinimumSyncPeers, params.BeaconConfig().MaxPeersToSync)
	// Weak/slow peers will be pushed down the list and trimmed since only percentage of peers is selected.
	limit := uint64(math.Round(float64(len(peers)) * peersPercentage))
	// Limit cannot be less that minimum peers required by sync mechanism.
	limit = max(limit, uint64(required))
	// Limit cannot be higher than number of peers available (safe-guard).
	limit = min(limit, uint64(len(peers)))
	return peers[:limit]
}
