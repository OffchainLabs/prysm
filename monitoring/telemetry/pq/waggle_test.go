package pqtel

import (
	"bytes"
	"context"
	"errors"
	"strconv"
	"testing"
	"time"

	"github.com/OffchainLabs/go-bitfield"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	teltest "github.com/OffchainLabs/prysm/v7/monitoring/telemetry/testing"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
)

const (
	testTopic      = "/eth2/01020304/beacon_aggregate_and_proof/ssz_snappy"
	testSlot       = primitives.Slot(10)
	testAggregator = primitives.ValidatorIndex(3)
)

var (
	testRoot    = "0x" + string(bytes.Repeat([]byte("ab"), 32))
	notExposed  = map[string]any{"missing": "not_exposed"}
	notReached  = map[string]any{"missing": "not_reached"}
	testMessage = map[string]any{
		"topic": testTopic, "transport": "waggle", "slot": int64(testSlot), "aggregator_index": int64(testAggregator), "woof_header_root": testRoot,
	}
)

func start(t *testing.T, waggle bool) *teltest.Capture {
	c := teltest.NewCapture(t)
	declaredWaggle.Store(nil)
	if waggle {
		DeclareWaggle(250*time.Millisecond, 100*time.Millisecond)
	}
	Start(c.Emitter, Context{Network: "test", GenesisValidatorsRoot: [32]byte{1}, GenesisTime: time.Now().Add(-time.Hour), SlotDuration: 4 * time.Second, ClientCommit: "test"})
	t.Cleanup(func() {
		Stop()
		declaredWaggle.Store(nil)
	})
	return c
}

func testAggregate() *ethpb.SignedAggregateAttestationAndProofPQ {
	bits := bitfield.NewBitlist(8)
	bits.SetBitAt(0, true)
	bits.SetBitAt(3, true)
	committees := ethpb.NewCommitteeBitsPQ()
	committees.SetBitAt(0, true)
	return &ethpb.SignedAggregateAttestationAndProofPQ{
		Message: &ethpb.AggregateAttestationAndProofPQ{
			AggregatorIndex: testAggregator,
			Aggregate: &ethpb.AttestationPQ{
				AggregationBits: bits,
				Data: &ethpb.AttestationData{
					Slot:            testSlot,
					BeaconBlockRoot: make([]byte, 32),
					Source:          &ethpb.Checkpoint{Root: make([]byte, 32)},
					Target:          &ethpb.Checkpoint{Root: make([]byte, 32)},
				},
				CommitteeBits: committees,
			},
			Proof: make([]byte, 1000),
		},
		Signature: make([]byte, 2404),
	}
}

func testID() *ethpb.AggregateID {
	return &ethpb.AggregateID{Slot: testSlot, AggregatorIndex: testAggregator, HeaderRoot: bytes.Repeat([]byte{0xab}, 32)}
}

func rawID(t *testing.T) []byte {
	raw, err := testID().MarshalSSZ()
	require.NoError(t, err)
	return raw
}

func mono(t *testing.T, point any) int64 {
	t.Helper()
	fields, ok := point.(map[string]any)
	require.Equal(t, true, ok, "not a point: %v", point)
	text, ok := fields["mono_ns"].(string)
	require.Equal(t, true, ok, "point without a time: %v", point)
	ns, err := strconv.ParseInt(text, 10, 64)
	require.NoError(t, err)
	return ns
}

func one(t *testing.T, records []teltest.Record, event string) teltest.Record {
	t.Helper()
	matched := teltest.Of(records, event)
	require.Equal(t, 1, len(matched), "records of %s", event)
	return matched[0]
}

// retain holds the header at base and chunk i at base plus i times step, for the first n chunks.
func retain(tracker *Tracker, base time.Time, step time.Duration, n int) {
	tracker.Header(base)
	for i := range n {
		tracker.Retained(i, base.Add(time.Duration(i)*step), i == woofChunks-1)
	}
}

func TestWaggle_Context(t *testing.T) {
	records := start(t, true).Records()
	transports := one(t, records, "pq.context").Field("aggregate_transports").(map[string]any)
	require.Equal(t, 1, len(transports))
	waggle := transports["waggle"].(map[string]any)
	require.Equal(t, "woof-aggregate-id-v1", waggle["identity_rule"])
	require.DeepEqual(t, map[string]any{"push_phase_ms": int64(250), "request_delay_ms": int64(100)}, waggle["dissemination_policy"])
	require.Equal(t, "observed", waggle["incomplete_receive"].(map[string]any)["coverage"])
	require.Equal(t, "observed", waggle["reconstruction"].(map[string]any)["coverage"])
	require.Equal(t, "woof_all_64_v1", waggle["piece_progress"].(map[string]any)["format"])
	require.Equal(t, "origin_admission", waggle["publish"].(map[string]any)["acceptance"])
}

