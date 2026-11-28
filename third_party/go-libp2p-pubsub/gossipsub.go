package pubsub

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"iter"
	"log/slog"
	"math/rand"
	"slices"
	"sort"
	"sync/atomic"
	"time"

	pb "github.com/libp2p/go-libp2p-pubsub/pb"

	"github.com/libp2p/go-libp2p/core/event"
	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/core/network"
	"github.com/libp2p/go-libp2p/core/peer"
	"github.com/libp2p/go-libp2p/core/peerstore"
	"github.com/libp2p/go-libp2p/core/protocol"
	"github.com/libp2p/go-libp2p/core/record"
	"github.com/libp2p/go-libp2p/p2p/host/peerstore/pstoremem"
	ma "github.com/multiformats/go-multiaddr"
	manet "github.com/multiformats/go-multiaddr/net"
	"google.golang.org/protobuf/proto"
)

const (
	// GossipSubID_v10 is the protocol ID for version 1.0.0 of the GossipSub protocol.
	// It is advertised along with GossipSubID_v11 and GossipSubID_v12 for backwards compatibility.
	GossipSubID_v10 = protocol.ID("/meshsub/1.0.0")

	// GossipSubID_v11 is the protocol ID for version 1.1.0 of the GossipSub protocol.
	// It is advertised along with GossipSubID_v12 for backwards compatibility.
	// See the spec for details about how v1.1.0 compares to v1.0.0:
	// https://github.com/libp2p/specs/blob/master/pubsub/gossipsub/gossipsub-v1.1.md
	GossipSubID_v11 = protocol.ID("/meshsub/1.1.0")

	// GossipSubID_v12 is the protocol ID for version 1.2.0 of the GossipSub protocol.
	// See the spec for details about how v1.2.0 compares to v1.1.0:
	// https://github.com/libp2p/specs/blob/master/pubsub/gossipsub/gossipsub-v1.2.md
	GossipSubID_v12 = protocol.ID("/meshsub/1.2.0")

	// GossipSubID_v13 is the protocol ID for version 1.3.0 of the GossipSub
	// protocol. It adds the extensions control message.
	GossipSubID_v13 = protocol.ID("/meshsub/1.3.0")
)

// Defines the default gossipsub parameters.
var (
	GossipSubD                                = 6
	GossipSubDlo                              = 5
	GossipSubDhi                              = 12
	GossipSubDscore                           = 4
	GossipSubDout                             = 2
	GossipSubHistoryLength                    = 5
	GossipSubHistoryGossip                    = 3
	GossipSubDlazy                            = 6
	GossipSubGossipFactor                     = 0.25
	GossipSubGossipRetransmission             = 3
	GossipSubHeartbeatInitialDelay            = 100 * time.Millisecond
	GossipSubHeartbeatInterval                = 1 * time.Second
	GossipSubFanoutTTL                        = 60 * time.Second
	GossipSubPrunePeers                       = 16
	GossipSubPruneBackoff                     = time.Minute
	GossipSubUnsubscribeBackoff               = 10 * time.Second
	GossipSubConnectors                       = 8
	GossipSubMaxPendingConnections            = 128
	GossipSubConnectionTimeout                = 30 * time.Second
	GossipSubDirectConnectTicks        uint64 = 300
	GossipSubDirectConnectInitialDelay        = time.Second
	GossipSubOpportunisticGraftTicks   uint64 = 60
	GossipSubOpportunisticGraftPeers          = 2
	GossipSubGraftFloodThreshold              = 10 * time.Second
	GossipSubMaxIHaveLength                   = 5000
	GossipSubMaxIHaveMessages                 = 10
	GossipSubMaxIDontWantLength               = 10
	GossipSubMaxIDontWantMessages             = 1000
	GossipSubIWantFollowupTime                = 3 * time.Second
	GossipSubIDontWantMessageThreshold        = 1024 // 1KB
	GossipSubIDontWantMessageTTL              = 3    // 3 heartbeats
)

type checksum struct {
	payload [32]byte
	length  uint8
}

// GossipSubParams defines all the gossipsub specific parameters.
type GossipSubParams struct {
	// overlay parameters.

	// D sets the optimal degree for a GossipSub topic mesh. For example, if D == 6,
	// each peer will want to have about six peers in their mesh for each topic they're subscribed to.
	// D should be set somewhere between Dlo and Dhi.
	D int

	// Dlo sets the lower bound on the number of peers we keep in a GossipSub topic mesh.
	// If we have fewer than Dlo peers, we will attempt to graft some more into the mesh at
	// the next heartbeat.
	Dlo int

	// Dhi sets the upper bound on the number of peers we keep in a GossipSub topic mesh.
	// If we have more than Dhi peers, we will select some to prune from the mesh at the next heartbeat.
	Dhi int

	// Dscore affects how peers are selected when pruning a mesh due to over subscription.
	// At least Dscore of the retained peers will be high-scoring, while the remainder are
	// chosen randomly.
	Dscore int

	// Dout sets the quota for the number of outbound connections to maintain in a topic mesh.
	// When the mesh is pruned due to over subscription, we make sure that we have outbound connections
	// to at least Dout of the survivor peers. This prevents sybil attackers from overwhelming
	// our mesh with incoming connections.
	//
	// Dout must be set below Dlo, and must not exceed D / 2.
	Dout int

	// gossip parameters

	// HistoryLength controls the size of the message cache used for gossip.
	// The message cache will remember messages for HistoryLength heartbeats.
	HistoryLength int

	// HistoryGossip controls how many cached message ids we will advertise in
	// IHAVE gossip messages. When asked for our seen message IDs, we will return
	// only those from the most recent HistoryGossip heartbeats. The slack between
	// HistoryGossip and HistoryLength allows us to avoid advertising messages
	// that will be expired by the time they're requested.
	//
	// HistoryGossip must be less than or equal to HistoryLength to
	// avoid a runtime panic.
	HistoryGossip int

	// Dlazy affects how many peers we will emit gossip to at each heartbeat.
	// We will send gossip to at least Dlazy peers outside our mesh. The actual
	// number may be more, depending on GossipFactor and how many peers we're
	// connected to.
	Dlazy int

	// GossipFactor affects how many peers we will emit gossip to at each heartbeat.
	// We will send gossip to GossipFactor * (total number of non-mesh peers), or
	// Dlazy, whichever is greater.
	GossipFactor float64

	// GossipRetransmission controls how many times we will allow a peer to request
	// the same message id through IWANT gossip before we start ignoring them. This is designed
	// to prevent peers from spamming us with requests and wasting our resources.
	GossipRetransmission int

	// heartbeat interval

	// HeartbeatInitialDelay is the short delay before the heartbeat timer begins
	// after the router is initialized.
	HeartbeatInitialDelay time.Duration

	// HeartbeatInterval controls the time between heartbeats.
	HeartbeatInterval time.Duration

	// SlowHeartbeatWarning is the duration threshold for heartbeat processing before emitting
	// a warning; this would be indicative of an overloaded peer.
	SlowHeartbeatWarning float64

	// FanoutTTL controls how long we keep track of the fanout state. If it's been
	// FanoutTTL since we've published to a topic that we're not subscribed to,
	// we'll delete the fanout map for that topic.
	FanoutTTL time.Duration

	// PrunePeers controls the number of peers to include in prune Peer eXchange.
	// When we prune a peer that's eligible for PX (has a good score, etc), we will try to
	// send them signed peer records for up to PrunePeers other peers that we
	// know of.
	PrunePeers int

	// PruneBackoff controls the backoff time for pruned peers. This is how long
	// a peer must wait before attempting to graft into our mesh again after being pruned.
	// When pruning a peer, we send them our value of PruneBackoff so they know
	// the minimum time to wait. Peers running older versions may not send a backoff time,
	// so if we receive a prune message without one, we will wait at least PruneBackoff
	// before attempting to re-graft.
	PruneBackoff time.Duration

	// UnsubscribeBackoff controls the backoff time to use when unsuscribing
	// from a topic. A peer should not resubscribe to this topic before this
	// duration.
	UnsubscribeBackoff time.Duration

	// Connectors controls the number of active connection attempts for peers obtained through PX.
	Connectors int

	// MaxPendingConnections sets the maximum number of pending connections for peers attempted through px.
	MaxPendingConnections int

	// ConnectionTimeout controls the timeout for connection attempts.
	ConnectionTimeout time.Duration

	// DirectConnectTicks is the number of heartbeat ticks for attempting to reconnect direct peers
	// that are not currently connected.
	DirectConnectTicks uint64

	// DirectConnectInitialDelay is the initial delay before opening connections to direct peers
	DirectConnectInitialDelay time.Duration

	// OpportunisticGraftTicks is the number of heartbeat ticks for attempting to improve the mesh
	// with opportunistic grafting. Every OpportunisticGraftTicks we will attempt to select some
	// high-scoring mesh peers to replace lower-scoring ones, if the median score of our mesh peers falls
	// below a threshold (see https://godoc.org/github.com/libp2p/go-libp2p-pubsub#PeerScoreThresholds).
	OpportunisticGraftTicks uint64

	// OpportunisticGraftPeers is the number of peers to opportunistically graft.
	OpportunisticGraftPeers int

	// If a GRAFT comes before GraftFloodThreshold has elapsed since the last PRUNE,
	// then there is an extra score penalty applied to the peer through P7.
	GraftFloodThreshold time.Duration

	// MaxIHaveLength is the maximum number of messages to include in an IHAVE message.
	// Also controls the maximum number of IHAVE ids we will accept and request with IWANT from a
	// peer within a heartbeat, to protect from IHAVE floods. You should adjust this value from the
	// default if your system is pushing more than 5000 messages in HistoryGossip heartbeats;
	// with the defaults this is 1666 messages/s.
	MaxIHaveLength int

	// MaxIHaveMessages is the maximum number of IHAVE messages to accept from a peer within a heartbeat.
	MaxIHaveMessages int

	// MaxIDontWantLength is the maximum number of messages to include in an IDONTWANT message. Also controls
	// the maximum number of IDONTWANT ids we will accept to protect against IDONTWANT floods. This value
	// should be adjusted if your system anticipates a larger amount than specified per heartbeat.
	MaxIDontWantLength int
	// MaxIDontWantMessages is the maximum number of IDONTWANT messages to accept from a peer within a heartbeat.
	MaxIDontWantMessages int

	// Time to wait for a message requested through IWANT following an IHAVE advertisement.
	// If the message is not received within this window, a broken promise is declared and
	// the router may apply bahavioural penalties.
	IWantFollowupTime time.Duration

	// IDONTWANT is only sent for messages larger than the threshold. This should be greater than
	// D_high * the size of the message id. Otherwise, the attacker can do the amplication attack by sending
	// small messages while the receiver replies back with larger IDONTWANT messages.
	IDontWantMessageThreshold int

	// IDONTWANT is cleared when it's older than the TTL.
	IDontWantMessageTTL int
}

func (params *GossipSubParams) validate() error {
	if !(params.HistoryGossip <= params.HistoryLength) {
		return fmt.Errorf("param HistoryGossip=%d must be less than or equal to HistoryLength=%d", params.HistoryGossip, params.HistoryLength)
	}

	if !(params.Dscore <= params.Dhi) {
		return fmt.Errorf("param Dscore=%d must be lower than or equal to  Dhi=%d", params.Dscore, params.Dhi)
	}

	// Bootstrappers set D=D_lo=D_hi=D_out=0
	// See https://github.com/libp2p/specs/blob/master/pubsub/gossipsub/gossipsub-v1.1.md#recommendations-for-network-operators
	if params.D == 0 && params.Dlo == 0 && params.Dhi == 0 && params.Dout == 0 {
		return nil
	}

	if !(params.Dlo <= params.D && params.D <= params.Dhi) {
		return fmt.Errorf("param D=%d must be between Dlo=%d and Dhi=%d", params.D, params.Dlo, params.Dhi)
	}

	if !(params.Dscore <= params.Dhi) {
		return fmt.Errorf("param Dscore=%d must be less than Dhi=%d", params.Dscore, params.Dhi)
	}

	if !(params.Dout < params.Dlo && params.Dout < (params.D/2)) {
		return fmt.Errorf("param Dout=%d must be less than Dlo=%d and Dout must not exceed D=%d / 2", params.Dout, params.Dlo, params.D)
	}

	return nil
}

// NewGossipSub returns a new PubSub object using the default GossipSubRouter as the router.
func NewGossipSub(ctx context.Context, h host.Host, opts ...Option) (*PubSub, error) {
	rt := DefaultGossipSubRouter(h)
	opts = append(opts, WithRawTracer(rt.tagTracer))
	return NewGossipSubWithRouter(ctx, h, rt, opts...)
}

// NewGossipSubWithRouter returns a new PubSub object using the given router.
func NewGossipSubWithRouter(ctx context.Context, h host.Host, rt PubSubRouter, opts ...Option) (*PubSub, error) {
	return NewPubSub(ctx, h, rt, opts...)
}

// DefaultGossipSubRouter returns a new GossipSubRouter with default parameters.
func DefaultGossipSubRouter(h host.Host) *GossipSubRouter {
	params := DefaultGossipSubParams()
	rt := &GossipSubRouter{
		peers:           make(map[peer.ID]protocol.ID),
		mesh:            make(map[string]map[peer.ID]struct{}),
		fanout:          make(map[string]map[peer.ID]struct{}),
		lastpub:         make(map[string]int64),
		gossip:          make(map[peer.ID][]*pb.ControlIHave),
		control:         make(map[peer.ID]*pb.ControlMessage),
		backoff:         make(map[string]map[peer.ID]time.Time),
		peerhave:        make(map[peer.ID]int),
		peerdontwant:    make(map[peer.ID]int),
		unwanted:        make(map[peer.ID]map[checksum]int),
		iasked:          make(map[peer.ID]int),
		outbound:        make(map[peer.ID]bool),
		connect:         make(chan connectInfo, params.MaxPendingConnections),
		cab:             pstoremem.NewAddrBook(),
		mcache:          NewMessageCache(params.HistoryGossip, params.HistoryLength),
		protos:          GossipSubDefaultProtocols,
		feature:         GossipSubDefaultFeatures,
		tagTracer:       newTagTracer(h.ConnManager()),
		params:          params,
		reducePXRecords: defaultPXRecordReducer,
	}

	rt.extensions = newExtensionsState(PeerExtensions{}, func(p peer.ID) {
		if rt.score != nil {
			rt.score.AddPenalty(p, 10)
		}
	}, rt.sendRPC)

	return rt
}

