package initialsync

import (
	"context"
	"math"
	"sort"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/peers"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/peers/scorers"
	"github.com/OffchainLabs/prysm/v7/cmd/beacon-chain/flags"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	leakybucket "github.com/OffchainLabs/prysm/v7/container/leaky-bucket"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/assert"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	prysmTime "github.com/OffchainLabs/prysm/v7/time"
	"github.com/libp2p/go-libp2p/core/peer"
	logTest "github.com/sirupsen/logrus/hooks/test"
)

func TestBlocksFetcher_WaitForMinimumPeersCancellation(t *testing.T) {
	resetFlags := *flags.Get()
	withPeers := resetFlags
	withPeers.MinimumSyncPeers = 1
	flags.Init(&withPeers)
	t.Cleanup(func() { flags.Init(&resetFlags) })

	for _, tt := range []struct {
		name     string
		mode     syncMode
		deadline bool
	}{
		{name: "finalized/canceled", mode: modeStopOnFinalizedEpoch},
		{name: "finalized/deadline", mode: modeStopOnFinalizedEpoch, deadline: true},
		{name: "nonconstrained/canceled", mode: modeNonConstrained},
		{name: "nonconstrained/deadline", mode: modeNonConstrained, deadline: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			// Channels can not be shared between synctest bubbles. Each case needs its own peers.
			mc, p2p, _ := initializeTestServices(t, nil, nil)
			synctest.Test(t, func(t *testing.T) {
				fetcher := &blocksFetcher{ctx: t.Context(), chain: mc, p2p: p2p, mode: tt.mode}
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				wantErr := context.Canceled
				if tt.deadline {
					var deadlineCancel context.CancelFunc
					ctx, deadlineCancel = context.WithTimeout(ctx, time.Second)
					defer deadlineCancel()
					wantErr = context.DeadlineExceeded
				}
				done := make(chan error, 1)
				go func() {
					_, err := fetcher.waitForMinimumPeers(ctx)
					done <- err
				}()
				synctest.Wait()
				select {
				case err := <-done:
					t.Fatalf("peer wait returned before cancellation: %v", err)
				default:
				}
				if tt.deadline {
					time.Sleep(time.Second)
				} else {
					cancel()
				}
				synctest.Wait()
				select {
				case err := <-done:
					require.ErrorIs(t, err, wantErr)
				default:
					t.Fatal("peer wait did not return on cancellation")
				}
			})
		})
	}
}

