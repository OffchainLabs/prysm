package woof

import (
	"bytes"
	"errors"
	"fmt"
	"time"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/pq"
	pqtel "github.com/OffchainLabs/prysm/v7/monitoring/telemetry/pq"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/libp2p/go-libp2p/core/peer"
	wagglepb "github.com/sukunrt/go-waggle/pb"
)

// handleMessage validates a message of peer from on topic, and acts on it.
// Rejected messages penalize the sender.
//
// Spec: Validation
func (e *Engine) handleMessage(topic string, from peer.ID, msg *wagglepb.ObjectPieces) {
	if err := e.receive(topic, from, msg); err != nil {
		e.drop(from, err)
	}
}

// drop logs a dropped message of peer from, and penalizes the peer if err wraps ErrReject.
func (e *Engine) drop(from peer.ID, err error) {
	if !errors.Is(err, ErrReject) {
		log.WithError(err).WithField("peer", from).Trace("Ignored WOOF message")
		return
	}

	log.WithError(err).WithField("peer", from).Debug("Rejected WOOF message")
	e.backend.Penalize(from, err)
}

// receive validates a message of peer from on topic, and acts on it.
func (e *Engine) receive(topic string, from peer.ID, raw *wagglepb.ObjectPieces) error {
	msg, err := decodeMessage(raw)
	if err != nil {
		return err
	}

	if msg.metadata == nil && msg.piece == nil {
		return fmt.Errorf("%w: message without metadata nor piece", ErrIgnore)
	}

	agg, err := e.aggregateOf(topic, msg)
	if err != nil {
		return err
	}

	e.reference(agg, from)
	ps := agg.peer(from)

	// The piece goes first: a valid chunk is used even if the metadata of its message is rejected.
	if msg.piece != nil {
		agg.bytes += len(raw.Pieces)
		if err := e.receivePiece(agg, from, ps, msg.piece); err != nil {
			return err
		}
	}

	if msg.metadata != nil {
		if err := e.receiveMetadata(agg, from, ps, msg.metadata); err != nil {
			return err
		}
	}

	return nil
}

// aggregateOf returns the tracked aggregate msg is about, which it starts to track if its AggregateID is valid.
func (e *Engine) aggregateOf(topic string, msg *message) (*aggregate, error) {
	sa := slotAggregator{slot: msg.id.Slot, aggregator: msg.id.AggregatorIndex}
	if key, ok := e.held[sa]; ok && key != msg.key {
		return nil, fmt.Errorf("%w: header of another aggregate held for slot %d and aggregator %d", ErrIgnore, sa.slot, sa.aggregator)
	}

	if agg, ok := e.aggregates[msg.key]; ok {
		if agg.topic != topic {
			return nil, fmt.Errorf("%w: aggregate on topic %s, tracked on %s", ErrIgnore, topic, agg.topic)
		}

		return agg, nil
	}

	if time.Now().After(e.backend.TrackingEnd(msg.id.Slot)) {
		return nil, fmt.Errorf("%w: tracking window of slot %d ended", ErrIgnore, msg.id.Slot)
	}

	if err := e.backend.ValidateAggregateID(e.ctx, topic, msg.id); err != nil {
		return nil, fmt.Errorf("aggregate ID: %w", err)
	}

	agg := e.track(msg.key, msg.id, topic)
	agg.tracker = pqtel.Track(topic, msg.id)
	return agg, nil
}

// receivePiece validates an AggregatePiece of peer from, whose state is ps, and keeps its chunk, and its header if needed.
func (e *Engine) receivePiece(agg *aggregate, from peer.ID, ps *peerState, piece *ethpb.AggregatePiece) error {
	if agg.header == nil {
		return e.receiveFirstPiece(agg, from, ps, piece)
	}

	index, err := e.checkChunk(agg, ps, piece.Chunk, agg.root)
	if err != nil {
		return err
	}

	e.receiveChunk(agg, ps, index, piece.Chunk)
	return nil
}

