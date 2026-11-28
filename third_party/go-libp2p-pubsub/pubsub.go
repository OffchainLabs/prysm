package pubsub

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"iter"
	"log/slog"
	"math/bits"
	"math/rand"
	"sync"
	"sync/atomic"
	"time"

	"github.com/libp2p/go-libp2p-pubsub/internal/gologshim"
	pb "github.com/libp2p/go-libp2p-pubsub/pb"
	"github.com/libp2p/go-libp2p-pubsub/timecache"

	"github.com/libp2p/go-libp2p/core/crypto"
	"github.com/libp2p/go-libp2p/core/discovery"
	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/core/network"
	"github.com/libp2p/go-libp2p/core/peer"
	"github.com/libp2p/go-libp2p/core/protocol"
	"google.golang.org/protobuf/proto"
)

const (
	// DefaultMaximumMessageSize is 1MiB.
	DefaultMaxMessageSize = 1 << 20
	// DefaultMaxControlMessageSize is 512KiB.
	DefaultMaxControlMessageSize = 512 << 10
)

var (
	// TimeCacheDuration specifies how long a message ID will be remembered as seen.
	// Use WithSeenMessagesTTL to configure this per pubsub instance, instead of overriding the global default.
	TimeCacheDuration = 120 * time.Second

	// TimeCacheStrategy specifies which type of lookup/cleanup strategy is used by the seen messages cache.
	// Use WithSeenMessagesStrategy to configure this per pubsub instance, instead of overriding the global default.
	TimeCacheStrategy = timecache.Strategy_FirstSeen

	// ErrSubscriptionCancelled may be returned when a subscription Next() is called after the
	// subscription has been cancelled.
	ErrSubscriptionCancelled = errors.New("subscription cancelled")
)

type ProtocolMatchFn = func(protocol.ID) func(protocol.ID) bool

type peerTopicState struct {
	requestsPartial bool
	supportsPartial bool
}

type peerOutgoingStream struct {
	network.Stream
	FirstMessage chan *RPC
	Cancel       context.CancelFunc
}

// PubSub is the implementation of the pubsub system.
type PubSub struct {
	// atomic counter for seqnos
	// NOTE: Must be declared at the top of the struct as we perform atomic
	// operations on this field.
	//
	// See: https://golang.org/pkg/sync/atomic/#pkg-note-BUG
	counter uint64

	host host.Host

	rt PubSubRouter

	val *validation

	disc *discover

	tracer *pubsubTracer

	logger *slog.Logger
	// rpcLogger is a logger that is only used to log RPC sends and receives
	rpcLogger *slog.Logger

	peerFilter PeerFilter

	// maxMessageSize is the maximum message size; it applies globally to all
	// topics.
	maxMessageSize int

	// maxControlMessageSize is the maximum size for control messages.
	maxControlMessageSize int

	// size of the outbound message channel that we maintain for each peer
	peerOutboundQueueSize int
	// hose, when set, is the node-wide window over frames in flight (WithHoseWindow).
	hose *hoseWindow
	// queueHooks, when set, installs the writer's side of the v0.5 rules on each new peer queue
	// (WithSpecV05).
	queueHooks func(*rpcQueue)
	// admitMsg, when set, decides whether a received message enters at all: at ingress, before
	// Preprocess and validation, and again when validation finishes (SEACAST's gate,
	// seacast_accept.go: a chunk of a group past its lifetime is ignored); validated says which of
	// the two. processLoop goroutine.
	admitMsg func(msg *Message, validated bool) bool
	// onVerdict, when set, hears each non-local message's validation verdict (seacast_accept.go).
	onVerdict func(src peer.ID, msg *Message, result ValidationResult)
	// admitUnsubscribed, when set, admits a received message on a topic we neither subscribe to nor
	// relay (seacast_want.go: the sampler's answers). processLoop goroutine.
	admitUnsubscribed func(m *pb.Message, from peer.ID) bool
	// upload counts the bytes this node has written to its streams, by class (upload.go).
	upload uploadCounter

	// incoming messages from other peers
	incoming chan incomingUnion

	// addSub is a control channel for us to add and remove subscriptions
	addSub chan *addSubReq

	// addRelay is a control channel for us to add and remove relays
	addRelay chan *addRelayReq

	// rmRelay is a relay cancellation channel
	rmRelay chan string

	// get list of topics we are subscribed to
	getTopics chan *topicReq

	// get chan of peers we are connected to
	getPeers chan *listPeerReq

	// send subscription here to cancel it
	cancelCh chan *Subscription

	// addSub is a channel for us to add a topic
	addTopic chan *addTopicReq

	// removeTopic is a topic cancellation channel
	rmTopic chan *rmTopicReq

	// a notification channel for new peer connections accumulated
	newPeers       chan struct{}
	newPeersPrioLk sync.RWMutex
	newPeersMx     sync.Mutex
	newPeersPend   map[peer.ID]struct{}

	// a notification channel for new outoging peer streams
	newPeerStream chan peerOutgoingStream

	// a notification channel for errors opening new peer streams
	newPeerError chan peer.ID

	// a notification channel for when our peers die
	peerDead       chan struct{}
	peerDeadPrioLk sync.RWMutex
	peerDeadMx     sync.Mutex
	peerDeadPend   map[peer.ID]struct{}
	// backoff for retrying new connections to dead peers
	deadPeerBackoff *backoff

	// The set of topics we are subscribed to
	mySubs map[string]map[*Subscription]struct{}

	// The set of topics we are relaying for
	myRelays map[string]int

	// The set of topics we are interested in
	myTopics map[string]*Topic

	// topics tracks which topics each of our peers are subscribed to
	topics map[string]map[peer.ID]peerTopicState

	// partialInterest tracks peers that request partial messages on a topic they are *not*
	// subscribed to. It is deliberately separate from topics rather than a flag inside
	// peerTopicState: everything that selects mesh peers, gossip targets and full-message
	// recipients reads topics, and a partial-interest peer must appear in none of those. A
	// separate map makes that true by construction instead of by remembering to filter.
	partialInterest map[string]map[peer.ID]peerTopicState

	// myPartialInterest is the same thing from our side: topics we have joined and want
	// partial messages on without subscribing. Announced to new peers in the hello packet.
	myPartialInterest map[string]bool

	// sendMsg handles messages that have been validated
	sendMsg chan *Message

	// sendMessageBatch publishes a batch of messages
	sendMessageBatch chan messageBatchAndPublishOptions

	// addVal handles validator registration requests
	addVal chan *addValReq

	// rmVal handles validator unregistration requests
	rmVal chan *rmValReq

	// eval thunk in event loop
	eval chan func()

	// peer blacklist
	blacklist     Blacklist
	blacklistPeer chan peer.ID

	peers map[peer.ID]*rpcQueue

	// sendDelay, when set (test-only), stalls this
	// node's outbound writer per RPC, so its rpcQueue backs up and overflows through the
	// normal doDropRPC path -- real queue pressure from a slow drain, not a probabilistic
	// strip (that is F2a). Models a node whose send path cannot keep up. Atomic, in nanoseconds: a fixture
	// may set it after the network is up (seacast_probewrite_test.go).
	sendDelay atomic.Int64

	inboundStreamsMx sync.Mutex
	inboundStreams   map[peer.ID]inboundHandler

	seenMessages    timecache.TimeCache
	seenMsgTTL      time.Duration
	seenMsgStrategy timecache.Strategy

	// deliveredMessages tracks messages delivered to subscribers and routed to peers.
	// It deduplicates publishes of already-delivered messages, while still allowing
	// republishes of messages that were only seen (e.g. ValidationIgnore).
	deliveredMessages timecache.TimeCache

	// generator used to compute the ID for a message
	idGen *msgIDGenerator

	// key for signing messages; nil when signing is disabled
	signKey crypto.PrivKey
	// source ID for signed messages; corresponds to signKey, empty when signing is disabled.
	// If empty, the author and seq-nr are completely omitted from the messages.
	signID peer.ID
	// strict mode rejects all unsigned messages prior to validation
	signPolicy MessageSignaturePolicy

	// filter for tracking subscriptions in topics of interest; if nil, then we track all subscriptions
	subFilter SubscriptionFilter

	// protoMatchFunc is a matching function for protocol selection.
	protoMatchFunc ProtocolMatchFn

	ctx context.Context

	// appSpecificRpcInspector is an auxiliary that may be set by the application to inspect incoming RPCs prior to
	// processing them. The inspector is invoked on an accepted RPC right prior to handling it.
	// The return value of the inspector function is an error indicating whether the RPC should be processed or not.
	// If the error is nil, the RPC is processed as usual. If the error is non-nil, the RPC is dropped.
	appSpecificRpcInspector func(peer.ID, *RPC) error
}

// PubSubRouter is the message router component of PubSub.
type PubSubRouter interface {
	// Protocols returns the list of protocols supported by the router.
	Protocols() []protocol.ID
	// Attach is invoked by the PubSub constructor to attach the router to a
	// freshly initialized PubSub instance.
	Attach(*PubSub)
	// OnNewOutboundStream notifies the router that a new outbound stream has been opened.
	// It includes a reference to the initial RPC that will be sent to the peer.
	// Routers may add messages to the RPC to try to have them sent in the
	// initial packet. This is also referred to as the "hello packet."
	OnNewOutboundStream(peer.ID, protocol.ID, *RPC) *RPC
	// OnClosedOutboundStream notifies the router that an outbound stream has been closed.
	OnClosedOutboundStream(peer.ID)
	OnNewIncomingStream(peer.ID, protocol.ID)
	OnClosedIncomingStream(peer.ID, protocol.ID)
	// EnoughPeers returns whether the router needs more peers before it's ready to publish new records.
	// Suggested (if greater than 0) is a suggested number of peers that the router should need.
	EnoughPeers(topic string, suggested int) bool
	// AcceptFrom is invoked on any RPC envelope before pushing it to the validation pipeline
	// or processing control information.
	// Allows routers with internal scoring to vet peers before committing any processing resources
	// to the message and implement an effective graylist and react to validation queue overload.
	AcceptFrom(peer.ID) AcceptStatus
	// Preprocess is invoked on messages in the RPC envelope right before pushing it to
	// the validation pipeline
	Preprocess(from peer.ID, msgs []*Message)
	// HandleRPC is invoked to process control messages in the RPC envelope.
	// It is invoked after subscriptions and payload messages have been processed.
	HandleRPC(*RPC)
	// Publish is invoked to forward a new message that has been validated.
	Publish(*Message)
	// Join notifies the router that we want to receive and forward messages in a topic.
	// It is invoked after the subscription announcement.
	Join(topic string)
	// Leave notifies the router that we are no longer interested in a topic.
	// It is invoked after the unsubscription announcement.
	Leave(topic string)
}