func TestBlocksFetcher_filterPeers(t *testing.T) {
	type weightedPeer struct {
		peer.ID
		usedCapacity int64
	}
	type args struct {
		peers           []weightedPeer
		peersPercentage float64
		capacityWeight  float64
	}

	batchSize := uint64(flags.Get().BlockBatchLimit)
	tests := []struct {
		name   string
		args   args
		update func(s *scorers.BlockProviderScorer)
		want   []peer.ID
	}{
		{
			name: "no peers available",
			args: args{
				peers:           []weightedPeer{},
				peersPercentage: 1.0,
				capacityWeight:  0.2,
			},
			want: []peer.ID{},
		},
		{
			name: "single peer",
			args: args{
				peers: []weightedPeer{
					{"a", 1200},
				},
				peersPercentage: 1.0,
				capacityWeight:  0.2,
			},
			want: []peer.ID{"a"},
		},
		{
			name: "multiple peers same capacity",
			args: args{
				peers: []weightedPeer{
					{"a", 2400},
					{"b", 2400},
					{"c", 2400},
				},
				peersPercentage: 1.0,
				capacityWeight:  0.2,
			},
			want: []peer.ID{"a", "b", "c"},
		},
		{
			name: "multiple peers capacity as tie-breaker",
			args: args{
				peers: []weightedPeer{
					{"a", 6000},
					{"b", 3000},
					{"c", 0},
					{"d", 9000},
					{"e", 6000},
				},
				peersPercentage: 1.0,
				capacityWeight:  0.2,
			},
			update: func(s *scorers.BlockProviderScorer) {
				s.IncrementProcessedBlocks("a", batchSize*2)
				s.IncrementProcessedBlocks("b", batchSize*2)
				s.IncrementProcessedBlocks("c", batchSize*2)
				s.IncrementProcessedBlocks("d", batchSize*2)
				s.IncrementProcessedBlocks("e", batchSize*2)
			},
			want: []peer.ID{"c", "b", "a", "e", "d"},
		},
		{
			name: "multiple peers same capacity different scores",
			args: args{
				peers: []weightedPeer{
					{"a", 9000},
					{"b", 9000},
					{"c", 9000},
					{"d", 9000},
					{"e", 9000},
				},
				peersPercentage: 0.8,
				capacityWeight:  0.2,
			},
			update: func(s *scorers.BlockProviderScorer) {
				s.IncrementProcessedBlocks("e", s.Params().ProcessedBlocksCap)
				s.IncrementProcessedBlocks("b", s.Params().ProcessedBlocksCap/2)
				s.IncrementProcessedBlocks("c", s.Params().ProcessedBlocksCap/4)
				s.IncrementProcessedBlocks("a", s.Params().ProcessedBlocksCap/8)
				s.IncrementProcessedBlocks("d", 0)
			},
			want: []peer.ID{"e", "b", "c", "a"},
		},
		{
			name: "multiple peers different capacities and scores",
			args: args{
				peers: []weightedPeer{
					{"a", 6500},
					{"b", 2500},
					{"c", 1000},
					{"d", 9000},
					{"e", 6500},
				},
				peersPercentage: 0.8,
				capacityWeight:  0.2,
			},
			update: func(s *scorers.BlockProviderScorer) {
				// Make sure that score takes priority over capacity.
				s.IncrementProcessedBlocks("c", batchSize*5)
				s.IncrementProcessedBlocks("b", batchSize*15)
				// Break tie using capacity as a tie-breaker (a and ghi have the same score).
				s.IncrementProcessedBlocks("a", batchSize*3)
				s.IncrementProcessedBlocks("e", batchSize*3)
				// Exclude peer (peers percentage is 80%).
				s.IncrementProcessedBlocks("d", batchSize)
			},
			want: []peer.ID{"b", "c", "a", "e"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc, p2p, _ := initializeTestServices(t, []primitives.Slot{}, []*peerData{})
			fetcher := newBlocksFetcher(t.Context(), &blocksFetcherConfig{
				chain:                    mc,
				p2p:                      p2p,
				peerFilterCapacityWeight: tt.args.capacityWeight,
			})
			// Non-leaking bucket, with initial capacity of 10000.
			fetcher.rateLimiter = leakybucket.NewCollector(0.000001, 10000, 1*time.Second, false)
			peerIDs := make([]peer.ID, 0)
			for _, pid := range tt.args.peers {
				peerIDs = append(peerIDs, pid.ID)
				fetcher.rateLimiter.Add(pid.ID.String(), pid.usedCapacity)
				fetcher.p2p.Peers().SetChainState(pid.ID, &ethpb.StatusV2{})
			}
			if tt.update != nil {
				tt.update(fetcher.p2p.Peers().Scorers().BlockProviderScorer())
			}
			// Since peer selection is probabilistic (weighted, with high scorers having higher
			// chance of being selected), we need multiple rounds of filtering to test the order:
			// over multiple attempts, top scorers should be picked on high positions more often.
			peerStats := make(map[peer.ID]int, len(tt.want))
			var filteredPIDs []peer.ID
			var err error
			for range 1000 {
				filteredPIDs = fetcher.filterPeers(t.Context(), peerIDs, 0, tt.args.peersPercentage)
				if len(filteredPIDs) <= 1 {
					break
				}
				require.NoError(t, err)
				for j, pid := range filteredPIDs {
					// The higher peer in the list, the more "points" will it get.
					peerStats[pid] += len(tt.want) - j
				}
			}

			// If percentage of peers was requested, rebuild combined filtered peers list.
			if len(filteredPIDs) != len(peerStats) && len(peerStats) > 0 {
				filteredPIDs = []peer.ID{}
				for pid := range peerStats {
					filteredPIDs = append(filteredPIDs, pid)
				}
			}

			// Sort by frequency of appearance in high positions on filtering.
			sort.Slice(filteredPIDs, func(i, j int) bool {
				return peerStats[filteredPIDs[i]] > peerStats[filteredPIDs[j]]
			})
			if tt.args.peersPercentage < 1.0 {
				limit := uint64(math.Round(float64(len(filteredPIDs)) * tt.args.peersPercentage))
				filteredPIDs = filteredPIDs[:limit]
			}

			// Re-arrange peers with the same remaining capacity, deterministically .
			// They are deliberately shuffled - so that on the same capacity any of
			// such peers can be selected. That's why they are sorted here.
			sort.SliceStable(filteredPIDs, func(i, j int) bool {
				score1 := fetcher.p2p.Peers().Scorers().BlockProviderScorer().Score(filteredPIDs[i])
				score2 := fetcher.p2p.Peers().Scorers().BlockProviderScorer().Score(filteredPIDs[j])
				if score1 == score2 {
					cap1 := fetcher.rateLimiter.Remaining(filteredPIDs[i].String())
					cap2 := fetcher.rateLimiter.Remaining(filteredPIDs[j].String())
					if cap1 == cap2 {
						return filteredPIDs[i].String() < filteredPIDs[j].String()
					}
				}
				return i < j
			})
			assert.DeepEqual(t, tt.want, filteredPIDs)
		})
	}

	t.Run("peers unable to serve are dropped before trimming", func(t *testing.T) {
		const start = primitives.Slot(100)

		mc, p2p, _ := initializeTestServices(t, []primitives.Slot{}, []*peerData{})
		fetcher := newBlocksFetcher(t.Context(), &blocksFetcherConfig{
			chain: mc,
			p2p:   p2p,
		})

		peerIDs := []peer.ID{"a", "b", "c", "d", "e"}
		for _, pid := range peerIDs[:4] {
			fetcher.p2p.Peers().SetChainState(pid, &ethpb.StatusV2{EarliestAvailableSlot: start + 1})
		}
		fetcher.p2p.Peers().SetChainState("e", &ethpb.StatusV2{EarliestAvailableSlot: start})

		for range 100 {
			filtered := fetcher.filterPeers(t.Context(), peerIDs, start, peersPercentagePerRequest)
			require.Equal(t, 1, len(filtered))
			require.Equal(t, peer.ID("e"), filtered[0])
		}
	})
}

