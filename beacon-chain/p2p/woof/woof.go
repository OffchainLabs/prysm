// Package woof implements the dissemination of aggregates of EIP-8529 (WOOF) over Waggle.
//
// An aggregator splits the proof of its aggregate into chunks, and signs a header that commits to them.
// Nodes push, announce, request and serve the chunks of each aggregate they track, with the header going
// along with the first chunk a peer gets. Once a node holds every chunk, it rebuilds the aggregate and hands
// it over for the validation and processing of aggregates.
//
// Spec: https://github.com/kamilsa/EIPs/blob/1ba46bfcd991adc2824681677fc26e7747f55cf2/EIPS/eip-8529.md#networking
package woof

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/pq"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	pqtel "github.com/OffchainLabs/prysm/v7/monitoring/telemetry/pq"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/libp2p/go-libp2p/core/peer"
	wagglepb "github.com/sukunrt/go-waggle/pb"
)

const eventQueueSize = 1024 // Events queued for the loop before Receive blocks.

var (
	// ErrIgnore marks a message the node drops.
	ErrIgnore = errors.New("ignore")

	// ErrReject marks a message the node drops, and for which it penalizes the sender.
	ErrReject = errors.New("reject")

	// ErrClosed is returned by the methods of a closed engine.
	ErrClosed = errors.New("woof engine closed")

	// ErrAlreadyTracked is returned when publishing an aggregate that the node already holds the header of.
	ErrAlreadyTracked = errors.New("aggregate already tracked")
)

type (
	// Config holds the dissemination parameters. They are not part of consensus.
	Config struct {
		PushPeers             int           // PUSH_PEERS: number of peers each valid chunk is pushed to.
		PushPhase             time.Duration // PUSH_PHASE: time after the first valid chunk during which chunks are pushed.
		AnnounceInterval      time.Duration // ANNOUNCE_INTERVAL: longest time before a valid chunk is announced.
		MaxRequestsPerPeer    int           // MAX_REQUESTS_PER_PEER: chunks of an aggregate requested from a peer at a time.
		RequestDelay          time.Duration // REQUEST_DELAY: time after tracking starts before chunks are requested.
		RequestTimeout        time.Duration // REQUEST_TIMEOUT: time after which a requested chunk can be requested again.
		RequestTimeoutPerByte time.Duration // REQUEST_TIMEOUT_PER_BYTE: time added to RequestTimeout per byte of the chunk.
		TickInterval          time.Duration // Period of the timers of the engine: announcements, requests, expiry.
	}

	// Transport sends Waggle messages, over a topic of go-waggle in production.
	Transport interface {
		// Peers returns the peers subscribed to topic.
		Peers(topic string) []peer.ID

		// Send queues msg for peer p on topic.
		Send(p peer.ID, topic string, msg *wagglepb.ObjectPieces) error
	}

	// Validator holds the checks of aggregates that need the chain, and processes rebuilt aggregates.
	// Errors wrapping ErrReject penalize the sender. Other errors make the node ignore the message.
	Validator interface {
		// ValidateAggregateID checks that id.slot is not from the future, that topic is the one of the fork digest
		// of the epoch of id.slot, and that id.aggregator_index is in an aggregation committee of id.slot.
		ValidateAggregateID(ctx context.Context, topic string, id *ethpb.AggregateID) error

		// ValidateHeader checks a header as the gossip validation of aggregates did, the aggregator signature included.
		ValidateHeader(ctx context.Context, header *ethpb.SignedAggregateHeaderPQ) error

		// TrackingEnd returns the end of the tracking window of the aggregates of slot.
		TrackingEnd(slot primitives.Slot) time.Time

		// ProcessAggregate validates and processes a rebuilt aggregate, as the gossip validation of aggregates did.
		ProcessAggregate(ctx context.Context, aggregate *Aggregate) error
	}

	// Backend is the Validator of the engine, and penalizes peers.
	Backend interface {
		Validator

		// Penalize penalizes peer p for err.
		Penalize(p peer.ID, err error)
	}

	// Aggregate is an aggregate rebuilt from its chunks.
	Aggregate struct {
		Signed     *ethpb.SignedAggregateAttestationAndProofPQ // The aggregate, with the proof rebuilt from its chunks.
		ID         []byte                                      // Serialized AggregateID.
		Topic      string                                      // Topic the aggregate was disseminated on.
		From       peer.ID                                     // Peer that sent the header.
		FirstChunk time.Time                                   // Time the first valid chunk arrived.
		Bytes      int                                         // Compressed bytes of the pieces received.
		Receipt    *pqtel.Attempt                              // Telemetry attempt of the complete receipt, nil with telemetry off.
	}

	// Engine disseminates aggregates over Waggle. The transport feeds it the received messages and the peers of each topic.
	// Its state is owned by a single goroutine, which runs the events queued by the other methods.
	Engine struct {
		cfg        Config
		transport  Transport
		backend    Backend
		ctx        context.Context
		cancel     context.CancelFunc
		events     chan func()
		wg         sync.WaitGroup
		aggregates map[aggregateKey]*aggregate         // Tracked aggregates.
		held       map[slotAggregator]aggregateKey     // Aggregate whose header the node holds, per aggregator and slot.
		latest     map[peerSlotAggregator]aggregateKey // Latest headerless aggregate each peer told about, per aggregator and slot.
	}
)