type BatchPublisher interface {
	PublishBatch(messages []*Message, opts *BatchPublishOptions)
}

type AcceptStatus int

const (
	// AcceptNone signals to drop the incoming RPC
	AcceptNone AcceptStatus = iota
	// AcceptControl signals to accept the incoming RPC only for control message processing by
	// the router. Included payload messages will _not_ be pushed to the validation queue.
	AcceptControl
	// AcceptAll signals to accept the incoming RPC for full processing
	AcceptAll
)

type Message struct {
	*pb.Message
	ID            string
	ReceivedFrom  peer.ID
	ValidatorData any
	Local         bool
	// rebuilt marks a publication of chunks this node rebuilt (WithRebuiltPublication).
	rebuilt bool
	// node is a chunk's arrival as the SEACAST node admitted it (seacast_node_chunk.go).
	node *nodeAttempt
}

func (m *Message) GetFrom() peer.ID {
	return peer.ID(m.Message.GetFrom())
}

// inboundHandler tracks an active inbound stream handler. The done channel is
// closed when the handler exits, allowing successive handlers for the same peer
// to serialize their newStream/closedStream notifications.
type inboundHandler struct {
	s    network.Stream
	done chan struct{}
}

type incomingKind uint8

const (
	incomingKindRPC = iota
	incomingKindNewStream
	incomingKindClosedStream
)

// incomingUnion wraps the different messages the incoming stream handler can
// send. We want these kinds of messages to be serialized.
type incomingUnion struct {
	rpc *RPC // only set when kind == RPC
	// s is only set when kind == NewStream or kind == ClosedStream
	s    network.Stream
	kind incomingKind
}

type RPC struct {
	pb.RPC

	// unexported on purpose, not sending this over the wire
	from peer.ID
	// wire size, set by the router before the RPC enters an outbound queue (queue accounting)
	size int
	// solicited marks an IWANT answer: the peer asked for these frames after any bitmap it
	// sent, so the dispatch-time cancel and projection leave them alone (havebitmap.go).
	solicited bool
	// replay marks an owed answer the queue took back in once there was room (A′, rpc_queue.go):
	// it takes room from no push; among the payload's frames it competes as an ordinary answer, and
	// it makes no other entry ahead of it wait for the hose nor is chosen ahead of one (fullLocked,
	// hasDataLocked, replayLead).
	replay bool
	// own marks a push of chunks this node published and did not rebuild (choose.go, §4.12's
	// own_chunk), set at enqueue; never an answer.
	own bool
	// repair marks a push of chunks this node rebuilt (§4.6's push_rebuilt), set by the router before it
	// enqueues it; the writer counts the frames written (OutboundStat.RepairFrames). Measurement only.
	repair bool
	// asks is every ask id the writer writes with this RPC, lost ones included, for v0.5's E
	// (specv05.go): set by the writer as it pops the RPC, read at the write. lostOnly marks an RPC
	// whose asks a class loss took entirely: reported at the write, then nothing is written. popped is
	// the pop's number in askSeq's order (rpc_queue.go): only an ask dispatched before it can be one
	// this RPC carries.
	asks     []string
	lostOnly bool
	popped   uint64
}

func (rpc *RPC) From() peer.ID {
	return rpc.from
}

// LogValue implements slog.LogValuer.
func (rpc *RPC) LogValue() slog.Value {
	// Messages
	msgs := make([]any, 0, len(rpc.Publish))
	for _, msg := range rpc.Publish {
		msgs = append(msgs, slog.Group(
			"message",
			slog.String("topic", msg.GetTopic()),
			slog.Any("dataPrefix", msg.Data[0:min(len(msg.Data), 32)]),
			slog.Any("dataLen", len(msg.Data)),
		))
	}

	fields := make([]slog.Attr, 0, len(msgs)+3)
	if len(msgs) > 0 {
		fields = append(fields, slog.Group("publish", msgs...))
	}
	if rpc.Control != nil {
		fields = append(fields, slog.Any("control", rpc.Control))
	}
	if rpc.Subscriptions != nil {
		fields = append(fields, slog.Any("subscriptions", rpc.Subscriptions))
	}
	if rpc.Partial != nil {
		fields = append(fields, slog.Any("Partial", rpc.Partial))
	}
	return slog.GroupValue(fields...)
}

