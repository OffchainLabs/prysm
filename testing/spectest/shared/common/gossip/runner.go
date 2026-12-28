// Package gossip runs the consensus spec networking gossip validation tests
// against the gossip validators of the sync service.
package gossip

import (
	"context"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/OffchainLabs/prysm/v7/async/event"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/blockchain"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/cache"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/feed"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/transition"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/db/filesystem"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/execution"
	forkchoicetypes "github.com/OffchainLabs/prysm/v7/beacon-chain/forkchoice/types"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/operations/attestations"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/operations/blstoexec"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/operations/payloadattestation"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/operations/slashings"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/operations/synccommittee"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/operations/voluntaryexits"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/p2p"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/peers"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/peers/scorers"
	p2ptest "github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/types"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/startup"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/sync"
	mockSync "github.com/OffchainLabs/prysm/v7/beacon-chain/sync/initial-sync/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/verification"
	"github.com/OffchainLabs/prysm/v7/build/bazel"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/encoding/ssz/detect"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/testing/assert"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/spectest/shared/common/forkchoice"
	"github.com/OffchainLabs/prysm/v7/testing/spectest/utils"
	"github.com/OffchainLabs/prysm/v7/testing/util"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"github.com/ethereum/go-ethereum/common"
	"github.com/golang/snappy"
	pubsub "github.com/libp2p/go-libp2p-pubsub"
	pubsubpb "github.com/libp2p/go-libp2p-pubsub/pb"
	"github.com/libp2p/go-libp2p/core/network"
	"github.com/libp2p/go-libp2p/core/peer"
	"github.com/pkg/errors"
)

type blockEntry struct {
	Block         string `json:"block"`
	PayloadStatus string `json:"payload_status"`
	Payload       string `json:"payload"`
	Failed        bool   `json:"failed"`
	Pending       bool   `json:"pending"`
	Late          bool   `json:"late"`
}

type checkpoint struct {
	Epoch uint64 `json:"epoch"`
	Root  string `json:"root"`
	Block string `json:"block"`
}

type message struct {
	CurrentTimeMs *int64  `json:"current_time_ms"`
	SubnetID      *uint64 `json:"subnet_id"`
	ColumnIndex   *uint64 `json:"column_index"`
	GroupID       string  `json:"group_id"`
	Message       string  `json:"message"`
	Expected      string  `json:"expected"`
	Reason        string  `json:"reason"`
}

type meta struct {
	Topic               string       `json:"topic"`
	Blocks              []blockEntry `json:"blocks"`
	FinalizedCheckpoint *checkpoint  `json:"finalized_checkpoint"`
	Messages            []message    `json:"messages"`
}

// topicByPrefix maps a message file prefix to the gossip topic that carries it.
var topicByPrefix = []struct{ prefix, topic string }{
	{"single_attestation_", p2p.GossipAttestationMessage},
	{"attestation_", p2p.GossipAttestationMessage},
	{"aggregate_", p2p.GossipAggregateAndProofMessage},
	{"block_", p2p.GossipBlockMessage},
	{"proposer_slashing_", p2p.GossipProposerSlashingMessage},
	{"attester_slashing_", p2p.GossipAttesterSlashingMessage},
	{"voluntary_exit_", p2p.GossipExitMessage},
	{"contribution_", p2p.GossipContributionAndProofMessage},
	{"sync_committee_message_", p2p.GossipSyncCommitteeMessage},
	{"bls_to_execution_change_", p2p.GossipBlsToExecutionChangeMessage},
	{"blob_sidecar_", p2p.GossipBlobSidecarMessage},
	{"data_column_sidecar_", p2p.GossipDataColumnSidecarMessage},
	{"payload_attestation_message_", p2p.GossipPayloadAttestationMessageMessage},
	{"execution_payload_envelope_", p2p.GossipExecutionPayloadEnvelopeMessage},
	{"execution_payload_bid_", p2p.GossipExecutionPayloadBidMessage},
	{"proposer_preferences_", p2p.GossipSignedProposerPreferencesMessage},
}

