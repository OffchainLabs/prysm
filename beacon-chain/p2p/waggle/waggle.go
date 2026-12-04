// Package waggle implements the transport of Waggle, the libp2p publish-subscribe protocol for objects
// that peers reconstruct incrementally from pieces (libp2p/specs#732), with the protocol ID /waggle/1.0.
//
// A node subscribes to a topic by opening a stream to each connected peer and sending a TopicSubscription
// on it. The stream then carries, from that peer to the node, the ObjectPieces messages of the topic.
// Two nodes subscribed to the same topic thus share two streams, one per direction.
//
// This package only moves messages. Like the specification, it leaves the meaning of topics, object IDs,
// metadata and pieces to the application, which decides what to send to which peer and validates what
// it receives.
package waggle

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/core/network"
	"github.com/libp2p/go-libp2p/core/peer"
	"github.com/libp2p/go-libp2p/core/protocol"
	"github.com/sirupsen/logrus"
)

const (
	ProtocolID              = protocol.ID("/waggle/1.0") // libp2p protocol ID of Waggle.
	defaultMaxMessageSize   = 1 << 16                    // Same as waggle-rs.
	defaultMaxQueuedPerPeer = 5000                       // Same as waggle-rs.
	defaultMaxTopicsPerPeer = 50                         // Same as waggle-rs.
	defaultWriteTimeout     = 10 * time.Second           // Time to write one message before the stream is reset.
	streamSetupTimeout      = 10 * time.Second           // Time to open a stream and exchange its subscription.
)

var (
	// ErrAlreadySubscribed is returned when subscribing to a topic the node is subscribed to.
	ErrAlreadySubscribed = errors.New("already subscribed to topic")

	// ErrNotSubscribed is returned when unsubscribing from a topic the node is not subscribed to.
	ErrNotSubscribed = errors.New("not subscribed to topic")

	// ErrPeerNotSubscribed is returned when sending to a peer that is not subscribed to the topic.
	ErrPeerNotSubscribed = errors.New("peer not subscribed to topic")

	// ErrQueueFull is returned when the outbound queue of the peer is full.
	ErrQueueFull = errors.New("outbound queue of peer full")

	// ErrClosed is returned when the service is closed.
	ErrClosed = errors.New("waggle service closed")
)

// Config holds the limits of a Waggle service. A zero value takes its default.
type Config struct {
	// MaxMessageSize bounds the encoded ObjectPieces messages sent and received on a topic,
	// without their length prefix. It also bounds TopicSubscription messages. Defaults to 65536.
	MaxMessageSize int

	// TopicMaxMessageSize overrides MaxMessageSize for the topics it holds.
	TopicMaxMessageSize map[string]int

	// MaxQueuedPerPeer bounds the messages queued for a peer, over all topics. Defaults to 5000.
	MaxQueuedPerPeer int

	// MaxTopicsPerPeer bounds the topics a peer can subscribe to. Defaults to 50.
	MaxTopicsPerPeer int

	// WriteTimeout bounds the time to write one message to a peer. Defaults to 10 seconds.
	WriteTimeout time.Duration

	// AcceptTopic decides whether a peer may subscribe to a topic. Nil accepts every topic.
	AcceptTopic func(topic string) bool
}

// Handler receives the events of a Waggle service.
//
// Methods are called from the goroutines of the streams, concurrently for different streams.
// For a given stream, calls are sequential and in stream order: Receive is called for the messages of a topic
// from a peer in the order the peer sent them, and PeerUnsubscribed after the matching PeerSubscribed.
// A method that blocks stops the stream it was called for.
type Handler interface {
	// Receive is called for each message a peer sends on a topic the node is subscribed to.
	Receive(topic string, from peer.ID, msg *Message)

	// PeerSubscribed is called when a peer subscribes to a topic. From then on, Send can send to that peer.
	PeerSubscribed(topic string, p peer.ID)

	// PeerUnsubscribed is called when a peer unsubscribes from a topic, or its stream fails.
	PeerUnsubscribed(topic string, p peer.ID)
}

