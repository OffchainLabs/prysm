package p2p

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/woof"
	pqtel "github.com/OffchainLabs/prysm/v7/monitoring/telemetry/pq"
	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/core/peer"
	wagglelibp2p "github.com/sukunrt/go-waggle/libp2p"
	wagglepb "github.com/sukunrt/go-waggle/pb"
	"github.com/sukunrt/go-waggle/waggle"
)

const (
	waggleSendQueueSize    = 1024                  // Send slots per peer and topic: go-waggle drops the messages sent to a full queue.
	wagglePeerPollInterval = 50 * time.Millisecond // Period at which the peers of a topic are polled, to report (un)subscriptions to the engine.
)

var errWaggleTopicNotSubscribed = errors.New("waggle topic not subscribed")

type (
	// waggleTransport carries the EIP-8529 aggregates over go-waggle. It is the woof.Transport of the service.
	//
	// go-waggle has no subscription events: each topic polls its peers, and reports the peers that appear
	// and disappear to the engine. The received messages are pulled from each topic and handed to the engine.
	waggleTransport struct {
		waggle *waggle.Waggle // go-waggle, plugged into the host.
		stop   func()         // Unplugs go-waggle from the host.

		mu     sync.RWMutex
		topics map[string]*waggleTopic // Subscribed topics, by name.
	}

	// waggleTopic is a subscribed go-waggle topic, with the peers subscribed to it.
	waggleTopic struct {
		name   string
		topic  *waggle.Topic
		engine *woof.Engine
		cancel context.CancelFunc
		wg     sync.WaitGroup

		mu    sync.RWMutex
		peers map[peer.ID]bool // Peers subscribed to the topic, as of the last poll.
	}
)

// newWaggleTransport starts go-waggle on host h.
func newWaggleTransport(h host.Host) (*waggleTransport, error) {
	w := waggle.NewWaggle()
	stop, err := wagglelibp2p.ConfigureHost(w, h)
	if err != nil {
		w.Close()
		return nil, fmt.Errorf("configure host: %w", err)
	}

	return &waggleTransport{waggle: w, stop: stop, topics: make(map[string]*waggleTopic)}, nil
}

// close unsubscribes from every topic and stops go-waggle.
func (t *waggleTransport) close() {
	t.stop()

	for _, topic := range t.removeTopics() {
		topic.close()
	}

	t.waggle.Close()
}