// skipCases maps a case name, in any fork, to why Prysm does not match the vector yet.
var skipCases = map[string]string{
	// Prysm differs on purpose or the runner cannot set the case up.
	"gossip_partial_data_column_sidecar":                                   "the partial column broadcaster validates these, the runner does not drive it",
	"gossip_beacon_aggregate_and_proof__ignore_finalized_not_ancestor":     "finalized root outside fork choice",
	"gossip_beacon_attestation__ignore_finalized_not_ancestor":             "finalized root outside fork choice",
	"gossip_beacon_block__reject_finalized_checkpoint_not_ancestor":        "finalized root outside fork choice",
	"gossip_blob_sidecar__reject_non_ancestor_finalized_checkpoint":        "finalized root outside fork choice",
	"gossip_data_column_sidecar__reject_non_ancestor_finalized_checkpoint": "finalized root outside fork choice",
	"gossip_attester_slashing__reject_no_slashable_validators":             "already slashed validators are ignored",
	"gossip_proposer_slashing__reject_proposer_not_slashable":              "already slashed proposer is ignored",
	"gossip_beacon_block__ignore_parent_consensus_failed_execution_known":  "descendants of a failed block are rejected",
	"gossip_execution_payload_bid__ignore_parent_block_hash_unknown":       "parent payload is checked against fork choice",
	"gossip_proposer_preferences__valid_at_gloas_fork_epoch":               "pre-fork blocks use the Gloas container",
	// Prysm gossip validation gaps, to be fixed.
	"gossip_beacon_attestation__reject_not_unaggregated":                                  "an aggregated attestation is ignored, not rejected",
	"gossip_beacon_attestation__reject_wrong_subnet":                                      "an aggregated attestation is ignored, not rejected",
	"gossip_beacon_attestation__reject_committee_index_out_of_range":                      "an aggregated attestation is ignored, not rejected",
	"gossip_beacon_attestation__valid_within_clock_disparity_old":                         "no clock disparity after the propagation range",
	"gossip_beacon_attestation__accepts_first_slot_when_epoch_window_closes":              "no clock disparity after the previous epoch",
	"gossip_beacon_attestation__accepts_last_slot_when_epoch_window_closes":               "no clock disparity after the previous epoch",
	"gossip_beacon_aggregate_and_proof__accepts_first_slot_when_epoch_window_closes":      "no clock disparity after the previous epoch",
	"gossip_beacon_aggregate_and_proof__accepts_last_slot_when_epoch_window_closes":       "no clock disparity after the previous epoch",
	"gossip_beacon_aggregate_and_proof__reject_zero_committees":                           "aggregate pool lookup error is ignored",
	"gossip_sync_committee_message__reject_validator_index_out_of_range":                  "unknown validator is ignored",
	"gossip_sync_committee_contribution_and_proof__reject_aggregator_index_out_of_range":  "unknown validator is ignored",
	"gossip_sync_committee_message__missed_period_boundary_slot":                          "validator outside the sync committee is ignored",
	"gossip_sync_committee_contribution_and_proof__missed_period_boundary_slot":           "validator outside the sync committee is ignored",
	"gossip_sync_committee_contribution_and_proof__reject_aggregator_not_in_subcommittee": "validator outside the sync committee is ignored",
	"gossip_data_column_sidecar__reject_block_failed_validation":                          "unseen block is checked before failed block",
	"gossip_execution_payload_envelope__reject_withdrawals_mismatch":                      "withdrawals are checked on import, not on gossip",
	"gossip_execution_payload_bid__valid_on_head_parent_proposer_equivocation":            "parent state only from the next slot cache",
	"gossip_execution_payload_bid__valid_on_head_parent_uses_parent_randao":               "parent state only from the next slot cache",
	"gossip_execution_payload_bid__reject_slot_not_higher_than_parent":                    "parent state only from the next slot cache",
	"gossip_proposer_preferences__valid_at_lookahead_disparity_edge":                      "no clock disparity on the proposal epoch",
}