// Service runs Waggle on a libp2p host.
type Service struct {
	host    host.Host
	cfg     Config
	handler Handler
	notifee *network.NotifyBundle
	ctx     context.Context
	cancel  context.CancelFunc
	wg      sync.WaitGroup

	mu     sync.Mutex
	closed bool
	topics map[string]*subscription // Topics the node is subscribed to.
	peers  map[peer.ID]*remotePeer  // Peers subscribed to topics of the node.
}

// subscription is a topic the node is subscribed to, with the streams on which peers send it the topic.
type subscription struct {
	topic     string
	cancelled bool
	streams   map[peer.ID]network.Stream
	opening   map[peer.ID]bool
}

// remotePeer is a peer subscribed to topics of the node.
type remotePeer struct {
	id      peer.ID
	queued  atomic.Int64       // Messages queued for the peer, over all its topics.
	senders map[string]*sender // Keyed by topic.
}

// sender writes the messages of one topic to the stream a peer opened to subscribe to it.
type sender struct {
	topic    string
	peer     *remotePeer
	stream   network.Stream
	queue    chan []byte   // Encoded messages. Its capacity is MaxQueuedPerPeer: the counter of the peer fills first.
	done     chan struct{} // Closed on teardown.
	stopOnce sync.Once
}

// New starts Waggle on host h. The handler receives the events of the service.
func New(h host.Host, cfg Config, handler Handler) (*Service, error) {
	if h == nil {
		return nil, errors.New("nil host")
	}

	if handler == nil {
		return nil, errors.New("nil handler")
	}

	if cfg.MaxMessageSize <= 0 {
		cfg.MaxMessageSize = defaultMaxMessageSize
	}

	if cfg.MaxQueuedPerPeer <= 0 {
		cfg.MaxQueuedPerPeer = defaultMaxQueuedPerPeer
	}

	if cfg.MaxTopicsPerPeer <= 0 {
		cfg.MaxTopicsPerPeer = defaultMaxTopicsPerPeer
	}

	if cfg.WriteTimeout <= 0 {
		cfg.WriteTimeout = defaultWriteTimeout
	}

	ctx, cancel := context.WithCancel(context.Background())
	s := &Service{
		host:    h,
		cfg:     cfg,
		handler: handler,
		ctx:     ctx,
		cancel:  cancel,
		topics:  make(map[string]*subscription),
		peers:   make(map[peer.ID]*remotePeer),
	}
	s.notifee = &network.NotifyBundle{ConnectedF: s.connected}

	h.SetStreamHandler(ProtocolID, s.handleStream)
	h.Network().Notify(s.notifee)

	return s, nil
}

// Close stops the service: it closes every stream and waits for their goroutines to end.
// The handler receives no event once Close returns.
func (s *Service) Close() error {
	streams, senders, ok := s.markClosed()
	if !ok {
		return nil
	}

	s.host.RemoveStreamHandler(ProtocolID)
	s.host.Network().StopNotify(s.notifee)
	s.cancel()

	for _, st := range streams {
		resetStream(st)
	}

	for _, snd := range senders {
		snd.stop()
	}

	s.wg.Wait()

	return nil
}

// markClosed marks the service closed, and returns its subscription streams and its senders.
// It returns false if the service was already closed.
func (s *Service) markClosed() ([]network.Stream, []*sender, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.closed {
		return nil, nil, false
	}
	s.closed = true

	streams := make([]network.Stream, 0)
	for _, sub := range s.topics {
		sub.cancelled = true
		for _, st := range sub.streams {
			streams = append(streams, st)
		}
	}

	senders := make([]*sender, 0)
	for _, rp := range s.peers {
		for _, snd := range rp.senders {
			senders = append(senders, snd)
		}
	}

	return streams, senders, true
}

// Subscribe subscribes the node to topic: it opens a subscription stream to each connected peer,
// and to each peer that connects later, until Unsubscribe.
func (s *Service) Subscribe(topic string) error {
	sub, err := s.addTopic(topic)
	if err != nil {
		return fmt.Errorf("subscribe: %w", err)
	}

	for _, p := range s.host.Network().Peers() {
		s.goOpenSubscription(sub, p)
	}
	return nil
}

// addTopic records that the node subscribed to topic, and returns the subscription.
func (s *Service) addTopic(topic string) (*subscription, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.closed {
		return nil, ErrClosed
	}

	if _, ok := s.topics[topic]; ok {
		return nil, ErrAlreadySubscribed
	}

	sub := &subscription{
		topic:   topic,
		streams: make(map[peer.ID]network.Stream),
		opening: make(map[peer.ID]bool),
	}

	s.topics[topic] = sub
	return sub, nil
}