// receiveFirstPiece validates a piece of an aggregate whose header the node does not hold.
// The piece must carry a valid header, and a chunk that verifies against it.
func (e *Engine) receiveFirstPiece(agg *aggregate, from peer.ID, ps *peerState, piece *ethpb.AggregatePiece) error {
	if len(piece.SignedHeader) == 0 {
		return fmt.Errorf("%w: chunk without the header of an aggregate whose header is not held", ErrIgnore)
	}

	header := piece.SignedHeader[0]
	if header.Message == nil || header.Message.Aggregate == nil || header.Message.Aggregate.Data == nil {
		return fmt.Errorf("%w: incomplete header", ErrReject)
	}

	headerRoot, err := header.Message.HashTreeRoot()
	if err != nil {
		return fmt.Errorf("%w: header root: %w", ErrReject, err)
	}

	if !bytes.Equal(headerRoot[:], agg.id.HeaderRoot) {
		return fmt.Errorf("%w: header root %#x, aggregate ID has %#x", ErrReject, headerRoot, agg.id.HeaderRoot)
	}

	if header.Message.Aggregate.Data.Slot != agg.id.Slot || header.Message.AggregatorIndex != agg.id.AggregatorIndex {
		return fmt.Errorf("%w: header of slot %d and aggregator %d, aggregate ID has slot %d and aggregator %d", ErrReject,
			header.Message.Aggregate.Data.Slot, header.Message.AggregatorIndex, agg.id.Slot, agg.id.AggregatorIndex)
	}

	if err := e.backend.ValidateHeader(e.ctx, header); err != nil {
		return fmt.Errorf("header: %w", err)
	}

	root := [32]byte(header.Message.ProofChunksRoot)
	index, err := e.checkChunk(agg, ps, piece.Chunk, root)
	if err != nil {
		return err
	}

	e.holdHeader(agg, header, root)
	agg.tracker.Header(time.Now())
	agg.from = from
	e.receiveChunk(agg, ps, index, piece.Chunk)
	return nil
}

// checkChunk validates a chunk the peer of ps sent, against root, and returns its index.
func (e *Engine) checkChunk(agg *aggregate, ps *peerState, chunk *ethpb.ProofChunk, root [32]byte) (int, error) {
	index, err := pq.ProofChunkIndex(chunk)
	if err != nil {
		return 0, fmt.Errorf("%w: %w", ErrReject, err)
	}

	if ps.received.has(index) {
		return 0, fmt.Errorf("%w: chunk %d sent twice", ErrReject, index)
	}

	ps.received = ps.received.with(index)

	// A chunk the node holds is compared, which spares the verification of its inclusion proof.
	if held := agg.chunks[index]; held != nil {
		if !bytes.Equal(held.Chunk, chunk.Chunk) {
			return 0, fmt.Errorf("%w: chunk %d differs from the one held", ErrReject, index)
		}

		return index, nil
	}

	if err := pq.VerifyProofChunk(chunk, root); err != nil {
		return 0, fmt.Errorf("%w: %w", ErrReject, err)
	}

	return index, nil
}

// receiveChunk records the valid chunk of index that the peer of ps sent, and keeps it if it is new.
func (e *Engine) receiveChunk(agg *aggregate, ps *peerState, index int, chunk *ethpb.ProofChunk) {
	ps.holds = ps.holds.with(index)
	ps.hasHeader = true
	if agg.have.has(index) {
		return
	}

	e.addChunk(agg, index, chunk)
}

// receiveMetadata validates the ProofChunkMetadata of peer from, records its have, and serves its requests.
func (e *Engine) receiveMetadata(agg *aggregate, from peer.ID, ps *peerState, metadata *ethpb.ProofChunkMetadata) error {
	have, request := chunkSetOf(metadata.Have), chunkSetOf(metadata.Request)
	if ps.announced&^have != 0 {
		return fmt.Errorf("%w: have %#x drops chunks of the earlier have %#x", ErrReject, uint64(have), uint64(ps.announced))
	}

	if overlap := request & (have | ps.received); overlap != 0 {
		return fmt.Errorf("%w: request of chunks %v the sender holds", ErrReject, overlap.indices())
	}

	ps.announced = have
	ps.holds |= have
	if have != 0 {
		ps.hasHeader = true
	}

	e.serve(agg, from, ps, request)
	return nil
}