func TestWaggle_AnnounceAndPullPolicy(t *testing.T) {
	c := teltest.NewCapture(t)
	DeclareWaggle(0, 0)
	Start(c.Emitter, Context{Network: "test", GenesisTime: time.Now().Add(-time.Hour), SlotDuration: 4 * time.Second, ClientCommit: "test"})
	t.Cleanup(func() {
		Stop()
		declaredWaggle.Store(nil)
	})
	policy := one(t, c.Records(), "pq.context").Field("aggregate_transports", "waggle", "dissemination_policy")
	require.DeepEqual(t, map[string]any{"push_phase_ms": int64(0), "request_delay_ms": int64(0)}, policy)
}

func TestWaggle_CompleteReceipt(t *testing.T) {
	c := start(t, true)
	signed := testAggregate()
	base := time.Now()
	tracker := Track(testTopic, testID())
	retain(tracker, base, 100*time.Microsecond, woofChunks)
	ready := base.Add(63 * 100 * time.Microsecond)
	// The proof is rebuilt well after the last chunk was retained.
	received := base.Add(20 * time.Millisecond)
	time.Sleep(25 * time.Millisecond)
	attempt := tracker.Received(received)
	require.NotNil(t, attempt)
	require.DeepEqual(t, WoofMessage(testTopic, testID()), attempt.Origin().Message)
	attempt.Decoded(signed)
	attempt.Started()
	attempt.Finished()
	attempt.Hold(signed)
	Held(signed).Pooled(true, nil)

	// The proposal that reuses the proof names the same WOOF identity.
	duty := ScheduleProposal(uint64(testSlot)+1, time.Now())
	duty.Select(Selection{ParentRoot: [32]byte{7}, Proof: signed.Message.Proof, Reused: []Message{attempt.Origin().Message}})
	_, publish := WithPublish(t.Context())
	publish.Before("block", nil, 1)
	publish.After(nil)
	duty.Published(publish, [32]byte{7}, signed.Message.Proof)

	records := c.Records()
	receipt := one(t, records, "pq.aggregate_received")
	require.DeepEqual(t, testMessage, receipt.Field("message"))
	require.Equal(t, uint64(received.UnixNano()), receipt.Timestamp)
	require.Equal(t, received.Sub(ready).Nanoseconds(), mono(t, receipt.Field("received"))-mono(t, receipt.Field("reconstruction_ready")))
	require.Equal(t, ready.Sub(base).Nanoseconds(), mono(t, receipt.Field("reconstruction_ready"))-mono(t, receipt.Field("waggle_progress", "first_valid_piece")))
	require.Equal(t, mono(t, receipt.Field("waggle_progress", "header_ready")), mono(t, receipt.Field("waggle_progress", "first_valid_piece")))
	offsets := receipt.Field("waggle_progress", "piece_offsets_us").([]any)
	require.Equal(t, woofChunks, len(offsets))
	for i, offset := range offsets {
		require.Equal(t, int64(i*100), offset)
	}
	require.NotEqual(t, receipt.Field("attempt", "id"), receipt.Field("tracking", "id"))

	processed := one(t, records, "pq.aggregate_processed")
	require.DeepEqual(t, testMessage, processed.Field("message"))
	require.Equal(t, receipt.Field("attempt", "id"), processed.Field("receipt_attempt", "id"))
	require.Equal(t, "inserted", processed.Field("pool_outcome"))
	require.Equal(t, int64(testSlot), processed.Field("vote", "slot"))
	require.DeepEqual(t, notExposed, processed.Field("sizes", "ssz_bytes"))
	require.DeepEqual(t, notExposed, processed.Field("sizes", "compressed_payload_bytes"))
	require.Equal(t, int64(1000), processed.Field("sizes", "proof_bytes"))
	require.Equal(t, true, mono(t, processed.Field("started")) >= mono(t, receipt.Field("received")))

	completed := one(t, records, "pq.duty_completed")
	require.DeepEqual(t, []any{testMessage}, completed.Field("reused_messages"))
	require.Equal(t, 0, len(teltest.Of(records, "pq.aggregate_receive_incomplete")))
}