// DefaultGossipSubParams returns the default gossip sub parameters
// as a config.
func DefaultGossipSubParams() GossipSubParams {
	return GossipSubParams{
		D:                         GossipSubD,
		Dlo:                       GossipSubDlo,
		Dhi:                       GossipSubDhi,
		Dscore:                    GossipSubDscore,
		Dout:                      GossipSubDout,
		HistoryLength:             GossipSubHistoryLength,
		HistoryGossip:             GossipSubHistoryGossip,
		Dlazy:                     GossipSubDlazy,
		GossipFactor:              GossipSubGossipFactor,
		GossipRetransmission:      GossipSubGossipRetransmission,
		HeartbeatInitialDelay:     GossipSubHeartbeatInitialDelay,
		HeartbeatInterval:         GossipSubHeartbeatInterval,
		FanoutTTL:                 GossipSubFanoutTTL,
		PrunePeers:                GossipSubPrunePeers,
		PruneBackoff:              GossipSubPruneBackoff,
		UnsubscribeBackoff:        GossipSubUnsubscribeBackoff,
		Connectors:                GossipSubConnectors,
		MaxPendingConnections:     GossipSubMaxPendingConnections,
		ConnectionTimeout:         GossipSubConnectionTimeout,
		DirectConnectTicks:        GossipSubDirectConnectTicks,
		DirectConnectInitialDelay: GossipSubDirectConnectInitialDelay,
		OpportunisticGraftTicks:   GossipSubOpportunisticGraftTicks,
		OpportunisticGraftPeers:   GossipSubOpportunisticGraftPeers,
		GraftFloodThreshold:       GossipSubGraftFloodThreshold,
		MaxIHaveLength:            GossipSubMaxIHaveLength,
		MaxIHaveMessages:          GossipSubMaxIHaveMessages,
		MaxIDontWantLength:        GossipSubMaxIDontWantLength,
		MaxIDontWantMessages:      GossipSubMaxIDontWantMessages,
		IWantFollowupTime:         GossipSubIWantFollowupTime,
		IDontWantMessageThreshold: GossipSubIDontWantMessageThreshold,
		IDontWantMessageTTL:       GossipSubIDontWantMessageTTL,
		SlowHeartbeatWarning:      0.1,
	}
}

// WithPeerScore is a gossipsub router option that enables peer scoring.
func WithPeerScore(params *PeerScoreParams, thresholds *PeerScoreThresholds) Option {
	return func(ps *PubSub) error {
		gs, ok := ps.rt.(*GossipSubRouter)
		if !ok {
			return fmt.Errorf("pubsub router is not gossipsub")
		}

		// sanity check: validate the score parameters
		err := params.validate()
		if err != nil {
			return err
		}

		// sanity check: validate the threshold values
		err = thresholds.validate()
		if err != nil {
			return err
		}

		gs.score = newPeerScore(params, ps.logger)
		gs.gossipThreshold = thresholds.GossipThreshold
		gs.publishThreshold = thresholds.PublishThreshold
		gs.graylistThreshold = thresholds.GraylistThreshold
		gs.acceptPXThreshold = thresholds.AcceptPXThreshold
		gs.opportunisticGraftThreshold = thresholds.OpportunisticGraftThreshold

		gs.gossipTracer = newGossipTracer()

		// hook the tracer
		if ps.tracer != nil {
			ps.tracer.raw = append(ps.tracer.raw, gs.score, gs.gossipTracer)
		} else {
			ps.tracer = &pubsubTracer{
				raw:   []RawTracer{gs.score, gs.gossipTracer},
				pid:   ps.host.ID(),
				idGen: ps.idGen,
			}
		}

		return nil
	}
}

// WithFloodPublish is a gossipsub router option that enables flood publishing.
// When this is enabled, published messages are forwarded to all peers with score >=
// to publishThreshold
func WithFloodPublish(floodPublish bool) Option {
	return func(ps *PubSub) error {
		gs, ok := ps.rt.(*GossipSubRouter)
		if !ok {
			return fmt.Errorf("pubsub router is not gossipsub")
		}

		gs.floodPublish = floodPublish

		return nil
	}
}

// WithPeerExchange is a gossipsub router option that enables Peer eXchange on PRUNE.
// This should generally be enabled in bootstrappers and well connected/trusted nodes
// used for bootstrapping.
func WithPeerExchange(doPX bool) Option {
	return func(ps *PubSub) error {
		gs, ok := ps.rt.(*GossipSubRouter)
		if !ok {
			return fmt.Errorf("pubsub router is not gossipsub")
		}

		gs.doPX = doPX
		return nil
	}
}

type PXRecordReducer func(pxRecords []*pb.PeerInfo, logger *slog.Logger, p peer.ID, addrs []ma.Multiaddr, record *record.Envelope) []*pb.PeerInfo

// WithCustomPXRecordReducer enables custom filtering of PX Records. See
// the implementation of OnlyPublicAddrsOnPeerExchange for an example.
func WithCustomPXRecordReducer(f PXRecordReducer) Option {
	return func(ps *PubSub) error {
		gs, ok := ps.rt.(*GossipSubRouter)
		if !ok {
			return fmt.Errorf("pubsub router is not gossipsub")
		}
		gs.reducePXRecords = f
		return nil
	}
}

// defaultPXRecordReducer serializes the Signed Peer Records within the record envelop
func defaultPXRecordReducer(pxRecords []*pb.PeerInfo, logger *slog.Logger, p peer.ID, addrs []ma.Multiaddr, record *record.Envelope) []*pb.PeerInfo {
	var recordBytes []byte
	if record != nil {
		var err error
		recordBytes, err = record.Marshal()
		if err != nil {
			logger.Warn("error marshaling signed peer record for", "peer", p, "err", err)
			return pxRecords
		}
	}
	return append(pxRecords, &pb.PeerInfo{PeerID: []byte(p), SignedPeerRecord: recordBytes})
}

// OnlyPublicAddrsOnPeerExchange is a gossipsub router option that defines ensures that only Signed Peer Records with
// public addresses are shared over the gossipsub PeerExchange method
func OnlyPublicAddrsOnPeerExchange() Option {
	return func(ps *PubSub) error {
		gs, ok := ps.rt.(*GossipSubRouter)
		if !ok {
			return fmt.Errorf("pubsub router is not gossipsub")
		}
		gs.reducePXRecords = publicAddrsPXRecordReducer
		return nil
	}
}

// publicAddrsPXRecordReducer checks if the given record.Envelop includes any public IP address and returns the pb.PeerInfo accordingly.
// If the Signed Peer Record includes at least a public IP, the record is shared,
// If not, we return an empty PeerRecord, at least notify the remote node that there is a peer in that topic.
func publicAddrsPXRecordReducer(pxRecords []*pb.PeerInfo, logger *slog.Logger, p peer.ID, addrs []ma.Multiaddr, record *record.Envelope) []*pb.PeerInfo {
	if !slices.ContainsFunc(addrs, manet.IsPublicAddr) {
		return defaultPXRecordReducer(pxRecords, logger, p, addrs, nil)
	}
	if !checkPubAddrsOnSignedPeerRecord(logger, p, record) {
		logger.Warn("no public address on signed peer record for", "peer", p)
		record = nil
	}
	return defaultPXRecordReducer(pxRecords, logger, p, addrs, record)
}

func checkPubAddrsOnSignedPeerRecord(logger *slog.Logger, p peer.ID, env *record.Envelope) bool {
	if env == nil {
		return false
	}
	rec, err := env.Record()
	if err != nil {
		logger.Warn("error getting peer record for from signed envelop", "peer", p, "err", err)
		return false
	}

	pRec, ok := rec.(*peer.PeerRecord)
	if !ok {
		logger.Warn("unable to convert peer record from envelop")
	}

	return slices.ContainsFunc(pRec.Addrs, manet.IsPublicAddr)
}

// WithDirectPeers is a gossipsub router option that specifies peers with direct
// peering agreements. These peers are connected outside of the mesh, with all (valid)
// message unconditionally forwarded to them. The router will maintain open connections
// to these peers. Note that the peering agreement should be reciprocal with direct peers
// symmetrically configured at both ends.
func WithDirectPeers(pis []peer.AddrInfo) Option {
	return func(ps *PubSub) error {
		gs, ok := ps.rt.(*GossipSubRouter)
		if !ok {
			return fmt.Errorf("pubsub router is not gossipsub")
		}

		direct := make(map[peer.ID]struct{})
		for _, pi := range pis {
			direct[pi.ID] = struct{}{}
			ps.host.Peerstore().AddAddrs(pi.ID, pi.Addrs, peerstore.PermanentAddrTTL)
		}

		gs.direct = direct

		if gs.tagTracer != nil {
			gs.tagTracer.isDirect = func(p peer.ID) bool {
				_, ok := gs.direct[p]
				return ok
			}
		}

		return nil
	}
}

// WithDirectConnectTicks is a gossipsub router option that sets the number of
// heartbeat ticks between attempting to reconnect direct peers that are not
// currently connected. A "tick" is based on the heartbeat interval, which is
// 1s by default. The default value for direct connect ticks is 300.
func WithDirectConnectTicks(t uint64) Option {
	return func(ps *PubSub) error {
		gs, ok := ps.rt.(*GossipSubRouter)
		if !ok {
			return fmt.Errorf("pubsub router is not gossipsub")
		}
		gs.params.DirectConnectTicks = t
		return nil
	}
}

// WithGossipSubParams is a gossip sub router option that allows a custom
// config to be set when instantiating the gossipsub router.
func WithGossipSubParams(cfg GossipSubParams) Option {
	return func(ps *PubSub) error {
		if err := cfg.validate(); err != nil {
			return err
		}
		gs, ok := ps.rt.(*GossipSubRouter)
		if !ok {
			return fmt.Errorf("pubsub router is not gossipsub")
		}
		// Overwrite current config and associated variables in the router.
		gs.params = cfg
		gs.connect = make(chan connectInfo, cfg.MaxPendingConnections)
		gs.mcache = NewMessageCache(cfg.HistoryGossip, cfg.HistoryLength)

		return nil
	}
}

// GossipSubRouter is a router that implements the gossipsub protocol.
// For each topic we have joined, we maintain an overlay through which
// messages flow; this is the mesh map.
// For each topic we publish to without joining, we maintain a list of peers
// to use for injecting our messages in the overlay with stable routes; this
// is the fanout map. Fanout peer lists are expired if we don't publish any
// messages to their topic for GossipSubFanoutTTL.
type GossipSubRouter struct {
	// node is SEACAST's node, which runs the path's rules (seacast_node_host.go); nil off the path.
	node *nodeBinding

	p          *PubSub
	logger     *slog.Logger
	peers      map[peer.ID]protocol.ID // peer protocols
	extensions *extensionsState

	direct           map[peer.ID]struct{}              // direct peers
	mesh             map[string]map[peer.ID]struct{}   // topic meshes
	fanout           map[string]map[peer.ID]struct{}   // topic fanout
	lastpub          map[string]int64                  // last publish time for fanout topics
	gossip           map[peer.ID][]*pb.ControlIHave    // pending gossip
	control          map[peer.ID]*pb.ControlMessage    // pending control messages
	peerhave         map[peer.ID]int                   // number of IHAVEs received from peer in the last heartbeat
	peerdontwant     map[peer.ID]int                   // number of IDONTWANTs received from peer in the last heartbeat
	unwanted         map[peer.ID]map[checksum]int      // TTL of the message ids peers don't want
	have             *haveState                        // optional HAVE bitmaps in place of IDONTWANT for structured-id groups (havebitmap.go)
	phaseForward     *phaseForwarding                  // optional push-pull phase transition on the eager-push path
	seacast          *seacast                          // optional: SEACAST's next version on the topics its types own (seacast.go)
	hoseAck          bool                              // acknowledge a received frame to its sender with our HAVE (hose.go)
	iwantWindow      time.Duration                     // optional one-outstanding-IWANT-per-id window
	iwantAsked       map[string]time.Time              // message ids with an IWANT in flight, by request time
	iwantPromised    map[string]map[peer.ID]time.Time  // commitment enforcement: open promises per id — every peer asked, and when
	parkK            int                               // broken promises before a peer is parked (0 = enforcement off)
	parkTTL          time.Duration                     // how long a parked peer's announcements are ineligible
	parkPromise      time.Duration                     // proactive promise deadline; break + refund fire here
	parkBreaks       map[peer.ID]int                   // broken-promise counts
	parkedUntil      map[peer.ID]time.Time             // parked peers by expiry
	parkGroups       map[peer.ID]map[string]*parkEntry // WithIHaveParkPerGroup: breaks and parks per (peer, group)
	parkScope        func(mid string) (string, bool)   // the group of an id, when the application names it
	paced            *pacedGossip                      // WithPacedGossip: heartbeat IHAVEs released one per tick
	parkBreaksCtr    *atomic.Int64                     // exposure counters, may be nil
	parksCtr         *atomic.Int64
	reqLedger        map[string]*RequestRecord        // passive request observation (requestobs.go); nil when off
	reqUnasked       int                              // first arrivals of ids never asked for
	withholdServe    bool                             // F1 injection: never/late IWANT service
	withholdDelay    time.Duration                    // 0 = silent, >0 = serve whole after delay
	withheldServes   *atomic.Int64                    // verified-exposure counter, may be nil
	controlMute      bool                             // injection: send no IDONTWANT (HAVE, hose ack, claim) to anyone
	controlMuted     *atomic.Int64                    // IDONTWANT ids suppressed under the mute
	lossClass        uint8                            // F2a injection: which class is shed at admission
	lossPct          int                              // drop probability, percent
	lossSeed         uint64                           // per-node seed from the harness
	lossDropped      *atomic.Int64                    // verified-exposure counter, may be nil
	sendingSolicited bool                             // transient: the RPC being sent answers an IWANT and must not be rarity-ranked
	sendingOwn       bool                             // transient: the RPC being sent pushes our own chunks (choose.go)
	offerTable       map[string]map[peer.ID]time.Time // offer table: unseen id -> announcers and when they offered
	offerTried       map[string]map[peer.ID]time.Time // asks already spent per id (relap on exhaustion)
	offerTopic       map[string]string                // id -> topic, for the request gate at retry time
	offerByPeer      map[peer.ID]int                  // offers recorded per peer, for the per-peer cap
	offerRetryCtr    *atomic.Int64                    // offer-table diagnostics: timer-driven retries sent
	v05              *specV05                         // optional: the rules spec v0.5 added (specv05.go)
	pull             chunkPull                        // a chunk's pull in the core's tables (seacast_pull.go)
	iasked           map[peer.ID]int                  // number of messages we have asked from peer in the last heartbeat
	outbound         map[peer.ID]bool                 // connection direction cache, marks peers with outbound connections
	backoff          map[string]map[peer.ID]time.Time // prune backoff
	connect          chan connectInfo                 // px connection requests
	cab              peerstore.AddrBook

	protos  []protocol.ID
	feature GossipSubFeatureTest

	mcache       *MessageCache
	tracer       *pubsubTracer
	score        *peerScore
	gossipTracer *gossipTracer
	tagTracer    *tagTracer
	gate         *peerGater

	// brokenPromises is what applyIwantPenalties charged per peer since the last reset (measurement only).
	brokenPromises brokenPromiseCount

	// config for gossipsub parameters
	params GossipSubParams

	// whether PX is enabled; this should be enabled in bootstrappers and other well connected/trusted
	// nodes.
	doPX            bool
	reducePXRecords PXRecordReducer

	// threshold for accepting PX from a peer; this should be positive and limited to scores
	// attainable by bootstrappers and trusted nodes
	acceptPXThreshold float64

	// threshold for peer score to emit/accept gossip
	// If the peer score is below this threshold, we won't emit or accept gossip from the peer.
	// When there is no score, this value is 0.
	gossipThreshold float64

	// flood publish score threshold; we only publish to peers with score >= to the threshold
	// when using flood publishing or the peer is a fanout or floodsub peer.
	publishThreshold float64

	// threshold for peer score before we graylist the peer and silently ignore its RPCs
	graylistThreshold float64

	// threshold for median peer score before triggering opportunistic grafting
	opportunisticGraftThreshold float64

	// whether to use flood publishing
	floodPublish bool

	// number of heartbeats since the beginning of time; this allows us to amortize some resource
	// clean up -- eg backoff clean up.
	heartbeatTicks uint64
}

