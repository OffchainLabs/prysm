package waggle

import (
	"bufio"
	"bytes"
	"errors"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/libp2p/go-libp2p"
	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/core/network"
	"github.com/libp2p/go-libp2p/core/peer"
)

const (
	testTopic   = "/eth2/00000000/beacon_aggregate_and_proof/ssz_snappy"
	testTimeout = 5 * time.Second
)

// event is one call to a recorder.
type event struct {
	topic string
	peer  peer.ID
	msg   *Message
}

// recorder is a Handler that records its calls, one channel per method.
type recorder struct {
	received     chan event
	subscribed   chan event
	unsubscribed chan event
	gate         chan struct{} // When non-nil, Receive blocks until it is closed.
}

// newRecorder returns a recorder with room for many events.
func newRecorder() *recorder {
	return &recorder{
		received:     make(chan event, 10000),
		subscribed:   make(chan event, 100),
		unsubscribed: make(chan event, 100),
	}
}

// Receive records a received message.
func (r *recorder) Receive(topic string, from peer.ID, msg *Message) {
	if r.gate != nil {
		<-r.gate
	}
	r.received <- event{topic: topic, peer: from, msg: msg}
}

// PeerSubscribed records a subscription.
func (r *recorder) PeerSubscribed(topic string, p peer.ID) {
	r.subscribed <- event{topic: topic, peer: p}
}

// PeerUnsubscribed records an unsubscription.
func (r *recorder) PeerUnsubscribed(topic string, p peer.ID) {
	r.unsubscribed <- event{topic: topic, peer: p}
}

// next returns the next event of ch, and fails the test if none comes in time.
func next(t *testing.T, ch chan event) event {
	t.Helper()
	select {
	case e := <-ch:
		return e
	case <-time.After(testTimeout):
		t.Fatal("timed out waiting for an event")
		return event{}
	}
}

// none fails the test if ch gets an event within a short time.
func none(t *testing.T, ch chan event) {
	t.Helper()
	select {
	case e := <-ch:
		t.Fatalf("unexpected event on topic %q from %s", e.topic, e.peer)
	case <-time.After(200 * time.Millisecond):
	}
}

// newHost returns a libp2p host listening on the loopback interface, closed at the end of the test.
func newHost(t *testing.T) host.Host {
	t.Helper()
	h, err := libp2p.New(libp2p.ListenAddrStrings("/ip4/127.0.0.1/tcp/0"), libp2p.ResourceManager(&network.NullResourceManager{}))
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, h.Close())
	})
	return h
}

// newNode returns a host running a Waggle service with cfg, and the recorder of the service.
func newNode(t *testing.T, cfg Config) (host.Host, *Service, *recorder) {
	t.Helper()
	h := newHost(t)
	rec := newRecorder()
	s, err := New(h, cfg, rec)
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, s.Close())
	})
	return h, s, rec
}

// connect connects host a to host b.
func connect(t *testing.T, a, b host.Host) {
	t.Helper()
	require.NoError(t, a.Connect(t.Context(), peer.AddrInfo{ID: b.ID(), Addrs: b.Addrs()}))
}

// rawSubscribe opens a Waggle stream from a to b and sends body as its first frame.
func rawSubscribe(t *testing.T, a, b host.Host, body []byte) network.Stream {
	t.Helper()
	st, err := a.NewStream(t.Context(), b.ID(), ProtocolID)
	require.NoError(t, err)
	require.NoError(t, writeFrame(st, body))
	return st
}

// waitReset fails the test if st is not reset or closed by the remote in time.
func waitReset(t *testing.T, st network.Stream) {
	t.Helper()
	require.NoError(t, st.SetReadDeadline(time.Now().Add(testTimeout)))
	_, err := st.Read(make([]byte, 1))
	require.NotNil(t, err)
	netErr := net.Error(nil)
	if errors.As(err, &netErr) && netErr.Timeout() {
		t.Fatal("stream was not reset")
	}
}