// realSignatureCases expect a signature failure but lack bls_setting 1, so TestFolders keeps them with fake crypto.
// Remove this skip when the spec tests include ethereum/consensus-specs#6012 (#18079).
var realSignatureCases = map[string]bool{
	"gossip_execution_payload_bid__reject_invalid_signature":       true,
	"gossip_execution_payload_envelope__reject_invalid_signature":  true,
	"gossip_payload_attestation_message__reject_invalid_signature": true,
	"gossip_proposer_preferences__reject_invalid_signature":        true,
}

var results = map[pubsub.ValidationResult]string{
	pubsub.ValidationAccept: "valid",
	pubsub.ValidationIgnore: "ignore",
	pubsub.ValidationReject: "reject",
}

// Run executes every networking gossip handler of fork.
func Run(t *testing.T, config string, fork int) {
	require.NoError(t, utils.SetConfig(t, config))
	params.SetGenesisFork(t, params.BeaconConfig(), fork)
	base := params.BeaconConfig().Copy()
	handlers, _ := utils.TestFolders(t, config, version.String(fork), "networking")
	for _, h := range handlers {
		if !strings.HasPrefix(h.Name(), "gossip_") {
			continue
		}
		t.Run(h.Name(), func(t *testing.T) {
			cases, casesPath := utils.TestFolders(t, config, version.String(fork), "networking/"+h.Name()+"/pyspec_tests")
			for _, c := range cases {
				t.Run(c.Name(), func(t *testing.T) {
					runCase(t, base, fork, casesPath+"/"+c.Name())
				})
			}
		})
	}
}

type harness struct {
	t         *testing.T
	dir       string
	builder   *forkchoice.Builder
	sync      *sync.Service
	fork      int
	gvr       [32]byte
	genesisMs int64
	imported  [][32]byte
}