var _ BatchPublisher = &GossipSubRouter{}

type connectInfo struct {
	p   peer.ID
	spr *record.Envelope
}

func (gs *GossipSubRouter) Protocols() []protocol.ID {
	return gs.protos
}

func (gs *GossipSubRouter) Attach(p *PubSub) {
	gs.p = p
	gs.logger = p.logger
	gs.tracer = p.tracer

	if gs.seacast != nil {
		// SEACAST's path runs on the node: each peer's queue is the node's.
		b, err := newNodeBinding(gs)
		if err != nil {
			panic(fmt.Sprintf("seacast: %v", err))
		}
		gs.node = b
		p.queueHooks = func(q *rpcQueue) { b.queueMade(q.peer, q) }
	} else if p.queueHooks == nil && gs.pullOn() {
		// A chunk's promise opens at the write (seacast_pull.go): the writer reports its asks.
		p.queueHooks = gs.v05QueueHooks
	}

	// start the scoring
	gs.score.Start(gs)

	// and the gossip tracing
	gs.gossipTracer.Start(gs)

	// and the tracer for connmgr tags
	gs.tagTracer.Start(gs, p.logger)

	// start using the same msg ID function as PubSub for caching messages.
	gs.mcache.SetMsgIdFn(p.idGen.ID)

	// start the heartbeat
	go gs.heartbeatTimer()

	// start the PX connectors
	for i := 0; i < gs.params.Connectors; i++ {
		go gs.connector()
	}

	// Manage our address book from events emitted by libp2p
	go gs.manageAddrBook()

	// connect to direct peers
	if len(gs.direct) > 0 {
		go func() {
			if gs.params.DirectConnectInitialDelay > 0 {
				time.Sleep(gs.params.DirectConnectInitialDelay)
			}
			for p := range gs.direct {
				gs.connect <- connectInfo{p: p}
			}
		}()
	}
}

func (gs *GossipSubRouter) manageAddrBook() {
	sub, err := gs.p.host.EventBus().Subscribe([]any{
		&event.EvtPeerIdentificationCompleted{},
		&event.EvtPeerConnectednessChanged{},
	})
	if err != nil {
		gs.logger.Error("failed to subscribe to peer identification events", "err", err)
		return
	}
	defer sub.Close()

	for {
		select {
		case <-gs.p.ctx.Done():
			cabCloser, ok := gs.cab.(io.Closer)
			if ok {
				errClose := cabCloser.Close()
				if errClose != nil {
					gs.logger.Warn("failed to close addr book", "err", errClose)
				}
			}
			return
		case ev := <-sub.Out():
			switch ev := ev.(type) {
			case event.EvtPeerIdentificationCompleted:
				if ev.SignedPeerRecord != nil {
					cab, ok := peerstore.GetCertifiedAddrBook(gs.cab)
					if ok {
						ttl := peerstore.RecentlyConnectedAddrTTL
						if gs.p.host.Network().Connectedness(ev.Peer) == network.Connected {
							ttl = peerstore.ConnectedAddrTTL
						}
						_, err := cab.ConsumePeerRecord(ev.SignedPeerRecord, ttl)
						if err != nil {
							gs.logger.Warn("failed to consume signed peer record", "err", err)
						}
					}
				}
			case event.EvtPeerConnectednessChanged:
				if ev.Connectedness != network.Connected {
					gs.cab.UpdateAddrs(ev.Peer, peerstore.ConnectedAddrTTL, peerstore.RecentlyConnectedAddrTTL)
				}
			}
		}
	}
}

func (gs *GossipSubRouter) OnNewIncomingStream(peer.ID, protocol.ID) {}

func (gs *GossipSubRouter) OnClosedIncomingStream(pid peer.ID, proto protocol.ID) {
	if gs.gate != nil {
		gs.gate.OnClosedIncomingStream(pid, proto)
	}
	if gs.feature(GossipSubFeatureExtensions, proto) {
		gs.extensions.OnClosedIncomingStream(pid, proto)
	}
}

func (gs *GossipSubRouter) OnNewOutboundStream(p peer.ID, proto protocol.ID, helloPacket *RPC) *RPC {
	gs.logger.Debug("PEERUP: Add new peer using protocol", "peer", p, "protocol", proto)
	gs.tracer.OnNewOutboundStream(p, proto)
	gs.peers[p] = proto

	// track the connection direction
	outbound := false
	conns := gs.p.host.Network().ConnsToPeer(p)
loop:
	for _, c := range conns {
		stat := c.Stat()

		if stat.Limited {
			continue
		}

		if stat.Direction == network.DirOutbound {
			// only count the connection if it has a pubsub stream
			for _, s := range c.GetStreams() {
				if s.Protocol() == proto {
					outbound = true
					break loop
				}
			}
		}
	}
	gs.outbound[p] = outbound
	if gs.feature(GossipSubFeatureExtensions, proto) {
		helloPacket = gs.extensions.OnNewOutboundStream(p, helloPacket)
	}
	return helloPacket
}

func (gs *GossipSubRouter) OnClosedOutboundStream(p peer.ID) {
	gs.logger.Debug("PEERDOWN: Remove disconnected peer", "peer", p)
	gs.tracer.OnClosedOutboundStream(p)
	if gs.feature(GossipSubFeatureExtensions, gs.peers[p]) {
		gs.extensions.OnClosedOutboundStream(p)
	}
	delete(gs.peers, p)
	for _, peers := range gs.mesh {
		delete(peers, p)
	}
	for _, peers := range gs.fanout {
		delete(peers, p)
	}
	delete(gs.gossip, p)
	delete(gs.control, p)
	delete(gs.outbound, p)
	delete(gs.unwanted, p)
	gs.haveForget(p)
	gs.brokenPromises.forget(p)
	gs.v05PeerGone(p)
	gs.seacastPeerGone(p)
}

func (gs *GossipSubRouter) EnoughPeers(topic string, suggested int) bool {
	// check all peers in the topic
	tmap, ok := gs.p.topics[topic]
	if !ok {
		return false
	}

	fsPeers, gsPeers := 0, 0
	// floodsub peers
	for p := range tmap {
		if !gs.feature(GossipSubFeatureMesh, gs.peers[p]) {
			fsPeers++
		}
	}

	// gossipsub peers
	gsPeers = len(gs.mesh[topic])

	if suggested == 0 {
		suggested = gs.params.Dlo
	}

	if fsPeers+gsPeers >= suggested || gsPeers >= gs.params.Dhi {
		return true
	}

	return false
}

func (gs *GossipSubRouter) AddDirectPeer(pi peer.AddrInfo) {
	if gs.direct == nil {
		gs.direct = make(map[peer.ID]struct{})
	}
	gs.direct[pi.ID] = struct{}{}
	gs.p.host.Peerstore().AddAddrs(pi.ID, pi.Addrs, peerstore.PermanentAddrTTL)
	gs.tagTracer.protectDirect(pi.ID)
}

func (gs *GossipSubRouter) RemoveDirectPeer(p peer.ID) {
	delete(gs.direct, p)
	gs.tagTracer.unprotectDirect(p)
}

func (gs *GossipSubRouter) AcceptFrom(p peer.ID) AcceptStatus {
	_, direct := gs.direct[p]
	if direct {
		return AcceptAll
	}

	if gs.score.Score(p) < gs.graylistThreshold {
		return AcceptNone
	}

	return gs.gate.AcceptFrom(p)
}

// Preprocess sends the IDONTWANT control messages to all the mesh
// peers. They need to be sent right before the validation because they
// should be seen by the peers as soon as possible.
func (gs *GossipSubRouter) Preprocess(from peer.ID, msgs []*Message) {
	tmids := make(map[string][]string)
	for _, msg := range msgs {
		if gs.seacastPreprocess(from, msg) {
			continue // the path's topics: the effects wait for the verdict (seacast_accept.go)
		}
		mid := gs.p.idGen.ID(msg)
		gs.noteArrival(mid, from)
		gs.iwantDelivered(mid)
		gs.haveNoteArrival(mid)
		gs.haveArrived(mid, from)
		if len(msg.GetData()) < gs.params.IDontWantMessageThreshold {
			continue
		}
		if from == gs.p.host.ID() && gs.have != nil {
			// Our own message, as Topic.validate passes it here: with HAVE bitmaps our HAVE for its
			// group goes once, when the publish is planned (haveOrigin), not once per message as each
			// joins a batch.
			continue
		}
		topic := msg.GetTopic()
		tmids[topic] = append(tmids[topic], mid)
	}
	for topic, mids := range tmids {
		if len(mids) == 0 {
			continue
		}
		// shuffle the messages got from the RPC envelope
		shuffleStrings(mids)
		// send IDONTWANT to all the mesh peers
		gs.idontwantMesh(topic, mids, from)
		// The hose acknowledgement: the sender is the one peer the mesh loop skips, and the one
		// whose window is waiting on this frame. Urgent, never parked.
		if gs.hoseAck && gs.have != nil && from != gs.p.host.ID() && gs.feature(GossipSubFeatureIdontwant, gs.peers[from]) {
			ack := rpcWithControl(nil, nil, nil, nil, nil, []*pb.ControlIDontWant{{MessageIDs: gs.haveIDontWantIDs(mids)}})
			gs.sendRPC(from, ack, true)
		}
	}
}

// idontwantMesh sends IDONTWANT for mids to every mesh peer of topic but from, in the urgent
// lane: Preprocess's announcement on receipt, one HAVE per group with bitmaps on.
func (gs *GossipSubRouter) idontwantMesh(topic string, mids []string, from peer.ID) {
	for p := range gs.mesh[topic] {
		if p == from {
			// We don't send IDONTWANT to the peer that sent us the messages
			continue
		}
		if gs.iRequestPartial(topic) && gs.peerSupportsSendingPartial(p, topic) {
			// Don't send IDONTWANT to peers that are using partial messages
			// for this topic
			continue
		}

		// send to only peers that support IDONTWANT
		if gs.feature(GossipSubFeatureIdontwant, gs.peers[p]) {
			sendMids := mids
			// One HAVE bitmap per group in place of one id per segment, when enabled; and
			// with dispatch on, parked to ride the next RPC out when something is queued.
			sendMids = gs.haveIDontWantIDs(sendMids)
			if len(sendMids) == 0 || gs.havePendAll(p, sendMids) {
				continue
			}
			idontwant := []*pb.ControlIDontWant{{MessageIDs: sendMids}}
			out := rpcWithControl(nil, nil, nil, nil, nil, idontwant)
			gs.sendRPC(p, out, true)
		}
	}
}

func (gs *GossipSubRouter) HandleRPC(rpc *RPC) {
	err := gs.extensions.HandleRPC(rpc)
	if err != nil {
		gs.logger.Debug("error in handling RPC", "from", rpc.from, "err", err)
	}

	ctl := rpc.GetControl()
	if ctl == nil {
		return
	}
	if gs.node != nil {
		gs.node.handleControl(rpc.from, ctl) // one frame for the RPC, and its one reply
		return
	}

	iwant := gs.handleIHave(rpc.from, ctl)
	iWantResponses := gs.handleIWant(rpc.from, ctl)
	prune := gs.handleGraft(rpc.from, ctl)
	gs.handlePrune(rpc.from, ctl)
	gs.handleIDontWant(rpc.from, ctl)

	if len(iwant) == 0 && len(iWantResponses) == 0 && len(prune) == 0 {
		return
	}

	out := rpcWithControl(iWantResponses, nil, iwant, nil, prune, nil)
	// Solicited data outranks rarity: an IWANT response is a direct demand signal, and the
	// rarity drain must never park it behind fresher traffic — a widely-announced message is
	// widely *offered*, which says nothing about the asker, who by asking proved it lacks
	// it. Measured before this exemption: the drain under load served background chatter
	// ahead of requested segments, worsening tails and inflating the server's re-serve load.
	if len(iWantResponses) > 0 {
		gs.sendingSolicited = true
	}
	gs.sendRPC(rpc.from, out, false)
	gs.sendingSolicited = false
}

