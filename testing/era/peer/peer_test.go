package peer

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"testing"
	"time"

	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	pb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"github.com/golang/snappy"
	"github.com/libp2p/go-libp2p"
	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/core/network"
	libp2ppeer "github.com/libp2p/go-libp2p/core/peer"
	"github.com/libp2p/go-libp2p/core/protocol"
	ma "github.com/multiformats/go-multiaddr"
)

func writePayload(w io.Writer, ssz []byte) error {
	if _, err := w.Write(binary.AppendUvarint(nil, uint64(len(ssz)))); err != nil {
		return err
	}
	sw := snappy.NewBufferedWriter(w)
	if _, err := sw.Write(ssz); err != nil {
		return err
	}
	return sw.Close()
}

func readChunk(r *bufio.Reader, contextLen int) (byte, []byte, []byte, error) {
	code, err := r.ReadByte()
	if err != nil {
		return 0, nil, nil, err
	}
	var ctx []byte
	if code == codeSuccess && contextLen > 0 {
		ctx = make([]byte, contextLen)
		if _, err := io.ReadFull(r, ctx); err != nil {
			return 0, nil, nil, err
		}
	}
	n, err := binary.ReadUvarint(r)
	if err != nil {
		return 0, nil, nil, err
	}
	b := make([]byte, n)
	if _, err := io.ReadFull(snappy.NewReader(r), b); err != nil {
		return 0, nil, nil, err
	}
	return code, ctx, b, nil
}

type chunk struct {
	code    byte
	context []byte
	body    []byte
}

func startPeer(t *testing.T, cfg Config) (*Peer, host.Host) {
	if cfg.Finalized == nil {
		cfg.Finalized = &pb.Checkpoint{Epoch: 3, Root: make([]byte, 32)}
	}
	if cfg.Block == nil {
		cfg.Block = func(primitives.Slot) ([]byte, error) { return nil, nil }
	}
	if cfg.StatusTimeout == 0 {
		cfg.StatusTimeout = time.Minute
	}
	p, err := Start(cfg)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, p.Close()) })
	c, err := libp2p.New(libp2p.ListenAddrStrings("/ip4/127.0.0.1/tcp/0"))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, c.Close()) })
	addr, err := ma.NewMultiaddr(p.Addr())
	require.NoError(t, err)
	info, err := libp2ppeer.AddrInfoFromP2pAddr(addr)
	require.NoError(t, err)
	require.NoError(t, c.Connect(context.Background(), *info))
	return p, c
}

func request(t *testing.T, p *Peer, c host.Host, proto string, req []byte, contextLen int) []chunk {
	s, err := c.NewStream(context.Background(), p.host.ID(), protocol.ID(proto))
	require.NoError(t, err)
	defer func() { _ = s.Close() }()
	if req != nil {
		require.NoError(t, writePayload(s, req))
	}
	require.NoError(t, s.CloseWrite())
	r := bufio.NewReader(s)
	var out []chunk
	for {
		code, ctx, body, err := readChunk(r, contextLen)
		if errors.Is(err, io.EOF) {
			return out
		}
		require.NoError(t, err)
		out = append(out, chunk{code: code, context: ctx, body: body})
	}
}

func rangeRequest(t *testing.T, start primitives.Slot, count, step uint64) []byte {
	b, err := (&pb.BeaconBlocksByRangeRequest{StartSlot: start, Count: count, Step: step}).MarshalSSZ()
	require.NoError(t, err)
	return b
}

func TestBlocksByRange(t *testing.T) {
	cfg := params.BeaconConfig()
	forkSlot, err := slots.EpochStart(cfg.AltairForkEpoch)
	require.NoError(t, err)
	served := map[primitives.Slot][]byte{
		forkSlot - 3: []byte("a"),
		forkSlot - 1: []byte("b"),
		forkSlot:     []byte("c"),
		forkSlot + 2: make([]byte, 200_000),
	}
	p, c := startPeer(t, Config{Block: func(s primitives.Slot) ([]byte, error) { return served[s], nil }})

	got := request(t, p, c, RangeProtocol, rangeRequest(t, forkSlot-4, 7, 1), 4)
	require.Equal(t, 4, len(got))
	want := []primitives.Slot{forkSlot - 3, forkSlot - 1, forkSlot, forkSlot + 2}
	for i, s := range want {
		require.Equal(t, byte(codeSuccess), got[i].code)
		require.DeepEqual(t, served[s], got[i].body)
		digest := params.ForkDigest(slots.ToEpoch(s))
		require.DeepEqual(t, digest[:], got[i].context, "slot %d", s)
	}
	pre, post := params.ForkDigest(cfg.AltairForkEpoch-1), params.ForkDigest(cfg.AltairForkEpoch)
	require.DeepEqual(t, pre[:], got[1].context)
	require.DeepEqual(t, post[:], got[2].context)

	got = request(t, p, c, RangeProtocol, rangeRequest(t, forkSlot-3, 1, 1), 4)
	require.Equal(t, 1, len(got))
	require.NoError(t, p.Err())
	require.Equal(t, uint64(2), p.Stats().RangeRequests)
	require.Equal(t, uint64(5), p.Stats().Blocks)
}