func runCase(t *testing.T, base *params.BeaconChainConfig, fork int, dir string) {
	if reason, ok := skipCases[path.Base(dir)]; ok {
		t.Skip(reason)
	}
	if utils.FakeCrypto && realSignatureCases[path.Base(dir)] {
		t.Skip("the case needs real signatures but its vector has no bls_setting")
	}

	helpers.ClearCache()
	transition.ClearNextSlotCache()

	var m meta
	require.NoError(t, utils.UnmarshalYaml(read(t, dir, "meta.yaml"), &m))

	if reason, ok := skipCases["gossip_"+m.Topic]; ok {
		t.Skip(reason)
	}
	require.NotEqual(t, 0, len(m.Blocks), "no anchor block")

	st, err := detect.UnmarshalState(decode(t, dir, "state"))
	require.NoError(t, err)
	gvr := [32]byte(st.GenesisValidatorsRoot())
	cfg := base.Copy()
	caseDir, err := bazel.Runfile(dir)
	require.NoError(t, err)

	// Not every case has a config, and a missing runfile would fetch the whole archive.
	raw, err := os.ReadFile(filepath.Join(caseDir, "config.yaml")) // #nosec G304 -- test-only path built from the spec test directory
	if err == nil {
		cfg, err = params.UnmarshalConfig(raw, cfg)
		require.NoError(t, err)
	} else {
		require.Equal(t, true, errors.Is(err, fs.ErrNotExist), err)
	}

	cfg.GenesisValidatorsRoot = gvr
	cfg.InitializeForkSchedule()
	params.OverrideBeaconConfig(cfg)
	types.InitializeDataMaps()

	anchor := readBlock(t, fork, dir, m.Blocks[0].Block)
	// Never cancelled: contexts derived from it inside a synctest bubble must not be closed from outside.
	ctx := context.Background()
	n := newNotifier()
	b := forkchoice.NewBuilderWithContext(ctx, t, st, anchor, blockchain.WithStateNotifier(n))
	chain := b.Service()
	s := sync.NewService(ctx,
		sync.WithP2P(&noPeers{FakeP2P: p2ptest.NewFuzzTestP2P(), peers: peers.NewStatus(t.Context(), &peers.StatusConfig{ScorerParams: &scorers.Config{}})}),
		sync.WithChainService(chain),
		sync.WithDatabase(b.DB()),
		sync.WithStateGen(b.StateGen()),
		sync.WithInitialSync(&mockSync.Sync{IsSyncing: false}),
		sync.WithOperationNotifier(n),
		sync.WithStateNotifier(n),
		sync.WithBlockNotifier(n),
		sync.WithAttestationNotifier(n),
		sync.WithAttestationPool(attestations.NewPool()),
		sync.WithAttestationCache(cache.NewAttestationCache()),
		sync.WithExitPool(voluntaryexits.NewPool()),
		sync.WithSlashingPool(slashings.NewPool()),
		sync.WithSyncCommsPool(synccommittee.NewStore()),
		sync.WithBlsToExecPool(blstoexec.NewPool()),
		sync.WithPayloadAttestationPool(payloadattestation.NewPool()),
		sync.WithProposerPreferencesCache(b.ProposerPreferencesCache()),
		sync.WithBuilderCircuitBreaker(cache.NewBuilderCircuitBreaker()),
		sync.WithSubscribedValidatorsCache(cache.NewSubscribedValidatorsCache()),
		sync.WithBlobStorage(filesystem.NewEphemeralBlobStorage(t)),
		sync.WithDataColumnStorage(filesystem.NewEphemeralDataColumnStorage(t)),
		sync.WithBatchVerifierLimit(1),
	)
	require.NotNil(t, s)
	h := &harness{t: t, fork: fork, dir: dir, builder: b, sync: s, gvr: gvr, genesisMs: st.GenesisTime().UnixMilli()}
	s.SetGossipClock(h.clockAt(0, false))

	latest := st.Slot()
	if m.Blocks[0].Payload != "" {
		h.setTime(h.slotStartMs(latest))
		h.receivePayload(m.Blocks[0])
	}
	for _, e := range m.Blocks[1:] {
		latest = max(latest, h.importBlock(ctx, e))
	}
	waitIdle()
	if m.FinalizedCheckpoint != nil {
		h.setFinalized(m.FinalizedCheckpoint)
	}

	preloaded := make(map[string]bool)
	for _, e := range m.Blocks {
		preloaded[e.Payload] = true
	}
	for i, msg := range m.Messages {
		want := msg.Expected
		if preloaded[msg.Message] && want == "valid" {
			// Prysm ignores a gossip envelope whose payload it already imported from another source.
			want = "ignore"
		}
		nowMs := h.slotStartMs(latest)
		if msg.CurrentTimeMs != nil {
			nowMs = *msg.CurrentTimeMs
		}
		h.inBubble(func() {
			bctx, bcancel := context.WithCancel(context.Background())
			defer bcancel()
			go s.RunSignatureVerifier(bctx)
			h.setTime(nowMs)
			if strings.HasPrefix(msg.Message, "execution_payload_envelope_") {
				// The envelope timestamp check reads the clock genesis, so it must be the state genesis.
				h.sync.SetGossipClock(h.clockAt(nowMs, true))
			}
			res, err := h.validate(bctx, msg, nowMs)
			assert.Equal(h.t, want, results[res], "message %d %s (%s): %v", i, msg.Message, msg.Reason, err)
			if res == pubsub.ValidationAccept {
				assert.NoError(h.t, err, "message %d %s: subscriber", i, msg.Message)
			}
		})
	}
}

// waitIdle waits for the goroutines that block import starts, so none of them adds to a global
// cache wait group while a bubble uses it.
func waitIdle() {
	for stable, last := 0, -1; stable < 3; time.Sleep(10 * time.Millisecond) {
		helpers.ClearCache()
		if n := runtime.NumGoroutine(); n == last {
			stable++
		} else {
			stable, last = 0, n
		}
	}
}

// inBubble runs f in a synctest bubble, which freezes the clock and waits for every goroutine f starts.
func (h *harness) inBubble(f func()) {
	t := h.t
	synctest.Test(t, func(bt *testing.T) {
		// Global cache wait groups must be idle when the bubble starts and released before it ends.
		helpers.ClearCache()
		defer helpers.ClearCache()
		h.t = bt
		defer func() { h.t = t }()
		f()
	})
}