func (gs *GossipSubRouter) handleIHave(p peer.ID, ctl *pb.ControlMessage) []*pb.ControlIWant {
	// we ignore IHAVE gossip from any peer whose score is below the gossip threshold
	score := gs.score.Score(p)
	if score < gs.gossipThreshold {
		gs.logger.Debug("IHAVE: ignoring peer with score below threshold", "peer", p, "score", score)
		return nil
	}

	// Commitment enforcement: a parked peer's announcements are ineligible for pull
	// selection until its park expires. Scoped to a group, the check is per id instead
	// (considerAnnounced), and the announce is still recorded.
	if gs.parkGroups == nil && gs.peerParked(p) {
		return nil
	}

	// IHAVE flood protection. With SEACAST's path installed the two limits apply as seacast.md
	// §4.3 writes them (seacast_ihave.go): MaxIHaveMessages counts the offer-bearing RPCs only, over
	// either limit the offers are still recorded and what would be asked is held back to the next
	// heartbeat, and only asks in reply to offers count against MaxIHaveLength, per candidate.
	overLimit := false
	if gs.seacast != nil {
		if len(ctl.GetIhave()) == 0 {
			return nil // not an offer-bearing RPC: nothing to count, nothing to ask
		}
		gs.seacast.ihave.Frame(p)
		overLimit = gs.seacast.ihave.Over(p, gs.params.MaxIHaveMessages, gs.params.MaxIHaveLength)
	} else {
		gs.peerhave[p]++
		if gs.peerhave[p] > gs.params.MaxIHaveMessages {
			gs.logger.Debug("IHAVE: peer has advertised too many times within this heartbeat interval; ignoring", "peer", p, "count", gs.peerhave[p])
			return nil
		}
		if gs.iasked[p] >= gs.params.MaxIHaveLength {
			gs.logger.Debug("IHAVE: peer has already advertised too many messages; ignoring", "peer", p, "messageCount", gs.iasked[p])
			return nil
		}
	}

	// iwant is the dedup set, and doubles as the id-to-topic map the request gate needs: an id
	// announced under several topics keeps the first, which is the one that admitted it.
	iwant := make(map[string]string)
	candidates := make([]string, 0, 32)
	for _, ihave := range ctl.GetIhave() {
		topic := ihave.GetTopicID()
		_, ok := gs.mesh[topic]
		if !ok {
			continue
		}

		if !gs.p.peerFilter(p, topic) {
			continue
		}

		pathTopic := gs.seacastType(topic) != nil
	checkIwantMsgsLoop:
		for msgIdx, mid := range ihave.GetMessageIDs() {
			// prevent remote peer from sending too many msg_ids on a single IHAVE message. A path
			// topic's entry is not cut: each of its offers is recorded, and the limits hold back its
			// asks (seacast-lite.md §4.4), within the RPC's size limit.
			if !pathTopic && msgIdx >= gs.params.MaxIHaveLength {
				gs.logger.Debug("IHAVE: peer has sent IHAVE on topic with too many messages; ignoring remaining msgs", "peer", p, "topic", topic, "messageCount", len(ihave.MessageIDs))
				break checkIwantMsgsLoop
			}

			// An IHAVE bitmap names a group's servable indices: expand it into the ids we
			// know, and asks by index for the rest; each is then an announce like any other.
			// Like an offered id (considerAnnounced), a bitmap may be the path's first word of
			// a group, and its topic places the group, before any check looks the root up: an ask
			// by index has no id to place it by, and a lookup would place it by the types' TopicOf.
			// An offered id places its group the same way. An accepted chunk places it again on its
			// type's topic (seacastPlaceAccepted). An offered id places it only in a valid id's form:
			// one the form checks below ignore (a pseudo id, an index at or beyond MAX_PLAIN_CHUNKS)
			// places nothing.
			if root, _, ok := decodeHave(mid); ok {
				gs.seacastPlaceRoot(topic, root)
			} else if root, ok := gs.seacastOfferedRoot(mid); ok {
				gs.seacastPlaceRoot(topic, root)
			}
			if gs.seacastOfferIgnored(mid) {
				continue // a v4 or unknown-version pseudo id in an offer: ignored, counted, never asked for
			}
			announced := []string{mid}
			if root, enc, ok := decodeHave(mid); ok {
				announced = gs.haveExpandIHave(root, enc)
			}
			for _, mid := range announced {
				gs.considerAnnounced(p, topic, mid, iwant, &candidates)
			}
		}
	}
	if overLimit {
		// Recorded as offers, and asked at the next heartbeat in the order held: drawn first, as
		// on_ihave's candidates are, so the sender's order doesn't choose which retry goes first.
		shuffleStrings(candidates)
		gs.seacastHoldBack(candidates, p)
		return nil
	}
	return gs.askFrom(p, candidates, iwant)
}

// considerAnnounced records one announced id from p and makes it a candidate to ask for.
func (gs *GossipSubRouter) considerAnnounced(p peer.ID, topic, mid string, iwant map[string]string, candidates *[]string) {
	gs.seacastNoteRoot(topic, mid) // an offer may be the path's first word of a group: its window applies
	if gs.haveSeen(mid) || (gs.seacast != nil && gs.haveHolds(mid)) || gs.expiredID(mid) {
		// Held, by its id or, on the path, by its index under another id (seacast-lite.md §4.4's held:
		// the chunk is in mine), or of a group past its lifetime (v0.5's D′): no offer, no ask. An ask
		// of a held index would leave no more at the writer (dropHeldAsks), with nothing to close its
		// record. A router with HAVE bitmaps and no path keeps its intake: the id is offered and asked.
		return
	}
	gs.recordOffer(mid, topic, p)
	if _, g, i, ok := gs.pullChunk(mid); ok && !gs.pullOfferKept(p, g, i) {
		return // a chunk offer the core did not keep: ignored, its id not learned (seacast_pull.go)
	}
	// An announce names the id a HAVE bitmap cannot; off the path, learn it so the bitmap's holders
	// count for this message before it arrives. On the path an id is recorded only for a chunk the
	// node stored (seacast-lite.md §4.4, "Why `expand` looks up `known_id`"): two ids can name one
	// index when an id carries the content's hash, so an offered id may be a forgery's, and a learned
	// one would name the later asks of the index to every announcer and our answers to asks by index.
	if gs.seacast == nil {
		gs.haveLearnID(mid)
	}
	if gs.seacastGated(mid) || gs.seacastUnauthenticable(mid) {
		// Its group stopped pulling, or its gate is closed (seacast-lite.md §4.4's gated and
		// authenticable, before the limits): not a candidate. The gate's opening asks from the ledger.
		return
	}
	if gs.seacastTiedTo(p, mid) {
		gs.seacast.ctr.TiedPassedOver.Add(1)
		return // its copy waits for its root: not asked for the index meanwhile (seacast_tie.go)
	}
	if gs.seacastAskOutstanding(p, mid) {
		if gs.seacast != nil { // a chunk's pull counts its promise without the path too
			gs.seacast.ctr.AskOutstanding.Add(1)
		}
		return // an ask of it to p is open: no second ask of a peer at once (seacast_ask.go)
	}
	if gs.parkGroups != nil && gs.peerParkedFor(p, mid) {
		// A parked announcer of a chunk is not asked now, but when every announcer is parked each
		// is asked once more, later (seacast_pull.go).
		if _, g, i, ok := gs.pullChunk(mid); ok {
			gs.pullLastResort(g, i)
		}
		return
	}
	if _, dup := iwant[mid]; dup {
		return
	}
	iwant[mid] = topic
	*candidates = append(*candidates, mid)
}

// askFrom turns p's announced candidates into the IWANT to send it, through the allowance, the
// rarity order and the request policies, recording what was asked.
func (gs *GossipSubRouter) askFrom(p peer.ID, candidates []string, iwant map[string]string) []*pb.ControlIWant {
	if len(candidates) == 0 {
		return nil
	}
	if gs.seacast != nil {
		return gs.askedIWant(p, gs.seacastAskFrom(p, candidates, iwant))
	}

	// Decide the per-peer allowance before consulting any request policy. The policies below
	// record state as a side effect of allowing an id, so selecting more ids than we will send
	// and truncating afterwards would leave phantom entries: an id marked as requested that no
	// IWANT ever carried, suppressed until its window expires. Shuffling the candidates here
	// rather than the selected list keeps the anti-gaming property -- a peer cannot steer which
	// ids we ask for by ordering its IHAVE -- while making selection and dispatch the same set.
	allowance := gs.params.MaxIHaveLength - gs.iasked[p]
	if allowance <= 0 {
		return nil
	}
	shuffleStrings(candidates)

	iwantlst := gs.selectIWants(candidates, iwant, p, allowance)
	if len(iwantlst) == 0 {
		return nil
	}

	gs.logger.Debug("IHAVE: Asking for messages from peer", "asking", len(iwantlst), "candidates", len(candidates), "peer", p)
	gs.iasked[p] += len(iwantlst)
	return gs.askedIWant(p, iwantlst)
}

// askedIWant records the ids asked of p in reply to its offers and makes the IWANT that carries them.
func (gs *GossipSubRouter) askedIWant(p peer.ID, iwantlst []string) []*pb.ControlIWant {
	if len(iwantlst) == 0 {
		return nil
	}
	gs.gossipTracer.AddPromise(p, iwantlst)
	gs.noteIWantSent(p, iwantlst)

	return []*pb.ControlIWant{{MessageIDs: iwantlst}}
}

// selectIWants picks at most allowance ids from candidates, consulting the active request
// policy in order.
//
// Selection and dispatch are the same set by construction, and that is the point: each policy
// records state as a side effect of allowing an id, so a caller that selected freely and
// truncated afterwards would leave phantom entries -- ids marked as requested that no IWANT
// ever carried, suppressed until their window expired. Callers must therefore shuffle
// candidates *before* calling this, not the result after.
//
// The request check (stop_pull) runs first, ahead of the policies that mutate their ledgers
// when they allow an id, so a refusal there touches nothing. topicOf maps each candidate to the
// topic it was announced under; it may be nil.
func (gs *GossipSubRouter) selectIWants(candidates []string, topicOf map[string]string, p peer.ID, allowance int) []string {
	if allowance <= 0 {
		return nil
	}
	out := make([]string, 0, min(len(candidates), allowance))
	for _, mid := range candidates {
		if len(out) >= allowance {
			break
		}
		if !gs.requestAllowed(p, topicOf[mid], mid) {
			continue
		}
		if !gs.iwantAllowed(mid, p) {
			continue
		}
		out = append(out, mid)
	}
	return out
}

func (gs *GossipSubRouter) handleIWant(p peer.ID, ctl *pb.ControlMessage) []*pb.Message {
	// we don't respond to IWANT requests from any peer whose score is below the gossip threshold
	score := gs.score.Score(p)
	if score < gs.gossipThreshold {
		gs.logger.Debug("IWANT: ignoring peer with score below threshold", "peer", p, "score", score)
		return nil
	}

	ihave := make(map[string]*pb.Message)
	if n := countIWantIDs(ctl); n > 0 {
		var inMesh int64
		for _, peers := range gs.mesh {
			if _, ok := peers[p]; ok {
				inMesh = n
				break
			}
		}
		gs.p.upload.noteAsksIn(n, inMesh)
	}
	var hoardCount map[string]int // a hoarder's probe test needs the RPC's asks per group (seacast_fault.go)
	if gs.seacastHoards() {
		hoardCount = gs.seacastAsksPerGroup(ctl)
	}
	for _, iwant := range ctl.GetIwant() {
		for _, mid := range iwant.GetMessageIDs() {
			// A v4 WANT (seacast_wire.go) resolves as the indexed ask it carries, its flags kept; a
			// malformed one, an unknown pseudo id, or one for a root of the phase path is dropped
			// and counted.
			resolved, standing, probe, drop := gs.seacastWantIn(mid)
			if drop {
				continue
			}
			mid = resolved
			// An ask by index resolves to the id we hold there, or to nothing.
			askRoot, askIndex, byIndex := decodeWant(mid)
			// (R5) p's probe of our claim: the first marked ask of the group from p, of an index we
			// claim, is answered whatever p's holdings say (seacast_probe.go).
			flagged := probe && byIndex && gs.seacastProbeOfClaim(p, askRoot, askIndex)
			if hoardCount != nil {
				r, i, known := askRoot, askIndex, byIndex
				if !known && gs.have != nil {
					r, i, known = gs.have.index(mid) // an ask by chunk id names its group too
				}
				if known && gs.seacastHoardRefuses(p, r, i, hoardCount) {
					continue
				}
			}
			if gs.expiredID(mid) {
				continue // an ask for a group past its lifetime is ignored, without penalty (v0.5's D′)
			}
			// A DECLARED asker's WANT is its interest (draft §4.5, §1.2), recorded before anything
			// refuses the ask, and standing whether or not the WANT says so.
			if byIndex && gs.seacastDeclare(p, askRoot, askIndex) {
				standing = true
			}
			if byIndex && !flagged && gs.havePeerHolds(p, askRoot, askIndex) {
				// The peer's own HAVE names the index: the ask is stale, overtaken by that HAVE on
				// the urgent lane, and the HAVE wins (the spec's §4.5, which also penalises; an
				// honest asker drops such asks before writing them).
				AsksForHeldDropped.Add(1)
				continue
			}
			// (R6) at the type's SERVE_LIMIT for this peer and group: refused without penalty. An
			// ask by its id counts as one by index: the limit is the group's, however the chunk is
			// named (an IHAVE without bitmaps names ids; the harness's cells ask by index).
			limitRoot := askRoot
			if !byIndex && gs.have != nil {
				if r, _, ok := gs.have.index(mid); ok && len(r) == haveRootLen {
					limitRoot = r
				}
			}
			if limitRoot != "" && gs.seacastServeLimited(p, limitRoot) {
				continue
			}
			mid, skip := gs.haveResolveWant(mid)
			if skip {
				switch {
				case byIndex && flagged && gs.seacastKeepProbe(p, askRoot, askIndex):
					// (R5) claimed, not stored: we are decoding; the first per asker and group is
					// answered when it is, once, in place of p's standing WANT of the index.
				case byIndex && standing && !gs.seacastProbeKept(p, askRoot, askIndex):
					gs.seacastStand(p, askRoot, askIndex) // §4.10: answered when the chunk arrives
				}
				continue
			}
			// Check if that peer has sent IDONTWANT before, if so don't send them the message.
			// An ask by index passes the peer's unwanted set: the ask is its later word, and a HAVE for
			// the index was handled above.
			if _, ok := gs.unwanted[p][computeChecksum(mid)]; ok && !byIndex {
				continue
			}

			msg, count, ok := gs.mcache.GetForPeer(mid, p)
			fromStore := false
			if !ok {
				// The message cache let it go: the path's type may still hold it (seacast_store.go).
				msg, ok = gs.seacastStoreGet(mid)
				fromStore = ok
			}
			if !ok {
				continue
			}
			n, onPath := gs.seacastServeCount(mid, p)
			if onPath {
				count = n // one count per (id, peer) whichever answered, the cache or the store (draft §4.5)
			}

			if !gs.p.peerFilter(p, msg.GetTopic()) {
				continue
			}

			if count > gs.params.GossipRetransmission {
				gs.logger.Debug("IWANT: Peer has asked for message too many times; ignoring request", "peer", p, "messageID", mid)
				continue
			}
			if fromStore {
				gs.seacast.ctr.ServedFromStore.Add(1) // an answer from the store, past the bound's test
			}

			gs.rebuiltServed(mid)
			if onPath {
				gs.seacastServed(p, mid) // served[p][g]++ against the type's SERVE_LIMIT (draft §4.5)
			}
			if flagged {
				gs.seacastServeProbe(p, askRoot, mid) // (R5) the cap taken, the answer's exemption at the writer
			}
			ihave[mid] = msg.Message
		}
	}

	if len(ihave) == 0 {
		return nil
	}

	gs.logger.Debug("IWANT: Sending messages to peer", "messageCount", len(ihave), "peer", p)

	msgs := make([]*pb.Message, 0, len(ihave))
	for _, msg := range ihave {
		msgs = append(msgs, msg)
	}

	if gs.withholdServe {
		return gs.withholdIWantServe(p, msgs)
	}

	return msgs
}

// countIWantIDs is the ask ids an RPC's control carries.
func countIWantIDs(ctl *pb.ControlMessage) int64 {
	var n int64
	for _, iwant := range ctl.GetIwant() {
		n += int64(len(iwant.GetMessageIDs()))
	}
	return n
}