// DefaultConfig returns the announce-and-pull profile the EIP recommends: PUSH_PHASE and REQUEST_DELAY of 0.
// Only the aggregator pushes its chunks. The other nodes announce the chunks they hold, and request those they miss.
func DefaultConfig() Config {
	return Config{
		PushPeers:             2,
		PushPhase:             0,
		AnnounceInterval:      50 * time.Millisecond,
		MaxRequestsPerPeer:    1,
		RequestDelay:          0,
		RequestTimeout:        500 * time.Millisecond,
		RequestTimeoutPerByte: 16 * time.Microsecond,
		TickInterval:          10 * time.Millisecond,
	}
}

// New starts an engine that sends its messages through transport. Close stops it.
func New(cfg Config, transport Transport, backend Backend) *Engine {
	ctx, cancel := context.WithCancel(context.Background())
	e := &Engine{
		cfg:        cfg,
		transport:  transport,
		backend:    backend,
		ctx:        ctx,
		cancel:     cancel,
		events:     make(chan func(), eventQueueSize),
		aggregates: make(map[aggregateKey]*aggregate),
		held:       make(map[slotAggregator]aggregateKey),
		latest:     make(map[peerSlotAggregator]aggregateKey),
	}

	e.wg.Add(1)
	go e.loop()

	return e
}

// Close stops the engine, and waits for its goroutines to end.
func (e *Engine) Close() {
	e.cancel()
	e.wg.Wait()
}

// Receive handles a message of peer from on topic.
func (e *Engine) Receive(topic string, from peer.ID, msg *wagglepb.ObjectPieces) {
	e.queue(func() { e.handleMessage(topic, from, msg) })
}

// PeerSubscribed handles the subscription of peer p to topic.
func (e *Engine) PeerSubscribed(topic string, p peer.ID) {
	e.queue(func() { e.peerSubscribed(topic, p) })
}

// PeerUnsubscribed handles the unsubscription of peer p from topic.
func (e *Engine) PeerUnsubscribed(topic string, p peer.ID) {
	e.queue(func() { e.peerUnsubscribed(topic, p) })
}

// Publish disseminates the aggregate of the node on topic, and returns its serialized AggregateID.
// signed.Signature is the aggregator signature of the header of the aggregate.
// The node tracks the aggregate with every chunk, and pushes them.
func (e *Engine) Publish(ctx context.Context, topic string, signed *ethpb.SignedAggregateAttestationAndProofPQ) ([]byte, error) {
	header := &ethpb.SignedAggregateHeaderPQ{Message: pq.AggregateHeader(signed.Message), Signature: signed.Signature}
	headerRoot, err := header.Message.HashTreeRoot()
	if err != nil {
		return nil, fmt.Errorf("header root: %w", err)
	}

	id := &ethpb.AggregateID{
		Slot:            signed.Message.Aggregate.Data.Slot,
		AggregatorIndex: signed.Message.AggregatorIndex,
		HeaderRoot:      headerRoot[:],
	}

	raw, err := id.MarshalSSZ()
	if err != nil {
		return nil, fmt.Errorf("aggregate ID: %w", err)
	}

	results := make(chan error, 1)
	if !e.queue(func() { results <- e.publish(topic, signed, header, id, aggregateKey(raw)) }) {
		return raw, ErrClosed
	}

	select {
	case err := <-results:
		return raw, err
	case <-ctx.Done():
		return raw, ctx.Err()
	case <-e.ctx.Done():
		return raw, ErrClosed
	}
}

// queue queues f to run on the loop. It returns false if the engine is closed.
func (e *Engine) queue(f func()) bool {
	select {
	case e.events <- f:
		return true
	case <-e.ctx.Done():
		return false
	}
}

// loop runs the queued events and the timers, until the engine is closed.
func (e *Engine) loop() {
	defer e.wg.Done()

	ticker := time.NewTicker(e.cfg.TickInterval)
	defer ticker.Stop()

	for {
		select {
		case f := <-e.events:
			f()
		case now := <-ticker.C:
			e.tick(now)
		case <-e.ctx.Done():
			return
		}
	}
}

// tick runs the timers of the tracked aggregates: expiry, announcements and requests.
func (e *Engine) tick(now time.Time) {
	for _, agg := range e.aggregates {
		if now.After(agg.end) {
			agg.tracker.Expired()
			e.remove(agg)
			continue
		}

		if !agg.announce.IsZero() && !now.Before(agg.announce) {
			e.announce(agg)
		}

		e.request(agg, now)
	}
}