// split splits the given RPC. If a sub RPC is too large and can't be split
// further (e.g. Message data is bigger than the RPC limit, or a single
// non-publish/non-partial message entry is bigger than the control limit), then
// it will be returned as an oversized RPC. The caller should filter out
// oversized RPCs.
func (rpc *RPC) split(limit, controlLimit int) iter.Seq[*RPC] {
	return func(yield func(*RPC) bool) {
		nextRPC := &RPC{from: rpc.from}

		{
			nextRPCSize := 0

			messagesInNextRPC := 0
			messageSlice := rpc.Publish

			// Merge/Append publish messages. This pattern is optimized compared the
			// the patterns for other fields because this is the common cause for
			// splitting a message.
			for _, msg := range rpc.Publish {
				// We know the message field number is <15 so this is safe.
				incrementalSize := pbFieldNumberLT15Size + sizeOfEmbeddedMsg(proto.Size(msg))
				if nextRPCSize+incrementalSize > limit {
					// The message doesn't fit. Let's set the messages that did fit
					// into this RPC, yield it, then make a new one
					nextRPC.Publish = messageSlice[:messagesInNextRPC]
					messageSlice = messageSlice[messagesInNextRPC:]
					if !yield(nextRPC) {
						return
					}

					nextRPC = &RPC{from: rpc.from}
					nextRPCSize = 0
					messagesInNextRPC = 0
				}
				messagesInNextRPC++
				nextRPCSize += incrementalSize
			}

			if nextRPCSize > 0 {
				// yield the message here for simplicity. We aren't optimally
				// packing this RPC, but we avoid successively calling proto.Size
				// on the messages for the next parts.
				nextRPC.Publish = messageSlice[:messagesInNextRPC]
				if !yield(nextRPC) {
					return
				}
			}
		}

		// Fast path check. It's possible the original RPC is now small enough
		// without the messages to publish
		originalPublishSlice := rpc.Publish
		rpc.Publish = nil
		defer func() {
			// Restore the original message before returning
			rpc.Publish = originalPublishSlice
		}()
		if s := proto.Size(&rpc.RPC); s <= limit && controlRPCSize(rpc) <= controlLimit {
			if s != 0 {
				nextRPC = &RPC{from: rpc.from}
				proto.Merge(&nextRPC.RPC, &rpc.RPC)
				yield(nextRPC)
			}
			return
		}

		// We have to split the RPC into multiple parts
		nextRPC = &RPC{from: rpc.from}

		// Merge/Append Subscriptions
		for _, sub := range rpc.Subscriptions {
			if nextRPC.Subscriptions = append(nextRPC.Subscriptions, sub); nextRPC.exceedsSizeLimits(limit, controlLimit) {
				nextRPC.Subscriptions = nextRPC.Subscriptions[:len(nextRPC.Subscriptions)-1]
				if !yield(nextRPC) {
					return
				}

				nextRPC = &RPC{from: rpc.from}
				nextRPC.Subscriptions = append(nextRPC.Subscriptions, sub)
			}
		}

		// Merge/Append Control messages
		if ctl := rpc.Control; ctl != nil {
			if nextRPC.Control == nil {
				nextRPC.Control = &pb.ControlMessage{}
				if nextRPC.exceedsSizeLimits(limit, controlLimit) {
					nextRPC.Control = nil
					if !yield(nextRPC) {
						return
					}
					nextRPC = &RPC{RPC: pb.RPC{Control: &pb.ControlMessage{}}, from: rpc.from}
				}
			}

			if extensions := ctl.GetExtensions(); extensions != nil {
				if nextRPC.Control.Extensions = extensions; nextRPC.exceedsSizeLimits(limit, controlLimit) {
					nextRPC.Control.Extensions = nil
					if !yield(nextRPC) {
						return
					}

					nextRPC = &RPC{RPC: pb.RPC{Control: &pb.ControlMessage{
						Extensions: extensions,
					}}, from: rpc.from}
				}
			}

			for _, graft := range ctl.GetGraft() {
				if nextRPC.Control.Graft = append(nextRPC.Control.Graft, graft); nextRPC.exceedsSizeLimits(limit, controlLimit) {
					nextRPC.Control.Graft = nextRPC.Control.Graft[:len(nextRPC.Control.Graft)-1]
					if !yield(nextRPC) {
						return
					}
					nextRPC = &RPC{RPC: pb.RPC{Control: &pb.ControlMessage{}}, from: rpc.from}
					nextRPC.Control.Graft = append(nextRPC.Control.Graft, graft)
				}
			}

			for _, prune := range ctl.GetPrune() {
				if nextRPC.Control.Prune = append(nextRPC.Control.Prune, prune); nextRPC.exceedsSizeLimits(limit, controlLimit) {
					nextRPC.Control.Prune = nextRPC.Control.Prune[:len(nextRPC.Control.Prune)-1]
					if !yield(nextRPC) {
						return
					}
					nextRPC = &RPC{RPC: pb.RPC{Control: &pb.ControlMessage{}}, from: rpc.from}
					nextRPC.Control.Prune = append(nextRPC.Control.Prune, prune)
				}
			}

			for _, iwant := range ctl.GetIwant() {
				if len(nextRPC.Control.Iwant) == 0 {
					// Initialize with a single IWANT.
					// For IWANTs we don't need more than a single one,
					// since there are no topic IDs here.
					newIWant := &pb.ControlIWant{}
					if nextRPC.Control.Iwant = append(nextRPC.Control.Iwant, newIWant); nextRPC.exceedsSizeLimits(limit, controlLimit) {
						nextRPC.Control.Iwant = nextRPC.Control.Iwant[:len(nextRPC.Control.Iwant)-1]
						if !yield(nextRPC) {
							return
						}
						nextRPC = &RPC{RPC: pb.RPC{Control: &pb.ControlMessage{
							Iwant: []*pb.ControlIWant{newIWant},
						}}, from: rpc.from}
					}
				}
				for _, msgID := range iwant.GetMessageIDs() {
					if nextRPC.Control.Iwant[0].MessageIDs = append(nextRPC.Control.Iwant[0].MessageIDs, msgID); nextRPC.exceedsSizeLimits(limit, controlLimit) {
						nextRPC.Control.Iwant[0].MessageIDs = nextRPC.Control.Iwant[0].MessageIDs[:len(nextRPC.Control.Iwant[0].MessageIDs)-1]
						if !yield(nextRPC) {
							return
						}
						nextRPC = &RPC{RPC: pb.RPC{Control: &pb.ControlMessage{
							Iwant: []*pb.ControlIWant{{MessageIDs: []string{msgID}}},
						}}, from: rpc.from}
					}
				}
			}

			for _, idontwant := range ctl.GetIdontwant() {
				if len(nextRPC.Control.Idontwant) == 0 {
					newIDontWant := &pb.ControlIDontWant{}
					if nextRPC.Control.Idontwant = append(nextRPC.Control.Idontwant, newIDontWant); nextRPC.exceedsSizeLimits(limit, controlLimit) {
						nextRPC.Control.Idontwant = nextRPC.Control.Idontwant[:len(nextRPC.Control.Idontwant)-1]
						if !yield(nextRPC) {
							return
						}
						nextRPC = &RPC{RPC: pb.RPC{Control: &pb.ControlMessage{
							Idontwant: []*pb.ControlIDontWant{newIDontWant},
						}}, from: rpc.from}
					}
				}
				for _, msgID := range idontwant.GetMessageIDs() {
					if nextRPC.Control.Idontwant[0].MessageIDs = append(nextRPC.Control.Idontwant[0].MessageIDs, msgID); nextRPC.exceedsSizeLimits(limit, controlLimit) {
						nextRPC.Control.Idontwant[0].MessageIDs = nextRPC.Control.Idontwant[0].MessageIDs[:len(nextRPC.Control.Idontwant[0].MessageIDs)-1]
						if !yield(nextRPC) {
							return
						}
						nextRPC = &RPC{RPC: pb.RPC{Control: &pb.ControlMessage{
							Idontwant: []*pb.ControlIDontWant{{MessageIDs: []string{msgID}}},
						}}, from: rpc.from}
					}
				}
			}

			for _, ihave := range ctl.GetIhave() {
				if len(nextRPC.Control.Ihave) == 0 ||
					nextRPC.Control.Ihave[len(nextRPC.Control.Ihave)-1].TopicID != ihave.TopicID {
					// Start a new IHAVE if we are referencing a new topic ID
					newIhave := &pb.ControlIHave{TopicID: ihave.TopicID}
					if nextRPC.Control.Ihave = append(nextRPC.Control.Ihave, newIhave); nextRPC.exceedsSizeLimits(limit, controlLimit) {
						nextRPC.Control.Ihave = nextRPC.Control.Ihave[:len(nextRPC.Control.Ihave)-1]
						if !yield(nextRPC) {
							return
						}
						nextRPC = &RPC{RPC: pb.RPC{Control: &pb.ControlMessage{
							Ihave: []*pb.ControlIHave{newIhave},
						}}, from: rpc.from}
					}
				}
				for _, msgID := range ihave.GetMessageIDs() {
					lastIHave := nextRPC.Control.Ihave[len(nextRPC.Control.Ihave)-1]
					if lastIHave.MessageIDs = append(lastIHave.MessageIDs, msgID); nextRPC.exceedsSizeLimits(limit, controlLimit) {
						lastIHave.MessageIDs = lastIHave.MessageIDs[:len(lastIHave.MessageIDs)-1]
						if !yield(nextRPC) {
							return
						}
						nextRPC = &RPC{RPC: pb.RPC{Control: &pb.ControlMessage{
							Ihave: []*pb.ControlIHave{{TopicID: ihave.TopicID, MessageIDs: []string{msgID}}},
						}}, from: rpc.from}
					}
				}
			}
		}

		if proto.Size(&nextRPC.RPC) > 0 {
			if !yield(nextRPC) {
				return
			}
		}
	}
}

func (rpc *RPC) exceedsSizeLimits(limit, controlLimit int) bool {
	return proto.Size(&rpc.RPC) > limit || controlRPCSize(rpc) > controlLimit
}

func controlRPCSize(rpc *RPC) int {
	if rpc == nil {
		return 0
	}
	// Compute the encoded size of an RPC containing only the Subscriptions and
	// Control fields, without allocating a temporary pb.RPC. Calling proto.Size
	// on the existing sub-message pointers doesn't allocate, whereas building a
	// throwaway pb.RPC{Subscriptions, Control} escapes to the heap.
	var size int
	// Subscriptions are field 1 in pb.RPC (field number < 16).
	for _, sub := range rpc.Subscriptions {
		size += pbFieldNumberLT15Size + sizeOfEmbeddedMsg(proto.Size(sub))
	}
	// Control is field 3 in pb.RPC (field number < 16).
	if rpc.Control != nil {
		size += pbFieldNumberLT15Size + sizeOfEmbeddedMsg(proto.Size(rpc.Control))
	}
	return size
}

// pbFieldNumberLT15Size is the number of bytes required to encode a protobuf
// field number less than or equal to 15 along with its wire type. This is 1
// byte because the protobuf encoding of field numbers is a varint encoding of:
// fieldNumber << 3 | wireType
// Refer to https://protobuf.dev/programming-guides/encoding/#structure
// for more details on the encoding of messages. You may also reference the
// concrete implementation of proto.Size(&pb.RPC{})
const pbFieldNumberLT15Size = 1

func sovRpc(x uint64) (n int) {
	return (bits.Len64(x) + 6) / 7
}

func sizeOfEmbeddedMsg(
	msgSize int,
) int {
	prefixSize := sovRpc(uint64(msgSize))
	return prefixSize + msgSize
}

type Option func(*PubSub) error

// NewPubSub returns a new PubSub management object.
func NewPubSub(ctx context.Context, h host.Host, rt PubSubRouter, opts ...Option) (*PubSub, error) {
	log := gologshim.Logger("pubsub").With(slog.Attr{Key: "id", Value: slog.StringValue(h.ID().String())})

	ps := &PubSub{
		host:                  h,
		ctx:                   ctx,
		rt:                    rt,
		logger:                log,
		val:                   newValidation(),
		peerFilter:            DefaultPeerFilter,
		disc:                  &discover{},
		maxMessageSize:        DefaultMaxMessageSize,
		maxControlMessageSize: DefaultMaxControlMessageSize,
		peerOutboundQueueSize: 32,
		signID:                h.ID(),
		signKey:               nil,
		signPolicy:            StrictSign,
		incoming:              make(chan incomingUnion, 32),
		newPeers:              make(chan struct{}, 1),
		newPeersPend:          make(map[peer.ID]struct{}),
		newPeerStream:         make(chan peerOutgoingStream),
		newPeerError:          make(chan peer.ID),
		peerDead:              make(chan struct{}, 1),
		peerDeadPend:          make(map[peer.ID]struct{}),
		deadPeerBackoff:       newBackoff(ctx, 1000, BackoffCleanupInterval, MaxBackoffAttempts),
		cancelCh:              make(chan *Subscription),
		getPeers:              make(chan *listPeerReq),
		addSub:                make(chan *addSubReq),
		addRelay:              make(chan *addRelayReq),
		rmRelay:               make(chan string),
		addTopic:              make(chan *addTopicReq),
		rmTopic:               make(chan *rmTopicReq),
		getTopics:             make(chan *topicReq),
		sendMsg:               make(chan *Message, 32),
		sendMessageBatch:      make(chan messageBatchAndPublishOptions, 1),
		addVal:                make(chan *addValReq),
		rmVal:                 make(chan *rmValReq),
		eval:                  make(chan func()),
		myTopics:              make(map[string]*Topic),
		mySubs:                make(map[string]map[*Subscription]struct{}),
		myRelays:              make(map[string]int),
		topics:                make(map[string]map[peer.ID]peerTopicState),
		partialInterest:       make(map[string]map[peer.ID]peerTopicState),
		myPartialInterest:     make(map[string]bool),
		peers:                 make(map[peer.ID]*rpcQueue),
		inboundStreams:        make(map[peer.ID]inboundHandler),
		blacklist:             NewMapBlacklist(),
		blacklistPeer:         make(chan peer.ID),
		seenMsgTTL:            TimeCacheDuration,
		seenMsgStrategy:       TimeCacheStrategy,
		idGen:                 newMsgIdGenerator(),
		counter:               uint64(time.Now().UnixNano()),
	}

	for _, opt := range opts {
		err := opt(ps)
		if err != nil {
			return nil, err
		}
	}

	if ps.rpcLogger == nil {
		ps.rpcLogger = slog.New(ps.logger.Handler().WithAttrs([]slog.Attr{slog.String("system", "pubsub/rpc")}))
	}

	if ps.signPolicy.mustSign() {
		if ps.signID == "" {
			return nil, fmt.Errorf("strict signature usage enabled but message author was disabled")
		}
		ps.signKey = ps.host.Peerstore().PrivKey(ps.signID)
		if ps.signKey == nil {
			return nil, fmt.Errorf("can't sign for peer %s: no private key", ps.signID)
		}
	}

	ps.seenMessages = timecache.NewTimeCacheWithStrategy(ps.seenMsgStrategy, ps.seenMsgTTL)
	ps.deliveredMessages = timecache.NewTimeCacheWithStrategy(ps.seenMsgStrategy, ps.seenMsgTTL)

	if err := ps.disc.Start(ps); err != nil {
		return nil, err
	}

	rt.Attach(ps)

	for _, id := range rt.Protocols() {
		if ps.protoMatchFunc != nil {
			h.SetStreamHandlerMatch(id, ps.protoMatchFunc(id), ps.handleNewStream)
		} else {
			h.SetStreamHandler(id, ps.handleNewStream)
		}
	}
	go ps.watchForNewPeers(ctx)

	ps.val.Start(ps)

	go ps.processLoop(ctx)

	return ps, nil
}