func (gs *GossipSubRouter) handleGraft(p peer.ID, ctl *pb.ControlMessage) []*pb.ControlPrune {
	var prune []string

	doPX := gs.doPX
	score := gs.score.Score(p)
	now := time.Now()

	for _, graft := range ctl.GetGraft() {
		topic := graft.GetTopicID()

		if !gs.p.peerFilter(p, topic) {
			continue
		}

		peers, ok := gs.mesh[topic]
		if !ok {
			// don't do PX when there is an unknown topic to avoid leaking our peers
			doPX = false
			// spam hardening: ignore GRAFTs for unknown topics
			continue
		}

		// check if it is already in the mesh; if so do nothing (we might have concurrent grafting)
		_, inMesh := peers[p]
		if inMesh {
			continue
		}

		// we don't GRAFT to/from direct peers; complain loudly if this happens
		_, direct := gs.direct[p]
		if direct {
			gs.logger.Warn("GRAFT: ignoring request from direct peer", "peer", p)
			// this is possibly a bug from non-reciprocal configuration; send a PRUNE
			prune = append(prune, topic)
			// but don't PX
			doPX = false
			continue
		}

		// make sure we are not backing off that peer
		expire, backoff := gs.backoff[topic][p]
		if backoff && now.Before(expire) {
			gs.logger.Debug("GRAFT: ignoring backed off peer", "peer", p)
			// add behavioural penalty
			gs.score.AddPenalty(p, 1)
			// no PX
			doPX = false
			// check the flood cutoff -- is the GRAFT coming too fast?
			floodCutoff := expire.Add(gs.params.GraftFloodThreshold - gs.params.PruneBackoff)
			if now.Before(floodCutoff) {
				// extra penalty
				gs.score.AddPenalty(p, 1)
			}
			// refresh the backoff
			gs.addBackoff(p, topic, false)
			prune = append(prune, topic)
			continue
		}

		// check the score
		if score < 0 {
			// we don't GRAFT peers with negative score
			gs.logger.Debug("GRAFT: ignoring peer with negative score", "peer", p, "score", score, "topic", topic)
			// we do send them PRUNE however, because it's a matter of protocol correctness
			prune = append(prune, topic)
			// but we won't PX to them
			doPX = false
			// add/refresh backoff so that we don't reGRAFT too early even if the score decays back up
			gs.addBackoff(p, topic, false)
			continue
		}

		// check the number of mesh peers; if it is at (or over) Dhi, we only accept grafts
		// from peers with outbound connections; this is a defensive check to restrict potential
		// mesh takeover attacks combined with love bombing
		if len(peers) >= gs.params.Dhi && !gs.outbound[p] {
			prune = append(prune, topic)
			gs.addBackoff(p, topic, false)
			continue
		}

		gs.logger.Debug("GRAFT: add mesh link from peer in topic", "peer", p, "topic", topic)
		gs.tracer.Graft(p, topic)
		peers[p] = struct{}{}
		gs.seacastJoinPush(p, topic, false) // a GRAFT accepted: p joins the push relation (part 6)
	}

	if len(prune) == 0 {
		return nil
	}

	cprune := make([]*pb.ControlPrune, 0, len(prune))
	for _, topic := range prune {
		cprune = append(cprune, gs.makePrune(p, topic, doPX, false))
	}

	return cprune
}

func (gs *GossipSubRouter) handlePrune(p peer.ID, ctl *pb.ControlMessage) {
	score := gs.score.Score(p)

	for _, prune := range ctl.GetPrune() {
		topic := prune.GetTopicID()
		peers, ok := gs.mesh[topic]
		if !ok {
			continue
		}

		gs.logger.Debug("PRUNE: Remove mesh link to peer in topic", "peer", p, "topic", topic)
		gs.tracer.Prune(p, topic)
		delete(peers, p)
		// is there a backoff specified by the peer? if so obey it.
		backoff := prune.GetBackoff()
		if backoff > 0 {
			gs.doAddBackoff(p, topic, time.Duration(backoff)*time.Second)
		} else {
			gs.addBackoff(p, topic, false)
		}

		px := prune.GetPeers()
		if len(px) > 0 {
			// we ignore PX from peers with insufficient score
			if score < gs.acceptPXThreshold {
				gs.logger.Debug("PRUNE: ignoring PX from peer with insufficient score", "peer", p, "score", score, "topic", topic)
				continue
			}

			gs.pxConnect(px)
		}
	}
}

func (gs *GossipSubRouter) handleIDontWant(p peer.ID, ctl *pb.ControlMessage) {
	idontwants := ctl.GetIdontwant()
	if len(idontwants) == 0 {
		return
	}

	// IDONTWANT flood protection
	if gs.peerdontwant[p] >= gs.params.MaxIDontWantMessages {
		gs.logger.Debug("IDONWANT: peer has advertised too many times within this heartbeat interval; ignoring", "peer", p, "count", gs.peerdontwant[p])
		return
	}
	gs.peerdontwant[p]++

	totalUnwantedIds := 0
	// Remember all the unwanted message ids
	var unwanted map[checksum]int
mainIDWLoop:
	for _, idontwant := range idontwants {
		for _, mid := range idontwant.GetMessageIDs() {
			// IDONTWANT flood protection
			if totalUnwantedIds >= gs.params.MaxIDontWantLength {
				gs.logger.Debug("IDONWANT: peer has advertised too many ids within this message; ignoring", "peer", p, "idCount", totalUnwantedIds)
				break mainIDWLoop
			}

			totalUnwantedIds++
			// A HAVE bitmap counts as one id against the flood limits and is expanded into
			// the unwanted set by index rather than stored under its own checksum.
			if gs.haveAbsorb(p, mid) {
				continue
			}
			if unwanted == nil {
				unwanted = gs.unwanted[p]
				if unwanted == nil {
					unwanted = make(map[checksum]int)
					gs.unwanted[p] = unwanted
				}
			}
			unwanted[computeChecksum(mid)] = gs.params.IDontWantMessageTTL
		}
	}
}

func (gs *GossipSubRouter) addBackoff(p peer.ID, topic string, isUnsubscribe bool) {
	backoff := gs.params.PruneBackoff
	if isUnsubscribe {
		backoff = gs.params.UnsubscribeBackoff
	}
	gs.doAddBackoff(p, topic, backoff)
}

func (gs *GossipSubRouter) doAddBackoff(p peer.ID, topic string, interval time.Duration) {
	backoff, ok := gs.backoff[topic]
	if !ok {
		backoff = make(map[peer.ID]time.Time)
		gs.backoff[topic] = backoff
	}
	expire := time.Now().Add(interval)
	if backoff[p].Before(expire) {
		backoff[p] = expire
	}
}

func (gs *GossipSubRouter) pxConnect(peers []*pb.PeerInfo) {
	if len(peers) > gs.params.PrunePeers {
		shufflePeerInfo(peers)
		peers = peers[:gs.params.PrunePeers]
	}

	toconnect := make([]connectInfo, 0, len(peers))

	for _, pi := range peers {
		p := peer.ID(pi.PeerID)

		_, connected := gs.peers[p]
		if connected {
			continue
		}

		var spr *record.Envelope
		if pi.SignedPeerRecord != nil {
			// the peer sent us a signed record; ensure that it is valid
			envelope, r, err := record.ConsumeEnvelope(pi.SignedPeerRecord, peer.PeerRecordEnvelopeDomain)
			if err != nil {
				gs.logger.Warn("error unmarshalling peer record obtained through px", "err", err)
				continue
			}
			rec, ok := r.(*peer.PeerRecord)
			if !ok {
				gs.logger.Warn("bogus peer record obtained through px: envelope payload is not PeerRecord")
				continue
			}
			if rec.PeerID != p {
				gs.logger.Warn("bogus peer record obtained through px: peer ID doesn't match expected peer", "recordPeerID", rec.PeerID, "expectedPeer", p)
				continue
			}
			spr = envelope
		}

		toconnect = append(toconnect, connectInfo{p, spr})
	}

	if len(toconnect) == 0 {
		return
	}

	for _, ci := range toconnect {
		select {
		case gs.connect <- ci:
		default:
			gs.logger.Debug("ignoring peer connection attempt; too many pending connections")
		}
	}
}

func (gs *GossipSubRouter) connector() {
	for {
		select {
		case ci := <-gs.connect:
			if gs.p.host.Network().Connectedness(ci.p) == network.Connected {
				continue
			}

			gs.logger.Debug("connecting to peer", "peer", ci.p)
			cab, ok := peerstore.GetCertifiedAddrBook(gs.cab)
			if ok && ci.spr != nil {
				_, err := cab.ConsumePeerRecord(ci.spr, peerstore.TempAddrTTL)
				if err != nil {
					gs.logger.Debug("error processing peer record", "err", err)
				}
			}

			ctx, cancel := context.WithTimeout(gs.p.ctx, gs.params.ConnectionTimeout)
			err := gs.p.host.Connect(ctx, peer.AddrInfo{ID: ci.p, Addrs: gs.cab.Addrs(ci.p)})
			cancel()
			if err != nil {
				gs.logger.Debug("error connecting to peer", "peer", ci.p, "err", err)
			}

		case <-gs.p.ctx.Done():
			return
		}
	}
}

func (gs *GossipSubRouter) PublishBatch(messages []*Message, opts *BatchPublishOptions) {
	strategy := opts.Strategy
	var admitted int // peers the node admitted an entry of the batch for
	if gs.node != nil {
		// The chunks through the node's source; the rest, off the path, as before.
		messages, admitted = gs.node.publishBatch(messages, strategy)
		if len(messages) == 0 {
			if opts.enqueued != nil {
				opts.enqueued(admitted)
			}
			return
		}
	}
	for _, msg := range messages {
		gs.seacastOriginOpen(msg) // v0.9's source: its state before anything of the group is sent
	}
	for _, msg := range messages {
		msgID := gs.p.idGen.ID(msg)
		onPath := gs.seacastType(msg.GetTopic()) != nil
		for p, rpc := range gs.rpcs(msg) {
			if onPath {
				gs.seacast.ctr.WriteBytes.Add(int64(proto.Size(&rpc.RPC))) // the path's write, apart (the reporting path)
			}
			strategy.AddRPC(p, msgID, rpc)
		}
	}
	gs.seacastStoreOwn(messages) // the path's own chunks into their types' stores (§4.7)

	notOwn := gs.notOwnChunks(messages)
	// Our HAVE leaves before the batch's data, so no relay pushes the frames back.
	gs.haveOrigin(messages)

	var enqueued map[peer.ID]struct{} // peers with an RPC of the batch admitted (WithBatchEnqueued)
	if opts.enqueued != nil {
		enqueued = make(map[peer.ID]struct{})
		defer func() { opts.enqueued(admitted + len(enqueued)) }()
	}
	for p, rpc := range strategy.All() {
		// Re-check IDONTWANT here, not only at plan time above: a batch plans every
		// (peer, message) pair before transmitting any of them, so an IDONTWANT arising from the
		// batch's own first copies cannot prune the remainder.
		//
		// How much this buys depends entirely on the scheduler. RoundRobinMessageIDScheduler
		// drains immediately, so the plan-to-drain window is local computation and nothing can
		// arrive inside it -- measured as no change at all in publisher upload. A *pacing*
		// scheduler, which is the natural choice when the publisher's uplink is the constraint
		// and the reason batch publishing exists, spreads sends over time and opens a real
		// window. RPCScheduler is a pluggable interface, so both cases are reachable.
		//
		// A second window is not closed here: sendRPC enqueues onto a per-peer queue that a
		// different goroutine drains to the wire, and an IDONTWANT arriving during that period
		// should also prune. Checking there would mean reading router-loop state from the write
		// goroutine, which is a data race, so it needs a concurrency change rather than a move.
		if rpc = gs.withoutUnwanted(rpc, p); rpc == nil {
			continue
		}
		// v0.9: a push target's first chunk follows a holding naming it. Here, in the order the
		// scheduler sends, so the lead names the chunk p is sent first (seacast-lite.md §5.1's copy
		// loop), not the first one planned to it.
		gs.seacastOriginLead(p, rpc)
		gs.sendingOwn = ownBatch(rpc, notOwn)
		if gs.sendRPC(p, rpc, false) && enqueued != nil {
			enqueued[p] = struct{}{}
		}
		gs.sendingOwn = false
	}
}

// ownBatch reports whether a published batch's RPC pushes only our own chunks: none of its messages
// in notOwn (choose.go's ownChunk). Router goroutine.
func ownBatch(rpc *RPC, notOwn map[*pb.Message]bool) bool {
	if len(rpc.Publish) == 0 {
		return false
	}
	for _, m := range rpc.Publish {
		if notOwn[m] {
			return false
		}
	}
	return true
}

// withoutUnwanted returns rpc with any message p has sent an IDONTWANT for removed, or nil when
// that leaves nothing to send.
//
// It never mutates the RPC. gs.rpcs yields a single shared *RPC per message to every recipient, so
// filtering in place would edit other peers' sends; the common case -- one message, still wanted --
// returns the original untouched and allocates nothing.
func (gs *GossipSubRouter) withoutUnwanted(rpc *RPC, p peer.ID) *RPC {
	unwanted := gs.unwanted[p]
	if len(unwanted) == 0 || len(rpc.Publish) == 0 {
		return rpc
	}
	drop := 0
	for _, msg := range rpc.Publish {
		if _, no := unwanted[computeChecksum(gs.p.idGen.RawID(msg))]; no {
			drop++
		}
	}
	if drop == 0 {
		return rpc
	}
	if drop == len(rpc.Publish) && len(rpc.Control.GetIhave()) == 0 &&
		len(rpc.Control.GetIwant()) == 0 && len(rpc.Control.GetGraft()) == 0 &&
		len(rpc.Control.GetPrune()) == 0 && len(rpc.Control.GetIdontwant()) == 0 {
		return nil
	}
	kept := make([]*pb.Message, 0, len(rpc.Publish)-drop)
	for _, msg := range rpc.Publish {
		if _, no := unwanted[computeChecksum(gs.p.idGen.RawID(msg))]; !no {
			kept = append(kept, msg)
		}
	}
	out := shallowRPCCopy(rpc)
	out.Publish = kept
	return out
}

func shallowRPCCopy(rpc *RPC) *RPC {
	out := &RPC{from: rpc.from}
	out.Subscriptions = rpc.Subscriptions
	out.Publish = rpc.Publish
	out.Control = rpc.Control
	out.Partial = rpc.Partial
	out.TestExtension = rpc.TestExtension
	// An answer stays an answer through a dispatch-time filter: the hose and the upload count read it.
	out.solicited = rpc.solicited
	out.replay = rpc.replay
	out.own = rpc.own
	out.repair = rpc.repair
	return out
}