// publish starts tracking the aggregate of the node, of header header and AggregateID id, with every chunk,
// and pushes the chunks.
func (e *Engine) publish(topic string, signed *ethpb.SignedAggregateAttestationAndProofPQ, header *ethpb.SignedAggregateHeaderPQ, id *ethpb.AggregateID, key aggregateKey) error {
	if agg, ok := e.aggregates[key]; ok {
		if agg.header != nil {
			return ErrAlreadyTracked
		}

		agg.tracker.Cancelled()
	}

	agg := e.track(key, id, topic)
	agg.own = true
	agg.done = true

	chunks, root := pq.ComputeProofChunkMessages(signed.Message.Proof)
	e.holdHeader(agg, header, root)
	for i, chunk := range chunks {
		e.addChunk(agg, i, chunk)
	}

	return nil
}

// track starts tracking the aggregate of key.
func (e *Engine) track(key aggregateKey, id *ethpb.AggregateID, topic string) *aggregate {
	agg := &aggregate{
		key:       key,
		id:        id,
		topic:     topic,
		end:       e.backend.TrackingEnd(id.Slot),
		trackedAt: time.Now(),
		peers:     make(map[peer.ID]*peerState),
	}

	e.aggregates[key] = agg
	return agg
}

// remove stops tracking agg.
func (e *Engine) remove(agg *aggregate) {
	delete(e.aggregates, agg.key)

	sa := agg.slotAggregator()
	if e.held[sa] == agg.key {
		delete(e.held, sa)
	}

	for p := range agg.peers {
		ref := peerSlotAggregator{peer: p, slotAggregator: sa}
		if e.latest[ref] == agg.key {
			delete(e.latest, ref)
		}
	}
}

// holdHeader records the header of agg, whose chunks verify against root. The node stops tracking
// the other aggregates of the same aggregator and slot.
func (e *Engine) holdHeader(agg *aggregate, header *ethpb.SignedAggregateHeaderPQ, root [32]byte) {
	agg.header = header
	agg.root = root

	sa := agg.slotAggregator()
	e.held[sa] = agg.key
	for _, other := range e.aggregates {
		if other != agg && other.slotAggregator() == sa {
			other.tracker.Evicted()
			e.remove(other)
		}
	}
}

// reference records that peer p told the node about agg. Before the node holds the header of agg,
// it keeps the latest aggregate each peer told it about, per aggregator and slot, and stops tracking
// those no peer refers to anymore.
func (e *Engine) reference(agg *aggregate, p peer.ID) {
	if agg.header != nil {
		return
	}

	ref := peerSlotAggregator{peer: p, slotAggregator: agg.slotAggregator()}
	if old, ok := e.latest[ref]; ok && old != agg.key {
		if other, ok := e.aggregates[old]; ok && other.header == nil {
			delete(other.peers, p)
			if len(other.peers) == 0 {
				other.tracker.Evicted()
				e.remove(other)
			}
		}
	}

	e.latest[ref] = agg.key
}

// peerSubscribed schedules the announcement of the chunks held to peer p, now subscribed to topic.
func (e *Engine) peerSubscribed(topic string, _ peer.ID) {
	now := time.Now()
	for _, agg := range e.aggregates {
		if agg.topic == topic && agg.have != 0 && agg.announce.IsZero() {
			agg.announce = now
		}
	}
}

// peerUnsubscribed forgets peer p, now unsubscribed from topic. Its outstanding requests can go to other peers.
func (e *Engine) peerUnsubscribed(topic string, p peer.ID) {
	for _, agg := range e.aggregates {
		if agg.topic != topic {
			continue
		}

		delete(agg.peers, p)
		if agg.header == nil && len(agg.peers) == 0 {
			agg.tracker.Evicted()
			e.remove(agg)
		}
	}
}

// complete rebuilds the proof of agg, which has every chunk, and hands over the aggregate.
func (e *Engine) complete(agg *aggregate) {
	agg.done = true

	chunks := make([][]byte, pq.TotalProofChunks)
	for i, chunk := range agg.chunks {
		chunks[i] = chunk.Chunk
	}

	proof, err := pq.ReconstructProof(chunks, agg.root)
	if err != nil {
		log.WithError(err).WithField("slot", agg.id.Slot).WithField("aggregator", agg.id.AggregatorIndex).Debug("Invalid aggregate proof")
		agg.invalid = true
		agg.tracker.Failed()
		return
	}

	header := agg.header.Message
	rebuilt := &Aggregate{
		Signed: &ethpb.SignedAggregateAttestationAndProofPQ{
			Message: &ethpb.AggregateAttestationAndProofPQ{
				AggregatorIndex: header.AggregatorIndex,
				Aggregate:       header.Aggregate,
				Proof:           proof,
			},
			Signature: agg.header.Signature,
		},
		ID:         agg.key[:],
		Topic:      agg.topic,
		From:       agg.from,
		FirstChunk: agg.firstAt,
		Bytes:      agg.bytes,
		Receipt:    agg.tracker.Received(time.Now()),
	}

	e.wg.Add(1)
	go func() {
		defer e.wg.Done()

		err := e.backend.ProcessAggregate(e.ctx, rebuilt)
		if err == nil {
			return
		}

		log.WithError(err).WithField("slot", agg.id.Slot).WithField("aggregator", agg.id.AggregatorIndex).Debug("Aggregate failed validation")
		if errors.Is(err, ErrReject) {
			e.queue(func() { agg.invalid = true })
		}
	}()
}