// Unsubscribe unsubscribes the node from topic: it resets the subscription streams of the topic.
// A reset, unlike a close, reaches the writer of the peer: a close only stops the local side from reading,
// and waggle-rs, which never reads the streams it writes to, would keep writing to it.
func (s *Service) Unsubscribe(topic string) error {
	streams, err := s.removeTopic(topic)
	if err != nil {
		return fmt.Errorf("unsubscribe: %w", err)
	}

	for _, st := range streams {
		resetStream(st)
	}

	return nil
}

// removeTopic forgets that the node subscribed to topic, and returns the subscription streams of the topic.
func (s *Service) removeTopic(topic string) ([]network.Stream, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	sub, ok := s.topics[topic]
	if !ok {
		return nil, ErrNotSubscribed
	}

	delete(s.topics, topic)
	sub.cancelled = true

	streams := make([]network.Stream, 0, len(sub.streams))
	for _, st := range sub.streams {
		streams = append(streams, st)
	}

	return streams, nil
}

// Topics returns the topics the node is subscribed to.
func (s *Service) Topics() []string {
	s.mu.Lock()
	defer s.mu.Unlock()

	topics := make([]string, 0, len(s.topics))
	for topic := range s.topics {
		topics = append(topics, topic)
	}

	return topics
}

// Peers returns the peers subscribed to topic: those Send can send its messages to.
func (s *Service) Peers(topic string) []peer.ID {
	s.mu.Lock()
	defer s.mu.Unlock()

	peers := make([]peer.ID, 0)
	for id, rp := range s.peers {
		if _, ok := rp.senders[topic]; ok {
			peers = append(peers, id)
		}
	}
	return peers
}

// Send queues msg for peer p on topic. It returns once the message is queued, before it is written.
// Messages to a peer on a topic are written in the order they were queued.
func (s *Service) Send(p peer.ID, topic string, msg *Message) error {
	if msg == nil || msg.ObjectID == nil {
		return fmt.Errorf("send: objectID: %w", ErrMissingField)
	}

	body := msg.marshal()
	if maxSize := s.maxMessageSize(topic); len(body) > maxSize {
		return fmt.Errorf("send message of %d bytes, limit %d: %w", len(body), maxSize, ErrMessageTooLarge)
	}

	snd, err := s.sender(p, topic)
	if err != nil {
		return fmt.Errorf("send: %w", err)
	}

	if snd.peer.queued.Add(1) > int64(s.cfg.MaxQueuedPerPeer) {
		snd.peer.queued.Add(-1)
		return ErrQueueFull
	}

	select {
	case <-snd.done:
		snd.peer.queued.Add(-1)
		return ErrPeerNotSubscribed
	default:
	}

	select {
	case snd.queue <- body:
		return nil
	case <-snd.done:
		snd.peer.queued.Add(-1)
		return ErrPeerNotSubscribed
	}
}

// sender returns the sender of topic to peer p.
func (s *Service) sender(p peer.ID, topic string) (*sender, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.closed {
		return nil, ErrClosed
	}

	rp, ok := s.peers[p]
	if !ok {
		return nil, ErrPeerNotSubscribed
	}

	snd, ok := rp.senders[topic]
	if !ok {
		return nil, ErrPeerNotSubscribed
	}

	return snd, nil
}

// maxMessageSize returns the bound of the encoded messages of topic.
func (s *Service) maxMessageSize(topic string) int {
	if size, ok := s.cfg.TopicMaxMessageSize[topic]; ok && size > 0 {
		return size
	}

	return s.cfg.MaxMessageSize
}

// connected opens the subscription streams of the node's topics to a peer that connected.
func (s *Service) connected(_ network.Network, c network.Conn) {
	p := c.RemotePeer()
	for _, sub := range s.subscriptions() {
		s.goOpenSubscription(sub, p)
	}
}

// subscriptions returns the subscriptions of the node.
func (s *Service) subscriptions() []*subscription {
	s.mu.Lock()
	defer s.mu.Unlock()

	subs := make([]*subscription, 0, len(s.topics))
	for _, sub := range s.topics {
		subs = append(subs, sub)
	}

	return subs
}

