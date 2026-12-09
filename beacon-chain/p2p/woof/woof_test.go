package woof

import (
	"bytes"
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/OffchainLabs/go-bitfield"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/pq"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/golang/snappy"
	"github.com/libp2p/go-libp2p/core/peer"
	wagglepb "github.com/sukunrt/go-waggle/pb"
)

const testTopic = "/eth2/01020304/beacon_aggregate_and_proof/ssz_snappy" // Topic of the tests.

type (
	// fakeBackend is a Backend whose checks return preset errors, and that records processed aggregates and penalties.
	fakeBackend struct {
		mu        sync.Mutex
		idErr     error           // Error of ValidateAggregateID.
		headerErr error           // Error of ValidateHeader.
		window    time.Duration   // Tracking window, from now.
		processed chan *Aggregate // Processed aggregates.
		penalized []peer.ID       // Penalized peers.
	}

	// sentMessage is a message a recordingTransport sent.
	sentMessage struct {
		to  peer.ID
		msg *message
	}

	// recordingTransport is a Transport that records the messages sent, decoded.
	recordingTransport struct {
		mu    sync.Mutex
		peers []peer.ID
		sent  []sentMessage
	}

	// network connects engines in memory. Messages of a link are delivered in order.
	network struct {
		mu      sync.Mutex
		engines map[peer.ID]*Engine
		links   map[[2]peer.ID]chan *wagglepb.ObjectPieces
		ctx     context.Context
	}

	// networkTransport is the Transport of a node of a network.
	networkTransport struct {
		net       *network
		self      peer.ID
		neighbors []peer.ID
	}

	// fixture is a signed aggregate split into chunks, and the messages that carry it.
	fixture struct {
		signed *ethpb.SignedAggregateAttestationAndProofPQ
		header *ethpb.SignedAggregateHeaderPQ
		key    aggregateKey
		chunks []*ethpb.ProofChunk
		root   [32]byte
	}
)

// newFakeBackend returns a backend that accepts everything, with a tracking window of one minute.
func newFakeBackend() *fakeBackend {
	return &fakeBackend{window: time.Minute, processed: make(chan *Aggregate, 64)}
}

// ValidateAggregateID returns b.idErr.
func (b *fakeBackend) ValidateAggregateID(context.Context, string, *ethpb.AggregateID) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.idErr
}

// ValidateHeader returns b.headerErr.
func (b *fakeBackend) ValidateHeader(context.Context, *ethpb.SignedAggregateHeaderPQ) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.headerErr
}

// TrackingEnd returns b.window from now.
func (b *fakeBackend) TrackingEnd(primitives.Slot) time.Time {
	b.mu.Lock()
	defer b.mu.Unlock()

	return time.Now().Add(b.window)
}

// ProcessAggregate records aggregate.
func (b *fakeBackend) ProcessAggregate(_ context.Context, aggregate *Aggregate) error {
	b.processed <- aggregate

	return nil
}

// Penalize records p.
func (b *fakeBackend) Penalize(p peer.ID, _ error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	b.penalized = append(b.penalized, p)
}

// penalties returns the penalized peers.
func (b *fakeBackend) penalties() []peer.ID {
	b.mu.Lock()
	defer b.mu.Unlock()

	return slicesClone(b.penalized)
}

// Peers returns t.peers.
func (t *recordingTransport) Peers(string) []peer.ID {
	t.mu.Lock()
	defer t.mu.Unlock()

	return slicesClone(t.peers)
}

// Send records msg, decoded.
func (t *recordingTransport) Send(p peer.ID, _ string, msg *wagglepb.ObjectPieces) error {
	decoded, err := decodeMessage(msg)
	if err != nil {
		return err
	}

	t.mu.Lock()
	defer t.mu.Unlock()

	t.sent = append(t.sent, sentMessage{to: p, msg: decoded})

	return nil
}

// sentTo returns the messages sent to p, and forgets them.
func (t *recordingTransport) sentTo(p peer.ID) []*message {
	t.mu.Lock()
	defer t.mu.Unlock()

	msgs, rest := make([]*message, 0), make([]sentMessage, 0)
	for _, s := range t.sent {
		if s.to == p {
			msgs = append(msgs, s.msg)
			continue
		}

		rest = append(rest, s)
	}

	t.sent = rest

	return msgs
}