func TestBlocksFetcher_removeStalePeerLocks(t *testing.T) {
	type peerData struct {
		peerID   peer.ID
		accessed time.Time
	}
	tests := []struct {
		name     string
		age      time.Duration
		peersIn  []peerData
		peersOut []peerData
	}{
		{
			name:     "empty map",
			age:      peerLockMaxAge,
			peersIn:  []peerData{},
			peersOut: []peerData{},
		},
		{
			name: "no stale peer locks",
			age:  peerLockMaxAge,
			peersIn: []peerData{
				{
					peerID:   "a",
					accessed: prysmTime.Now(),
				},
				{
					peerID:   "b",
					accessed: prysmTime.Now(),
				},
				{
					peerID:   "c",
					accessed: prysmTime.Now(),
				},
			},
			peersOut: []peerData{
				{
					peerID:   "a",
					accessed: prysmTime.Now(),
				},
				{
					peerID:   "b",
					accessed: prysmTime.Now(),
				},
				{
					peerID:   "c",
					accessed: prysmTime.Now(),
				},
			},
		},
		{
			name: "one stale peer lock",
			age:  peerLockMaxAge,
			peersIn: []peerData{
				{
					peerID:   "a",
					accessed: prysmTime.Now(),
				},
				{
					peerID:   "b",
					accessed: prysmTime.Now().Add(-peerLockMaxAge),
				},
				{
					peerID:   "c",
					accessed: prysmTime.Now(),
				},
			},
			peersOut: []peerData{
				{
					peerID:   "a",
					accessed: prysmTime.Now(),
				},
				{
					peerID:   "c",
					accessed: prysmTime.Now(),
				},
			},
		},
		{
			name: "all peer locks are stale",
			age:  peerLockMaxAge,
			peersIn: []peerData{
				{
					peerID:   "a",
					accessed: prysmTime.Now().Add(-peerLockMaxAge),
				},
				{
					peerID:   "b",
					accessed: prysmTime.Now().Add(-peerLockMaxAge),
				},
				{
					peerID:   "c",
					accessed: prysmTime.Now().Add(-peerLockMaxAge),
				},
			},
			peersOut: []peerData{},
		},
	}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	fetcher := newBlocksFetcher(ctx, &blocksFetcherConfig{})

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fetcher.peerLocks = make(map[peer.ID]*peerLock, len(tt.peersIn))
			for _, data := range tt.peersIn {
				fetcher.peerLocks[data.peerID] = &peerLock{
					Mutex:    sync.Mutex{},
					accessed: data.accessed,
				}
			}

			fetcher.removeStalePeerLocks(tt.age)

			var peersOut1, peersOut2 []peer.ID
			for _, data := range tt.peersOut {
				peersOut1 = append(peersOut1, data.peerID)
			}
			for peerID := range fetcher.peerLocks {
				peersOut2 = append(peersOut2, peerID)
			}
			sort.SliceStable(peersOut1, func(i, j int) bool {
				return peersOut1[i].String() < peersOut1[j].String()
			})
			sort.SliceStable(peersOut2, func(i, j int) bool {
				return peersOut2[i].String() < peersOut2[j].String()
			})
			assert.DeepEqual(t, peersOut1, peersOut2, "Unexpected peers map")
		})
	}
}