// TestNew checks the creation of a service.
func TestNew(t *testing.T) {
	t.Run("nil host", func(t *testing.T) {
		_, err := New(nil, Config{}, newRecorder())
		require.ErrorContains(t, "nil host", err)
	})

	t.Run("nil handler", func(t *testing.T) {
		_, err := New(newHost(t), Config{}, nil)
		require.ErrorContains(t, "nil handler", err)
	})

	t.Run("defaults", func(t *testing.T) {
		_, s, _ := newNode(t, Config{MaxTopicsPerPeer: 3})
		require.Equal(t, defaultMaxMessageSize, s.cfg.MaxMessageSize)
		require.Equal(t, defaultMaxQueuedPerPeer, s.cfg.MaxQueuedPerPeer)
		require.Equal(t, 3, s.cfg.MaxTopicsPerPeer)
		require.Equal(t, defaultWriteTimeout, s.cfg.WriteTimeout)
	})
}

// TestSubscribe checks that subscribing opens a subscription stream to each connected peer.
func TestSubscribe(t *testing.T) {
	t.Run("before connecting", func(t *testing.T) {
		ha, a, _ := newNode(t, Config{})
		hb, b, recB := newNode(t, Config{})
		require.NoError(t, a.Subscribe(testTopic))
		connect(t, ha, hb)

		e := next(t, recB.subscribed)
		require.Equal(t, testTopic, e.topic)
		require.Equal(t, ha.ID(), e.peer)
		require.DeepEqual(t, []peer.ID{ha.ID()}, b.Peers(testTopic))
		require.DeepEqual(t, []string{testTopic}, a.Topics())
	})

	t.Run("after connecting", func(t *testing.T) {
		ha, a, _ := newNode(t, Config{})
		hb, b, recB := newNode(t, Config{})
		connect(t, ha, hb)
		require.NoError(t, a.Subscribe(testTopic))

		e := next(t, recB.subscribed)
		require.Equal(t, ha.ID(), e.peer)
		require.DeepEqual(t, []peer.ID{ha.ID()}, b.Peers(testTopic))
		require.Equal(t, 0, len(a.Peers(testTopic)))
	})

	t.Run("both sides", func(t *testing.T) {
		ha, a, recA := newNode(t, Config{})
		hb, b, recB := newNode(t, Config{})
		require.NoError(t, a.Subscribe(testTopic))
		require.NoError(t, b.Subscribe(testTopic))
		connect(t, ha, hb)

		require.Equal(t, hb.ID(), next(t, recA.subscribed).peer)
		require.Equal(t, ha.ID(), next(t, recB.subscribed).peer)
		none(t, recA.subscribed)
		none(t, recB.subscribed)
	})

	t.Run("twice", func(t *testing.T) {
		_, a, _ := newNode(t, Config{})
		require.NoError(t, a.Subscribe(testTopic))
		require.ErrorIs(t, a.Subscribe(testTopic), ErrAlreadySubscribed)
	})

	t.Run("reconnect", func(t *testing.T) {
		ha, a, _ := newNode(t, Config{})
		hb, _, recB := newNode(t, Config{})
		require.NoError(t, a.Subscribe(testTopic))
		connect(t, ha, hb)
		next(t, recB.subscribed)

		require.NoError(t, ha.Network().ClosePeer(hb.ID()))
		require.Equal(t, ha.ID(), next(t, recB.unsubscribed).peer)

		connect(t, ha, hb)
		require.Equal(t, ha.ID(), next(t, recB.subscribed).peer)
	})

	t.Run("peer without waggle", func(t *testing.T) {
		ha, a, _ := newNode(t, Config{})
		hb := newHost(t)
		connect(t, ha, hb)
		require.NoError(t, a.Subscribe(testTopic))
		require.Eventually(t, func() bool {
			a.mu.Lock()
			defer a.mu.Unlock()
			return len(a.topics[testTopic].opening) == 0
		}, testTimeout, 10*time.Millisecond)
		a.mu.Lock()
		defer a.mu.Unlock()
		require.Equal(t, 0, len(a.topics[testTopic].streams))
	})
}