// MsgIdFunction returns a unique ID for the passed Message, and PubSub can be customized to use any
// implementation of this function by configuring it with the Option from WithMessageIdFn.
type MsgIdFunction func(pmsg *pb.Message) string

// WithMessageIdFn is an option to customize the way a message ID is computed for a pubsub message.
// The default ID function is DefaultMsgIdFn (concatenate source and seq nr.),
// but it can be customized to e.g. the hash of the message.
func WithMessageIdFn(fn MsgIdFunction) Option {
	return func(p *PubSub) error {
		p.idGen.Default = fn
		return nil
	}
}

// PeerFilter is used to filter pubsub peers. It should return true for peers that are accepted for
// a given topic. PubSub can be customized to use any implementation of this function by configuring
// it with the Option from WithPeerFilter.
type PeerFilter func(pid peer.ID, topic string) bool

// WithPeerFilter is an option to set a filter for pubsub peers.
// The default peer filter is DefaultPeerFilter (which always returns true), but it can be customized
// to any custom implementation.
func WithPeerFilter(filter PeerFilter) Option {
	return func(p *PubSub) error {
		p.peerFilter = filter
		return nil
	}
}

// WithPeerOutboundQueueSize is an option to set the buffer size for outbound messages to a peer
// We start dropping messages to a peer if the outbound queue if full
func WithPeerOutboundQueueSize(size int) Option {
	return func(p *PubSub) error {
		if size <= 0 {
			return errors.New("outbound queue size must always be positive")
		}
		p.peerOutboundQueueSize = size
		return nil
	}
}

// WithMessageSignaturePolicy sets the mode of operation for producing and verifying message signatures.
func WithMessageSignaturePolicy(policy MessageSignaturePolicy) Option {
	return func(p *PubSub) error {
		p.signPolicy = policy
		return nil
	}
}

// WithMessageSigning enables or disables message signing (enabled by default).
// Deprecated: signature verification without message signing,
// or message signing without verification, are not recommended.
func WithMessageSigning(enabled bool) Option {
	return func(p *PubSub) error {
		if enabled {
			p.signPolicy |= msgSigning
		} else {
			p.signPolicy &^= msgSigning
		}
		return nil
	}
}

// WithMessageAuthor sets the author for outbound messages to the given peer ID
// (defaults to the host's ID). If message signing is enabled, the private key
// must be available in the host's peerstore.
func WithMessageAuthor(author peer.ID) Option {
	return func(p *PubSub) error {
		author := author
		if author == "" {
			author = p.host.ID()
		}
		p.signID = author
		return nil
	}
}

// WithNoAuthor omits the author and seq-number data of messages, and disables the use of signatures.
// Not recommended to use with the default message ID function, see WithMessageIdFn.
func WithNoAuthor() Option {
	return func(p *PubSub) error {
		p.signID = ""
		p.signPolicy &^= msgSigning
		return nil
	}
}

// WithStrictSignatureVerification is an option to enable or disable strict message signing.
// When enabled (which is the default), unsigned messages will be discarded.
// Deprecated: signature verification without message signing,
// or message signing without verification, are not recommended.
func WithStrictSignatureVerification(required bool) Option {
	return func(p *PubSub) error {
		if required {
			p.signPolicy |= msgVerification
		} else {
			p.signPolicy &^= msgVerification
		}
		return nil
	}
}

// WithBlacklist provides an implementation of the blacklist; the default is a
// MapBlacklist
func WithBlacklist(b Blacklist) Option {
	return func(p *PubSub) error {
		p.blacklist = b
		return nil
	}
}

// WithDiscovery provides a discovery mechanism used to bootstrap and provide peers into PubSub
func WithDiscovery(d discovery.Discovery, opts ...DiscoverOpt) Option {
	return func(p *PubSub) error {
		discoverOpts := defaultDiscoverOptions()
		for _, opt := range opts {
			err := opt(discoverOpts)
			if err != nil {
				return err
			}
		}

		p.disc.discovery = &pubSubDiscovery{Discovery: d, opts: discoverOpts.opts}
		p.disc.options = discoverOpts
		return nil
	}
}

// WithEventTracer provides a tracer for the pubsub system
func WithEventTracer(tracer EventTracer) Option {
	return func(p *PubSub) error {
		if p.tracer != nil {
			p.tracer.tracer = tracer
		} else {
			p.tracer = &pubsubTracer{tracer: tracer, pid: p.host.ID(), idGen: p.idGen}
		}
		return nil
	}
}

// WithRawTracer adds a raw tracer to the pubsub system.
// Multiple tracers can be added using multiple invocations of the option.
func WithRawTracer(tracer RawTracer) Option {
	return func(p *PubSub) error {
		if p.tracer != nil {
			p.tracer.raw = append(p.tracer.raw, tracer)
		} else {
			p.tracer = &pubsubTracer{raw: []RawTracer{tracer}, pid: p.host.ID(), idGen: p.idGen}
		}
		return nil
	}
}

// WithLogger customizes pubsub's logger.
func WithLogger(logger *slog.Logger) Option {
	return func(p *PubSub) error {
		p.logger = logger
		return nil
	}
}

// WithRPCLogger customizes pubsub's RPC logger
func WithRPCLogger(logger *slog.Logger) Option {
	return func(p *PubSub) error {
		p.rpcLogger = logger
		return nil
	}
}

// WithMaxMessageSize sets the global maximum message size for pubsub wire
// messages. The default value is 1MiB (DefaultMaxMessageSize).
//
// Observe the following warnings when setting this option.
//
// WARNING #1: Make sure to change the default protocol prefixes for floodsub
// (FloodSubID) and gossipsub (GossipSubID). This avoids accidentally joining
// the public default network, which uses the default max message size, and
// therefore will cause messages to be dropped.
//
// WARNING #2: Reducing the default max message limit is fine, if you are
// certain that your application messages will not exceed the new limit.
// However, be wary of increasing the limit, as pubsub networks are naturally
// write-amplifying, i.e. for every message we receive, we send D copies of the
// message to our peers. If those messages are large, the bandwidth requirements
// will grow linearly. Note that propagation is sent on the uplink, which
// traditionally is more constrained than the downlink. Instead, consider
// out-of-band retrieval for large messages, by sending a CID (Content-ID) or
// another type of locator, such that messages can be fetched on-demand, rather
// than being pushed proactively. Under this design, you'd use the pubsub layer
// as a signalling system, rather than a data delivery system.
func WithMaxMessageSize(maxMessageSize int) Option {
	return func(ps *PubSub) error {
		ps.maxMessageSize = maxMessageSize
		return nil
	}
}

// WithMaxControlMessageSize sets the maximum size for pubsub control messages.
// The default value is 512KiB (DefaultMaxControlMessageSize).
func WithMaxControlMessageSize(maxControlMessageSize int) Option {
	return func(ps *PubSub) error {
		ps.maxControlMessageSize = maxControlMessageSize
		return nil
	}
}

// WithProtocolMatchFn sets a custom matching function for protocol selection to
// be used by the protocol handler on the Host's Mux. Should be combined with
// WithGossipSubProtocols feature function for checking if certain protocol features
// are supported
func WithProtocolMatchFn(m ProtocolMatchFn) Option {
	return func(ps *PubSub) error {
		ps.protoMatchFunc = m
		return nil
	}
}

// WithSeenMessagesTTL configures when a previously seen message ID can be forgotten about
func WithSeenMessagesTTL(ttl time.Duration) Option {
	return func(ps *PubSub) error {
		ps.seenMsgTTL = ttl
		return nil
	}
}

// WithSeenMessagesStrategy configures which type of lookup/cleanup strategy is used by the seen messages cache
func WithSeenMessagesStrategy(strategy timecache.Strategy) Option {
	return func(ps *PubSub) error {
		ps.seenMsgStrategy = strategy
		return nil
	}
}

// WithAppSpecificRpcInspector sets a hook that inspect incomings RPCs prior to
// processing them.  The inspector is invoked on an accepted RPC just before it
// is handled.  If inspector's error is nil, the RPC is handled. Otherwise, it
// is dropped.
func WithAppSpecificRpcInspector(inspector func(peer.ID, *RPC) error) Option {
	return func(ps *PubSub) error {
		ps.appSpecificRpcInspector = inspector
		return nil
	}
}