// Peers returns the neighbors of the node.
func (t *networkTransport) Peers(string) []peer.ID {
	return t.neighbors
}

// Send queues msg on the link from the node to p.
func (t *networkTransport) Send(p peer.ID, topic string, msg *wagglepb.ObjectPieces) error {
	t.net.link(t.self, p, topic) <- msg

	return nil
}

// link returns the queue of the link from one node to another, started on first use.
func (n *network) link(from, to peer.ID, topic string) chan *wagglepb.ObjectPieces {
	n.mu.Lock()
	defer n.mu.Unlock()

	key := [2]peer.ID{from, to}
	if ch, ok := n.links[key]; ok {
		return ch
	}

	ch := make(chan *wagglepb.ObjectPieces, 4096)
	n.links[key] = ch
	target := n.engines[to]

	go func() {
		for {
			select {
			case msg := <-ch:
				target.Receive(topic, from, msg)
			case <-n.ctx.Done():
				return
			}
		}
	}()

	return ch
}

// slicesClone returns a copy of s.
func slicesClone[T any](s []T) []T {
	return append(make([]T, 0, len(s)), s...)
}

// testConfig returns a configuration whose timers do not fire during a test.
func testConfig() Config {
	cfg := DefaultConfig()
	cfg.PushPhase = time.Hour
	cfg.RequestDelay = time.Hour
	cfg.TickInterval = time.Hour

	return cfg
}

// newFixture returns an aggregate of aggregator at slot, with a proof of proofSize bytes.
func newFixture(t *testing.T, slot primitives.Slot, aggregator primitives.ValidatorIndex, proofSize int) *fixture {
	proof := make([]byte, proofSize)
	for i := range proof {
		proof[i] = byte(i*13 + int(aggregator))
	}

	signed := &ethpb.SignedAggregateAttestationAndProofPQ{
		Message: &ethpb.AggregateAttestationAndProofPQ{
			AggregatorIndex: aggregator,
			Aggregate: &ethpb.AttestationPQ{
				AggregationBits: bitfield.NewBitlist(8),
				Data: &ethpb.AttestationData{
					Slot:            slot,
					BeaconBlockRoot: make([]byte, 32),
					Source:          &ethpb.Checkpoint{Root: make([]byte, 32)},
					Target:          &ethpb.Checkpoint{Root: make([]byte, 32)},
				},
				CommitteeBits: ethpb.NewCommitteeBitsPQ(),
			},
			Proof: proof,
		},
		Signature: make([]byte, 2404),
	}

	header := &ethpb.SignedAggregateHeaderPQ{Message: pq.AggregateHeader(signed.Message), Signature: signed.Signature}
	headerRoot, err := header.Message.HashTreeRoot()
	require.NoError(t, err)
	raw, err := (&ethpb.AggregateID{Slot: slot, AggregatorIndex: aggregator, HeaderRoot: headerRoot[:]}).MarshalSSZ()
	require.NoError(t, err)

	chunks, root := pq.ComputeProofChunkMessages(proof)
	return &fixture{signed: signed, header: header, key: aggregateKey(raw), chunks: chunks, root: root}
}

// piece returns a message carrying chunk i, with the header if withHeader.
func (f *fixture) piece(t *testing.T, i int, withHeader bool) *wagglepb.ObjectPieces {
	piece := &ethpb.AggregatePiece{Chunk: f.chunks[i]}
	if withHeader {
		piece.SignedHeader = []*ethpb.SignedAggregateHeaderPQ{f.header}
	}

	msg, err := encodeMessage(f.key, nil, piece)
	require.NoError(t, err)
	return msg
}

// metadata returns a message carrying have and request.
func (f *fixture) metadata(t *testing.T, have, request chunkSet) *wagglepb.ObjectPieces {
	msg, err := encodeMessage(f.key, &ethpb.ProofChunkMetadata{Have: have.bitvector(), Request: request.bitvector()}, nil)
	require.NoError(t, err)
	return msg
}

// inLoop runs f on the loop of e, after the events queued before, and waits for it.
func inLoop(e *Engine, f func()) {
	done := make(chan struct{})
	e.queue(func() {
		f()
		close(done)
	})
	<-done
}