// subscribe subscribes to topic, and hands its messages and its peers to engine.
// Subscribing to a topic already subscribed does nothing.
func (t *waggleTransport) subscribe(name string, engine *woof.Engine) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	if t.topics[name] != nil {
		return nil
	}

	topic, err := t.waggle.NewTopic(name, waggleSendQueueSize, nil)
	if err != nil {
		return fmt.Errorf("new topic: %w", err)
	}

	if err := topic.Subscribe(); err != nil {
		topic.Close()
		return fmt.Errorf("subscribe: %w", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	wt := &waggleTopic{name: name, topic: topic, engine: engine, cancel: cancel, peers: make(map[peer.ID]bool)}
	wt.wg.Go(wt.receive)
	wt.wg.Go(func() { wt.pollPeers(ctx) })

	t.topics[name] = wt
	return nil
}

// unsubscribe unsubscribes from topic. Unsubscribing from a topic not subscribed does nothing.
func (t *waggleTransport) unsubscribe(name string) {
	topic := t.removeTopic(name)
	if topic == nil {
		return
	}

	topic.close()
}

// removeTopic forgets topic, and returns it. It returns nil if the topic is not subscribed.
func (t *waggleTransport) removeTopic(name string) *waggleTopic {
	t.mu.Lock()
	defer t.mu.Unlock()

	topic := t.topics[name]
	delete(t.topics, name)
	return topic
}

// removeTopics forgets every topic, and returns them.
func (t *waggleTransport) removeTopics() []*waggleTopic {
	t.mu.Lock()
	defer t.mu.Unlock()

	topics := make([]*waggleTopic, 0, len(t.topics))
	for _, topic := range t.topics {
		topics = append(topics, topic)
	}

	clear(t.topics)
	return topics
}

// topic returns the subscribed topic of that name, nil if none.
func (t *waggleTransport) topic(name string) *waggleTopic {
	t.mu.RLock()
	defer t.mu.RUnlock()

	return t.topics[name]
}

// Peers returns the peers subscribed to topic.
func (t *waggleTransport) Peers(name string) []peer.ID {
	topic := t.topic(name)
	if topic == nil {
		return nil
	}

	return topic.subscribedPeers()
}

// Send queues msg for peer p on topic.
func (t *waggleTransport) Send(p peer.ID, name string, msg *wagglepb.ObjectPieces) error {
	topic := t.topic(name)
	if topic == nil {
		return fmt.Errorf("%s: %w", name, errWaggleTopicNotSubscribed)
	}

	topic.topic.SendMessage(p, msg)
	pqtel.TrafficTX(name, waggleMessageSize(msg))
	return nil
}

// close stops the topic, and reports its peers as unsubscribed to the engine.
func (w *waggleTopic) close() {
	w.cancel()
	w.topic.Unsubscribe()
	w.topic.Close()
	w.wg.Wait()

	for _, p := range w.subscribedPeers() {
		w.engine.PeerUnsubscribed(w.name, p)
	}
}

// receive hands the messages of the topic to the engine, in the order of each peer's stream, until the topic is closed.
func (w *waggleTopic) receive() {
	for {
		from, msg := w.topic.ReceiveMessage()
		if msg == nil {
			return
		}

		pqtel.TrafficRX(w.name, waggleMessageSize(msg))
		w.engine.Receive(w.name, from, msg)
	}
}

// pollPeers refreshes the peers of the topic every wagglePeerPollInterval, until ctx is done.
func (w *waggleTopic) pollPeers(ctx context.Context) {
	ticker := time.NewTicker(wagglePeerPollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}

		w.refreshPeers()
	}
}

// refreshPeers reads the peers subscribed to the topic from go-waggle, and reports the changes to the engine.
//
// go-waggle lists only the peers with a free send slot. A known peer missing from that list is kept
// as long as go-waggle still has a send stream to it, so that a busy peer is not reported as unsubscribed.
func (w *waggleTopic) refreshPeers() {
	current := make(map[peer.ID]bool)
	for _, p := range w.topic.PeersWithCapacity() {
		current[p] = true
	}

	for _, p := range w.subscribedPeers() {
		if current[p] {
			continue
		}

		if _, err := w.topic.GetPeerCapacity(p); err == nil {
			current[p] = true
		}
	}

	added, removed := w.replacePeers(current)
	for _, p := range added {
		w.engine.PeerSubscribed(w.name, p)
	}

	for _, p := range removed {
		w.engine.PeerUnsubscribed(w.name, p)
	}
}

// replacePeers sets the peers of the topic to current, and returns the peers added and removed.
func (w *waggleTopic) replacePeers(current map[peer.ID]bool) (added, removed []peer.ID) {
	w.mu.Lock()
	defer w.mu.Unlock()

	for p := range current {
		if !w.peers[p] {
			added = append(added, p)
		}
	}

	for p := range w.peers {
		if !current[p] {
			removed = append(removed, p)
		}
	}

	w.peers = current
	return added, removed
}

// subscribedPeers returns the peers subscribed to the topic, as of the last poll.
func (w *waggleTopic) subscribedPeers() []peer.ID {
	w.mu.RLock()
	defer w.mu.RUnlock()

	peers := make([]peer.ID, 0, len(w.peers))
	for p := range w.peers {
		peers = append(peers, p)
	}

	return peers
}

// waggleMessageSize returns the size of the fields of msg.
func waggleMessageSize(msg *wagglepb.ObjectPieces) int {
	return len(msg.ObjectID) + len(msg.PiecesMetadata) + len(msg.Pieces)
}