func (h *harness) validate(ctx context.Context, msg message, nowMs int64) (pubsub.ValidationResult, error) {
	topic := ""
	for _, p := range topicByPrefix {
		if strings.HasPrefix(msg.Message, p.prefix) {
			topic = p.topic
			break
		}
	}
	require.NotEqual(h.t, "", topic, "unknown message type %s", msg.Message)
	name := topic
	if msg.SubnetID != nil {
		name = fmt.Sprintf("%s_%d", topic, *msg.SubnetID)
	}
	epoch := slots.ToEpoch(primitives.Slot(uint64(max(nowMs-h.genesisMs, 0)) / params.BeaconConfig().SlotDurationMillis()))
	full := fmt.Sprintf("/eth2/%x/%s", params.ForkDigest(epoch), name) + "/ssz_snappy"
	data := read(h.t, h.dir, msg.Message+".ssz_snappy")
	return h.sync.ValidateGossip(ctx, topic, &pubsub.Message{Message: &pubsubpb.Message{Data: data, Topic: &full}})
}

func (h *harness) importBlock(ctx context.Context, e blockEntry) primitives.Slot {
	t := h.t
	blk := readBlock(t, h.fork, h.dir, e.Block)
	slot := blk.Block().Slot()
	root, err := blk.Block().HashTreeRoot()
	require.NoError(t, err)
	switch {
	case e.Failed:
		h.sync.SetBadBlock(ctx, root)
		return slot
	case e.Pending:
		require.NoError(t, h.sync.QueuePendingBlock(blk, root))
		return slot
	}
	nowMs := h.slotStartMs(slot)
	if e.Late {
		nowMs += int64(params.BeaconConfig().SlotDurationMillis() / 2)
	}
	h.setTime(nowMs)
	switch e.PayloadStatus {
	case "", "VALID":
		h.builder.SetEngineStatus(nil)
	case "NOT_VALIDATED":
		h.builder.SetEngineStatus(execution.ErrAcceptedSyncingPayloadStatus)
	case "INVALIDATED":
		h.builder.SetEngineStatus(execution.ErrInvalidPayloadStatus)
	default:
		t.Fatalf("unknown payload status %s", e.PayloadStatus)
	}
	defer h.builder.SetEngineStatus(nil)
	err = h.builder.Service().ReceiveBlock(ctx, blk, root, nil)
	if e.PayloadStatus != "INVALIDATED" {
		require.NoError(t, err, "block %s", e.Block)
	}
	h.imported = append(h.imported, root)
	h.waitNextSlotState(ctx, root)
	h.receivePayload(e)
	return slot
}

// waitNextSlotState waits for the next slot state that block import stores for a new head, in a goroutine since Fulu.
func (h *harness) waitNextSlotState(ctx context.Context, root [32]byte) {
	head, err := h.builder.Service().HeadRoot(ctx)
	require.NoError(h.t, err)
	if [32]byte(head) != root {
		return
	}

	// Always wait until the state is stored, which takes longer with an epoch transition. Block import gives up after 5 seconds.
	require.Eventually(h.t, func() bool {
		return transition.NextSlotStateReadOnly(root[:], math.MaxUint64) != nil
	}, 5*time.Second, time.Millisecond, "no next slot state for block %#x", root)
}

func (h *harness) receivePayload(e blockEntry) {
	if e.Payload == "" {
		return
	}
	env := &ethpb.SignedExecutionPayloadEnvelope{}
	require.NoError(h.t, env.UnmarshalSSZ(decode(h.t, h.dir, e.Payload)))
	invalid := e.PayloadStatus == "INVALIDATED"
	h.builder.ExecutionPayloadEnvelope(h.t, env, !invalid)
	if invalid {
		// The envelope subscriber records a payload the engine rejects as bad.
		h.sync.SetBadPayload(h.t.Context(), [32]byte(env.Message.BeaconBlockRoot))
	}
}

