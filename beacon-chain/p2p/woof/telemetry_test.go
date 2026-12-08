package woof

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/pq"
	pqtel "github.com/OffchainLabs/prysm/v7/monitoring/telemetry/pq"
	teltest "github.com/OffchainLabs/prysm/v7/monitoring/telemetry/testing"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/libp2p/go-libp2p/core/peer"
)

const (
	receivedEvent   = "pq.aggregate_received"
	incompleteEvent = "pq.aggregate_receive_incomplete"
)

func startTelemetry(t *testing.T) *teltest.Capture {
	c := teltest.NewCapture(t)
	pqtel.DeclareWaggle(time.Hour, time.Hour)
	pqtel.Start(c.Emitter, pqtel.Context{Network: "test", GenesisValidatorsRoot: [32]byte{1}, GenesisTime: time.Now().Add(-time.Hour), SlotDuration: 4 * time.Second, ClientCommit: "test"})
	t.Cleanup(pqtel.Stop)
	return c
}

func (f *fixture) message() map[string]any {
	return map[string]any{
		"topic":            testTopic,
		"transport":        "waggle",
		"slot":             int64(f.signed.Message.Aggregate.Data.Slot),
		"aggregator_index": int64(f.signed.Message.AggregatorIndex),
		"woof_header_root": fmt.Sprintf("%#x", f.key[16:]),
	}
}

func monoOf(t *testing.T, point any) int64 {
	t.Helper()
	fields, ok := point.(map[string]any)
	require.Equal(t, true, ok, "not a point: %v", point)
	var ns int64
	_, err := fmt.Sscan(fmt.Sprint(fields["mono_ns"]), &ns)
	require.NoError(t, err, "point without a time: %v", point)
	return ns
}

func TestTelemetry_CompleteReceipt(t *testing.T) {
	const p1 = peer.ID("p1")
	c := startTelemetry(t)
	backend := newFakeBackend()
	e := New(testConfig(), &recordingTransport{peers: []peer.ID{p1}}, backend)
	t.Cleanup(e.Close)
	f := newFixture(t, 10, 3, 200000)

	e.Receive(testTopic, p1, f.piece(t, 0, true))
	_, _ = held(e, f)
	require.Equal(t, 0, len(teltest.Of(c.Records(), receivedEvent)), "a receipt before the aggregate was rebuilt")

	time.Sleep(5 * time.Millisecond)
	for i := 1; i < pq.TotalProofChunks; i++ {
		e.Receive(testTopic, p1, f.piece(t, i, false))
	}

	var got *Aggregate
	select {
	case got = <-backend.processed:
	case <-time.After(10 * time.Second):
		t.Fatal("aggregate not rebuilt")
	}
	require.NotNil(t, got.Receipt)

	records := c.Records()
	require.Equal(t, 0, len(teltest.Of(records, incompleteEvent)))
	received := teltest.Of(records, receivedEvent)
	require.Equal(t, 1, len(received))
	r := received[0]
	require.DeepEqual(t, f.message(), r.Field("message"))
	require.NotNil(t, r.Field("tracking"))

	first := monoOf(t, r.Field("waggle_progress", "first_valid_piece"))
	ready := monoOf(t, r.Field("reconstruction_ready"))
	complete := monoOf(t, r.Field("received"))
	require.Equal(t, true, first+int64(5*time.Millisecond) <= ready, "readiness is not the retention of the last chunk")
	require.Equal(t, true, ready <= complete, "complete receipt before readiness")
	require.Equal(t, true, monoOf(t, r.Field("waggle_progress", "header_ready")) <= first)

	offsets := r.Field("waggle_progress", "piece_offsets_us").([]any)
	require.Equal(t, pq.TotalProofChunks, len(offsets))
	require.Equal(t, int64(0), offsets[0])
	for i, offset := range offsets {
		require.Equal(t, true, offset.(int64) <= (ready-first)/1000, "chunk %d retained after readiness", i)
	}
}