// processLoop handles all inputs arriving on the channels
func (p *PubSub) processLoop(ctx context.Context) {
	defer func() {
		// Clean up go routines.
		for _, queue := range p.peers {
			queue.Close()
		}
		p.peers = nil
		p.topics = nil
		p.seenMessages.Done()
		p.deliveredMessages.Done()
	}()

	for {
		select {
		case <-p.newPeers:
			p.handlePendingPeers()

		case s := <-p.newPeerStream:
			pid := s.Conn().RemotePeer()

			q, ok := p.peers[pid]
			if !ok {
				p.logger.Warn("new stream for unknown peer", "peer", pid)
				s.Cancel()
				s.Reset()
				continue
			}

			if p.blacklist.Contains(pid) {
				p.logger.Warn("closing stream for blacklisted peer", "peer", pid)
				q.Close()
				delete(p.peers, pid)
				s.Cancel()
				s.Reset()
				continue
			}

			helloPacket := p.getHelloPacket()
			helloPacket = p.rt.OnNewOutboundStream(pid, s.Protocol(), helloPacket)
			s.FirstMessage <- helloPacket

		case pid := <-p.newPeerError:
			if q, ok := p.peers[pid]; ok {
				q.Close() // its hooks take down what was made with the queue
			}
			delete(p.peers, pid)

		case <-p.peerDead:
			p.handleDeadPeers()

		case treq := <-p.getTopics:
			var out []string
			for t := range p.mySubs {
				out = append(out, t)
			}
			treq.resp <- out
		case topic := <-p.addTopic:
			p.handleAddTopic(topic)
		case topic := <-p.rmTopic:
			p.handleRemoveTopic(topic)
		case sub := <-p.cancelCh:
			p.handleRemoveSubscription(sub)
		case sub := <-p.addSub:
			p.handleAddSubscription(sub)
		case relay := <-p.addRelay:
			p.handleAddRelay(relay)
		case topic := <-p.rmRelay:
			p.handleRemoveRelay(topic)
		case preq := <-p.getPeers:
			tmap, ok := p.topics[preq.topic]
			if preq.topic != "" && !ok {
				preq.resp <- nil
				continue
			}
			var peers []peer.ID
			for p := range p.peers {
				if preq.topic != "" {
					_, ok := tmap[p]
					if !ok {
						continue
					}
				}
				peers = append(peers, p)
			}
			preq.resp <- peers
		case in := <-p.incoming:
			switch in.kind {
			case incomingKindRPC:
				p.handleIncomingRPC(in.rpc)
			case incomingKindNewStream:
				p.rt.OnNewIncomingStream(
					in.s.Conn().RemotePeer(), in.s.Protocol())
			case incomingKindClosedStream:
				p.onClosedIncomingStream(
					in.s.Conn().RemotePeer(), in.s.Protocol())
			}
		case msg := <-p.sendMsg:
			p.publishMessage(msg)

		case batchAndOpts := <-p.sendMessageBatch:
			p.publishMessageBatch(batchAndOpts)

		case req := <-p.addVal:
			p.val.AddValidator(req)

		case req := <-p.rmVal:
			p.val.RemoveValidator(req)

		case thunk := <-p.eval:
			thunk()

		case pid := <-p.blacklistPeer:
			p.logger.Info("Blacklisting peer", "peer", pid)
			p.blacklist.Add(pid)

			q, ok := p.peers[pid]
			if ok {
				q.Close()
				delete(p.peers, pid)
				p.clearPeerFromTopicsState(pid)
				p.rt.OnClosedOutboundStream(pid)
			}

		case <-ctx.Done():
			p.logger.Info("pubsub processloop shutting down")
			return
		}
	}
}

func (p *PubSub) handlePendingPeers() {
	p.newPeersPrioLk.Lock()

	if len(p.newPeersPend) == 0 {
		p.newPeersPrioLk.Unlock()
		return
	}

	newPeers := p.newPeersPend
	p.newPeersPend = make(map[peer.ID]struct{})
	p.newPeersPrioLk.Unlock()

	for pid := range newPeers {
		// Make sure we have a non-limited connection. We do this late because we may have
		// disconnected in the meantime.
		if p.host.Network().Connectedness(pid) != network.Connected {
			continue
		}

		if _, ok := p.peers[pid]; ok {
			p.logger.Debug("already have connection to peer", "peer", pid)
			continue
		}

		if p.blacklist.Contains(pid) {
			p.logger.Warn("ignoring connection from blacklisted peer", "peer", pid)
			continue
		}

		rpcQueue := newRpcQueue(p.peerOutboundQueueSize)
		rpcQueue.hose, rpcQueue.peer = p.hose, pid
		if p.queueHooks != nil {
			p.queueHooks(rpcQueue)
		}
		p.peers[pid] = rpcQueue
		go p.handleNewPeer(p.ctx, pid, rpcQueue)
	}
}

func (p *PubSub) onClosedIncomingStream(pid peer.ID, proto protocol.ID) {
	// This topic state is made when a peer sends us messages. If they close the
	// incoming stream, we must clear their state or risk leaking memory.
	p.clearPeerFromTopicsState(pid)
	p.rt.OnClosedIncomingStream(pid, proto)
}

func (p *PubSub) clearPeerFromTopicsState(pid peer.ID) {
	for t := range p.partialInterest {
		p.clearPartialInterest(t, pid)
	}
	for t, tmap := range p.topics {
		if _, ok := tmap[pid]; ok {
			delete(tmap, pid)
			if len(tmap) == 0 {
				delete(p.topics, t)
			}
			p.notifyLeave(t, pid)
		}
	}
}

func (p *PubSub) handleDeadPeers() {
	p.peerDeadPrioLk.Lock()

	if len(p.peerDeadPend) == 0 {
		p.peerDeadPrioLk.Unlock()
		return
	}

	deadPeers := p.peerDeadPend
	p.peerDeadPend = make(map[peer.ID]struct{})
	p.peerDeadPrioLk.Unlock()

	for pid := range deadPeers {
		q, ok := p.peers[pid]
		if !ok {
			continue
		}

		q.Close()
		delete(p.peers, pid)

		p.clearPeerFromTopicsState(pid)
		p.rt.OnClosedOutboundStream(pid)

		if p.host.Network().Connectedness(pid) == network.Connected {
			backoffDelay, err := p.deadPeerBackoff.updateAndGet(pid)
			if err != nil {
				p.logger.Debug("error updating backoff", "err", err, "peer", pid)
				continue
			}

			// still connected, must be a duplicate connection being closed.
			// we respawn the writer as we need to ensure there is a stream active
			p.logger.Debug("peer declared dead but still connected; respawning writer", "peer", pid)
			rpcQueue := newRpcQueue(p.peerOutboundQueueSize)
			rpcQueue.hose, rpcQueue.peer = p.hose, pid
			if p.queueHooks != nil {
				p.queueHooks(rpcQueue)
			}
			p.peers[pid] = rpcQueue
			go p.handleNewPeerWithBackoff(p.ctx, pid, backoffDelay, rpcQueue)
		}
	}
}

// handleAddTopic adds a tracker for a particular topic.
// Only called from processLoop.
func (p *PubSub) handleAddTopic(req *addTopicReq) {
	topic := req.topic
	topicID := topic.topic

	t, ok := p.myTopics[topicID]
	if ok {
		req.resp <- t
		return
	}

	p.myTopics[topicID] = topic
	req.resp <- topic
}

// handleRemoveTopic removes Topic tracker from bookkeeping.
// Only called from processLoop.
func (p *PubSub) handleRemoveTopic(req *rmTopicReq) {
	topic := p.myTopics[req.topic.topic]

	if topic == nil {
		req.resp <- nil
		return
	}

	if len(topic.evtHandlers) == 0 &&
		len(p.mySubs[req.topic.topic]) == 0 &&
		p.myRelays[req.topic.topic] == 0 {
		delete(p.myTopics, topic.topic)
		req.resp <- nil
		return
	}

	req.resp <- fmt.Errorf("cannot close topic: outstanding event handlers or subscriptions")
}

// handleRemoveSubscription removes Subscription sub from bookeeping.
// If this was the last subscription and no more relays exist for a given topic,
// it will also announce that this node is not subscribing to this topic anymore.
// Only called from processLoop.
func (p *PubSub) handleRemoveSubscription(sub *Subscription) {
	subs := p.mySubs[sub.topic]

	if subs == nil {
		return
	}

	sub.err = ErrSubscriptionCancelled
	sub.close()
	delete(subs, sub)

	if len(subs) == 0 {
		delete(p.mySubs, sub.topic)

		// stop announcing only if there are no more subs and relays
		if p.myRelays[sub.topic] == 0 {
			p.disc.StopAdvertise(sub.topic)
			// skip mesh unsubscription for fanout-only topics since we never joined
			topic := p.myTopics[sub.topic]
			if topic == nil || !topic.fanoutOnly {
				p.announce(sub.topic, false)
				p.rt.Leave(sub.topic)
			}
		}
	}
}

// handleAddSubscription adds a Subscription for a particular topic. If it is
// the first subscription and no relays exist so far for the topic, it will
// announce that this node subscribes to the topic.
// Only called from processLoop.
func (p *PubSub) handleAddSubscription(req *addSubReq) {
	sub := req.sub
	subs := p.mySubs[sub.topic]

	// announce we want this topic if neither subs nor relays exist so far
	if len(subs) == 0 && p.myRelays[sub.topic] == 0 {
		p.disc.Advertise(sub.topic)
		// skip mesh subscription for fanout-only topics;
		// discovery/advertising is still needed to find peers for fanout publishing
		topic := p.myTopics[sub.topic]
		if topic == nil || !topic.fanoutOnly {
			p.announce(sub.topic, true)
			p.rt.Join(sub.topic)
		}
	}

	// make new if not there
	if subs == nil {
		p.mySubs[sub.topic] = make(map[*Subscription]struct{})
	}

	sub.cancelCh = p.cancelCh

	p.mySubs[sub.topic][sub] = struct{}{}

	req.resp <- sub
}

