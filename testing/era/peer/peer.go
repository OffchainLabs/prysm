// Package peer serves blocks to one beacon node over libp2p req/resp, with no gossip and no discovery.
package peer

import (
	"crypto/rand"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/OffchainLabs/go-bitfield"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	pb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"github.com/libp2p/go-libp2p"
	"github.com/libp2p/go-libp2p/core/crypto"
	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/core/network"
	"github.com/libp2p/go-libp2p/core/protocol"
)

const (
	protocolPrefix = "/eth2/beacon_chain/req/"
	protocolSuffix = "/ssz_snappy"

	StatusProtocol   = protocolPrefix + "status/2" + protocolSuffix
	PingProtocol     = protocolPrefix + "ping/1" + protocolSuffix
	MetaDataProtocol = protocolPrefix + "metadata/3" + protocolSuffix
	GoodbyeProtocol  = protocolPrefix + "goodbye/1" + protocolSuffix
	RangeProtocol    = protocolPrefix + "beacon_blocks_by_range/2" + protocolSuffix

	streamTimeout = 30 * time.Second
	maxRequestLen = 1024
)

type Config struct {
	// Block returns nil for a slot that the peer does not serve. The peer calls it from one goroutine at a time.
	Block         func(primitives.Slot) ([]byte, error)
	HeadSlot      primitives.Slot
	HeadRoot      [32]byte
	Finalized     *pb.Checkpoint
	StatusTimeout time.Duration
	Logf          func(format string, args ...any)
}

type Stats struct {
	RangeRequests uint64
	Blocks        uint64
	Statuses      uint64
}

type Peer struct {
	cfg  Config
	host host.Host

	blockMu sync.Mutex

	statusSeen sync.Map

	rangeRequests atomic.Uint64
	blocks        atomic.Uint64
	statuses      atomic.Uint64

	errMu sync.Mutex
	err   error
}

func Start(cfg Config) (*Peer, error) {
	if cfg.Block == nil || cfg.Finalized == nil {
		return nil, errors.New("peer config needs Block and Finalized")
	}
	if cfg.Logf == nil {
		cfg.Logf = func(string, ...any) {}
	}
	key, _, err := crypto.GenerateSecp256k1Key(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("generate key: %w", err)
	}
	h, err := libp2p.New(
		libp2p.Identity(key),
		libp2p.ListenAddrStrings("/ip4/127.0.0.1/tcp/0"),
		libp2p.Ping(false),
	)
	if err != nil {
		return nil, fmt.Errorf("new libp2p host: %w", err)
	}
	p := &Peer{cfg: cfg, host: h}
	h.Network().Notify(&network.NotifyBundle{ConnectedF: p.connected})
	p.handle(StatusProtocol, p.status)
	p.handle(PingProtocol, p.ping)
	p.handle(MetaDataProtocol, p.metaData)
	p.handle(GoodbyeProtocol, p.goodbye)
	p.handle(RangeProtocol, p.blocksByRange)
	return p, nil
}

func (p *Peer) Addr() string {
	return fmt.Sprintf("%s/p2p/%s", p.host.Addrs()[0], p.host.ID())
}

func (p *Peer) Close() error {
	return p.host.Close()
}

func (p *Peer) Stats() Stats {
	return Stats{RangeRequests: p.rangeRequests.Load(), Blocks: p.blocks.Load(), Statuses: p.statuses.Load()}
}

// Err ignores failed stream reads and writes, because the node can cancel a request.
func (p *Peer) Err() error {
	p.errMu.Lock()
	defer p.errMu.Unlock()
	return p.err
}

func (p *Peer) fail(err error) {
	p.errMu.Lock()
	defer p.errMu.Unlock()
	if p.err == nil {
		p.err = err
	}
}

// The node can dial its --peer before it registers its handshake handler, and then never sends Status on that connection.
func (p *Peer) connected(_ network.Network, c network.Conn) {
	id := c.ID()
	p.cfg.Logf("Peer: connection %s from %s", id, c.RemotePeer())
	time.AfterFunc(p.cfg.StatusTimeout, func() {
		if _, ok := p.statusSeen.Load(id); ok || c.IsClosed() {
			return
		}
		p.cfg.Logf("Peer: no Status on connection %s after %s, closing it", id, p.cfg.StatusTimeout)
		_ = c.Close()
	})
}