func (gs *GossipSubRouter) Publish(msg *Message) {
	if gs.node != nil && gs.node.delivered(msg) {
		return // a chunk: the node's forward, or its source for our own
	}
	onPath := gs.node == nil && gs.seacastType(msg.GetTopic()) != nil
	if onPath {
		gs.seacastOriginOpen(msg) // v0.9's source: before the accept's holding, which then names nothing yet
		gs.seacastAccepted(msg)   // the fill at ACCEPT, and the holding to the scope and the sender
	} else {
		gs.haveOrigin([]*Message{msg}) // our HAVE ahead of the data, as PublishBatch sends it
	}
	// Our own chunk: published here, not rebuilt, on a topic that carries chunks (choose.go). A
	// message we forward was received from a peer.
	gs.sendingOwn = gs.ownChunk(msg)
	for p, rpc := range gs.rpcs(msg) {
		gs.seacastOriginLead(p, rpc) // v0.9: a push target's first chunk follows a holding naming it
		if onPath {
			gs.seacast.ctr.WriteBytes.Add(int64(proto.Size(&rpc.RPC))) // the path's write, apart (the reporting path)
		}
		gs.sendRPC(p, rpc, false)
	}
	gs.sendingOwn = false
}

func (gs *GossipSubRouter) rpcs(msg *Message) iter.Seq2[peer.ID, *RPC] {
	return func(yield func(peer.ID, *RPC) bool) {
		if gs.expiredID(gs.p.idGen.ID(msg)) {
			// A late copy of a group past its lifetime: not served, forwarded or announced (v0.5's
			// D′). The application has it delivered regardless; what it does with it is its own.
			return
		}
		gs.mcache.Put(msg)
		gs.pacedBorn(gs.p.idGen.ID(msg))
		// A message we forward is validated and in mcache: servable. Our own messages never
		// pass through Preprocess either, so this is also where the publisher's are recorded.
		gs.haveNoteServable(gs.p.idGen.ID(msg))
		gs.rebuiltArrived(gs.p.idGen.ID(msg))

		from := msg.ReceivedFrom
		topic := msg.GetTopic()

		tosend := make(map[peer.ID]struct{})
		// announce collects mesh peers that phase forwarding elected to IHAVE instead of push.
		var announce []peer.ID
		// ranked is SEACAST's forward's choice, in its order: the pushes leave in it (rankedPushOrder).
		var ranked []peer.ID

		// any peers in the topic?
		tmap, ok := gs.p.topics[topic]
		if !ok {
			return
		}

		if gs.floodPublish && from == gs.p.host.ID() {
			for p := range tmap {
				_, direct := gs.direct[p]
				if direct || gs.score.Score(p) >= gs.publishThreshold {
					tosend[p] = struct{}{}
				}
			}
		} else {
			// direct peers
			for p := range gs.direct {
				_, inTopic := tmap[p]
				if inTopic {
					tosend[p] = struct{}{}
				}
			}

			// floodsub peers
			for p := range tmap {
				if !gs.feature(GossipSubFeatureMesh, gs.peers[p]) && gs.score.Score(p) >= gs.publishThreshold {
					tosend[p] = struct{}{}
				}
			}

			// gossipsub peers
			gmap, ok := gs.mesh[topic]
			if !ok {
				// we are not in the mesh for topic, use fanout peers
				gmap = gs.getFanoutPeersForPublishing(topic)
			}

			csum := computeChecksum(gs.p.idGen.ID(msg))
			for p := range gmap {
				// Check if it has already received an IDONTWANT for the message.
				// If so, don't send it to the peer
				if _, ok := gs.unwanted[p][csum]; ok {
					continue
				}
				tosend[p] = struct{}{}
			}

			// The phase path on the topics its matcher accepts, and SEACAST's path on the topics
			// its types own, the latter running the same machinery under the type's push budget in
			// this step (seacast.go); the two never claim one topic (WithSeacast, Join).
			_, onSeacast := gs.seacastDegree(topic)
			if onSeacast {
				gs.seacastNoteRoot(topic, gs.p.idGen.ID(msg))
			} else {
				gs.seacastNoteOffRoot(topic, gs.p.idGen.ID(msg))
			}
			if gs.phaseForward != nil && (gs.phaseForward.match(topic) || onSeacast) {
				mid := gs.p.idGen.ID(msg)
				cand := gmap
				fromSelf := from == gs.p.host.ID()
				wideSrc := fromSelf && gs.phaseForward.srcConnections
				if wideSrc {
					// The source's wide first hop (WithPhaseSourceConnections): every connected
					// gossipsub-capable topic peer is a candidate, gated the way flood publish gates.
					cand = make(map[peer.ID]struct{}, len(tmap))
					for p := range tmap {
						if !gs.feature(GossipSubFeatureMesh, gs.peers[p]) {
							continue
						}
						if gs.score.Score(p) < gs.publishThreshold {
							continue
						}
						if _, ok := gs.unwanted[p][csum]; ok {
							continue
						}
						cand[p] = struct{}{}
						tosend[p] = struct{}{}
					}
				}
				if d, ok := gs.seacastPushBudget(topic, ownPublication(msg, gs.p.host.ID())); ok {
					if root, index, ok := gs.seacastForwardedChunk(mid); ok {
						// A chunk: the forward through the core (seacastTrim).
						ranked, announce = gs.phaseForward.seacastTrim(gs, mid, root, index, csum, from, cand, tosend, fromSelf, d)
					} else {
						announce = gs.phaseForward.trimDegree(gs, mid, csum, cand, tosend, fromSelf, d)
					}
				} else {
					announce = gs.phaseForward.trim(gs, mid, csum, cand, tosend, fromSelf)
				}
				if wideSrc {
					// Pushes range over every connection; the announce stays with the mesh,
					// so non-mesh peers are not invited to pull from the source.
					kept := announce[:0]
					for _, p := range announce {
						if _, inMesh := gmap[p]; inMesh {
							kept = append(kept, p)
						}
					}
					announce = kept
				}
				if onSeacast && gs.seacastDutyNone(topic) {
					// A node of duty NONE (a sampler, §1.2) receives only: it pushes nothing and
					// offers nothing of the chunks it accepts; its holding reaches the sender
					// alone (seacastAccepted). Without this a sampler's topic peers pull the cell
					// from it and serve it back to the sampler's own standing requests.
					for p := range tosend {
						delete(tosend, p)
					}
					announce = nil
				}
				if onSeacast && fromSelf {
					// v0.7's single offer at the source: no peer is offered a chunk it is pushed (part 6's
					// instrument, want 0).
					gs.seacast.ctr.SourceOfferOverlap.Add(int64(seacastSourceOverlap(announce, tosend)))
				}
				if onSeacast && fromSelf && gs.seacastOriginPlan(gs.p.idGen.ID(msg), tosend) {
					announce = nil // v0.9: the source offers at each chunk's acknowledgement (seacast_origin.go)
				}
				if onSeacast {
					gs.seacastNoteDispatch(len(tosend), len(announce))
				}
			}
		}

		out := rpcWithMessages(msg.Message)
		for _, pid := range gs.rankedPushOrder(tosend, ranked) {
			if pid == from || pid == peer.ID(msg.GetFrom()) {
				continue
			}
			if gs.iSupportSendingPartial(topic) && gs.peerRequestsPartial(pid, topic) {
				// The peer requested partial messages. We'll skip sending them full messages
				continue
			}
			gs.haveNotePushed(pid, gs.p.idGen.ID(msg))
			if !yield(pid, out) {
				return
			}
		}

		// Phase forwarding: the mesh peers not pushed get an immediate IHAVE, so they can
		// pull with an ordinary IWANT instead of waiting for the heartbeat's gossip.
		if len(announce) > 0 {
			mid := gs.p.idGen.ID(msg)
			for _, pid := range announce {
				if pid == from || pid == peer.ID(msg.GetFrom()) {
					continue
				}
				if gs.iSupportSendingPartial(topic) && gs.peerRequestsPartial(pid, topic) {
					continue
				}
				ids := gs.haveIHaveIDs(pid, []string{mid})
				if len(ids) == 0 {
					continue
				}
				ihave := rpcWithControl(nil,
					[]*pb.ControlIHave{{TopicID: &topic, MessageIDs: ids}},
					nil, nil, nil, nil)
				if !yield(pid, ihave) {
					return
				}
			}
		}
	}
}

// pushOrder is the order a message's pushes leave in: Go's map order. The publisher's batch
// scheduler yields one peer per message per pass, so this order is which peer gets each frame
// first.
func (gs *GossipSubRouter) pushOrder(set map[peer.ID]struct{}) []peer.ID {
	peers := make([]peer.ID, 0, len(set))
	for p := range set {
		peers = append(peers, p)
	}
	return peers
}

// rankedPushOrder is pushOrder with SEACAST's forward's choice first, in the order it was chosen:
// at the source, the first copy of each chunk then goes to the target ranked first (seacast-lite.md
// §5.3's targets[copy], [c2]). The rest of set (direct and floodsub peers) follows in map order.
func (gs *GossipSubRouter) rankedPushOrder(set map[peer.ID]struct{}, ranked []peer.ID) []peer.ID {
	if len(ranked) == 0 {
		return gs.pushOrder(set)
	}
	peers := make([]peer.ID, 0, len(set))
	in := make(map[peer.ID]struct{}, len(ranked))
	for _, p := range ranked {
		if _, ok := set[p]; ok {
			peers = append(peers, p)
			in[p] = struct{}{}
		}
	}
	for p := range set {
		if _, ok := in[p]; !ok {
			peers = append(peers, p)
		}
	}
	return peers
}

func (gs *GossipSubRouter) peerSupportsSendingPartial(p peer.ID, topic string) bool {
	if !gs.extensions.myExtensions.PartialMessages {
		return false
	}
	if peerStates, ok := gs.p.topics[topic]; ok && peerStates[p].supportsPartial {
		return true
	}
	// A peer may declare partial interest in a topic it is not subscribed to; see
	// PubSub.announcePartialInterest.
	state, ok := gs.p.partialInterestState(topic, p)

	return ok && state.supportsPartial
}

func (gs *GossipSubRouter) peerRequestsPartial(p peer.ID, topic string) bool {
	if !gs.extensions.myExtensions.PartialMessages {
		return false
	}
	if peerStates, ok := gs.p.topics[topic]; ok && peerStates[p].requestsPartial {
		return true
	}
	state, ok := gs.p.partialInterestState(topic, p)

	return ok && state.requestsPartial
}

func (gs *GossipSubRouter) iSupportSendingPartial(topic string) bool {
	myTopicState := gs.p.myTopics[topic]
	return myTopicState != nil && myTopicState.supportsPartialMessages
}

func (gs *GossipSubRouter) iRequestPartial(topic string) bool {
	myTopicState := gs.p.myTopics[topic]
	return myTopicState != nil && myTopicState.requestPartialMessages
}

func (gs *GossipSubRouter) Join(topic string) {
	gmap, ok := gs.mesh[topic]
	if ok {
		return
	}
	if gs.seacastJoinRefused(topic) {
		gs.logger.Warn("JOIN refused: the topic is owned by a SEACAST type and matched by the phase path", "topic", topic)
		return
	}

	gs.logger.Debug("JOIN topic", "topic", topic)
	gs.tracer.Join(topic)

	gmap, ok = gs.fanout[topic]
	if ok {
		backoff := gs.backoff[topic]
		// these peers have a score above the publish threshold, which may be negative
		// so drop the ones with a negative score
		for p := range gmap {
			_, doBackOff := backoff[p]
			if gs.score.Score(p) < 0 || doBackOff {
				delete(gmap, p)
			}
		}

		if len(gmap) < gs.params.D {
			// we need more peers; eager, as this would get fixed in the next heartbeat
			more := gs.getPeers(topic, gs.params.D-len(gmap), func(p peer.ID) bool {
				// filter our current peers, direct peers, peers we are backing off, and
				// peers with negative scores
				_, inMesh := gmap[p]
				_, direct := gs.direct[p]
				_, doBackOff := backoff[p]
				return !inMesh && !direct && !doBackOff && gs.score.Score(p) >= 0
			})
			for _, p := range more {
				gmap[p] = struct{}{}
			}
		}
		gs.mesh[topic] = gmap
		delete(gs.fanout, topic)
		delete(gs.lastpub, topic)
	} else {
		backoff := gs.backoff[topic]
		peers := gs.getPeers(topic, gs.params.D, func(p peer.ID) bool {
			// filter direct peers, peers we are backing off and peers with negative score
			_, direct := gs.direct[p]
			_, doBackOff := backoff[p]
			return !direct && !doBackOff && gs.score.Score(p) >= 0
		})
		gmap = peerListToMap(peers)
		gs.mesh[topic] = gmap
	}

	for p := range gmap {
		gs.logger.Debug("JOIN: Add mesh link to peer in topic", "peer", p, "topic", topic)
		gs.tracer.Graft(p, topic)
		gs.sendGraft(p, topic)
		gs.seacastJoinPush(p, topic, true) // our own GRAFT: in the relation at once on gossipsub's wires
	}
}

func (gs *GossipSubRouter) Leave(topic string) {
	gmap, ok := gs.mesh[topic]
	if !ok {
		return
	}

	gs.logger.Debug("LEAVE topic", "topic", topic)
	gs.tracer.Leave(topic)

	delete(gs.mesh, topic)

	for p := range gmap {
		gs.logger.Debug("LEAVE: Remove mesh link to peer in topic", "peer", p, "topic", topic)
		gs.tracer.Prune(p, topic)
		gs.sendPrune(p, topic, true)
		// Add a backoff to this peer to prevent us from eagerly
		// re-grafting this peer into our mesh if we rejoin this
		// topic before the backoff period ends.
		gs.addBackoff(p, topic, true)
	}
}

func (gs *GossipSubRouter) sendGraft(p peer.ID, topic string) {
	graft := []*pb.ControlGraft{{TopicID: &topic}}
	out := rpcWithControl(nil, nil, nil, graft, nil, nil)
	gs.sendRPC(p, out, false)
}

func (gs *GossipSubRouter) sendPrune(p peer.ID, topic string, isUnsubscribe bool) {
	prune := []*pb.ControlPrune{gs.makePrune(p, topic, gs.doPX, isUnsubscribe)}
	out := rpcWithControl(nil, nil, nil, nil, prune, nil)
	gs.sendRPC(p, out, false)
}