// TestUnsubscribe checks that unsubscribing closes the subscription streams of the topic.
func TestUnsubscribe(t *testing.T) {
	t.Run("peer is notified", func(t *testing.T) {
		ha, a, _ := newNode(t, Config{})
		hb, b, recB := newNode(t, Config{})
		require.NoError(t, a.Subscribe(testTopic))
		connect(t, ha, hb)
		next(t, recB.subscribed)

		require.NoError(t, a.Unsubscribe(testTopic))
		e := next(t, recB.unsubscribed)
		require.Equal(t, testTopic, e.topic)
		require.Equal(t, ha.ID(), e.peer)
		require.Equal(t, 0, len(b.Peers(testTopic)))
		require.ErrorIs(t, b.Send(ha.ID(), testTopic, &Message{ObjectID: []byte("o")}), ErrPeerNotSubscribed)
		require.Equal(t, 0, len(a.Topics()))
	})

	t.Run("not subscribed", func(t *testing.T) {
		_, a, _ := newNode(t, Config{})
		require.ErrorIs(t, a.Unsubscribe(testTopic), ErrNotSubscribed)
	})

	t.Run("subscribe again", func(t *testing.T) {
		ha, a, recA := newNode(t, Config{})
		hb, b, recB := newNode(t, Config{})
		require.NoError(t, a.Subscribe(testTopic))
		connect(t, ha, hb)
		next(t, recB.subscribed)
		require.NoError(t, a.Unsubscribe(testTopic))
		next(t, recB.unsubscribed)

		require.NoError(t, a.Subscribe(testTopic))
		next(t, recB.subscribed)
		require.NoError(t, b.Send(ha.ID(), testTopic, &Message{ObjectID: []byte("o")}))
		require.DeepEqual(t, []byte("o"), next(t, recA.received).msg.ObjectID)
	})
}