func (p *Peer) handle(id protocol.ID, fn func(network.Stream) error) {
	p.host.SetStreamHandler(id, func(s network.Stream) {
		defer func() { _ = s.Close() }()
		_ = s.SetDeadline(time.Now().Add(streamTimeout))
		if err := fn(s); err != nil {
			p.cfg.Logf("Peer: %s: %v", id, err)
			_ = s.Reset()
		}
	})
}

func (p *Peer) status(s network.Stream) error {
	b, err := readPayload(s, maxRequestLen)
	if err != nil {
		return err
	}
	in := &pb.StatusV2{}
	if err := in.UnmarshalSSZ(b); err != nil {
		p.fail(fmt.Errorf("decode status: %w", err))
		return err
	}
	p.statusSeen.Store(s.Conn().ID(), true)
	p.statuses.Add(1)
	out := &pb.StatusV2{
		// The node runs at the wall-clock fork. The peer serves history, so it uses the digest of the node.
		ForkDigest:     in.ForkDigest,
		FinalizedRoot:  p.cfg.Finalized.Root,
		FinalizedEpoch: p.cfg.Finalized.Epoch,
		HeadRoot:       p.cfg.HeadRoot[:],
		HeadSlot:       p.cfg.HeadSlot,
	}
	return writeSSZ(s, out)
}

func (p *Peer) ping(s network.Stream) error {
	if _, err := readPayload(s, 8); err != nil {
		return err
	}
	seq := primitives.SSZUint64(1)
	return writeSSZ(s, &seq)
}

func (p *Peer) metaData(s network.Stream) error {
	return writeSSZ(s, &pb.MetaDataV2{
		SeqNumber:         1,
		Attnets:           bitfield.NewBitvector64(),
		Syncnets:          bitfield.Bitvector4{0},
		CustodyGroupCount: params.BeaconConfig().CustodyRequirement,
	})
}

func (p *Peer) goodbye(s network.Stream) error {
	_, err := readPayload(s, 8)
	return err
}

func (p *Peer) blocksByRange(s network.Stream) error {
	b, err := readPayload(s, maxRequestLen)
	if err != nil {
		return err
	}
	req := &pb.BeaconBlocksByRangeRequest{}
	if err := req.UnmarshalSSZ(b); err != nil {
		p.fail(fmt.Errorf("decode blocks by range request: %w", err))
		return err
	}
	p.rangeRequests.Add(1)
	if limit := params.BeaconConfig().MaxRequestBlocksDeneb; req.Count == 0 || req.Count > limit || req.Step != 1 {
		err := fmt.Errorf("invalid request start=%d count=%d step=%d, count must be in [1, %d] and step 1", req.StartSlot, req.Count, req.Step, limit)
		p.fail(err)
		return writeChunk(s, codeInvalidRequest, nil, []byte(err.Error()))
	}
	for i := uint64(0); i < req.Count; i++ {
		slot := req.StartSlot + primitives.Slot(i)
		blk, err := p.block(slot)
		if err != nil {
			p.fail(fmt.Errorf("block at slot %d: %w", slot, err))
			return writeChunk(s, codeServerError, nil, []byte("block not readable"))
		}
		if blk == nil {
			continue
		}
		digest := params.ForkDigest(slots.ToEpoch(slot))
		if err := writeChunk(s, codeSuccess, digest[:], blk); err != nil {
			return err
		}
		p.blocks.Add(1)
	}
	return nil
}

func (p *Peer) block(slot primitives.Slot) ([]byte, error) {
	p.blockMu.Lock()
	defer p.blockMu.Unlock()
	return p.cfg.Block(slot)
}

type sszMarshaler interface {
	MarshalSSZ() ([]byte, error)
}

func writeSSZ(s network.Stream, msg sszMarshaler) error {
	b, err := msg.MarshalSSZ()
	if err != nil {
		return fmt.Errorf("encode response: %w", err)
	}
	return writeChunk(s, codeSuccess, nil, b)
}