func TestTelemetry_Incomplete(t *testing.T) {
	const p1 = peer.ID("p1")

	setup := func(t *testing.T) (*teltest.Capture, *Engine, *fakeBackend) {
		c := startTelemetry(t)
		backend := newFakeBackend()
		e := New(testConfig(), &recordingTransport{peers: []peer.ID{p1}}, backend)
		t.Cleanup(e.Close)
		return c, e, backend
	}

	incomplete := func(t *testing.T, c *teltest.Capture, f *fixture, outcome, reason, errorType string) teltest.Record {
		t.Helper()
		records := c.Records()
		require.Equal(t, 0, len(teltest.Of(records, receivedEvent)))
		closed := teltest.Of(records, incompleteEvent)
		require.Equal(t, 1, len(closed))
		r := closed[0]
		require.DeepEqual(t, f.message(), r.Field("message"))
		require.Equal(t, outcome, r.Field("outcome"))
		require.Equal(t, reason, r.Field("reason"))
		require.Equal(t, errorType, r.ErrorType)
		require.NotNil(t, r.Field("tracking"))
		return r
	}

	t.Run("tracking window ends with chunks missing", func(t *testing.T) {
		c, e, _ := setup(t)
		f := newFixture(t, 10, 3, 200000)

		e.Receive(testTopic, p1, f.piece(t, 0, true))
		e.Receive(testTopic, p1, f.piece(t, 7, false))
		inLoop(e, func() { e.tick(time.Now().Add(2 * time.Minute)) })

		r := incomplete(t, c, f, "expired", "timeout", "timeout")
		require.DeepEqual(t, map[string]any{"missing": "not_reached"}, r.Field("reconstruction_ready"))
		offsets := r.Field("waggle_progress", "piece_offsets_us").([]any)
		require.Equal(t, int64(0), offsets[0])
		require.Equal(t, true, offsets[7].(int64) < 4294967295)
		require.Equal(t, int64(4294967295), offsets[1])
	})

	t.Run("header of another aggregate of the aggregator", func(t *testing.T) {
		c, e, _ := setup(t)
		announced, kept := newFixture(t, 10, 3, 200000), newFixture(t, 10, 3, 100000)
		require.NotEqual(t, announced.key, kept.key)

		e.Receive(testTopic, p1, announced.metadata(t, 0b11, 0))
		e.Receive(testTopic, p1, kept.piece(t, 0, true))
		_, tracked := held(e, announced)
		require.Equal(t, false, tracked)

		r := incomplete(t, c, announced, "expired", "evicted", "evicted")
		require.DeepEqual(t, map[string]any{"missing": "not_reached"}, r.Field("waggle_progress", "header_ready"))
		require.DeepEqual(t, map[string]any{"missing": "not_reached"}, r.Field("waggle_progress", "first_valid_piece"))
	})

	t.Run("proof that does not rebuild", func(t *testing.T) {
		c, e, backend := setup(t)
		f := newFixture(t, 10, 3, 200000)

		e.Receive(testTopic, p1, f.piece(t, 0, true))
		for i := 1; i < pq.TotalProofChunks-1; i++ {
			e.Receive(testTopic, p1, f.piece(t, i, false))
		}
		inLoop(e, func() {
			e.aggregates[f.key].chunks[5] = &ethpb.ProofChunk{Chunk: []byte{1}}
		})
		e.Receive(testTopic, p1, f.piece(t, pq.TotalProofChunks-1, false))
		_, _ = held(e, f)

		r := incomplete(t, c, f, "failed", "assembly_error", "assembly_error")
		require.Equal(t, true, monoOf(t, r.Field("reconstruction_ready")) <= monoOf(t, r.Field("terminal")))
		require.Equal(t, 0, len(backend.processed))
	})

	t.Run("replaced by the aggregate of the node", func(t *testing.T) {
		c, e, _ := setup(t)
		f := newFixture(t, 10, 3, 1000)

		e.Receive(testTopic, p1, f.metadata(t, 0b11, 0))
		_, tracked := held(e, f)
		require.Equal(t, true, tracked)
		_, err := e.Publish(context.Background(), testTopic, f.signed)
		require.NoError(t, err)

		incomplete(t, c, f, "cancelled", "cancelled", "")
	})

	t.Run("rejected chunk leaves the tracker open", func(t *testing.T) {
		c, e, _ := setup(t)
		f := newFixture(t, 10, 3, 200000)

		e.Receive(testTopic, p1, f.piece(t, 0, true))
		bad := &ethpb.AggregatePiece{Chunk: &ethpb.ProofChunk{Index: f.chunks[1].Index, Chunk: []byte{1}, ChunkInclusionProof: f.chunks[1].ChunkInclusionProof}}
		msg, err := encodeMessage(f.key, nil, bad)
		require.NoError(t, err)
		e.Receive(testTopic, p1, msg)
		have, tracked := held(e, f)
		require.Equal(t, true, tracked)
		require.Equal(t, chunkSet(1), have)

		records := c.Records()
		require.Equal(t, 0, len(teltest.Of(records, incompleteEvent)))
		require.Equal(t, 0, len(teltest.Of(records, receivedEvent)))
	})
}

func TestTelemetry_Disabled(t *testing.T) {
	const p1 = peer.ID("p1")
	backend := newFakeBackend()
	e := New(testConfig(), &recordingTransport{peers: []peer.ID{p1}}, backend)
	t.Cleanup(e.Close)
	f := newFixture(t, 10, 3, 200000)

	for i := range pq.TotalProofChunks {
		e.Receive(testTopic, p1, f.piece(t, i, i == 0))
	}

	select {
	case got := <-backend.processed:
		require.Equal(t, true, got.Receipt == nil)
	case <-time.After(10 * time.Second):
		t.Fatal("aggregate not rebuilt")
	}
}