func TestWaitForSuitablePeers(t *testing.T) {
	const required = 2

	resetFlags := *flags.Get()
	withPeers := resetFlags
	withPeers.MinimumSyncPeers = required
	flags.Init(&withPeers)
	t.Cleanup(func() { flags.Init(&resetFlags) })

	chainState := &ethpb.StatusV2{HeadSlot: 1000}
	newStatus := func(t *testing.T) *peers.Status {
		return peers.NewStatus(t.Context(), &peers.StatusConfig{PeerLimit: 30, ScorerParams: &scorers.Config{}})
	}

	// Each case makes the second and last required peer suitable. The first one is always suitable.
	for _, tt := range []struct {
		name   string
		before func(status *peers.Status, pid peer.ID)
		update func(status *peers.Status, pid peer.ID)
	}{
		{
			name:   "peer connects",
			before: func(status *peers.Status, pid peer.ID) { status.SetChainState(pid, chainState) },
			update: func(status *peers.Status, pid peer.ID) { status.SetConnectionState(pid, peers.Connected) },
		},
		{
			name:   "peer sends its status",
			before: func(status *peers.Status, pid peer.ID) { status.SetConnectionState(pid, peers.Connected) },
			update: func(status *peers.Status, pid peer.ID) { status.SetChainState(pid, chainState) },
		},
		{
			name:   "peer answers our status request",
			before: func(status *peers.Status, pid peer.ID) { status.SetConnectionState(pid, peers.Connected) },
			update: func(status *peers.Status, pid peer.ID) {
				status.Scorers().PeerStatusScorer().SetPeerStatus(pid, chainState, nil)
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				const updateAfter = waitingForPeersLogInterval + time.Second

				hook := logTest.NewGlobal()
				status := newStatus(t)
				status.SetConnectionState("a", peers.Connected)
				status.SetChainState("a", chainState)
				tt.before(status, "b")

				start := time.Now()
				time.AfterFunc(updateAfter, func() { tt.update(status, "b") })

				got, err := waitForSuitablePeers(t.Context(), status, func() []peer.ID {
					_, suitable := status.BestNonFinalized(required, 0)
					return suitable
				})
				require.NoError(t, err)
				require.Equal(t, required, len(got))

				// The time is simulated: there is no delay at all after the update.
				require.Equal(t, updateAfter, time.Since(start))

				// One log at the beginning, one after waitingForPeersLogInterval, and one when the peers are found.
				var messages []string
				for _, entry := range hook.AllEntries() {
					messages = append(messages, entry.Message)
				}
				require.DeepEqual(t, []string{
					"Waiting for enough suitable peers before syncing",
					"Waiting for enough suitable peers before syncing",
					"Found enough suitable peers, syncing",
				}, messages)
				require.Equal(t, required, hook.LastEntry().Data["suitable"])
			})
		})
	}

	t.Run("enough peers from the beginning", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			hook := logTest.NewGlobal()
			start := time.Now()
			got, err := waitForSuitablePeers(t.Context(), newStatus(t), func() []peer.ID { return make([]peer.ID, required) })
			require.NoError(t, err)
			require.Equal(t, required, len(got))
			require.Equal(t, time.Duration(0), time.Since(start))
			require.Equal(t, 0, len(hook.AllEntries()))
		})
	})
}