// held returns the chunks e holds of the aggregate of f, and whether it tracks it.
func held(e *Engine, f *fixture) (chunkSet, bool) {
	have, tracked := chunkSet(0), false
	inLoop(e, func() {
		agg, ok := e.aggregates[f.key]
		if ok {
			have, tracked = agg.have, true
		}
	})

	return have, tracked
}

// TestDecodeMessage checks the decoding of messages, and their limits.
func TestDecodeMessage(t *testing.T) {
	f := newFixture(t, 10, 3, 200000)

	t.Run("round trip", func(t *testing.T) {
		piece := &ethpb.AggregatePiece{SignedHeader: []*ethpb.SignedAggregateHeaderPQ{f.header}, Chunk: f.chunks[5]}
		metadata := &ethpb.ProofChunkMetadata{Have: chunkSet(0b101).bitvector(), Request: chunkSet(0b10).bitvector()}
		msg, err := encodeMessage(f.key, metadata, piece)
		require.NoError(t, err)
		require.Equal(t, true, len(msg.Pieces) <= MaxMessageSize)

		decoded, err := decodeMessage(msg)
		require.NoError(t, err)
		require.Equal(t, f.key, decoded.key)
		require.Equal(t, primitives.Slot(10), decoded.id.Slot)
		require.DeepEqual(t, metadata, decoded.metadata)
		require.DeepEqual(t, piece, decoded.piece)
	})

	t.Run("largest piece", func(t *testing.T) {
		require.Equal(t, 23276, maxPieceLength)
	})

	t.Run("short object ID", func(t *testing.T) {
		_, err := decodeMessage(&wagglepb.ObjectPieces{ObjectID: f.key[:47], PiecesMetadata: []byte{}})
		require.ErrorIs(t, err, ErrReject)
	})

	t.Run("malformed metadata", func(t *testing.T) {
		_, err := decodeMessage(&wagglepb.ObjectPieces{ObjectID: f.key[:], PiecesMetadata: make([]byte, 15)})
		require.ErrorIs(t, err, ErrReject)
	})

	t.Run("piece too large before decompression", func(t *testing.T) {
		pieces := snappy.Encode(nil, make([]byte, maxPieceLength+1))
		_, err := decodeMessage(&wagglepb.ObjectPieces{ObjectID: f.key[:], Pieces: pieces})
		require.ErrorIs(t, err, ErrReject)
	})

	t.Run("message too large", func(t *testing.T) {
		_, err := decodeMessage(&wagglepb.ObjectPieces{ObjectID: f.key[:], Pieces: make([]byte, MaxMessageSize)})
		require.ErrorIs(t, err, ErrReject)
	})

	t.Run("not snappy", func(t *testing.T) {
		_, err := decodeMessage(&wagglepb.ObjectPieces{ObjectID: f.key[:], Pieces: []byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff}})
		require.ErrorIs(t, err, ErrReject)
	})

	t.Run("piece without chunk", func(t *testing.T) {
		_, err := decodeMessage(&wagglepb.ObjectPieces{ObjectID: f.key[:], Pieces: snappy.Encode(nil, []byte{1, 2, 3})})
		require.ErrorIs(t, err, ErrReject)
	})
}

// TestChunkSet checks the conversion of chunk sets to SSZ bitvectors.
func TestChunkSet(t *testing.T) {
	t.Run("bit order", func(t *testing.T) {
		set := chunkSet(0).with(0).with(9).with(63)
		bv := set.bitvector()
		require.Equal(t, true, bv.BitAt(0))
		require.Equal(t, true, bv.BitAt(9))
		require.Equal(t, true, bv.BitAt(63))
		require.Equal(t, uint64(3), bv.Count())
		require.Equal(t, set, chunkSetOf(bv))
		require.DeepEqual(t, []int{0, 9, 63}, set.indices())
	})

	t.Run("malformed bitvector", func(t *testing.T) {
		require.Equal(t, chunkSet(0), chunkSetOf(bitfield.Bitvector64{1}))
	})
}