// goOpenSubscription opens, in a new goroutine, the subscription stream of sub to peer p,
// unless it is open or being opened.
func (s *Service) goOpenSubscription(sub *subscription, p peer.ID) {
	if p == s.host.ID() {
		return
	}

	if !s.markOpening(sub, p) {
		return
	}

	go func() {
		defer s.wg.Done()
		s.runSubscription(sub, p)
	}()
}

// markOpening records that the subscription stream of sub to peer p is being opened.
// It returns false if the stream is not needed: it is open or being opened, or the subscription ended.
// On success, it adds one to the wait group of the service, which the caller releases.
func (s *Service) markOpening(sub *subscription, p peer.ID) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.closed || sub.cancelled || sub.opening[p] || sub.streams[p] != nil {
		return false
	}

	sub.opening[p] = true
	s.wg.Add(1)
	return true
}

// runSubscription opens the subscription stream of sub to peer p,
// and passes the messages it receives on it to the handler until the stream ends.
func (s *Service) runSubscription(sub *subscription, p peer.ID) {
	logger := log.WithFields(logrus.Fields{"topic": sub.topic, "peer": p})

	st, err := s.openSubscription(sub.topic, p)
	if err := s.addStream(sub, p, st, err); err != nil {
		logger.WithError(err).Debug("Could not open Waggle subscription stream")
		return
	}
	defer s.removeStream(sub, p, st)

	maxSize := s.maxMessageSize(sub.topic)
	r := bufio.NewReader(st)
	for {
		body, err := readFrame(r, maxSize)
		if err != nil {
			logger.WithError(err).Debug("Waggle subscription stream ended")
			resetStream(st)
			return
		}

		msg, err := unmarshalMessage(body)
		if err != nil {
			logger.WithError(err).Debug("Received malformed Waggle message")
			resetStream(st)
			return
		}

		s.handler.Receive(sub.topic, p, msg)
	}
}

// addStream ends the opening of the subscription stream of sub to peer p, whose outcome is st and openErr.
// It records st as the open stream, unless opening failed or the subscription ended meanwhile.
// In the latter case it resets st.
func (s *Service) addStream(sub *subscription, p peer.ID, st network.Stream, openErr error) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	delete(sub.opening, p)
	if openErr != nil {
		return openErr
	}

	if s.closed || sub.cancelled {
		resetStream(st)
		return ErrNotSubscribed
	}

	sub.streams[p] = st

	return nil
}

// removeStream forgets st as the subscription stream of sub to peer p, unless another stream replaced it.
func (s *Service) removeStream(sub *subscription, p peer.ID, st network.Stream) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if sub.streams[p] == st {
		delete(sub.streams, p)
	}
}

// openSubscription opens a Waggle stream to peer p and sends the subscription to topic on it.
func (s *Service) openSubscription(topic string, p peer.ID) (network.Stream, error) {
	ctx, cancel := context.WithTimeout(s.ctx, streamSetupTimeout)
	defer cancel()

	st, err := s.host.NewStream(ctx, p, ProtocolID)
	if err != nil {
		return nil, fmt.Errorf("new stream: %w", err)
	}

	if err := st.SetWriteDeadline(time.Now().Add(streamSetupTimeout)); err != nil {
		resetStream(st)
		return nil, fmt.Errorf("set write deadline: %w", err)
	}

	if err := writeFrame(st, marshalSubscription(topic)); err != nil {
		resetStream(st)
		return nil, fmt.Errorf("send subscription: %w", err)
	}

	if err := st.SetWriteDeadline(time.Time{}); err != nil {
		resetStream(st)
		return nil, fmt.Errorf("clear write deadline: %w", err)
	}

	return st, nil
}