// TestSend checks that messages reach the peers subscribed to their topic.
func TestSend(t *testing.T) {
	t.Run("in order", func(t *testing.T) {
		ha, a, recA := newNode(t, Config{})
		hb, b, recB := newNode(t, Config{})
		require.NoError(t, a.Subscribe(testTopic))
		connect(t, ha, hb)
		next(t, recB.subscribed)

		sent := make([]*Message, 0, 200)
		for i := range 200 {
			msg := &Message{ObjectID: []byte{byte(i)}}
			switch i % 4 {
			case 1:
				msg.Metadata = []byte{byte(i), 1}
			case 2:
				msg.Pieces = bytes.Repeat([]byte{byte(i)}, 1000+i)
			case 3:
				msg.Metadata, msg.Pieces = []byte{}, []byte{}
			}
			sent = append(sent, msg)
			require.NoError(t, b.Send(ha.ID(), testTopic, msg))
		}
		for _, want := range sent {
			e := next(t, recA.received)
			require.Equal(t, testTopic, e.topic)
			require.Equal(t, hb.ID(), e.peer)
			require.DeepEqual(t, want, e.msg)
			require.Equal(t, want.Metadata == nil, e.msg.Metadata == nil)
			require.Equal(t, want.Pieces == nil, e.msg.Pieces == nil)
		}
	})

	t.Run("topics are separate", func(t *testing.T) {
		ha, a, recA := newNode(t, Config{})
		hb, b, recB := newNode(t, Config{})
		require.NoError(t, a.Subscribe("one"))
		require.NoError(t, a.Subscribe("two"))
		connect(t, ha, hb)
		next(t, recB.subscribed)
		next(t, recB.subscribed)

		require.NoError(t, b.Send(ha.ID(), "two", &Message{ObjectID: []byte("2")}))
		require.NoError(t, b.Send(ha.ID(), "one", &Message{ObjectID: []byte("1")}))
		got := map[string]string{}
		for range 2 {
			e := next(t, recA.received)
			got[e.topic] = string(e.msg.ObjectID)
		}
		require.DeepEqual(t, map[string]string{"one": "1", "two": "2"}, got)
	})

	t.Run("peer not subscribed", func(t *testing.T) {
		ha, a, _ := newNode(t, Config{})
		hb, b, recB := newNode(t, Config{})
		require.NoError(t, a.Subscribe(testTopic))
		connect(t, ha, hb)
		next(t, recB.subscribed)
		require.ErrorIs(t, b.Send(ha.ID(), "other", &Message{ObjectID: []byte("o")}), ErrPeerNotSubscribed)
		require.ErrorIs(t, a.Send(hb.ID(), testTopic, &Message{ObjectID: []byte("o")}), ErrPeerNotSubscribed)
	})

	t.Run("missing object ID", func(t *testing.T) {
		_, a, _ := newNode(t, Config{})
		require.ErrorIs(t, a.Send("p", testTopic, &Message{}), ErrMissingField)
		require.ErrorIs(t, a.Send("p", testTopic, nil), ErrMissingField)
	})

	t.Run("too large", func(t *testing.T) {
		_, a, _ := newNode(t, Config{MaxMessageSize: 100, TopicMaxMessageSize: map[string]int{"small": 10}})
		require.ErrorIs(t, a.Send("p", "small", &Message{ObjectID: make([]byte, 9)}), ErrMessageTooLarge)
		require.ErrorIs(t, a.Send("p", testTopic, &Message{ObjectID: make([]byte, 99)}), ErrMessageTooLarge)
		require.ErrorIs(t, a.Send("p", testTopic, &Message{ObjectID: make([]byte, 97)}), ErrPeerNotSubscribed)
	})

	t.Run("receiver refuses an oversized frame", func(t *testing.T) {
		ha, a, recA := newNode(t, Config{TopicMaxMessageSize: map[string]int{testTopic: 100}})
		hb, b, recB := newNode(t, Config{})
		require.NoError(t, a.Subscribe(testTopic))
		connect(t, ha, hb)
		next(t, recB.subscribed)

		require.NoError(t, b.Send(ha.ID(), testTopic, &Message{ObjectID: make([]byte, 200)}))
		next(t, recB.unsubscribed)
		none(t, recA.received)
	})

	t.Run("queue full", func(t *testing.T) {
		ha, a, recA := newNode(t, Config{})
		hb, b, recB := newNode(t, Config{MaxQueuedPerPeer: 2})
		recA.gate = make(chan struct{})
		require.NoError(t, a.Subscribe(testTopic))
		connect(t, ha, hb)
		next(t, recB.subscribed)

		// The receiver stops reading: the stream window fills, the writer blocks, then the queue fills.
		sent := 0
		full := false
		for !full && sent < 5000 {
			err := b.Send(ha.ID(), testTopic, &Message{ObjectID: []byte{byte(sent)}, Pieces: make([]byte, 60000)})
			if errors.Is(err, ErrQueueFull) {
				full = true
				break
			}
			require.NoError(t, err)
			sent++
		}
		require.Equal(t, true, full)

		close(recA.gate)
		for i := range sent {
			require.DeepEqual(t, []byte{byte(i)}, next(t, recA.received).msg.ObjectID)
		}
		require.Eventually(t, func() bool {
			return b.Send(ha.ID(), testTopic, &Message{ObjectID: []byte("after")}) == nil
		}, testTimeout, 10*time.Millisecond)
	})

	t.Run("concurrent senders", func(t *testing.T) {
		ha, a, recA := newNode(t, Config{})
		hb, b, recB := newNode(t, Config{})
		require.NoError(t, a.Subscribe(testTopic))
		connect(t, ha, hb)
		next(t, recB.subscribed)

		wg := sync.WaitGroup{}
		for g := range 8 {
			wg.Go(func() {
				for i := range 50 {
					require.NoError(t, b.Send(ha.ID(), testTopic, &Message{ObjectID: []byte{byte(g), byte(i)}}))
				}
			})
		}
		wg.Wait()

		last := map[byte]int{}
		for range 8 * 50 {
			id := next(t, recA.received).msg.ObjectID
			prev, ok := last[id[0]]
			require.Equal(t, true, !ok || int(id[1]) == prev+1, "messages of one goroutine out of order")
			last[id[0]] = int(id[1])
		}
	})
}