// sendRPC reports whether `out` was admitted to the peer's send queue.
//
// The result exists for the partial-messages extension, whose application state cannot be
// corrected after the fact. Gossipsub drops a message here on queue pressure and relies on the
// receiver learning of it through the next heartbeat's IHAVE -- a design that works because IHAVE
// is *regenerated* rather than remembered. An application that records "I told this peer X" has no
// such regeneration: it will not say X again, because it believes it already has. Returning
// admission lets such an application record only what actually went out.
//
// Only the fate of `out` is reported. Piggybacked control and gossip are unaffected: they are
// re-queued on drop by doDropRPC, which is the recovery this return value exists to substitute for.
func (gs *GossipSubRouter) sendRPC(p peer.ID, out *RPC, urgent bool) bool {
	q, ok := gs.p.peers[p]
	if !ok {
		// No queue to send to this peer. Nothing to do.
		gs.doDropRPC(out, p, "No send queue for peer. Can't send RPC")
		return false
	}
	if gs.node != nil {
		return gs.node.send(p, out, urgent)
	}
	if gs.seacast != nil {
		gs.seacastOrderSend(p, out) // the ordering checks on what enters the writer (seacast_order.go)
	}
	if gs.have != nil && gs.have.ledger != nil {
		// Every send path, IWANT answers to gossip peers included, must reach the ledger.
		gs.haveQueue(p)
	}

	// Any pending control messages?
	var controlMessage RPC
	ctl, ok := gs.control[p]
	if ok {
		gs.piggybackControl(p, &controlMessage, ctl)
		delete(gs.control, p)
	}
	ihave, ok := gs.gossip[p]
	if ok {
		gs.piggybackGossip(p, &controlMessage, ihave)
		delete(gs.gossip, p)
	}

	controlSize := proto.Size(&controlMessage.RPC)
	dropIfOversized := func(rpc *RPC) bool {
		if !rpc.exceedsSizeLimits(gs.p.maxMessageSize, gs.p.maxControlMessageSize) {
			return false
		}
		size := proto.Size(&rpc.RPC)
		controlSize := controlRPCSize(rpc)
		gs.doDropRPC(rpc, p, fmt.Sprintf("Dropping oversized RPC. Size: %d, limit: %d. Control size: %d, control limit: %d", size, gs.p.maxMessageSize, controlSize, gs.p.maxControlMessageSize))
		return true
	}
	if controlSize > 0 {
		if !controlMessage.exceedsSizeLimits(gs.p.maxMessageSize, gs.p.maxControlMessageSize) {
			gs.doSendRPC(&controlMessage, p, q, urgent)
		} else {
			for rpc := range controlMessage.split(gs.p.maxMessageSize, gs.p.maxControlMessageSize) {
				if dropIfOversized(rpc) {
					continue
				}
				gs.doSendRPC(rpc, p, q, urgent)
			}
		}
	}

	// If we're below the max message size, go ahead and send
	if !out.exceedsSizeLimits(gs.p.maxMessageSize, gs.p.maxControlMessageSize) {
		return gs.doSendRPC(out, p, q, urgent)
	}

	// Potentially split the RPC into multiple RPCs that are below the max message size.
	// Admitted only if every fragment was: a partially delivered message is not delivered.
	admitted := true
	for rpc := range out.split(gs.p.maxMessageSize, gs.p.maxControlMessageSize) {
		if dropIfOversized(rpc) {
			admitted = false
			continue
		}
		if !gs.doSendRPC(rpc, p, q, urgent) {
			admitted = false
		}
	}

	return admitted
}

func (gs *GossipSubRouter) doDropRPC(rpc *RPC, p peer.ID, reason string) {
	gs.logger.Debug("dropping message to peer", "peer", p, "reason", reason)
	gs.tracer.DropRPC(rpc, p)
	if ctl := rpc.GetControl(); ctl != nil {
		for _, iw := range ctl.GetIwant() {
			gs.noteIWantDropped(p, iw.GetMessageIDs())
		}
	}
	// push control messages that need to be retried
	ctl := rpc.GetControl()
	if ctl != nil {
		gs.pushControl(p, ctl)
	}
}

// doSendRPC reports whether the RPC was admitted to the queue. Injected class loss counts as not
// admitted, which is the honest answer: the RPC will not arrive, and an application that latches
// "sent" on it would be wrong in exactly the way the failure injection is meant to expose.
func (gs *GossipSubRouter) doSendRPC(rpc *RPC, p peer.ID, q *rpcQueue, urgent bool) bool {
	if rpc = gs.applyControlMute(rpc); rpc == nil {
		return false
	}
	if rpc = gs.applyClassLoss(rpc, p); rpc == nil {
		return false
	}
	if h := gs.p.hose; h != nil && h.cfg.FrameSlots && !urgent && len(rpc.Publish) > 1 {
		return gs.sendFrameByFrame(rpc, p, q)
	}
	// Sized once, here on the router goroutine, before the first queue sees it: the same RPC
	// goes to every peer of a publish, and the queues read the size under their own locks.
	if rpc.size == 0 {
		rpc.size = proto.Size(&rpc.RPC)
	}
	// An IWANT answer is exempt from the dispatch-time cancel and projection (havebitmap.go):
	// the asker proved it lacks the frame after any bitmap it sent. The marks go on a copy when
	// they change: the RPC may already sit in another peer's queue, whose writer reads them.
	solicited, own := gs.sendingSolicited, gs.sendingOwn && !gs.sendingSolicited
	if rpc.solicited != solicited || rpc.own != own {
		marked := shallowRPCCopy(rpc)
		marked.size = rpc.size
		marked.solicited, marked.own = solicited, own
		rpc = marked
	}
	var err error
	if urgent {
		err = q.UrgentPush(rpc, false)
	} else {
		err = q.Push(rpc, false)
	}
	if err != nil {
		if gs.v05OfferSkipped() && errIsQueueFull(err) {
			gs.oweRefused(p, q, rpc) // before doDropRPC, which strips the gossip from the control
		}
		gs.doDropRPC(rpc, p, "queue full")
		return false
	}
	gs.tracer.SendRPC(rpc, p)

	return true
}

// sendFrameByFrame queues a multi-frame RPC (a batched IWANT answer) as one RPC per frame, the
// rest of the RPC riding on the first, so every frame waits for its own slot in the hose window.
func (gs *GossipSubRouter) sendFrameByFrame(rpc *RPC, p peer.ID, q *rpcQueue) bool {
	ok := true
	for i, m := range rpc.Publish {
		sub := &RPC{from: rpc.from}
		if i == 0 {
			sub = shallowRPCCopy(rpc)
		}
		sub.Publish = []*pb.Message{m}
		ok = gs.doSendRPC(sub, p, q, false) && ok
	}
	return ok
}

func (gs *GossipSubRouter) heartbeatTimer() {
	select {
	case <-time.After(gs.params.HeartbeatInitialDelay):
	case <-gs.p.ctx.Done():
		return
	}
	select {
	case gs.p.eval <- gs.heartbeat:
	case <-gs.p.ctx.Done():
		return
	}

	ticker := time.NewTicker(gs.params.HeartbeatInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			select {
			case gs.p.eval <- gs.heartbeat:
			case <-gs.p.ctx.Done():
				return
			}
		case <-gs.p.ctx.Done():
			return
		}
	}
}

func (gs *GossipSubRouter) heartbeat() {
	var pathTopics []string // the path's topics, gossiped once over the types after the loops (seacast_gossip.go)
	start := time.Now()
	defer func() {
		if gs.params.SlowHeartbeatWarning > 0 {
			slowWarning := time.Duration(gs.params.SlowHeartbeatWarning * float64(gs.params.HeartbeatInterval))
			if dt := time.Since(start); dt > slowWarning {
				gs.logger.Warn("slow heartbeat", "took", dt)
			}
		}
	}()

	gs.heartbeatTicks++

	tograft := make(map[peer.ID][]string)
	toprune := make(map[peer.ID][]string)
	noPX := make(map[peer.ID]bool)

	// clean up expired backoffs
	gs.clearBackoff()

	// clean up iasked counters
	gs.clearIHaveCounters()

	// clean up IDONTWANT counters
	gs.clearIDontWantCounters()

	// expire outstanding-IWANT records
	gs.clearIWantAsked()

	// apply IWANT request penalties
	gs.applyIwantPenalties()

	// ensure direct peers are connected
	gs.directConnect()

	// cache scores throughout the heartbeat
	scores := make(map[peer.ID]float64)
	score := func(p peer.ID) float64 {
		s, ok := scores[p]
		if !ok {
			s = gs.score.Score(p)
			scores[p] = s
		}
		return s
	}

	// maintain the mesh for topics we have joined
	for topic, peers := range gs.mesh {
		prunePeer := func(p peer.ID) {
			gs.tracer.Prune(p, topic)
			delete(peers, p)
			gs.addBackoff(p, topic, false)
			topics := toprune[p]
			toprune[p] = append(topics, topic)
		}

		graftPeer := func(p peer.ID) {
			gs.logger.Debug("HEARTBEAT: Add mesh link to peer in topic", "peer", p, "topic", topic)
			gs.tracer.Graft(p, topic)
			peers[p] = struct{}{}
			topics := tograft[p]
			tograft[p] = append(topics, topic)
		}

		// drop all peers with negative score, without PX
		for p := range peers {
			if score(p) < 0 {
				gs.logger.Debug("HEARTBEAT: Prune peer with negative score", "peer", p, "score", score(p), "topic", topic)
				prunePeer(p)
				noPX[p] = true
			}
		}

		// do we have enough peers?
		if l := len(peers); l < gs.params.Dlo {
			backoff := gs.backoff[topic]
			ineed := gs.params.D - l
			plst := gs.getPeers(topic, ineed, func(p peer.ID) bool {
				// filter our current and direct peers, peers we are backing off, and peers with negative score
				_, inMesh := peers[p]
				_, doBackoff := backoff[p]
				_, direct := gs.direct[p]
				return !inMesh && !doBackoff && !direct && score(p) >= 0
			})

			for _, p := range plst {
				graftPeer(p)
			}
		}

		// do we have too many peers?
		if len(peers) >= gs.params.Dhi {
			plst := peerMapToList(peers)

			// sort by score (but shuffle first for the case we don't use the score)
			shufflePeers(plst)
			sort.Slice(plst, func(i, j int) bool {
				return score(plst[i]) > score(plst[j])
			})

			// We keep the first D_score peers by score and the remaining up to D randomly
			// under the constraint that we keep D_out peers in the mesh (if we have that many)
			shufflePeers(plst[gs.params.Dscore:])

			// count the outbound peers we are keeping
			outbound := 0
			for _, p := range plst[:gs.params.D] {
				if gs.outbound[p] {
					outbound++
				}
			}

			// if it's less than D_out, bubble up some outbound peers from the random selection
			if outbound < gs.params.Dout {
				rotate := func(i int) {
					// rotate the plst to the right and put the ith peer in the front
					p := plst[i]
					for j := i; j > 0; j-- {
						plst[j] = plst[j-1]
					}
					plst[0] = p
				}

				// first bubble up all outbound peers already in the selection to the front
				if outbound > 0 {
					ihave := outbound
					for i := 1; i < gs.params.D && ihave > 0; i++ {
						p := plst[i]
						if gs.outbound[p] {
							rotate(i)
							ihave--
						}
					}
				}

				// now bubble up enough outbound peers outside the selection to the front
				ineed := gs.params.Dout - outbound
				for i := gs.params.D; i < len(plst) && ineed > 0; i++ {
					p := plst[i]
					if gs.outbound[p] {
						rotate(i)
						ineed--
					}
				}
			}

			// prune the excess peers
			for _, p := range plst[gs.params.D:] {
				gs.logger.Debug("HEARTBEAT: Remove mesh link to peer in topic", "peer", p, "topic", topic)
				prunePeer(p)
			}
		}

		// do we have enough outboud peers?
		if len(peers) >= gs.params.Dlo {
			// count the outbound peers we have
			outbound := 0
			for p := range peers {
				if gs.outbound[p] {
					outbound++
				}
			}

			// if it's less than D_out, select some peers with outbound connections and graft them
			if outbound < gs.params.Dout {
				ineed := gs.params.Dout - outbound
				backoff := gs.backoff[topic]
				plst := gs.getPeers(topic, ineed, func(p peer.ID) bool {
					// filter our current and direct peers, peers we are backing off, and peers with negative score
					_, inMesh := peers[p]
					_, doBackoff := backoff[p]
					_, direct := gs.direct[p]
					return !inMesh && !doBackoff && !direct && gs.outbound[p] && score(p) >= 0
				})

				for _, p := range plst {
					graftPeer(p)
				}
			}
		}

		// should we try to improve the mesh with opportunistic grafting?
		if gs.heartbeatTicks%gs.params.OpportunisticGraftTicks == 0 && len(peers) > 1 {
			// Opportunistic grafting works as follows: we check the median score of peers in the
			// mesh; if this score is below the opportunisticGraftThreshold, we select a few peers at
			// random with score over the median.
			// The intention is to (slowly) improve an underperforming mesh by introducing good
			// scoring peers that may have been gossiping at us. This allows us to get out of sticky
			// situations where we are stuck with poor peers and also recover from churn of good peers.

			// now compute the median peer score in the mesh
			plst := peerMapToList(peers)
			sort.Slice(plst, func(i, j int) bool {
				return score(plst[i]) < score(plst[j])
			})
			medianIndex := len(peers) / 2
			medianScore := scores[plst[medianIndex]]

			// if the median score is below the threshold, select a better peer (if any) and GRAFT
			if medianScore < gs.opportunisticGraftThreshold {
				backoff := gs.backoff[topic]
				plst = gs.getPeers(topic, gs.params.OpportunisticGraftPeers, func(p peer.ID) bool {
					_, inMesh := peers[p]
					_, doBackoff := backoff[p]
					_, direct := gs.direct[p]
					return !inMesh && !doBackoff && !direct && score(p) > medianScore
				})

				for _, p := range plst {
					gs.logger.Debug("HEARTBEAT: Opportunistically graft peer on topic", "peer", p, "topic", topic)
					graftPeer(p)
				}
			}
		}

		// 2nd arg are mesh peers excluded from gossip. We already push
		// messages to them, so its redundant to gossip IHAVEs.
		if gs.seacastType(topic) != nil {
			pathTopics = append(pathTopics, topic)
			continue
		}
		gs.emitGossip(topic, peers)
	}

	// expire fanout for topics we haven't published to in a while
	now := time.Now().UnixNano()
	for topic, lastpub := range gs.lastpub {
		if lastpub+int64(gs.params.FanoutTTL) < now {
			delete(gs.fanout, topic)
			delete(gs.lastpub, topic)
		}
	}

	// maintain our fanout for topics we are publishing but we have not joined
	for topic, peers := range gs.fanout {
		// check whether our peers are still in the topic and have a score above the publish threshold
		for p := range peers {
			_, ok := gs.p.topics[topic][p]
			if !ok || score(p) < gs.publishThreshold {
				delete(peers, p)
			}
		}

		// do we need more peers?
		if len(peers) < gs.params.D {
			ineed := gs.params.D - len(peers)
			plst := gs.getPeers(topic, ineed, func(p peer.ID) bool {
				// filter our current and direct peers and peers with score above the publish threshold
				_, inFanout := peers[p]
				_, direct := gs.direct[p]
				return !inFanout && !direct && score(p) >= gs.publishThreshold
			})

			for _, p := range plst {
				peers[p] = struct{}{}
			}
		}

		// 2nd arg are fanout peers excluded from gossip. We already push
		// messages to them, so its redundant to gossip IHAVEs.
		if gs.seacastType(topic) != nil {
			pathTopics = append(pathTopics, topic)
			continue
		}
		gs.emitGossip(topic, peers)
	}
	gs.seacastEmitGossip(pathTopics) // §4.8: one job per selected peer over the types

	// send coalesced GRAFT/PRUNE messages (will piggyback gossip)
	gs.sendGraftPrune(tograft, toprune, noPX)
	gs.seacastJoinPushGrafted(tograft) // join_push at our own GRAFTs, each offer after its GRAFT

	// flush all pending gossip that wasn't piggybacked above
	gs.flush()

	// advance the message history window
	gs.mcache.Shift()
	gs.sweepPaced()

	gs.extensions.Heartbeat()
}