// handleStream handles a stream a peer opened to subscribe to a topic of the node.
// It reads the subscription, then writes the messages of the topic to the stream until either side closes it.
func (s *Service) handleStream(st network.Stream) {
	p := st.Conn().RemotePeer()
	logger := log.WithField("peer", p)

	if err := st.SetReadDeadline(time.Now().Add(streamSetupTimeout)); err != nil {
		resetStream(st)
		return
	}

	r := bufio.NewReader(st)
	body, err := readFrame(r, s.cfg.MaxMessageSize)
	if err != nil {
		logger.WithError(err).Debug("Could not read Waggle subscription")
		resetStream(st)
		return
	}

	topic, err := unmarshalSubscription(body)
	if err != nil {
		logger.WithError(err).Debug("Received malformed Waggle subscription")
		resetStream(st)
		return
	}

	logger = logger.WithField("topic", topic)
	if s.cfg.AcceptTopic != nil && !s.cfg.AcceptTopic(topic) {
		logger.Debug("Refused Waggle subscription to topic")
		resetStream(st)
		return
	}

	if err := st.SetReadDeadline(time.Time{}); err != nil {
		resetStream(st)
		return
	}

	snd, err := s.addSender(p, topic, st)
	if err != nil {
		logger.WithError(err).Debug("Refused Waggle subscription")
		resetStream(st)
		return
	}
	defer s.wg.Done()

	s.handler.PeerSubscribed(topic, p)

	writerDone := make(chan struct{})
	go func() {
		defer close(writerDone)
		s.write(snd)
	}()

	// The peer sends nothing after its subscription. A read returns when it closes the stream,
	// when the stream fails, or when the peer breaks the protocol by sending more data.
	if _, err := r.ReadByte(); err == nil {
		logger.Debug("Peer sent data on its Waggle subscription stream")
	}
	snd.stop()
	<-writerDone

	s.removeSender(snd)
	s.handler.PeerUnsubscribed(topic, p)
}

// addSender records that peer p subscribed to topic on stream st, and returns the sender of the topic to p.
// On success, it adds one to the wait group of the service, which the caller releases.
func (s *Service) addSender(p peer.ID, topic string, st network.Stream) (*sender, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.closed {
		return nil, ErrClosed
	}

	rp, ok := s.peers[p]
	if !ok {
		rp = &remotePeer{id: p, senders: make(map[string]*sender)}
		s.peers[p] = rp
	}

	if _, ok := rp.senders[topic]; ok {
		return nil, errors.New("duplicate subscription to topic")
	}

	if len(rp.senders) >= s.cfg.MaxTopicsPerPeer {
		return nil, fmt.Errorf("peer subscribed to %d topics, limit reached", len(rp.senders))
	}

	snd := &sender{
		topic:  topic,
		peer:   rp,
		stream: st,
		queue:  make(chan []byte, s.cfg.MaxQueuedPerPeer),
		done:   make(chan struct{}),
	}

	rp.senders[topic] = snd
	s.wg.Add(1)

	return snd, nil
}

// removeSender forgets the sender of a topic to a peer.
func (s *Service) removeSender(snd *sender) {
	s.mu.Lock()
	defer s.mu.Unlock()

	rp := snd.peer
	if rp.senders[snd.topic] == snd {
		delete(rp.senders, snd.topic)
	}

	if len(rp.senders) == 0 && s.peers[rp.id] == rp {
		delete(s.peers, rp.id)
	}
}

// write writes the queued messages of snd to its stream until snd stops or a write fails.
// On exit, it releases the queue slots of the messages left unwritten.
func (s *Service) write(snd *sender) {
	defer func() {
		for {
			select {
			case <-snd.queue:
				snd.peer.queued.Add(-1)
			default:
				return
			}
		}
	}()

	for {
		select {
		case <-snd.done:
			return
		case body := <-snd.queue:
			snd.peer.queued.Add(-1)
			if err := snd.stream.SetWriteDeadline(time.Now().Add(s.cfg.WriteTimeout)); err != nil {
				snd.stop()
				return
			}

			if err := writeFrame(snd.stream, body); err != nil {
				log.WithError(err).WithFields(logrus.Fields{"topic": snd.topic, "peer": snd.peer.id}).Debug("Could not write Waggle message")
				snd.stop()
				return
			}
		}
	}
}

// stop ends the sender: it closes its stream, which unblocks the reader of the stream, and signals its writer.
func (snd *sender) stop() {
	snd.stopOnce.Do(func() {
		close(snd.done)
		resetStream(snd.stream)
	})
}

// resetStream resets a stream. A failure only means it is already gone.
func resetStream(st network.Stream) {
	if err := st.Reset(); err != nil {
		log.WithError(err).Trace("Could not reset Waggle stream")
	}
}