// TestHandleMessage checks the validation of received messages, and what the node does with valid ones.
func TestHandleMessage(t *testing.T) {
	const (
		p1 = peer.ID("p1")
		p2 = peer.ID("p2")
		p3 = peer.ID("p3")
	)

	// setup returns an engine whose transport knows p1, p2 and p3.
	setup := func(t *testing.T, cfg Config) (*Engine, *fakeBackend, *recordingTransport) {
		backend, transport := newFakeBackend(), &recordingTransport{peers: []peer.ID{p1, p2, p3}}
		e := New(cfg, transport, backend)
		t.Cleanup(e.Close)
		return e, backend, transport
	}

	t.Run("chunk with header kept and pushed", func(t *testing.T) {
		e, backend, transport := setup(t, testConfig())
		f := newFixture(t, 10, 3, 200000)

		e.Receive(testTopic, p1, f.piece(t, 4, true))
		have, _ := held(e, f)
		require.Equal(t, chunkSet(0).with(4), have)
		require.Equal(t, 0, len(backend.penalties()))

		// The chunk goes to the two peers not known to hold it, with the header.
		require.Equal(t, 0, len(transport.sentTo(p1)))
		for _, p := range []peer.ID{p2, p3} {
			msgs := transport.sentTo(p)
			require.Equal(t, 1, len(msgs))
			require.Equal(t, 1, len(msgs[0].piece.SignedHeader))
		}
	})

	t.Run("no push after the push phase", func(t *testing.T) {
		cfg := testConfig()
		cfg.PushPhase = 0
		e, _, transport := setup(t, cfg)
		f := newFixture(t, 10, 3, 200000)

		e.Receive(testTopic, p1, f.piece(t, 4, true))
		_, _ = held(e, f)
		require.Equal(t, 0, len(transport.sentTo(p2))+len(transport.sentTo(p3)))
	})

	t.Run("chunk without header ignored", func(t *testing.T) {
		e, backend, _ := setup(t, testConfig())
		f := newFixture(t, 10, 3, 200000)

		e.Receive(testTopic, p1, f.piece(t, 4, false))
		have, tracked := held(e, f)
		require.Equal(t, true, tracked)
		require.Equal(t, chunkSet(0), have)
		require.Equal(t, 0, len(backend.penalties()))
	})

	t.Run("header of another aggregate rejected", func(t *testing.T) {
		e, backend, _ := setup(t, testConfig())
		f, other := newFixture(t, 10, 3, 200000), newFixture(t, 10, 3, 1000)

		piece := &ethpb.AggregatePiece{SignedHeader: []*ethpb.SignedAggregateHeaderPQ{other.header}, Chunk: other.chunks[0]}
		msg, err := encodeMessage(f.key, nil, piece)
		require.NoError(t, err)
		e.Receive(testTopic, p1, msg)
		have, _ := held(e, f)
		require.Equal(t, chunkSet(0), have)
		require.DeepEqual(t, []peer.ID{p1}, backend.penalties())
	})

	t.Run("invalid header rejected", func(t *testing.T) {
		e, backend, _ := setup(t, testConfig())
		backend.headerErr = fmt.Errorf("%w: bad signature", ErrReject)
		f := newFixture(t, 10, 3, 200000)

		e.Receive(testTopic, p1, f.piece(t, 4, true))
		have, _ := held(e, f)
		require.Equal(t, chunkSet(0), have)
		require.DeepEqual(t, []peer.ID{p1}, backend.penalties())
	})

	t.Run("invalid aggregate ID rejected", func(t *testing.T) {
		e, backend, _ := setup(t, testConfig())
		backend.idErr = fmt.Errorf("%w: not an aggregator", ErrReject)
		f := newFixture(t, 10, 3, 200000)

		e.Receive(testTopic, p1, f.piece(t, 4, true))
		_, tracked := held(e, f)
		require.Equal(t, false, tracked)
		require.DeepEqual(t, []peer.ID{p1}, backend.penalties())
	})

	t.Run("expired aggregate ignored", func(t *testing.T) {
		e, backend, _ := setup(t, testConfig())
		backend.window = -time.Second
		f := newFixture(t, 10, 3, 200000)

		e.Receive(testTopic, p1, f.piece(t, 4, true))
		_, tracked := held(e, f)
		require.Equal(t, false, tracked)
		require.Equal(t, 0, len(backend.penalties()))
	})

	t.Run("chunk index beyond the tree rejected", func(t *testing.T) {
		e, backend, _ := setup(t, testConfig())
		f := newFixture(t, 10, 3, 200000)
		f.chunks[6].Index = []byte{70}

		e.Receive(testTopic, p1, f.piece(t, 6, true))
		have, _ := held(e, f)
		require.Equal(t, chunkSet(0), have)
		require.DeepEqual(t, []peer.ID{p1}, backend.penalties())
	})

	t.Run("invalid inclusion proof rejected and header not kept", func(t *testing.T) {
		e, backend, _ := setup(t, testConfig())
		f := newFixture(t, 10, 3, 200000)
		f.chunks[6].Chunk = bytes.Clone(f.chunks[6].Chunk)
		f.chunks[6].Chunk[0] ^= 1

		e.Receive(testTopic, p1, f.piece(t, 6, true))
		e.Receive(testTopic, p2, f.piece(t, 7, false))
		have, _ := held(e, f)
		require.Equal(t, chunkSet(0), have)
		require.DeepEqual(t, []peer.ID{p1}, backend.penalties())
	})

	t.Run("chunk sent twice rejected", func(t *testing.T) {
		e, backend, _ := setup(t, testConfig())
		f := newFixture(t, 10, 3, 200000)

		e.Receive(testTopic, p1, f.piece(t, 4, true))
		e.Receive(testTopic, p1, f.piece(t, 4, false))
		e.Receive(testTopic, p2, f.piece(t, 4, false))
		_, _ = held(e, f)
		require.DeepEqual(t, []peer.ID{p1}, backend.penalties())
	})

	t.Run("other aggregate of the same aggregator ignored once a header is held", func(t *testing.T) {
		e, backend, _ := setup(t, testConfig())
		f, other := newFixture(t, 10, 3, 200000), newFixture(t, 10, 3, 1000)

		e.Receive(testTopic, p1, f.piece(t, 4, true))
		e.Receive(testTopic, p2, other.piece(t, 0, true))
		_, tracked := held(e, other)
		require.Equal(t, false, tracked)
		require.Equal(t, 0, len(backend.penalties()))
	})

	t.Run("one headerless aggregate per peer, aggregator and slot", func(t *testing.T) {
		e, _, _ := setup(t, testConfig())
		f, other := newFixture(t, 10, 3, 200000), newFixture(t, 10, 3, 1000)

		e.Receive(testTopic, p1, f.metadata(t, 1, 0))
		e.Receive(testTopic, p1, other.metadata(t, 1, 0))
		_, tracked := held(e, f)
		require.Equal(t, false, tracked)
		_, tracked = held(e, other)
		require.Equal(t, true, tracked)
	})

	t.Run("have dropping chunks rejected", func(t *testing.T) {
		e, backend, _ := setup(t, testConfig())
		f := newFixture(t, 10, 3, 200000)

		e.Receive(testTopic, p1, f.metadata(t, 0b11, 0))
		e.Receive(testTopic, p1, f.metadata(t, 0b01, 0))
		_, _ = held(e, f)
		require.DeepEqual(t, []peer.ID{p1}, backend.penalties())
	})

	t.Run("request of an announced chunk rejected", func(t *testing.T) {
		e, backend, _ := setup(t, testConfig())
		f := newFixture(t, 10, 3, 200000)

		e.Receive(testTopic, p1, f.metadata(t, 0b01, 0b01))
		_, _ = held(e, f)
		require.DeepEqual(t, []peer.ID{p1}, backend.penalties())
	})

	t.Run("requests served once, the header with the first chunk only", func(t *testing.T) {
		cfg := testConfig()
		cfg.PushPhase = 0
		e, backend, transport := setup(t, cfg)
		f := newFixture(t, 10, 3, 200000)

		e.Receive(testTopic, p1, f.piece(t, 0, true))
		e.Receive(testTopic, p1, f.piece(t, 1, false))
		e.Receive(testTopic, p2, f.metadata(t, 0, 0b01))
		e.Receive(testTopic, p2, f.metadata(t, 0, 0b11))
		_, _ = held(e, f)

		msgs := transport.sentTo(p2)
		require.Equal(t, 2, len(msgs))
		require.DeepEqual(t, []byte{0}, msgs[0].piece.Chunk.Index)
		require.Equal(t, 1, len(msgs[0].piece.SignedHeader))
		require.DeepEqual(t, []byte{1}, msgs[1].piece.Chunk.Index)
		require.Equal(t, 0, len(msgs[1].piece.SignedHeader))
		require.Equal(t, 0, len(backend.penalties()))
	})

	t.Run("every chunk rebuilds the aggregate", func(t *testing.T) {
		e, backend, _ := setup(t, testConfig())
		f := newFixture(t, 10, 3, 200001)

		e.Receive(testTopic, p1, f.piece(t, 0, true))
		for i := 1; i < pq.TotalProofChunks; i++ {
			e.Receive(testTopic, p1, f.piece(t, i, false))
		}

		select {
		case got := <-backend.processed:
			require.DeepEqual(t, f.signed, got.Signed)
			require.DeepEqual(t, f.key[:], got.ID)
			require.Equal(t, testTopic, got.Topic)
			require.Equal(t, p1, got.From)
			require.Equal(t, false, got.FirstChunk.IsZero())
			require.Equal(t, true, got.Bytes > 0)
		case <-time.After(5 * time.Second):
			t.Fatal("aggregate not processed")
		}
	})
}

