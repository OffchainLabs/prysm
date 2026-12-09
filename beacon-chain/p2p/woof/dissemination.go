package woof

import (
	"math/rand/v2"
	"slices"
	"time"

	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/libp2p/go-libp2p/core/peer"
)

// addChunk keeps the valid chunk of index, pushes it, and schedules its announcement.
// Once the node holds every chunk, it rebuilds the aggregate.
//
// Spec: Dissemination
func (e *Engine) addChunk(agg *aggregate, index int, chunk *ethpb.ProofChunk) {
	now := time.Now()
	if agg.have == 0 {
		agg.firstAt = now
	}

	agg.chunks[index] = chunk
	agg.have = agg.have.with(index)
	agg.tracker.Retained(index, now, agg.have == allChunks)
	for _, ps := range agg.peers {
		delete(ps.requests, index)
	}

	if agg.announce.IsZero() {
		agg.announce = now.Add(e.cfg.AnnounceInterval)
	}

	e.push(agg, index, now)

	if agg.have == allChunks && !agg.done {
		e.complete(agg)
	}
}

// push sends the chunk of index to PushPeers peers not known to hold it, those pushed the fewest chunks first.
// Pushes stop PushPhase after the first chunk became valid, except for the aggregator.
func (e *Engine) push(agg *aggregate, index int, now time.Time) {
	if agg.invalid || (!agg.own && now.Sub(agg.firstAt) >= e.cfg.PushPhase) {
		return
	}

	candidates := make([]peer.ID, 0)
	for _, p := range e.transport.Peers(agg.topic) {
		if ps := agg.peers[p]; ps == nil || !ps.holds.has(index) {
			candidates = append(candidates, p)
		}
	}

	rand.Shuffle(len(candidates), func(i, j int) { candidates[i], candidates[j] = candidates[j], candidates[i] })
	slices.SortStableFunc(candidates, func(a, b peer.ID) int {
		return pushedCount(agg, a) - pushedCount(agg, b)
	})

	sent := 0
	for _, p := range candidates {
		if sent == e.cfg.PushPeers {
			return
		}

		if e.sendChunk(agg, p, agg.peer(p), index) {
			sent++
		}
	}
}

// pushedCount returns the number of chunks of agg the node sent peer p.
func pushedCount(agg *aggregate, p peer.ID) int {
	ps := agg.peers[p]
	if ps == nil {
		return 0
	}

	return len(ps.sent.indices())
}

// serve sends peer p the requested chunks the node holds and did not send p before.
func (e *Engine) serve(agg *aggregate, p peer.ID, ps *peerState, request chunkSet) {
	if agg.invalid {
		return
	}

	for _, index := range (request & agg.have &^ ps.sent).indices() {
		e.sendChunk(agg, p, ps, index)
	}
}

// announce sends the have of the node to each peer it changed for since the node last told it.
// It skips peers known to hold every chunk, as they have nothing left to request or push.
func (e *Engine) announce(agg *aggregate) {
	agg.announce = time.Time{}
	for _, p := range e.transport.Peers(agg.topic) {
		ps := agg.peer(p)
		if ps.told != agg.have && ps.holds != allChunks {
			e.sendMetadata(agg, p, ps, 0)
		}
	}
}