func TestWaggle_DeferredRetryKeepsIdentity(t *testing.T) {
	c := start(t, true)
	signed := testAggregate()
	tracker := Track(testTopic, testID())
	retain(tracker, time.Now(), 0, woofChunks)
	first := tracker.Received(time.Now())
	first.Decoded(signed)
	first.Park(signed)
	first.Parked(signed, true, false)
	retry := Resume(signed)
	retry.Started()
	retry.Finished()
	retry.Rejected()

	records := c.Records()
	receipt := one(t, records, "pq.aggregate_received")
	processed := teltest.Of(records, "pq.aggregate_processed")
	require.Equal(t, 2, len(processed))
	for _, p := range processed {
		require.DeepEqual(t, testMessage, p.Field("message"))
		require.Equal(t, receipt.Field("attempt", "id"), p.Field("receipt_attempt", "id"))
		require.DeepEqual(t, notExposed, p.Field("sizes", "ssz_bytes"))
	}
	require.Equal(t, "deferred", processed[0].Field("outcome"))
	require.Equal(t, "rejected", processed[1].Field("outcome"))
}

func TestWaggle_Incomplete(t *testing.T) {
	sentinel := int64(pieceNotRetained)
	tests := []struct {
		name      string
		retained  int
		header    bool
		end       func(*Tracker)
		outcome   string
		reason    string
		errorType string
	}{
		{name: "window ended with too few chunks", retained: 5, header: true, end: (*Tracker).Expired, outcome: "expired", reason: "timeout", errorType: "timeout"},
		{name: "headerless tracker dropped", end: (*Tracker).Evicted, outcome: "expired", reason: "evicted", errorType: "evicted"},
		{name: "proof fails reconstruction", retained: woofChunks, header: true, end: (*Tracker).Failed, outcome: "failed", reason: "assembly_error", errorType: "assembly_error"},
		{name: "replaced by the own aggregate", end: (*Tracker).Cancelled, outcome: "cancelled", reason: "cancelled"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := start(t, true)
			base := time.Now()
			tracker := Track(testTopic, testID())
			if tt.header {
				retain(tracker, base, time.Millisecond, tt.retained)
			}
			time.Sleep(time.Duration(tt.retained+1) * time.Millisecond)
			tt.end(tracker)
			// A closed tracker reports nothing more.
			tt.end(tracker)
			tracker.Expired()
			require.Equal(t, true, tracker.Received(time.Now()) == nil)

			records := c.Records()
			require.Equal(t, 0, len(teltest.Of(records, "pq.aggregate_received")))
			require.Equal(t, 0, len(teltest.Of(records, "pq.aggregate_processed")))
			incomplete := one(t, records, "pq.aggregate_receive_incomplete")
			require.DeepEqual(t, testMessage, incomplete.Field("message"))
			require.Equal(t, tt.outcome, incomplete.Field("outcome"))
			require.Equal(t, tt.reason, incomplete.Field("reason"))
			require.Equal(t, tt.errorType, incomplete.ErrorType)
			require.Equal(t, strconv.FormatUint(incomplete.Timestamp, 10), incomplete.Field("terminal", "unix_ns"))
			offsets := incomplete.Field("waggle_progress", "piece_offsets_us").([]any)
			for i, offset := range offsets {
				want := sentinel
				if i < tt.retained {
					want = int64(i * 1000)
				}
				require.Equal(t, want, offset)
			}
			switch {
			case tt.retained == woofChunks:
				require.Equal(t, int64(63*time.Millisecond), mono(t, incomplete.Field("reconstruction_ready"))-mono(t, incomplete.Field("waggle_progress", "first_valid_piece")))
			case tt.retained > 0:
				require.DeepEqual(t, notReached, incomplete.Field("reconstruction_ready"))
				mono(t, incomplete.Field("waggle_progress", "header_ready"))
			default:
				require.DeepEqual(t, notReached, incomplete.Field("reconstruction_ready"))
				require.DeepEqual(t, notReached, incomplete.Field("waggle_progress", "header_ready"))
				require.DeepEqual(t, notReached, incomplete.Field("waggle_progress", "first_valid_piece"))
			}
		})
	}
}

func TestWaggle_CompleteAfterFailedTracker(t *testing.T) {
	c := start(t, true)
	failed := Track(testTopic, testID())
	retain(failed, time.Now(), 0, woofChunks)
	failed.Failed()
	later := Track(testTopic, testID())
	retain(later, time.Now(), 0, woofChunks)
	require.NotNil(t, later.Received(time.Now()))
	// A second complete delivery of the identity is no new receipt.
	again := Track(testTopic, testID())
	retain(again, time.Now(), 0, woofChunks)
	repeat := again.Received(time.Now())

	records := c.Records()
	incomplete := one(t, records, "pq.aggregate_receive_incomplete")
	receipt := one(t, records, "pq.aggregate_received")
	require.NotEqual(t, incomplete.Field("tracking", "id"), receipt.Field("tracking", "id"))
	require.Equal(t, receipt.Field("attempt", "id"), repeat.receiptID)
}