func TestBlocksByRangeInvalid(t *testing.T) {
	limit := params.BeaconConfig().MaxRequestBlocksDeneb
	tests := []struct {
		name         string
		count, step  uint64
		wantRejected bool
	}{
		{"limit", limit, 1, false},
		{"above limit", limit + 1, 1, true},
		{"zero count", 0, 1, true},
		{"step 2", 4, 2, true},
		{"step 0", 4, 0, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, c := startPeer(t, Config{Block: func(primitives.Slot) ([]byte, error) { return []byte("x"), nil }})
			got := request(t, p, c, RangeProtocol, rangeRequest(t, 10, tt.count, tt.step), 4)
			if !tt.wantRejected {
				require.Equal(t, int(tt.count), len(got))
				require.NoError(t, p.Err())
				return
			}
			require.Equal(t, 1, len(got))
			require.Equal(t, byte(codeInvalidRequest), got[0].code)
			require.ErrorContains(t, "invalid request", p.Err())
		})
	}
}

func TestBlocksByRangeBlockError(t *testing.T) {
	p, c := startPeer(t, Config{Block: func(s primitives.Slot) ([]byte, error) {
		if s == 11 {
			return nil, errors.New("disk")
		}
		return []byte("x"), nil
	}})
	got := request(t, p, c, RangeProtocol, rangeRequest(t, 10, 3, 1), 4)
	require.Equal(t, 2, len(got))
	require.Equal(t, byte(codeServerError), got[1].code)
	require.ErrorContains(t, "block at slot 11: disk", p.Err())
}

func TestStatus(t *testing.T) {
	root := [32]byte{7}
	fin := &pb.Checkpoint{Epoch: 5, Root: make([]byte, 32)}
	fin.Root[0] = 9
	p, c := startPeer(t, Config{HeadSlot: 200, HeadRoot: root, Finalized: fin})
	in, err := (&pb.StatusV2{ForkDigest: []byte{1, 2, 3, 4}, FinalizedRoot: make([]byte, 32), HeadRoot: make([]byte, 32)}).MarshalSSZ()
	require.NoError(t, err)
	got := request(t, p, c, StatusProtocol, in, 0)
	require.Equal(t, 1, len(got))
	out := &pb.StatusV2{}
	require.NoError(t, out.UnmarshalSSZ(got[0].body))
	require.DeepEqual(t, []byte{1, 2, 3, 4}, out.ForkDigest)
	require.Equal(t, primitives.Slot(200), out.HeadSlot)
	require.DeepEqual(t, root[:], out.HeadRoot)
	require.Equal(t, primitives.Epoch(5), out.FinalizedEpoch)
	require.DeepEqual(t, fin.Root, out.FinalizedRoot)
	require.Equal(t, uint64(1), p.Stats().Statuses)
}

func TestPingAndMetaData(t *testing.T) {
	p, c := startPeer(t, Config{})
	seq := primitives.SSZUint64(4)
	in, err := seq.MarshalSSZ()
	require.NoError(t, err)
	got := request(t, p, c, PingProtocol, in, 0)
	require.Equal(t, 1, len(got))
	require.DeepEqual(t, []byte{1, 0, 0, 0, 0, 0, 0, 0}, got[0].body)

	got = request(t, p, c, MetaDataProtocol, nil, 0)
	require.Equal(t, 1, len(got))
	md := &pb.MetaDataV2{}
	require.NoError(t, md.UnmarshalSSZ(got[0].body))
	require.Equal(t, params.BeaconConfig().CustodyRequirement, md.CustodyGroupCount)
}

func TestConnectionWithoutStatusIsClosed(t *testing.T) {
	for _, sendStatus := range []bool{false, true} {
		t.Run(fmt.Sprintf("status=%v", sendStatus), func(t *testing.T) {
			p, c := startPeer(t, Config{StatusTimeout: 300 * time.Millisecond})
			if sendStatus {
				in, err := (&pb.StatusV2{ForkDigest: make([]byte, 4), FinalizedRoot: make([]byte, 32), HeadRoot: make([]byte, 32)}).MarshalSSZ()
				require.NoError(t, err)
				request(t, p, c, StatusProtocol, in, 0)
			}
			time.Sleep(time.Second)
			want := network.Connected
			if !sendStatus {
				want = network.NotConnected
			}
			require.Equal(t, want, c.Network().Connectedness(p.host.ID()))
		})
	}
}