// TestTick checks the timers of the engine: announcements, requests and expiry.
func TestTick(t *testing.T) {
	const (
		p1 = peer.ID("p1")
		p2 = peer.ID("p2")
	)

	t.Run("announces once per change", func(t *testing.T) {
		transport := &recordingTransport{peers: []peer.ID{p1, p2}}
		cfg := testConfig()
		cfg.PushPhase = 0
		e := New(cfg, transport, newFakeBackend())
		t.Cleanup(e.Close)
		f := newFixture(t, 10, 3, 200000)

		e.Receive(testTopic, p1, f.piece(t, 0, true))
		e.Receive(testTopic, p1, f.piece(t, 1, false))
		inLoop(e, func() { e.tick(time.Now().Add(time.Second)) })
		inLoop(e, func() { e.tick(time.Now().Add(2 * time.Second)) })

		for _, p := range []peer.ID{p1, p2} {
			msgs := transport.sentTo(p)
			require.Equal(t, 1, len(msgs))
			require.Equal(t, chunkSet(0b11), chunkSetOf(msgs[0].metadata.Have))
		}
	})

	t.Run("no announcement to a peer that holds every chunk", func(t *testing.T) {
		transport := &recordingTransport{peers: []peer.ID{p1, p2}}
		cfg := testConfig()
		cfg.PushPhase = 0
		e := New(cfg, transport, newFakeBackend())
		t.Cleanup(e.Close)
		f := newFixture(t, 10, 3, 200000)

		// p1 holds every chunk. p2 holds chunk 0 only, the same chunk as the node, and still gets the announcement.
		e.Receive(testTopic, p1, f.metadata(t, allChunks, 0))
		e.Receive(testTopic, p2, f.piece(t, 0, true))
		inLoop(e, func() { e.tick(time.Now().Add(time.Second)) })

		require.Equal(t, 0, len(transport.sentTo(p1)))
		toP2 := transport.sentTo(p2)
		require.Equal(t, 1, len(toP2))
		require.Equal(t, chunkSet(0b01), chunkSetOf(toP2[0].metadata.Have))
	})

	t.Run("requests the rarest chunks, one per peer, and retries after a timeout", func(t *testing.T) {
		transport := &recordingTransport{peers: []peer.ID{p1, p2}}
		cfg := testConfig()
		cfg.RequestDelay = 0
		e := New(cfg, transport, newFakeBackend())
		t.Cleanup(e.Close)
		f := newFixture(t, 10, 3, 200000)

		e.Receive(testTopic, p1, f.metadata(t, 0b11, 0))
		e.Receive(testTopic, p2, f.metadata(t, 0b01, 0))
		_, _ = held(e, f)
		now := time.Now()
		inLoop(e, func() { e.tick(now) })

		// Chunk 1 only p1 has goes to p1. Chunk 0 goes to p2, as p1 has a request outstanding.
		toP1, toP2 := transport.sentTo(p1), transport.sentTo(p2)
		require.Equal(t, 1, len(toP1))
		require.Equal(t, chunkSet(0b10), chunkSetOf(toP1[0].metadata.Request))
		require.Equal(t, 1, len(toP2))
		require.Equal(t, chunkSet(0b01), chunkSetOf(toP2[0].metadata.Request))

		// Before the timeout, nothing is requested again. After it, the chunks are.
		inLoop(e, func() { e.tick(now.Add(100 * time.Millisecond)) })
		require.Equal(t, 0, len(transport.sentTo(p1))+len(transport.sentTo(p2)))
		inLoop(e, func() { e.tick(now.Add(2 * time.Second)) })
		require.Equal(t, 1, len(transport.sentTo(p1)))
		require.Equal(t, 1, len(transport.sentTo(p2)))
	})

	t.Run("no request before the request delay", func(t *testing.T) {
		transport := &recordingTransport{peers: []peer.ID{p1}}
		e := New(testConfig(), transport, newFakeBackend())
		t.Cleanup(e.Close)
		f := newFixture(t, 10, 3, 200000)

		e.Receive(testTopic, p1, f.metadata(t, 0b11, 0))
		inLoop(e, func() { e.tick(time.Now()) })
		require.Equal(t, 0, len(transport.sentTo(p1)))
	})

	t.Run("expired aggregates dropped", func(t *testing.T) {
		e := New(testConfig(), &recordingTransport{}, newFakeBackend())
		t.Cleanup(e.Close)
		f := newFixture(t, 10, 3, 200000)

		e.Receive(testTopic, p1, f.piece(t, 0, true))
		inLoop(e, func() { e.tick(time.Now().Add(2 * time.Minute)) })
		_, tracked := held(e, f)
		require.Equal(t, false, tracked)
		inLoop(e, func() {
			require.Equal(t, 0, len(e.held))
			require.Equal(t, 0, len(e.latest))
		})
	})
}