// handleAddRelay adds a relay for a particular topic. If it is
// the first relay and no subscriptions exist so far for the topic , it will
// announce that this node relays for the topic.
// Only called from processLoop.
func (p *PubSub) handleAddRelay(req *addRelayReq) {
	topic := req.topic

	p.myRelays[topic]++

	// announce we want this topic if neither relays nor subs exist so far
	if p.myRelays[topic] == 1 && len(p.mySubs[topic]) == 0 {
		p.disc.Advertise(topic)
		p.announce(topic, true)
		p.rt.Join(topic)
	}

	// flag used to prevent calling cancel function multiple times
	isCancelled := false

	relayCancelFunc := func() {
		if isCancelled {
			return
		}

		select {
		case p.rmRelay <- topic:
			isCancelled = true
		case <-p.ctx.Done():
		}
	}

	req.resp <- relayCancelFunc
}

// handleRemoveRelay removes one relay reference from bookkeeping.
// If this was the last relay reference and no more subscriptions exist
// for a given topic, it will also announce that this node is not relaying
// for this topic anymore.
// Only called from processLoop.
func (p *PubSub) handleRemoveRelay(topic string) {
	if p.myRelays[topic] == 0 {
		return
	}

	p.myRelays[topic]--

	if p.myRelays[topic] == 0 {
		delete(p.myRelays, topic)

		// stop announcing only if there are no more relays and subs
		if len(p.mySubs[topic]) == 0 {
			p.disc.StopAdvertise(topic)
			p.announce(topic, false)
			p.rt.Leave(topic)
		}
	}
}

// setPartialInterestFromPeer records a peer's partial-message interest in a topic it is not
// subscribed to. An announcement with both partial flags clear withdraws it, which is the same
// wire form as an ordinary unsubscribe -- correctly, since both mean "drop my state for this
// topic".
// Only called from processLoop.
func (p *PubSub) setPartialInterestFromPeer(topic string, pid peer.ID, subopt *pb.RPC_SubOpts) {
	if !subopt.GetRequestsPartial() && !subopt.GetSupportsSendingPartial() {
		p.clearPartialInterest(topic, pid)
		return
	}

	tmap, ok := p.partialInterest[topic]
	if !ok {
		tmap = make(map[peer.ID]peerTopicState)
		p.partialInterest[topic] = tmap
	}
	// Derived exactly as for a subscription, so the flags mean the same thing whether or not the
	// peer is subscribed. Whether "requests implies supports" is the right default is a
	// pre-existing question and not one to settle here.
	tmap[pid] = peerTopicState{
		requestsPartial: subopt.GetRequestsPartial(),
		supportsPartial: subopt.GetRequestsPartial() || subopt.GetSupportsSendingPartial(),
	}
}

// clearPartialInterest drops a peer's partial-only interest in a topic.
// Only called from processLoop.
func (p *PubSub) clearPartialInterest(topic string, pid peer.ID) {
	tmap, ok := p.partialInterest[topic]
	if !ok {
		return
	}
	delete(tmap, pid)
	if len(tmap) == 0 {
		delete(p.partialInterest, topic)
	}
}

// PartialInterestState returns a peer's partial-only interest in a topic.
// Only called from processLoop.
func (p *PubSub) partialInterestState(topic string, pid peer.ID) (peerTopicState, bool) {
	tmap, ok := p.partialInterest[topic]
	if !ok {
		return peerTopicState{}, false
	}
	state, ok := tmap[pid]

	return state, ok
}

// partialInterestPeers iterates the peers with partial-only interest in a topic.
// Only called from processLoop.
func (p *PubSub) partialInterestPeers(topic string) map[peer.ID]peerTopicState {
	return p.partialInterest[topic]
}

// announcePartialInterest tells every peer whether we want partial messages on a topic we have
// joined but not subscribed to.
//
// It is sent as subscribe=false so peers do not add us to their mesh, count us as a topic
// subscriber, or forward us full messages -- none of which we are asking for. What we are asking
// for is to be a valid recipient of partial messages on the topic, which without this is
// impossible: the partial flags are carried only in a subscribe announcement, so a
// joined-but-unsubscribed topic can never be seen as requesting partials at all.
// Only called from processLoop.
func (p *PubSub) announcePartialInterest(topic string, interested bool) error {
	// Refused on a topic we are subscribed to, in either direction. The announcement carries
	// subscribe=false, so on a subscribed topic it would tell every peer to drop us from the
	// topic's subscriber set -- silently cutting off the messages we are subscribed for. A
	// subscription already carries the partial flags, so there is nothing this could add.
	if len(p.mySubs[topic]) != 0 || p.myRelays[topic] != 0 {
		return fmt.Errorf("cannot announce partial interest in %q: already subscribed or relaying", topic)
	}

	if interested {
		p.myPartialInterest[topic] = true
	} else {
		delete(p.myPartialInterest, topic)
	}

	var requestPartialMessages, supportsPartialMessages bool
	if interested {
		if t, ok := p.myTopics[topic]; ok {
			requestPartialMessages = t.requestPartialMessages
			supportsPartialMessages = t.supportsPartialMessages
		}
	}
	subopt := &pb.RPC_SubOpts{
		Topicid:                &topic,
		Subscribe:              proto.Bool(false),
		RequestsPartial:        &requestPartialMessages,
		SupportsSendingPartial: &supportsPartialMessages,
	}

	out := rpcWithSubs(subopt)
	for pid, peer := range p.peers {
		if err := peer.Push(out, false); err != nil {
			// No retry: unlike a subscription, partial interest is re-announced in the hello
			// packet of every new stream, and losing it costs a missed optimisation rather than
			// missed messages.
			p.logger.Info("Can't send partial-interest announcement to peer: queue full", "peer", pid)
			p.tracer.DropRPC(out, pid)
			continue
		}
		p.tracer.SendRPC(out, pid)
	}

	return nil
}

// announce announces whether or not this node is interested in a given topic
// Only called from processLoop.
func (p *PubSub) announce(topic string, sub bool) {
	var requestPartialMessages bool
	var supportsPartialMessages bool
	if sub {
		if t, ok := p.myTopics[topic]; ok {
			requestPartialMessages = t.requestPartialMessages
			supportsPartialMessages = t.supportsPartialMessages
		}
	}
	subopt := &pb.RPC_SubOpts{
		Topicid:                &topic,
		Subscribe:              &sub,
		RequestsPartial:        &requestPartialMessages,
		SupportsSendingPartial: &supportsPartialMessages,
	}

	out := rpcWithSubs(subopt)
	for pid, peer := range p.peers {
		err := peer.Push(out, false)
		if err != nil {
			p.logger.Info("Can't send announce message to peer: queue full; scheduling retry", "peer", pid)
			p.tracer.DropRPC(out, pid)
			go p.announceRetry(pid, topic, sub)
			continue
		}
		p.tracer.SendRPC(out, pid)
	}
}

func (p *PubSub) announceRetry(pid peer.ID, topic string, sub bool) {
	time.Sleep(time.Duration(1+rand.Intn(1000)) * time.Millisecond)

	retry := func() {
		_, okSubs := p.mySubs[topic]
		_, okRelays := p.myRelays[topic]

		ok := okSubs || okRelays

		if (ok && sub) || (!ok && !sub) {
			p.doAnnounceRetry(pid, topic, sub)
		}
	}

	select {
	case p.eval <- retry:
	case <-p.ctx.Done():
	}
}

func (p *PubSub) doAnnounceRetry(pid peer.ID, topic string, sub bool) {
	peer, ok := p.peers[pid]
	if !ok {
		return
	}

	var requestPartialMessages bool
	var supportsPartialMessages bool
	if sub {
		if t, ok := p.myTopics[topic]; ok {
			requestPartialMessages = t.requestPartialMessages
			supportsPartialMessages = t.supportsPartialMessages
		}
	}
	subopt := &pb.RPC_SubOpts{
		Topicid:                &topic,
		Subscribe:              &sub,
		RequestsPartial:        &requestPartialMessages,
		SupportsSendingPartial: &supportsPartialMessages,
	}

	out := rpcWithSubs(subopt)
	err := peer.Push(out, false)
	if err != nil {
		p.logger.Info("Can't send announce message to peer: queue full; scheduling retry", "peer", pid)
		p.tracer.DropRPC(out, pid)
		go p.announceRetry(pid, topic, sub)
		return
	}
	p.tracer.SendRPC(out, pid)
}

// notifySubs sends a given message to all corresponding subscribers.
// Only called from processLoop.
func (p *PubSub) notifySubs(msg *Message) {
	p.tracer.DeliverMessage(msg)

	topic := msg.GetTopic()
	subs := p.mySubs[topic]
	for f := range subs {
		if f.filter != nil && !f.filter(msg) {
			continue
		}
		select {
		case f.ch <- msg:
		default:
			p.tracer.UndeliverableMessage(msg)
			p.logger.Info("Can't deliver message to subscription for topic; subscriber too slow", "topic", topic)
		}
	}
}

// seenMessage returns whether we already saw this message before
func (p *PubSub) seenMessage(id string) bool {
	return p.seenMessages.Has(id)
}

// markSeen marks a message as seen such that seenMessage returns `true' for the given id
// returns true if the message was freshly marked
func (p *PubSub) markSeen(id string) bool {
	return p.seenMessages.Add(id)
}

// markDelivered marks a message as delivered to subscribers and routed to peers.
// returns true if the message was freshly marked
func (p *PubSub) markDelivered(id string) bool {
	return p.deliveredMessages.Add(id)
}

// subscribedToMessage returns whether we are subscribed to one of the topics
// of a given message
func (p *PubSub) subscribedToMsg(msg *pb.Message) bool {
	if len(p.mySubs) == 0 {
		return false
	}

	topic := msg.GetTopic()
	_, ok := p.mySubs[topic]

	return ok
}

// canRelayMsg returns whether we are able to relay for one of the topics
// of a given message
func (p *PubSub) canRelayMsg(msg *pb.Message) bool {
	if len(p.myRelays) == 0 {
		return false
	}

	topic := msg.GetTopic()
	relays := p.myRelays[topic]

	return relays > 0
}

func (p *PubSub) notifyLeave(topic string, pid peer.ID) {
	if t, ok := p.myTopics[topic]; ok {
		t.sendNotification(PeerEvent{PeerLeave, pid})
	}
}