// request asks peers for the missing chunks they announced, the rarest first, with at most MaxRequestsPerPeer
// requests outstanding per peer. A request not served in time is retried, from another peer if one announced the chunk.
func (e *Engine) request(agg *aggregate, now time.Time) {
	if agg.done || agg.invalid || now.Sub(agg.trackedAt) < e.cfg.RequestDelay {
		return
	}

	for _, ps := range agg.peers {
		for index, deadline := range ps.requests {
			if now.After(deadline) {
				delete(ps.requests, index)
				ps.timedOut = ps.timedOut.with(index)
			}
		}
	}

	missing := allChunks &^ agg.have &^ agg.requested()
	if missing == 0 {
		return
	}

	peers := make([]peer.ID, 0, len(agg.peers))
	for p, ps := range agg.peers {
		if ps.announced&missing != 0 {
			peers = append(peers, p)
		}
	}

	if len(peers) == 0 {
		return
	}

	rand.Shuffle(len(peers), func(i, j int) { peers[i], peers[j] = peers[j], peers[i] })

	// The rarest chunks first, those announced by the fewest peers.
	chunks := missing.indices()
	rand.Shuffle(len(chunks), func(i, j int) { chunks[i], chunks[j] = chunks[j], chunks[i] })
	slices.SortStableFunc(chunks, func(a, b int) int {
		return announcedCount(agg, a) - announcedCount(agg, b)
	})

	deadline := now.Add(e.cfg.RequestTimeout + time.Duration(agg.chunkSize())*e.cfg.RequestTimeoutPerByte)
	requests := make(map[peer.ID]chunkSet)
	for _, index := range chunks {
		if p, ok := e.requestPeer(agg, peers, index); ok {
			agg.peers[p].requests[index] = deadline
			requests[p] = requests[p].with(index)
		}
	}

	for p, request := range requests {
		if e.sendMetadata(agg, p, agg.peers[p], request) {
			continue
		}

		for _, index := range request.indices() {
			delete(agg.peers[p].requests, index)
		}
	}
}

// requestPeer returns a peer to request the chunk of index from: one that announced it and has room for a request,
// preferring those it did not time out on before.
func (e *Engine) requestPeer(agg *aggregate, peers []peer.ID, index int) (peer.ID, bool) {
	fallback, found := peer.ID(""), false
	for _, p := range peers {
		ps := agg.peers[p]
		if !ps.announced.has(index) || len(ps.requests) >= e.cfg.MaxRequestsPerPeer {
			continue
		}

		if !ps.timedOut.has(index) {
			return p, true
		}

		if !found {
			fallback, found = p, true
		}
	}

	return fallback, found
}

// announcedCount returns the number of peers that announced the chunk of index.
func announcedCount(agg *aggregate, index int) int {
	count := 0
	for _, ps := range agg.peers {
		if ps.announced.has(index) {
			count++
		}
	}

	return count
}

// sendChunk sends peer p the chunk of index, with the header if p is not known to hold it.
// It returns whether the message was queued.
func (e *Engine) sendChunk(agg *aggregate, p peer.ID, ps *peerState, index int) bool {
	piece := &ethpb.AggregatePiece{Chunk: agg.chunks[index]}
	if !ps.hasHeader {
		piece.SignedHeader = []*ethpb.SignedAggregateHeaderPQ{agg.header}
	}

	msg, err := encodeMessage(agg.key, nil, piece)
	if err != nil {
		log.WithError(err).Error("Could not encode a proof chunk")
		return false
	}

	if err := e.transport.Send(p, agg.topic, msg); err != nil {
		log.WithError(err).WithField("peer", p).Debug("Could not send a proof chunk")
		return false
	}

	ps.sent = ps.sent.with(index)
	ps.holds = ps.holds.with(index)
	ps.hasHeader = true
	return true
}

// sendMetadata sends peer p the have of the node, and request. It returns whether the message was queued.
func (e *Engine) sendMetadata(agg *aggregate, p peer.ID, ps *peerState, request chunkSet) bool {
	metadata := &ethpb.ProofChunkMetadata{Have: agg.have.bitvector(), Request: request.bitvector()}
	msg, err := encodeMessage(agg.key, metadata, nil)
	if err != nil {
		log.WithError(err).Error("Could not encode proof chunk metadata")
		return false
	}

	if err := e.transport.Send(p, agg.topic, msg); err != nil {
		log.WithError(err).WithField("peer", p).Debug("Could not send proof chunk metadata")
		return false
	}

	ps.told = agg.have
	return true
}
