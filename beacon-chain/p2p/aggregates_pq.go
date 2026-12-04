package p2p

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/waggle"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/woof"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	pqtel "github.com/OffchainLabs/prysm/v7/monitoring/telemetry/pq"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/libp2p/go-libp2p/core/peer"
)

var errNoAggregateBackend = fmt.Errorf("%w: no aggregate backend registered", woof.ErrIgnore)

type (
	// woofBackend is the woof.Backend of the service. It forwards the checks to the registered woof.Validator,
	// and penalizes peers through the bad responses scorer.
	woofBackend struct {
		s       *Service
		mu      sync.RWMutex
		backend woof.Validator
	}

	// waggleTransport is the woof.Transport of the service: the Waggle service, with the sent bytes accounted.
	waggleTransport struct {
		s *Service
	}

	// waggleHandler is the waggle.Handler of the service: the WOOF engine, with the received bytes accounted.
	waggleHandler struct {
		engine *woof.Engine
	}
)

// startAggregateDissemination starts Waggle on the host, and the WOOF engine of EIP-8529 aggregates over it.
func (s *Service) startAggregateDissemination() error {
	s.woofBackend = &woofBackend{s: s}
	s.woof = woof.New(woof.DefaultConfig(), &waggleTransport{s: s}, s.woofBackend)

	w, err := waggle.New(s.host, waggle.Config{MaxMessageSize: woof.MaxMessageSize, AcceptTopic: isPQAggregateTopic}, &waggleHandler{engine: s.woof})
	if err != nil {
		s.woof.Close()
		return fmt.Errorf("start waggle: %w", err)
	}

	s.waggle = w
	return nil
}

// stopAggregateDissemination stops the WOOF engine and Waggle.
func (s *Service) stopAggregateDissemination() {
	if s.woof != nil {
		s.woof.Close()
	}

	if s.waggle == nil {
		return
	}

	if err := s.waggle.Close(); err != nil {
		log.WithError(err).Error("Could not close waggle")
	}
}

// RegisterAggregateBackend sets the backend of the EIP-8529 aggregates. Messages are ignored until it is set.
func (s *Service) RegisterAggregateBackend(backend woof.Validator) {
	s.woofBackend.mu.Lock()
	defer s.woofBackend.mu.Unlock()

	s.woofBackend.backend = backend
}

// SubscribeAggregates subscribes to the Waggle topic of EIP-8529 aggregates.
func (s *Service) SubscribeAggregates(topic string) error {
	if err := s.waggle.Subscribe(topic); err != nil {
		return fmt.Errorf("subscribe to %s: %w", topic, err)
	}

	pqtel.TrafficJoin(topic)

	return nil
}

// UnsubscribeAggregates unsubscribes from the Waggle topic of EIP-8529 aggregates.
func (s *Service) UnsubscribeAggregates(topic string) error {
	if err := s.waggle.Unsubscribe(topic); err != nil {
		return fmt.Errorf("unsubscribe from %s: %w", topic, err)
	}

	pqtel.TrafficLeave(topic)

	return nil
}

// broadcastAggregatePQ disseminates the aggregate of the node over WOOF, on the Waggle topic of topic.
// An aggregate the node already tracks, received from its peers, is not disseminated again.
func (s *Service) broadcastAggregatePQ(ctx context.Context, signed *ethpb.SignedAggregateAttestationAndProofPQ, topic string) error {
	topic += s.Encoding().ProtocolSuffix()
	ctx, publish := pqtel.WithPublish(ctx)
	publish.Before(topic, nil, len(s.waggle.Peers(topic)))

	id, err := s.woof.Publish(ctx, topic, signed)
	if errors.Is(err, woof.ErrAlreadyTracked) {
		return nil
	}

	publish.After(err)
	if publish != nil && err == nil {
		publish.GossipID = id
	}

	pqtel.AggregatePublished(ctx, publish, signed)
	if err != nil {
		return fmt.Errorf("publish aggregate: %w", err)
	}

	return nil
}

// registered returns the registered backend, nil if none.
func (b *woofBackend) registered() woof.Validator {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.backend
}

// ValidateAggregateID forwards to the registered backend.
func (b *woofBackend) ValidateAggregateID(ctx context.Context, topic string, id *ethpb.AggregateID) error {
	backend := b.registered()
	if backend == nil {
		return errNoAggregateBackend
	}

	return backend.ValidateAggregateID(ctx, topic, id)
}

// ValidateHeader forwards to the registered backend.
func (b *woofBackend) ValidateHeader(ctx context.Context, header *ethpb.SignedAggregateHeaderPQ) error {
	backend := b.registered()
	if backend == nil {
		return errNoAggregateBackend
	}

	return backend.ValidateHeader(ctx, header)
}

// TrackingEnd forwards to the registered backend. Without one, every tracking window has ended.
func (b *woofBackend) TrackingEnd(slot primitives.Slot) time.Time {
	backend := b.registered()
	if backend == nil {
		return time.Time{}
	}

	return backend.TrackingEnd(slot)
}

// ProcessAggregate forwards to the registered backend.
func (b *woofBackend) ProcessAggregate(ctx context.Context, aggregate *woof.Aggregate) error {
	backend := b.registered()
	if backend == nil {
		return errNoAggregateBackend
	}

	return backend.ProcessAggregate(ctx, aggregate)
}

// Penalize counts a bad response of peer p.
func (b *woofBackend) Penalize(p peer.ID, err error) {
	log.WithError(err).WithField("peer", p).Debug("Penalizing peer for an invalid WOOF message")
	b.s.peers.Scorers().BadResponsesScorer().Increment(p)
}

// Peers returns the peers subscribed to topic.
func (t *waggleTransport) Peers(topic string) []peer.ID {
	return t.s.waggle.Peers(topic)
}

// Send queues msg for peer p on topic.
func (t *waggleTransport) Send(p peer.ID, topic string, msg *waggle.Message) error {
	if err := t.s.waggle.Send(p, topic, msg); err != nil {
		return fmt.Errorf("waggle send: %w", err)
	}

	pqtel.TrafficTX(topic, waggleMessageSize(msg))
	return nil
}

// Receive accounts the bytes of msg, and hands it to the engine.
func (h *waggleHandler) Receive(topic string, from peer.ID, msg *waggle.Message) {
	pqtel.TrafficRX(topic, waggleMessageSize(msg))
	h.engine.Receive(topic, from, msg)
}

// PeerSubscribed hands the subscription of p to the engine.
func (h *waggleHandler) PeerSubscribed(topic string, p peer.ID) {
	h.engine.PeerSubscribed(topic, p)
}

// PeerUnsubscribed hands the unsubscription of p to the engine.
func (h *waggleHandler) PeerUnsubscribed(topic string, p peer.ID) {
	h.engine.PeerUnsubscribed(topic, p)
}

// waggleMessageSize returns the size of the fields of msg.
func waggleMessageSize(msg *waggle.Message) int {
	return len(msg.ObjectID) + len(msg.Metadata) + len(msg.Pieces)
}