func TestWaggle_ProgressLimit(t *testing.T) {
	c := start(t, true)
	held := make([]*Tracker, progressLimit)
	for i := range held {
		held[i] = Track(testTopic, testID())
	}
	over := Track(testTopic, testID())
	retain(over, time.Now(), 0, 3)
	over.Expired()
	held[0].Expired()
	// The closed tracker freed its vector for the next one.
	next := Track(testTopic, testID())
	next.Expired()

	incomplete := teltest.Of(c.Records(), "pq.aggregate_receive_incomplete")
	require.Equal(t, 3, len(incomplete))
	require.Equal(t, true, incomplete[0].Field("waggle_progress") == nil)
	require.DeepEqual(t, notReached, incomplete[0].Field("reconstruction_ready"))
	require.NotNil(t, incomplete[1].Field("waggle_progress"))
	require.NotNil(t, incomplete[2].Field("waggle_progress"))
}

func TestWaggle_Publication(t *testing.T) {
	missing := map[string]any{"topic": testTopic, "transport": "waggle", "missing": "not_created"}
	tests := []struct {
		name      string
		err       error
		native    string
		noID      bool
		cancel    bool
		message   map[string]any
		result    map[string]string
		dispatch  map[string]any
		cause     string
		errorType string
		duty      string
	}{
		{name: "the engine took the aggregate", message: testMessage, result: map[string]string{"outcome": "accepted", "stage": "network", "reason": "none"}, dispatch: notExposed, cause: "resolved", duty: "published"},
		{name: "the engine already held it", err: errors.New("aggregate already tracked"), native: WoofStale, message: testMessage, result: map[string]string{"outcome": "suppressed", "stage": "network", "reason": "stale"}, dispatch: notReached, cause: "resolved", duty: "suppressed"},
		{name: "the caller stopped waiting", err: context.Canceled, native: WoofUnresolved, cancel: true, message: testMessage, result: map[string]string{"outcome": "unknown"}, dispatch: notExposed, cause: "interrupted"},
		{name: "the engine is closed", err: errors.New("woof engine closed"), native: WoofShutdown, message: testMessage, result: map[string]string{"outcome": "failed", "stage": "network", "reason": "shutdown"}, dispatch: notReached, cause: "resolved", errorType: "shutdown", duty: "failed"},
		{name: "no AggregateID was built", err: errors.New("header root"), noID: true, message: missing, result: map[string]string{"outcome": "failed", "stage": "network", "reason": "other"}, dispatch: notReached, cause: "resolved", errorType: "other", duty: "failed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := start(t, true)
			duty := ScheduleCommittee(CommitteeSchedule{Slot: uint64(testSlot), Members: 8, CommitteesPerSlot: 1, Collection: time.Now(), Broadcast: time.Now()})
			ctx, cancel := context.WithCancel(WithPublishLink(t.Context(), PublishLink{Duty: duty}))
			defer cancel()
			ctx, publish := WithPublish(ctx)
			publish.Before(testTopic, nil, 0)
			if tt.cancel {
				cancel()
			}
			publish.After(tt.err)
			id := rawID(t)
			if tt.noID {
				id = nil
			}
			WoofPublished(ctx, publish, testAggregate(), id, tt.native)
			broadcast := tt.err
			if tt.native == WoofStale {
				broadcast = nil
			}
			duty.Broadcast(broadcast)

			records := c.Records()
			publication := one(t, records, "pq.aggregate_publication")
			require.DeepEqual(t, tt.message, publication.Field("message"))
			for key, want := range tt.result {
				require.Equal(t, want, publication.Field("result", key))
			}
			require.Equal(t, len(tt.result) == 1, publication.Field("result", "at") == nil)
			require.DeepEqual(t, tt.dispatch, publication.Field("origin_dispatch"))
			require.Equal(t, tt.cause, publication.Field("closed", "cause"))
			require.Equal(t, tt.errorType, publication.ErrorType)
			require.Equal(t, true, publication.Field("recipient_count") == nil)
			require.DeepEqual(t, notExposed, publication.Field("sizes", "ssz_bytes"))
			require.DeepEqual(t, notExposed, publication.Field("sizes", "compressed_payload_bytes"))
			mono(t, publication.Field("handoff"))
			mono(t, publication.Field("invoked"))
			completed := teltest.Of(records, "pq.duty_completed")
			if tt.duty == "" {
				require.Equal(t, 0, len(completed))
				return
			}
			require.Equal(t, 1, len(completed))
			require.Equal(t, tt.duty, completed[0].Field("outcome"))
			require.Equal(t, publication.Field("publication", "id"), completed[0].Field("publication", "id"))
		})
	}
}