// TestPublish checks that a published aggregate reaches every node of a network, under both profiles.
func TestPublish(t *testing.T) {
	const nodes = 12

	pull := DefaultConfig()
	pushes := DefaultConfig()
	pushes.PushPhase, pushes.RequestDelay = 250*time.Millisecond, 100*time.Millisecond

	for name, cfg := range map[string]Config{"with pushes": pushes, "announce and pull": pull} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			net := &network{engines: make(map[peer.ID]*Engine), links: make(map[[2]peer.ID]chan *wagglepb.ObjectPieces), ctx: ctx}
			ids := make([]peer.ID, nodes)
			for i := range ids {
				ids[i] = peer.ID(fmt.Sprintf("node%d", i))
			}

			// A ring with chords: each node has 4 neighbors.
			backends := make([]*fakeBackend, nodes)
			for i, id := range ids {
				neighbors := []peer.ID{ids[(i+1)%nodes], ids[(i+nodes-1)%nodes], ids[(i+5)%nodes], ids[(i+nodes-5)%nodes]}
				backends[i] = newFakeBackend()
				e := New(cfg, &networkTransport{net: net, self: id, neighbors: neighbors}, backends[i])
				defer e.Close()
				net.engines[id] = e
			}

			f := newFixture(t, 10, 3, 200000)
			start := time.Now()
			id, err := net.engines[ids[0]].Publish(ctx, testTopic, f.signed)
			require.NoError(t, err)
			require.DeepEqual(t, f.key[:], id)

			for i := 1; i < nodes; i++ {
				select {
				case got := <-backends[i].processed:
					require.DeepEqual(t, f.signed, got.Signed)
				case <-time.After(10 * time.Second):
					t.Fatalf("node %d did not get the aggregate", i)
				}
			}

			t.Logf("every node got the aggregate in %s", time.Since(start))
			for i := range backends {
				require.Equal(t, 0, len(backends[i].penalties()), "node %d penalized a peer", i)
			}
		})
	}

	t.Run("publishing twice", func(t *testing.T) {
		e := New(testConfig(), &recordingTransport{}, newFakeBackend())
		defer e.Close()
		f := newFixture(t, 10, 3, 1000)

		_, err := e.Publish(context.Background(), testTopic, f.signed)
		require.NoError(t, err)
		_, err = e.Publish(context.Background(), testTopic, f.signed)
		require.ErrorIs(t, err, ErrAlreadyTracked)
	})
}