// TestHandleStream checks how a node handles the subscription streams that peers open.
func TestHandleStream(t *testing.T) {
	t.Run("refused topic", func(t *testing.T) {
		ha, a, _ := newNode(t, Config{})
		hb, b, recB := newNode(t, Config{AcceptTopic: func(topic string) bool { return topic != "bad" }})
		require.NoError(t, a.Subscribe("bad"))
		require.NoError(t, a.Subscribe("good"))
		connect(t, ha, hb)

		require.Equal(t, "good", next(t, recB.subscribed).topic)
		none(t, recB.subscribed)
		require.Equal(t, 0, len(b.Peers("bad")))
	})

	t.Run("topic limit", func(t *testing.T) {
		ha, a, _ := newNode(t, Config{})
		hb, _, recB := newNode(t, Config{MaxTopicsPerPeer: 1})
		require.NoError(t, a.Subscribe("one"))
		require.NoError(t, a.Subscribe("two"))
		connect(t, ha, hb)

		next(t, recB.subscribed)
		none(t, recB.subscribed)
	})

	t.Run("duplicate subscription", func(t *testing.T) {
		ha := newHost(t)
		hb, _, recB := newNode(t, Config{})
		connect(t, ha, hb)

		rawSubscribe(t, ha, hb, marshalSubscription(testTopic))
		next(t, recB.subscribed)
		waitReset(t, rawSubscribe(t, ha, hb, marshalSubscription(testTopic)))
		none(t, recB.subscribed)
	})

	t.Run("malformed subscription", func(t *testing.T) {
		ha := newHost(t)
		hb, _, recB := newNode(t, Config{})
		connect(t, ha, hb)

		waitReset(t, rawSubscribe(t, ha, hb, []byte{0xff}))
		none(t, recB.subscribed)
	})

	t.Run("subscription too large", func(t *testing.T) {
		ha := newHost(t)
		hb, _, recB := newNode(t, Config{MaxMessageSize: 16})
		connect(t, ha, hb)

		waitReset(t, rawSubscribe(t, ha, hb, marshalSubscription(string(make([]byte, 20)))))
		none(t, recB.subscribed)
	})

	t.Run("data after the subscription", func(t *testing.T) {
		ha := newHost(t)
		hb, _, recB := newNode(t, Config{})
		connect(t, ha, hb)

		st := rawSubscribe(t, ha, hb, marshalSubscription(testTopic))
		next(t, recB.subscribed)
		_, err := st.Write([]byte{1})
		require.NoError(t, err)
		next(t, recB.unsubscribed)
	})

	t.Run("peer closes its stream", func(t *testing.T) {
		ha := newHost(t)
		hb, b, recB := newNode(t, Config{})
		connect(t, ha, hb)

		st := rawSubscribe(t, ha, hb, marshalSubscription(testTopic))
		next(t, recB.subscribed)
		require.NoError(t, b.Send(ha.ID(), testTopic, &Message{ObjectID: []byte("o"), Pieces: []byte("p")}))

		body, err := readFrame(bufio.NewReader(st), 100)
		require.NoError(t, err)
		require.DeepEqual(t, (&Message{ObjectID: []byte("o"), Pieces: []byte("p")}).marshal(), body)

		require.NoError(t, st.CloseWrite())
		next(t, recB.unsubscribed)
	})
}

// TestClose checks that closing a service ends its streams and its methods.
func TestClose(t *testing.T) {
	t.Run("peers are notified", func(t *testing.T) {
		ha, a, recA := newNode(t, Config{})
		hb, b, recB := newNode(t, Config{})
		require.NoError(t, a.Subscribe(testTopic))
		require.NoError(t, b.Subscribe(testTopic))
		connect(t, ha, hb)
		next(t, recA.subscribed)
		next(t, recB.subscribed)

		require.NoError(t, a.Close())
		require.Equal(t, ha.ID(), next(t, recB.unsubscribed).peer)
		require.Equal(t, hb.ID(), next(t, recA.unsubscribed).peer)
	})

	t.Run("methods fail after close", func(t *testing.T) {
		_, a, _ := newNode(t, Config{})
		require.NoError(t, a.Close())
		require.NoError(t, a.Close())
		require.ErrorIs(t, a.Subscribe(testTopic), ErrClosed)
		require.ErrorIs(t, a.Send("p", testTopic, &Message{ObjectID: []byte("o")}), ErrClosed)
	})

	t.Run("waits for its streams", func(t *testing.T) {
		ha, a, _ := newNode(t, Config{})
		hb, b, _ := newNode(t, Config{})
		require.NoError(t, a.Subscribe(testTopic))
		require.NoError(t, b.Subscribe(testTopic))
		connect(t, ha, hb)
		require.Eventually(t, func() bool { return len(a.Peers(testTopic)) == 1 }, testTimeout, 10*time.Millisecond)

		done := make(chan struct{})
		go func() {
			require.NoError(t, a.Close())
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(testTimeout):
			t.Fatal("Close did not return")
		}
		require.Equal(t, 0, len(a.Peers(testTopic)))
		a.mu.Lock()
		defer a.mu.Unlock()
		require.Equal(t, 0, len(a.topics[testTopic].streams))
	})
}
