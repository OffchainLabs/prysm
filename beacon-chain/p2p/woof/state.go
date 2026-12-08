package woof

import (
	"encoding/binary"
	"math/bits"
	"time"

	"github.com/OffchainLabs/go-bitfield"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/pq"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	pqtel "github.com/OffchainLabs/prysm/v7/monitoring/telemetry/pq"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/libp2p/go-libp2p/core/peer"
)

const allChunks = chunkSet(1<<pq.TotalProofChunks - 1) // Every chunk of a proof.

type (
	// aggregateKey is the serialized AggregateID of an aggregate.
	aggregateKey [aggregateIDSize]byte

	// chunkSet is a set of chunk indices, bit i standing for chunk i.
	// Its little-endian encoding is the SSZ Bitvector[TOTAL_PROOF_CHUNKS] of the set.
	chunkSet uint64

	// slotAggregator identifies the aggregates of an aggregator at a slot, of which a node holds the header of one at most.
	slotAggregator struct {
		slot       primitives.Slot
		aggregator primitives.ValidatorIndex
	}

	// peerSlotAggregator identifies the aggregates a peer told the node about, for an aggregator at a slot.
	peerSlotAggregator struct {
		peer peer.ID
		slotAggregator
	}

	// aggregate is the state the node keeps about a tracked aggregate.
	aggregate struct {
		key       aggregateKey                           // Serialized AggregateID.
		id        *ethpb.AggregateID                     // AggregateID.
		topic     string                                 // Topic the aggregate is disseminated on.
		end       time.Time                              // End of the tracking window.
		trackedAt time.Time                              // Time the node started tracking the aggregate.
		header    *ethpb.SignedAggregateHeaderPQ         // Header, nil until the node holds a valid chunk.
		root      [32]byte                               // proof_chunks_root of the header.
		chunks    [pq.TotalProofChunks]*ethpb.ProofChunk // Valid chunks the node holds, with their inclusion proof.
		have      chunkSet                               // Indices of the valid chunks the node holds.
		firstAt   time.Time                              // Time the first chunk became valid, zero before.
		from      peer.ID                                // Peer that sent the header, empty for the aggregate of the node.
		bytes     int                                    // Compressed bytes of the pieces received.
		announce  time.Time                              // Time to announce have to the peers, zero if nothing to announce.
		own       bool                                   // Whether the node is the aggregator: PUSH_PHASE does not apply.
		done      bool                                   // Whether the aggregate was rebuilt and handed over.
		invalid   bool                                   // Whether the aggregate was found invalid: no more push, request or serve.
		peers     map[peer.ID]*peerState                 // State per peer.
		tracker   *pqtel.Tracker                         // Telemetry of the receive tracker, nil for the aggregate of the node or with telemetry off.
	}

	// peerState is what the node knows about a peer, for an aggregate.
	peerState struct {
		announced chunkSet          // Latest have the peer announced.
		holds     chunkSet          // Chunks the peer is known to hold: announced, sent to the node, or received from it.
		sent      chunkSet          // Chunks the node sent the peer.
		received  chunkSet          // Chunks the peer sent the node.
		hasHeader bool              // Whether the peer is known to hold the header.
		told      chunkSet          // have of the node, as last told to the peer.
		requests  map[int]time.Time // Chunks the node requested from the peer, with their deadline.
		timedOut  chunkSet          // Chunks requested from the peer that it did not send in time.
	}
)

// has returns whether chunk i is in s.
func (s chunkSet) has(i int) bool {
	return s&(1<<i) != 0
}

// with returns s with chunk i.
func (s chunkSet) with(i int) chunkSet {
	return s | 1<<i
}

// indices returns the chunks of s, in increasing order.
func (s chunkSet) indices() []int {
	indices := make([]int, 0, bits.OnesCount64(uint64(s)))
	for rest := uint64(s); rest != 0; rest &= rest - 1 {
		indices = append(indices, bits.TrailingZeros64(rest))
	}

	return indices
}

// bitvector returns s as a Bitvector[TOTAL_PROOF_CHUNKS].
func (s chunkSet) bitvector() bitfield.Bitvector64 {
	b := bitfield.NewBitvector64()
	binary.LittleEndian.PutUint64(b, uint64(s))
	return b
}

// chunkSetOf returns the set of a Bitvector[TOTAL_PROOF_CHUNKS]. A malformed bitvector gives the empty set.
func chunkSetOf(b bitfield.Bitvector64) chunkSet {
	if len(b) != 8 {
		return 0
	}

	return chunkSet(binary.LittleEndian.Uint64(b))
}

// slotAggregator returns the aggregator and slot of a.
func (a *aggregate) slotAggregator() slotAggregator {
	return slotAggregator{slot: a.id.Slot, aggregator: a.id.AggregatorIndex}
}

// peer returns the state of peer p, created if missing.
func (a *aggregate) peer(p peer.ID) *peerState {
	ps, ok := a.peers[p]
	if !ok {
		ps = &peerState{requests: make(map[int]time.Time)}
		a.peers[p] = ps
	}

	return ps
}

// requested returns the chunks requested from some peer, and not received yet.
func (a *aggregate) requested() chunkSet {
	requested := chunkSet(0)
	for _, ps := range a.peers {
		for i := range ps.requests {
			requested = requested.with(i)
		}
	}

	return requested
}

// chunkSize returns the expected size of a chunk: the size of the largest chunk held, or the maximum size if none.
func (a *aggregate) chunkSize() int {
	size := 0
	for _, chunk := range a.chunks {
		if chunk != nil {
			size = max(size, len(chunk.Chunk))
		}
	}

	if size == 0 {
		return pq.MaxProofChunkSize
	}

	return size
}