// setFinalized also patches the next slot states, which the validators read as the parent state.
func (h *harness) setFinalized(c *checkpoint) {
	root := common.FromHex(c.Root)
	if c.Block != "" {
		r, err := readBlock(h.t, h.fork, h.dir, c.Block).Block().HashTreeRoot()
		require.NoError(h.t, err)
		root = r[:]
	}
	for _, r := range h.imported {
		if st, ok := transition.NextSlotStateReadOnly(r[:], math.MaxUint64).(state.BeaconState); ok {
			require.NoError(h.t, st.SetFinalizedCheckpoint(&ethpb.Checkpoint{Epoch: primitives.Epoch(c.Epoch), Root: root}))
		}
	}
	fc := h.builder.ForkChoicer()
	fc.Lock()
	defer fc.Unlock()
	require.NoError(h.t, fc.UpdateFinalizedCheckpoint(&forkchoicetypes.Checkpoint{Epoch: primitives.Epoch(c.Epoch), Root: [32]byte(root)}))
}

func (h *harness) slotStartMs(slot primitives.Slot) int64 {
	return h.genesisMs + int64(uint64(slot)*params.BeaconConfig().SlotDurationMillis())
}

// setTime moves genesis so that the synctest clock reads nowMs.
func (h *harness) setTime(nowMs int64) {
	clock, ini := h.clockAt(nowMs, false)
	h.builder.Service().SetGenesisTime(clock.GenesisTime())
	h.builder.Service().SetForkChoiceGenesisTime(clock.GenesisTime())
	h.sync.SetGossipClock(clock, ini)
}

func (h *harness) clockAt(nowMs int64, stateGenesis bool) (*startup.Clock, *verification.Initializer) {
	genesis := time.Now().Add(-time.Duration(nowMs-h.genesisMs) * time.Millisecond)
	var opts []startup.ClockOpt
	if stateGenesis {
		shift := genesis.Sub(time.UnixMilli(h.genesisMs))
		genesis = time.UnixMilli(h.genesisMs)
		opts = append(opts, startup.WithNower(func() time.Time { return time.Now().Add(-shift) }))
	}
	clock := startup.NewClock(genesis, h.gvr, opts...)
	cw := startup.NewClockSynchronizer()
	require.NoError(h.t, cw.SetClock(clock))
	b := h.builder
	ini, err := verification.NewInitializerWaiter(cw, b.ForkChoicer(), b.StateGen(), b.Service()).WaitForInitializer(h.t.Context())
	require.NoError(h.t, err)
	return clock, ini
}

// noPeers fails every request, so validators cannot fetch missing objects.
type noPeers struct {
	*p2ptest.FakeP2P
	peers *peers.Status
}

func (p *noPeers) Peers() *peers.Status { return p.peers }

func (*noPeers) Send(context.Context, any, string, peer.ID) (network.Stream, error) {
	return nil, errors.New("no peers")
}

// notifier uses one feed, sent to once outside the bubbles: a feed set up inside one bubble fails in the next.
type notifier struct{ feed *event.Feed }

func newNotifier() *notifier {
	f := new(event.Feed)
	f.Send(&feed.Event{})
	return &notifier{feed: f}
}

func (n *notifier) OperationFeed() event.SubscriberSender { return n.feed }
func (n *notifier) StateFeed() event.SubscriberSender     { return n.feed }
func (n *notifier) BlockFeed() *event.Feed                { return n.feed }

func readBlock(t *testing.T, fork int, dir, name string) interfaces.ReadOnlySignedBeaconBlock {
	return forkchoice.UnmarshalSignedBlock(t, fork, decode(t, dir, name))
}

func read(t *testing.T, dir, name string) []byte {
	b, err := util.BazelFileBytes(dir, name)
	require.NoError(t, err)
	return b
}

func decode(t *testing.T, dir, name string) []byte {
	b, err := snappy.Decode(nil, read(t, dir, name+".ssz_snappy"))
	require.NoError(t, err)
	return b
}