func (p *PubSub) handleIncomingRPC(rpc *RPC) {
	// pass the rpc through app specific validation (if any available).
	if p.appSpecificRpcInspector != nil {
		// check if the RPC is allowed by the external inspector
		if err := p.appSpecificRpcInspector(rpc.from, rpc); err != nil {
			p.logger.Debug("application-specific inspection failed, rejecting incoming rpc", "err", err)
			return // reject the RPC
		}
	}

	p.tracer.RecvRPC(rpc)

	subs := rpc.GetSubscriptions()
	if len(subs) != 0 && p.subFilter != nil {
		var err error
		subs, err = p.subFilter.FilterIncomingSubscriptions(rpc.from, subs)
		if err != nil {
			p.logger.Debug("subscription filter error; ignoring RPC", "err", err)
			return
		}
	}

	for _, subopt := range subs {
		t := subopt.GetTopicid()

		if subopt.GetSubscribe() {
			tmap, ok := p.topics[t]
			if !ok {
				tmap = make(map[peer.ID]peerTopicState)
				p.topics[t] = tmap
			}

			pts := peerTopicState{
				requestsPartial: subopt.GetRequestsPartial(),
				// If the peer requested partial, they support it by default
				supportsPartial: subopt.GetRequestsPartial() || subopt.GetSupportsSendingPartial(),
			}
			// A subscription supersedes any partial-only interest, so the peer is never in both
			// maps at once and peerRequestsPartial has one answer rather than two.
			p.clearPartialInterest(t, rpc.from)
			_, seenBefore := tmap[rpc.from]
			tmap[rpc.from] = pts
			if !seenBefore {
				if topic, ok := p.myTopics[t]; ok {
					peer := rpc.from
					topic.sendNotification(PeerEvent{PeerJoin, peer})
				}
			}
		} else {
			// subscribe=false with partial flags set is a peer telling us it wants partial
			// messages on a topic it is not subscribed to. The encoding costs no new field and
			// degrades safely: an implementation that does not know about it sees a plain
			// unsubscribe and simply does not serve the peer.
			p.setPartialInterestFromPeer(t, rpc.from, subopt)

			tmap, ok := p.topics[t]
			if !ok {
				continue
			}
			if _, ok := tmap[rpc.from]; ok {
				delete(tmap, rpc.from)
				if len(tmap) == 0 {
					delete(p.topics, t)
				}
				p.notifyLeave(t, rpc.from)
			}
		}
	}

	// ask the router to vet the peer before commiting any processing resources
	switch p.rt.AcceptFrom(rpc.from) {
	case AcceptNone:
		p.logger.Debug("received RPC from router graylisted peer; dropping RPC", "peer", rpc.from)
		return

	case AcceptControl:
		if len(rpc.GetPublish()) > 0 {
			p.logger.Debug("peer was throttled by router; ignoring payload messages", "peer", rpc.from, "messageCount", len(rpc.GetPublish()))
		}
		p.tracer.ThrottlePeer(rpc.from)

	case AcceptAll:
		var toPush []*Message
		for _, pmsg := range rpc.GetPublish() {
			if !(p.subscribedToMsg(pmsg) || p.canRelayMsg(pmsg) || (p.admitUnsubscribed != nil && p.admitUnsubscribed(pmsg, rpc.from))) {
				p.logger.Debug("received message in topic we didn't subscribe to; ignoring message")
				continue
			}

			msg := &Message{Message: pmsg, ID: "", ReceivedFrom: rpc.from, ValidatorData: nil, Local: false}
			if p.admitMsg != nil && !p.admitMsg(msg, false) {
				continue
			}
			if p.shouldPush(msg) {
				toPush = append(toPush, msg)
			}
		}
		p.rt.Preprocess(rpc.from, toPush)
		for _, msg := range toPush {
			p.pushMsg(msg)
		}
	}

	p.rt.HandleRPC(rpc)
}

// DefaultMsgIdFn returns a unique ID of the passed Message
func DefaultMsgIdFn(pmsg *pb.Message) string {
	return string(pmsg.GetFrom()) + string(pmsg.GetSeqno())
}

// DefaultPeerFilter accepts all peers on all topics
func DefaultPeerFilter(pid peer.ID, topic string) bool {
	return true
}

// shouldPush filters a message before validating and pushing it
// It returns true if the message can be further validated and pushed
func (p *PubSub) shouldPush(msg *Message) bool {
	src := msg.ReceivedFrom
	// reject messages from blacklisted peers
	if p.blacklist.Contains(src) {
		p.logger.Debug("dropping message from blacklisted peer", "peer", src)
		p.tracer.RejectMessage(msg, RejectBlacklstedPeer)
		return false
	}

	// even if they are forwarded by good peers
	if p.blacklist.Contains(msg.GetFrom()) {
		p.logger.Debug("dropping message from blacklisted source", "source", src)
		p.tracer.RejectMessage(msg, RejectBlacklistedSource)
		return false
	}

	err := p.checkSigningPolicy(msg)
	if err != nil {
		p.logger.Debug("dropping message from peer", "peer", src, "err", err)
		return false
	}

	// reject messages claiming to be from ourselves but not locally published
	self := p.host.ID()
	if peer.ID(msg.GetFrom()) == self && src != self {
		p.logger.Debug("dropping message claiming to be from self but forwarded from peer", "peer", src)
		p.tracer.RejectMessage(msg, RejectSelfOrigin)
		return false
	}

	// have we already seen and validated this message?
	id := p.idGen.ID(msg)
	if p.seenMessage(id) {
		p.tracer.DuplicateMessage(msg)
		if gs, ok := p.rt.(*GossipSubRouter); ok {
			gs.noteDuplicate(id, src)
			if gs.node == nil || !gs.node.duplicate(msg) {
				gs.seacastAckDuplicate(id, src) // the hose's acknowledgement off the path; on it, the path's own
			}
		}
		return false
	}

	return true
}

// pushMsg pushes a message performing validation as necessary
func (p *PubSub) pushMsg(msg *Message) {
	src := msg.ReceivedFrom
	id := p.idGen.ID(msg)

	if !p.val.Push(src, msg) {
		return
	}

	if p.markSeen(id) {
		p.publishMessage(msg)
	}
}

func (p *PubSub) checkSigningPolicy(msg *Message) error {
	// reject unsigned messages when strict before we even process the id
	if p.signPolicy.mustVerify() {
		if p.signPolicy.mustSign() {
			if msg.Signature == nil {
				p.tracer.RejectMessage(msg, RejectMissingSignature)
				return ValidationError{Reason: RejectMissingSignature}
			}
			// Actual signature verification happens in the validation pipeline,
			// after checking if the message was already seen or not,
			// to avoid unnecessary signature verification processing-cost.
		} else {
			if msg.Signature != nil {
				p.tracer.RejectMessage(msg, RejectUnexpectedSignature)
				return ValidationError{Reason: RejectUnexpectedSignature}
			}
			// If we are expecting signed messages, and not authoring messages,
			// then do no accept seq numbers, from data, or key data.
			// The default msgID function still relies on Seqno and From,
			// but is not used if we are not authoring messages ourselves.
			if p.signID == "" {
				if msg.Seqno != nil || msg.From != nil || msg.Key != nil {
					p.tracer.RejectMessage(msg, RejectUnexpectedAuthInfo)
					return ValidationError{Reason: RejectUnexpectedAuthInfo}
				}
			}
		}
	}

	return nil
}

func (p *PubSub) publishMessage(msg *Message) {
	if !msg.Local && p.admitMsg != nil && !p.admitMsg(msg, true) {
		// Its group died while it was being validated: ignored, and the tracers that saw it enter
		// validation see it end there.
		p.tracer.RejectMessage(msg, RejectValidationIgnored)
		return
	}
	if !p.markDelivered(p.idGen.ID(msg)) {
		return
	}
	p.notifySubs(msg)
	if !msg.Local {
		p.rt.Publish(msg)
	}
}

func (p *PubSub) publishMessageBatch(batchAndOpts messageBatchAndPublishOptions) {
	msgs := batchAndOpts.messages[:0]
	for _, msg := range batchAndOpts.messages {
		if !p.markDelivered(p.idGen.ID(msg)) {
			continue
		}
		p.notifySubs(msg)
		msgs = append(msgs, msg)
	}

	// We type checked when pushing the batch to the channel
	p.rt.(BatchPublisher).PublishBatch(msgs, batchAndOpts.opts)
}

type addTopicReq struct {
	topic *Topic
	resp  chan *Topic
}

type rmTopicReq struct {
	topic *Topic
	resp  chan error
}

// RequestPartialMessages requests that peers, if they support it, send us
// partial messages on this topic.
//
// If a peer does not support partial messages, this has no effect, and the peer
// will continue sending us full messages.
//
// It is an error to use this option if partial messages are not enabled.
// This option implies `SupportsPartialMessages`.
func RequestPartialMessages() TopicOpt {
	return func(t *Topic) error {
		gs, ok := t.p.rt.(*GossipSubRouter)
		if !ok {
			return errors.New("partial messages only supported by gossipsub")
		}

		if !gs.extensions.myExtensions.PartialMessages {
			return errors.New("partial messages are not enabled")
		}
		t.requestPartialMessages = true
		t.supportsPartialMessages = true
		return nil
	}
}

// SupportsPartialMessages signals to other peers that you will send partial
// message metadata and fulfill their partial message request, but you will not
// request partial messages.
func SupportsPartialMessages() TopicOpt {
	return func(t *Topic) error {
		gs, ok := t.p.rt.(*GossipSubRouter)
		if !ok {
			return errors.New("partial messages only supported by gossipsub")
		}

		if !gs.extensions.myExtensions.PartialMessages {
			return errors.New("partial messages are not enabled")
		}
		t.supportsPartialMessages = true
		return nil
	}
}

type TopicOpt func(t *Topic) error