func (gs *GossipSubRouter) clearIHaveCounters() {
	if len(gs.peerhave) > 0 {
		// throw away the old map and make a new one
		gs.peerhave = make(map[peer.ID]int)
	}
	if len(gs.iasked) > 0 {
		// throw away the old map and make a new one
		gs.iasked = make(map[peer.ID]int)
	}
	gs.seacastHeartbeatLimits() // the path's limits start again, and what they held back is retried (§4.8)
	gs.seacastDropStaleWaits()  // the copies kept and the ties past their window (seacast-lite.md §6.4)
}

func (gs *GossipSubRouter) clearIDontWantCounters() {
	if len(gs.peerdontwant) > 0 {
		// throw away the old map and make a new one
		gs.peerdontwant = make(map[peer.ID]int)
	}

	// decrement TTLs of all the IDONTWANTs and delete it from the cache when it reaches zero
	for p, mids := range gs.unwanted {
		for mid := range mids {
			mids[mid]--
			if mids[mid] <= 0 {
				delete(mids, mid)
			}
		}
		if len(mids) == 0 {
			delete(gs.unwanted, p)
		}
	}
	gs.haveHeartbeat()
}

func (gs *GossipSubRouter) applyIwantPenalties() {
	for p, count := range gs.gossipTracer.GetBrokenPromises() {
		if _, ok := gs.peers[p]; ok {
			// Counted for a connected peer only: the tracer keeps a departed peer's promises, and
			// the entry of a peer already removed would never go.
			gs.brokenPromises.add(p, count)
		}
		gs.logger.Info("peer didn't follow up in IWANT requests; adding penalty", "peer", p, "requestCount", count)
		gs.score.AddPenalty(p, count)
	}
}

func (gs *GossipSubRouter) clearBackoff() {
	// we only clear once every 15 ticks to avoid iterating over the map(s) too much
	if gs.heartbeatTicks%15 != 0 {
		return
	}

	now := time.Now()
	for topic, backoff := range gs.backoff {
		for p, expire := range backoff {
			// add some slack time to the expiration
			// https://github.com/libp2p/specs/pull/289
			if expire.Add(2 * GossipSubHeartbeatInterval).Before(now) {
				delete(backoff, p)
			}
		}
		if len(backoff) == 0 {
			delete(gs.backoff, topic)
		}
	}
}

func (gs *GossipSubRouter) directConnect() {
	// we donly do this every some ticks to allow pending connections to complete and account
	// for restarts/downtime
	if gs.heartbeatTicks%gs.params.DirectConnectTicks != 0 {
		return
	}

	var toconnect []peer.ID
	for p := range gs.direct {
		_, connected := gs.peers[p]
		if !connected {
			toconnect = append(toconnect, p)
		}
	}

	if len(toconnect) > 0 {
		go func() {
			for _, p := range toconnect {
				gs.connect <- connectInfo{p: p}
			}
		}()
	}
}

func (gs *GossipSubRouter) sendGraftPrune(tograft, toprune map[peer.ID][]string, noPX map[peer.ID]bool) {
	for p, topics := range tograft {
		graft := make([]*pb.ControlGraft, 0, len(topics))
		for _, topic := range topics {
			// copy topic string here since
			// the reference to the string
			// topic here changes with every
			// iteration of the slice.
			copiedID := topic
			graft = append(graft, &pb.ControlGraft{TopicID: &copiedID})
		}

		var prune []*pb.ControlPrune
		pruning, ok := toprune[p]
		if ok {
			delete(toprune, p)
			prune = make([]*pb.ControlPrune, 0, len(pruning))
			for _, topic := range pruning {
				prune = append(prune, gs.makePrune(p, topic, gs.doPX && !noPX[p], false))
			}
		}

		out := rpcWithControl(nil, nil, nil, graft, prune, nil)
		gs.sendRPC(p, out, false)
	}

	for p, topics := range toprune {
		prune := make([]*pb.ControlPrune, 0, len(topics))
		for _, topic := range topics {
			prune = append(prune, gs.makePrune(p, topic, gs.doPX && !noPX[p], false))
		}

		out := rpcWithControl(nil, nil, nil, nil, prune, nil)
		gs.sendRPC(p, out, false)
	}
}

// emitGossip emits IHAVE gossip advertising items in the message cache window
// of this topic.
func (gs *GossipSubRouter) emitGossip(topic string, exclude map[peer.ID]struct{}) {
	mids := gs.mcache.GetGossipIDs(topic)

	// Send gossip to GossipFactor peers above threshold, with a minimum of D_lazy.
	// First we collect the peers above gossipThreshold that are not in the exclude set
	// and then randomly select from that set.
	// We also exclude direct peers, as there is no reason to emit gossip to them.
	peers := make([]peer.ID, 0, len(gs.p.topics[topic]))
	for p := range gs.p.topics[topic] {
		_, inExclude := exclude[p]
		_, direct := gs.direct[p]

		if inExclude {
			continue
		}
		if !direct && gs.feature(GossipSubFeatureMesh, gs.peers[p]) && gs.score.Score(p) >= gs.gossipThreshold {
			peers = append(peers, p)
		}
	}

	target := gs.params.Dlazy
	factor := int(gs.params.GossipFactor * float64(len(peers)))
	if factor > target {
		target = factor
	}

	if target > len(peers) {
		target = len(peers)
	} else {
		shufflePeers(peers)
	}
	peers = peers[:target]

	nextPartial := 0
	iSupportPartial := gs.iSupportSendingPartial(topic)
	// split peers inplace into partial and non partial.
	for i, p := range peers {
		if iSupportPartial && gs.peerRequestsPartial(p, topic) {
			peers[i], peers[nextPartial] = peers[nextPartial], peers[i]
			nextPartial++
		}
	}
	partialMessagePeers := peers[:nextPartial]
	peers = peers[nextPartial:]

	// Emit the IHAVE gossip to the selected peers.
	if len(peers) > 0 && len(mids) > 0 {
		// shuffle to emit in random order
		shuffleStrings(mids)

		// truncation is done after shuffling per peer below
		if len(mids) > gs.params.MaxIHaveLength {
			gs.logger.Debug("too many messages for gossip; will truncate IHAVE list", "messageCount", len(mids))
		}

		for _, p := range peers {
			peerMids := mids
			if len(mids) > gs.params.MaxIHaveLength {
				// we do this per peer so that we emit a different set for each peer.
				// we have enough redundancy in the system that this will significantly increase the message
				// coverage when we do truncate.
				peerMids = make([]string, gs.params.MaxIHaveLength)
				shuffleStrings(mids)
				copy(peerMids, mids)
			}
			gs.gossipTo(p, topic, peerMids)
		}
	}

	if len(partialMessagePeers) > 0 {
		gs.extensions.partialMessagesExtension.EmitGossip(topic, partialMessagePeers)
	}
}

func (gs *GossipSubRouter) flush() {
	// send gossip first, which will also piggyback pending control
	for p, ihave := range gs.gossip {
		delete(gs.gossip, p)
		out := rpcWithControl(nil, ihave, nil, nil, nil, nil)
		gs.sendRPC(p, out, false)
	}

	// send the remaining control messages that wasn't merged with gossip
	for p, ctl := range gs.control {
		delete(gs.control, p)
		out := rpcWithControl(nil, nil, nil, ctl.Graft, ctl.Prune, nil)
		gs.sendRPC(p, out, false)
	}
}

func (gs *GossipSubRouter) enqueueGossip(p peer.ID, ihave *pb.ControlIHave) {
	gossip := gs.gossip[p]
	if gs.have != nil && gs.have.ihaveOn {
		dedupeHaveIHave(gossip, ihave)
	}
	gossip = append(gossip, ihave)
	gs.gossip[p] = gossip
}

func (gs *GossipSubRouter) piggybackGossip(p peer.ID, out *RPC, ihave []*pb.ControlIHave) {
	ctl := out.GetControl()
	if ctl == nil {
		ctl = &pb.ControlMessage{}
		out.Control = ctl
	}

	ctl.Ihave = ihave
}

func (gs *GossipSubRouter) pushControl(p peer.ID, ctl *pb.ControlMessage) {
	// remove IHAVE/IWANT/IDONTWANT from control message, gossip is not retried
	ctl.Ihave = nil
	ctl.Iwant = nil
	ctl.Idontwant = nil
	if ctl.Graft != nil || ctl.Prune != nil {
		gs.control[p] = ctl
	}
}

func (gs *GossipSubRouter) piggybackControl(p peer.ID, out *RPC, ctl *pb.ControlMessage) {
	// check control message for staleness first
	var tograft []*pb.ControlGraft
	var toprune []*pb.ControlPrune

	for _, graft := range ctl.GetGraft() {
		topic := graft.GetTopicID()
		peers, ok := gs.mesh[topic]
		if !ok {
			continue
		}
		_, ok = peers[p]
		if ok {
			tograft = append(tograft, graft)
		}
	}

	for _, prune := range ctl.GetPrune() {
		topic := prune.GetTopicID()
		peers, ok := gs.mesh[topic]
		if !ok {
			toprune = append(toprune, prune)
			continue
		}
		_, ok = peers[p]
		if !ok {
			toprune = append(toprune, prune)
		}
	}

	if len(tograft) == 0 && len(toprune) == 0 {
		return
	}

	xctl := out.Control
	if xctl == nil {
		xctl = &pb.ControlMessage{}
		out.Control = xctl
	}

	if len(tograft) > 0 {
		xctl.Graft = append(xctl.Graft, tograft...)
	}
	if len(toprune) > 0 {
		xctl.Prune = append(xctl.Prune, toprune...)
	}
}

func (gs *GossipSubRouter) makePrune(p peer.ID, topic string, doPX bool, isUnsubscribe bool) *pb.ControlPrune {
	if !gs.feature(GossipSubFeaturePX, gs.peers[p]) {
		// GossipSub v1.0 -- no peer exchange, the peer won't be able to parse it anyway
		return &pb.ControlPrune{TopicID: &topic}
	}

	backoff := uint64(gs.params.PruneBackoff / time.Second)
	if isUnsubscribe {
		backoff = uint64(gs.params.UnsubscribeBackoff / time.Second)
	}

	var px []*pb.PeerInfo
	if doPX {
		// select peers for Peer eXchange
		peers := gs.getPeers(topic, gs.params.PrunePeers, func(xp peer.ID) bool {
			return p != xp && gs.score.Score(xp) >= 0
		})

		cab, cabOK := peerstore.GetCertifiedAddrBook(gs.cab)
		px = make([]*pb.PeerInfo, 0, len(peers))
		for _, p := range peers {
			var record *record.Envelope
			if cabOK {
				record = cab.GetPeerRecord(p)
			}
			px = gs.reducePXRecords(px, gs.logger, p, gs.p.host.Peerstore().Addrs(p), record)
		}
	}

	return &pb.ControlPrune{TopicID: &topic, Peers: px, Backoff: &backoff}
}

// getFanoutPeersForPublishing returns fanout peers for a topic, initializing them if needed,
// and updates lastpub to keep the fanout alive.
func (gs *GossipSubRouter) getFanoutPeersForPublishing(topic string) map[peer.ID]struct{} {
	peers := gs.fanout[topic]
	if len(peers) == 0 {
		peerSlice := gs.getPeers(topic, gs.params.D, func(p peer.ID) bool {
			_, direct := gs.direct[p]
			return !direct && gs.score.Score(p) >= gs.publishThreshold
		})
		if len(peerSlice) > 0 {
			peers = peerListToMap(peerSlice)
			gs.fanout[topic] = peers
		}
	}
	gs.lastpub[topic] = time.Now().UnixNano()
	return peers
}

func (gs *GossipSubRouter) getPeers(topic string, count int, filter func(peer.ID) bool) []peer.ID {
	tmap, ok := gs.p.topics[topic]
	if !ok {
		return nil
	}

	peers := make([]peer.ID, 0, len(tmap))
	for p := range tmap {
		if gs.feature(GossipSubFeatureMesh, gs.peers[p]) && filter(p) && gs.p.peerFilter(p, topic) {
			peers = append(peers, p)
		}
	}

	shufflePeers(peers)

	if count > 0 && len(peers) > count {
		peers = peers[:count]
	}

	return peers
}

// WithDefaultTagTracer returns the tag tracer of the GossipSubRouter as a PubSub option.
// This is useful for cases where the GossipSubRouter is instantiated externally, and is
// injected into the GossipSub constructor as a dependency. This allows the tag tracer to be
// also injected into the GossipSub constructor as a PubSub option dependency.
func (gs *GossipSubRouter) WithDefaultTagTracer() Option {
	return WithRawTracer(gs.tagTracer)
}

// SendControl dispatches the given set of control messages to the given peer.
// The control messages are sent as a single RPC, with the given (optional) messages.
// Args:
//
//	p: the peer to send the control messages to.
//	ctl: the control messages to send.
//	msgs: the messages to send in the same RPC (optional).
//	The control messages are piggybacked on the messages.
//
// Returns:
//
//	nothing.
func (gs *GossipSubRouter) SendControl(p peer.ID, ctl *pb.ControlMessage, msgs ...*pb.Message) {
	out := rpcWithControl(msgs, ctl.Ihave, ctl.Iwant, ctl.Graft, ctl.Prune, ctl.Idontwant)
	gs.sendRPC(p, out, false)
}

func peerListToMap(peers []peer.ID) map[peer.ID]struct{} {
	pmap := make(map[peer.ID]struct{})
	for _, p := range peers {
		pmap[p] = struct{}{}
	}
	return pmap
}

func peerMapToList(peers map[peer.ID]struct{}) []peer.ID {
	plst := make([]peer.ID, 0, len(peers))
	for p := range peers {
		plst = append(plst, p)
	}
	return plst
}

func shufflePeers(peers []peer.ID) {
	for i := range peers {
		j := rand.Intn(i + 1)
		peers[i], peers[j] = peers[j], peers[i]
	}
}

func shufflePeerInfo(peers []*pb.PeerInfo) {
	for i := range peers {
		j := rand.Intn(i + 1)
		peers[i], peers[j] = peers[j], peers[i]
	}
}

func shuffleStrings(lst []string) {
	for i := range lst {
		j := rand.Intn(i + 1)
		lst[i], lst[j] = lst[j], lst[i]
	}
}

func computeChecksum(mid string) checksum {
	var cs checksum
	if len(mid) > 32 || len(mid) == 0 {
		cs.payload = sha256.Sum256([]byte(mid))
	} else {
		cs.length = uint8(copy(cs.payload[:], mid))
	}
	return cs
}