func TestWaggle_NoGossipsubRecords(t *testing.T) {
	c := start(t, true)
	require.Equal(t, true, Receive(testTopic, []byte{1, 2, 3}, 100) == nil)
	records := c.Records()
	require.Equal(t, 1, len(records))
	require.Equal(t, "pq.context", records[0].Event)
}

func TestGossipsub_Unchanged(t *testing.T) {
	c := start(t, false)
	signed := testAggregate()
	gossipID := []byte{0xde, 0xad, 0xbe, 0xef}
	message := map[string]any{"topic": testTopic, "transport": "gossipsub", "gossip_message_id": "0xdeadbeef"}

	TrafficJoin(testTopic)
	t.Cleanup(func() { TrafficLeave(testTopic) })
	// The bucket a topic was joined in is not observed from its start, so it is reported as not observed.
	time.Sleep(110 * time.Millisecond)
	TrafficRX(testTopic, 700)
	TrafficTX(testTopic, 300)

	attempt := Receive(testTopic, gossipID, 900)
	attempt.Decoded(signed)
	attempt.Started()
	attempt.Finished()
	attempt.Hold(signed)
	Held(signed).Pooled(true, nil)
	require.DeepEqual(t, Message{Topic: testTopic, GossipID: "0xdeadbeef"}, attempt.Origin().Message)
	// A redelivery is a new attempt on the first receipt.
	Receive(testTopic, gossipID, 900).Ignored()

	payload := make([]byte, 900)
	ctx, publish := WithPublish(t.Context())
	publish.Before(testTopic, payload, 2)
	PublishValidated(payload, string(gossipID))
	publish.After(nil)
	AggregatePublished(ctx, publish, signed)

	// The traffic window closes on the next second of the process clock.
	time.Sleep(1200 * time.Millisecond)
	Stop()
	records := c.Records()

	transports := one(t, records, "pq.context").Field("aggregate_transports").(map[string]any)
	require.Equal(t, 1, len(transports))
	gossipsub := transports["gossipsub"].(map[string]any)
	require.Equal(t, gossipIdentityRule, gossipsub["identity_rule"])
	require.Equal(t, 4, len(gossipsub))
	require.Equal(t, "not_applicable", gossipsub["incomplete_receive"].(map[string]any)["coverage"])

	receipt := one(t, records, "pq.aggregate_received")
	require.DeepEqual(t, message, receipt.Field("message"))
	require.Equal(t, 3, len(receipt.Data))

	processed := teltest.Of(records, "pq.aggregate_processed")
	require.Equal(t, 2, len(processed))
	require.DeepEqual(t, message, processed[0].Field("message"))
	require.Equal(t, receipt.Field("attempt", "id"), processed[1].Field("receipt_attempt", "id"))
	require.Equal(t, int64(signed.SizeSSZ()), processed[0].Field("sizes", "ssz_bytes"))
	require.Equal(t, int64(900), processed[0].Field("sizes", "compressed_payload_bytes"))

	publication := one(t, records, "pq.aggregate_publication")
	require.DeepEqual(t, message, publication.Field("message"))
	require.Equal(t, "accepted", publication.Field("result", "outcome"))
	require.Equal(t, "none", publication.Field("result", "reason"))
	require.DeepEqual(t, notExposed, publication.Field("origin_dispatch"))
	require.Equal(t, "resolved", publication.Field("closed", "cause"))
	require.Equal(t, int64(900), publication.Field("sizes", "compressed_payload_bytes"))

	var rx, tx int64
	for _, window := range teltest.Of(records, "pq.aggregate_traffic") {
		require.Equal(t, testTopic, window.Field("topic"))
		require.Equal(t, "compressed", window.Field("rx_scope", "payload_encoding"))
		for _, bucket := range window.Field("buckets").([]any) {
			fields := bucket.(map[string]any)
			if count, ok := fields["rx"].(map[string]any)["payload_bytes"].(int64); ok {
				rx += count
			}
			if count, ok := fields["tx"].(map[string]any)["payload_bytes"].(int64); ok {
				tx += count
			}
		}
	}
	require.Equal(t, int64(700), rx)
	require.Equal(t, int64(300), tx)
}