// FanoutOnly enforces fanout-only mode for the topic. In this mode, the node can publish
// messages to the topic but will never subscribe to the p2p mesh, even if Topic.Subscribe
// is called. Subscribers will only receive locally published messages via Topic.Publish.
// Calling Topic.Relay on a fanout-only topic will return ErrFanoutOnlyTopic.
func FanoutOnly() TopicOpt {
	return func(t *Topic) error {
		t.fanoutOnly = true
		return nil
	}
}

// WithTopicMessageIdFn sets custom MsgIdFunction for a Topic, enabling topics to have own msg id generation rules.
func WithTopicMessageIdFn(msgId MsgIdFunction) TopicOpt {
	return func(t *Topic) error {
		t.p.idGen.Set(t.topic, msgId)
		return nil
	}
}

// Join joins the topic and returns a Topic handle. Only one Topic handle should exist per topic, and Join will error if
// the Topic handle already exists.
func (p *PubSub) Join(topic string, opts ...TopicOpt) (*Topic, error) {
	t, ok, err := p.tryJoin(topic, opts...)
	if err != nil {
		return nil, err
	}

	if !ok {
		return nil, fmt.Errorf("topic already exists")
	}

	return t, nil
}

// tryJoin is an internal function that tries to join a topic
// Returns the topic if it can be created or found
// Returns true if the topic was newly created, false otherwise
// Can be removed once pubsub.Publish() and pubsub.Subscribe() are removed
func (p *PubSub) tryJoin(topic string, opts ...TopicOpt) (*Topic, bool, error) {
	if p.subFilter != nil && !p.subFilter.CanSubscribe(topic) {
		return nil, false, fmt.Errorf("topic is not allowed by the subscription filter")
	}

	t := &Topic{
		p:           p,
		topic:       topic,
		evtHandlers: make(map[*TopicEventHandler]struct{}),
	}

	for _, opt := range opts {
		err := opt(t)
		if err != nil {
			return nil, false, err
		}
	}

	resp := make(chan *Topic, 1)
	select {
	case t.p.addTopic <- &addTopicReq{
		topic: t,
		resp:  resp,
	}:
	case <-t.p.ctx.Done():
		return nil, false, t.p.ctx.Err()
	}
	returnedTopic := <-resp

	if returnedTopic != t {
		return returnedTopic, false, nil
	}

	return t, true, nil
}

type addSubReq struct {
	sub  *Subscription
	resp chan *Subscription
}

type SubOpt func(sub *Subscription) error

// Subscribe returns a new Subscription for the given topic.
// Note that subscription is not an instantaneous operation. It may take some time
// before the subscription is processed by the pubsub main loop and propagated to our peers.
//
// Deprecated: use pubsub.Join() and topic.Subscribe() instead
func (p *PubSub) Subscribe(topic string, opts ...SubOpt) (*Subscription, error) {
	// ignore whether the topic was newly created or not, since either way we have a valid topic to work with
	topicHandle, _, err := p.tryJoin(topic)
	if err != nil {
		return nil, err
	}

	return topicHandle.Subscribe(opts...)
}

// WithBufferSize is a Subscribe option to customize the size of the subscribe output buffer.
// The default length is 32 but it can be configured to avoid dropping messages if the consumer is not reading fast
// enough.
func WithBufferSize(size int) SubOpt {
	return func(sub *Subscription) error {
		sub.ch = make(chan *Message, size)
		return nil
	}
}

// WithMessageFilter sets a filter function for the subscription.
// Messages for which the filter function returns false are dropped
// before entering the subscription's channel buffer.
// This filtering happens in notifySubs, so filtered messages never
// consume buffer capacity.
func WithMessageFilter(filter func(*Message) bool) SubOpt {
	return func(sub *Subscription) error {
		sub.filter = filter
		return nil
	}
}

type topicReq struct {
	resp chan []string
}

// GetTopics returns the topics this node is subscribed to.
func (p *PubSub) GetTopics() []string {
	out := make(chan []string, 1)
	select {
	case p.getTopics <- &topicReq{resp: out}:
	case <-p.ctx.Done():
		return nil
	}
	return <-out
}

// Publish publishes data to the given topic.
//
// Deprecated: use pubsub.Join() and topic.Publish() instead
func (p *PubSub) Publish(topic string, data []byte, opts ...PubOpt) error {
	// ignore whether the topic was newly created or not, since either way we have a valid topic to work with
	t, _, err := p.tryJoin(topic)
	if err != nil {
		return err
	}

	return t.Publish(context.TODO(), data, opts...)
}

type PeerFeedbackKind int

const (
	PeerFeedbackUsefulMessage PeerFeedbackKind = iota
	PeerFeedbackInvalidMessage
)

// PeerFeedback lets applications inform GossipSub's peer scorer about the
// performance of a peer's message. This is useful if the application is using
// partial messages, because the application handles merging parts.
func (p *PubSub) PeerFeedback(topic string, peer peer.ID, kind PeerFeedbackKind) error {
	gs, ok := p.rt.(*GossipSubRouter)
	if !ok {
		return errors.New("peer feedback is only supported by GossipSub")
	}
	return p.syncEval(func() {
		if gs.score == nil {
			return
		}
		gs.score.Lock()
		defer gs.score.Unlock()
		switch kind {
		case PeerFeedbackUsefulMessage:
			gs.score.markFirstMessageDelivery(peer, topic)
		case PeerFeedbackInvalidMessage:
			gs.score.markInvalidMessageDelivery(peer, topic)
		}
	})
}

// PublishBatch publishes a batch of messages. This only works for routers that
// implement the BatchPublisher interface.
//
// Users should make sure there is enough space in the Peer's outbound queue to
// ensure messages are not dropped. WithPeerOutboundQueueSize should be set to
// at least the expected number of batched messages per peer plus some slack to
// account for gossip messages.
//
// The default publish strategy is RoundRobinMessageIDScheduler.
func (p *PubSub) PublishBatch(batch *MessageBatch, opts ...BatchPubOpt) error {
	if _, ok := p.rt.(BatchPublisher); !ok {
		return fmt.Errorf("pubsub router is not a BatchPublisher")
	}

	publishOptions := &BatchPublishOptions{}
	for _, o := range opts {
		err := o(publishOptions)
		if err != nil {
			return err
		}
	}
	setDefaultBatchPublishOptions(publishOptions)

	// A stopped router drains the channel no more: return its error rather than block on it. The
	// check comes first because a select with room in the channel may still take the send.
	if err := p.ctx.Err(); err != nil {
		return err
	}
	select {
	case p.sendMessageBatch <- messageBatchAndPublishOptions{
		messages: batch.take(),
		opts:     publishOptions,
	}:
	case <-p.ctx.Done():
		return p.ctx.Err()
	}

	return nil
}

func (p *PubSub) nextSeqno() []byte {
	seqno := make([]byte, 8)
	counter := atomic.AddUint64(&p.counter, 1)
	binary.BigEndian.PutUint64(seqno, counter)
	return seqno
}

type listPeerReq struct {
	resp  chan []peer.ID
	topic string
}

// ListPeers returns a list of peers we are connected to in the given topic.
func (p *PubSub) ListPeers(topic string) []peer.ID {
	out := make(chan []peer.ID)
	select {
	case p.getPeers <- &listPeerReq{
		resp:  out,
		topic: topic,
	}:
	case <-p.ctx.Done():
		return nil
	}
	return <-out
}

// BlacklistPeer blacklists a peer; all messages from this peer will be unconditionally dropped.
func (p *PubSub) BlacklistPeer(pid peer.ID) {
	select {
	case p.blacklistPeer <- pid:
	case <-p.ctx.Done():
	}
}

// RegisterTopicValidator registers a validator for topic.
// By default validators are asynchronous, which means they will run in a separate goroutine.
// The number of active goroutines is controlled by global and per topic validator
// throttles; if it exceeds the throttle threshold, messages will be dropped.
func (p *PubSub) RegisterTopicValidator(topic string, val any, opts ...ValidatorOpt) error {
	addVal := &addValReq{
		topic:    topic,
		validate: val,
		resp:     make(chan error, 1),
	}

	for _, opt := range opts {
		err := opt(addVal)
		if err != nil {
			return err
		}
	}

	select {
	case p.addVal <- addVal:
	case <-p.ctx.Done():
		return p.ctx.Err()
	}
	return <-addVal.resp
}

// UnregisterTopicValidator removes a validator from a topic.
// Returns an error if there was no validator registered with the topic.
func (p *PubSub) UnregisterTopicValidator(topic string) error {
	rmVal := &rmValReq{
		topic: topic,
		resp:  make(chan error, 1),
	}

	select {
	case p.rmVal <- rmVal:
	case <-p.ctx.Done():
		return p.ctx.Err()
	}
	return <-rmVal.resp
}

type RelayCancelFunc func()

type addRelayReq struct {
	topic string
	resp  chan RelayCancelFunc
}

func (p *PubSub) syncEval(f func()) error {
	done := make(chan struct{})
	syncFn := func() {
		defer close(done)
		f()
	}
	select {
	case p.eval <- syncFn:
		select {
		case <-done:
		case <-p.ctx.Done():
			return p.ctx.Err()
		}
	case <-p.ctx.Done():
		return p.ctx.Err()
	}
	return nil
}

// AddDirectPeer tags the peer as a direct peer at the internal router
func (p *PubSub) AddDirectPeer(pInfo peer.AddrInfo) error {
	gs, ok := p.rt.(*GossipSubRouter)
	if !ok {
		return errors.New("add direct peer only supported by gossipsub")
	}
	return p.syncEval(func() {
		gs.AddDirectPeer(pInfo)
	})
}

// RemoveDirectPeer un-tags the peer from being direct peer at the internal router
func (p *PubSub) RemoveDirectPeer(pid peer.ID) error {
	gs, ok := p.rt.(*GossipSubRouter)
	if !ok {
		return errors.New("remove direct peer only supported by gossipsub")
	}
	return p.syncEval(func() {
		gs.RemoveDirectPeer(pid)
	})
}
