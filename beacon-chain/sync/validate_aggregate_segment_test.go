package sync

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/OffchainLabs/go-bitfield"
	mock "github.com/OffchainLabs/prysm/v7/beacon-chain/blockchain/testing"
	dbtest "github.com/OffchainLabs/prysm/v7/beacon-chain/db/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/operations/attestations/pqpool"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/p2p"
	p2ptest "github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/startup"
	mockSync "github.com/OffchainLabs/prysm/v7/beacon-chain/sync/initial-sync/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/verification/segmentauth"
	"github.com/OffchainLabs/prysm/v7/config/features"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/container/segments"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/golang/snappy"
	pubsub "github.com/libp2p/go-libp2p-pubsub"
	pb "github.com/libp2p/go-libp2p-pubsub/pb"
	"github.com/libp2p/go-libp2p/core/peer"
	"github.com/sirupsen/logrus"
	logTest "github.com/sirupsen/logrus/hooks/test"
)

// The aggregate segment topic's receive path: each chunk travels as pq-silver f06eaec1c2 sends
// it, snappy(u16 LE len || attachment || frame) with the claim as the attachment where the sender
// sends it, and its frame in the attached layout. Level 1 checks the frame; the group is admitted on
// first sight, 64 a slot; its record is opened with its claim on the node's path; the group is
// reassembled and the aggregate goes through the aggregate topic's checks, whatever the rule does
// with the group.

// aggregateSegmentVectors is the part of the aggregate vectors (beacon-chain/p2p/internal/segmentgossip/
// testdata, written from pq-silver f06eaec1c2 and seacast-rs 8bfb7ce645 by a vector printer) that
// the receive path needs: the input, its claim, the body Rust compressed and the group made of it.
type aggregateSegmentVectors struct {
	Preset string `json:"preset"`
	Input  struct {
		Slot            uint64 `json:"slot"`
		AggregatorIndex uint64 `json:"aggregator_index"`
		Committee       uint64 `json:"committee"`
		AggregationBits string `json:"aggregation_bits"`
		ProofBytes      int    `json:"proof_bytes"`
		SlotsPerEpoch   uint64 `json:"slots_per_epoch"`
	} `json:"input"`
	InputSSZLen    int      `json:"input_ssz_len"`
	InputSSZSha256 string   `json:"input_ssz_sha256"`
	Claim          string   `json:"claim"`
	CompressedBody string   `json:"compressed_body"`
	N              int      `json:"n"`
	K              int      `json:"k"`
	SegmentSize    int      `json:"segment_size"`
	GroupKey       string   `json:"group_key"`
	FrameSha256    []string `json:"frame_sha256"`
}

func loadAggregateSegmentVectors(t *testing.T) *aggregateSegmentVectors {
	t.Helper()
	preset := "mainnet"
	if len(ethpb.NewCommitteeBitsPQ()) == 1 {
		preset = "minimal"
	}
	raw, err := os.ReadFile(filepath.Join("..", "p2p", "internal", "segmentgossip", "testdata", "aggregate_vectors_"+preset+".json"))
	require.NoError(t, err)
	v := &aggregateSegmentVectors{}
	require.NoError(t, json.Unmarshal(raw, v))
	require.Equal(t, preset, v.Preset)
	return v
}

func unhexT(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	require.NoError(t, err)
	return b
}

// aggregateSegmentConfig has every fork from genesis, the PQ fork's included, so that the node's
// digest is the PQ fork's and a group decodes as a PQ aggregate.
func aggregateSegmentConfig(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.AltairForkEpoch, cfg.BellatrixForkEpoch, cfg.CapellaForkEpoch = 0, 0, 0
	cfg.DenebForkEpoch, cfg.ElectraForkEpoch, cfg.FuluForkEpoch, cfg.GloasForkEpoch = 0, 0, 0, 0
	cfg.PQForkEpoch = 0
	params.OverrideBeaconConfig(cfg)
	params.BeaconConfig().InitializeForkSchedule()
}

// aggregateSegmentService is a Service with the aggregates' segments on, as the node sets them up
// (initAggregateSegmentReassembly), a little into slot of its clock, whose chain has no block: an
// aggregate it rebuilds waits for its block. Its p2p is the test service, whose aggregate type runs
// Silver's rule.
func aggregateSegmentService(t *testing.T, slot primitives.Slot, flags *features.Flags) (*Service, *p2ptest.TestP2P) {
	t.Helper()
	aggregateSegmentConfig(t)
	reset := features.InitWithReset(flags)
	t.Cleanup(reset)
	p := p2ptest.NewTestP2P(t)
	genesis := time.Now().Add(-time.Duration(slot)*params.BeaconConfig().SlotDuration() - time.Second)
	clock := startup.NewClock(genesis, [32]byte{})
	s := &Service{
		ctx: context.Background(),
		cfg: &config{
			p2p:                 p,
			beaconDB:            dbtest.SetupDB(t),
			chain:               &mock.ChainService{},
			initialSync:         &mockSync.Sync{},
			clock:               clock,
			attestationNotifier: &mock.SimpleNotifier{Feed: mock.NewEventFeedWrapper()},
			pqAttPool:           pqpool.New(),
		},
		blkRootToPendingAtts: make(map[[32]byte][]any),
	}
	s.initCaches()
	require.NoError(t, s.initAggregateSegmentReassembly())
	require.NotNil(t, s.aggregateReassembler)
	require.Equal(t, slot, clock.CurrentSlot())
	return s, p
}

// aggregateFlags are the flags of a node with the aggregates' segments on, and no whole copies.
func aggregateFlags() *features.Flags {
	return &features.Flags{EnableSegmentedPayloadGossip: true, EnableSegmentedAggregateGossip: true, SeacastUplinkMbps: 50}
}

// vectorAggregate is the vectors' input aggregate (the printer's) with its aggregator index and
// aggregation bits given: AttestationData at the vectors' slot (index 0, beacon_block_root 0xa0^i,
// source epoch target-1 and root 0x50+i, target the slot's epoch and root 0x70+i), committee bit
// set, a proof of i*31 % 251 and a signature of i % 256.
func vectorAggregate(v *aggregateSegmentVectors, aggregator uint64, bits bitfield.Bitlist) *ethpb.SignedAggregateAttestationAndProofPQ {
	seq := func(n int, f func(i int) byte) []byte {
		b := make([]byte, n)
		for i := range b {
			b[i] = f(i)
		}
		return b
	}
	target := primitives.Epoch(v.Input.Slot / v.Input.SlotsPerEpoch)
	source := target
	if source > 0 {
		source--
	}
	committee := ethpb.NewCommitteeBitsPQ()
	committee.SetBitAt(v.Input.Committee, true)
	return &ethpb.SignedAggregateAttestationAndProofPQ{
		Message: &ethpb.AggregateAttestationAndProofPQ{
			AggregatorIndex: primitives.ValidatorIndex(aggregator),
			Aggregate: &ethpb.AttestationPQ{
				AggregationBits: bits,
				Data: &ethpb.AttestationData{
					Slot:            primitives.Slot(v.Input.Slot),
					BeaconBlockRoot: seq(32, func(i int) byte { return 0xa0 ^ byte(i) }),
					Source:          &ethpb.Checkpoint{Epoch: source, Root: seq(32, func(i int) byte { return 0x50 + byte(i) })},
					Target:          &ethpb.Checkpoint{Epoch: target, Root: seq(32, func(i int) byte { return 0x70 + byte(i) })},
				},
				CommitteeBits: committee,
			},
			Proof: seq(v.Input.ProofBytes, func(i int) byte { return byte(i * 31 % 251) }),
		},
		Signature: seq(2404, func(i int) byte { return byte(i % 256) }),
	}
}

// aggregateGroup is a group as a peer sends it: its segments in the attached layout and the claim.
type aggregateGroup struct {
	key   [32]byte
	segs  []*segments.SegmentMessage
	claim []byte
	k     int
}

// v2Group is V2's group, cut from the body Rust compressed (seacast-rs's build_group), every frame
// checked against V2's sha256; with V1's claim.
func v2Group(t *testing.T, v *aggregateSegmentVectors) *aggregateGroup {
	t.Helper()
	h, err := segments.HasherByID(segments.HashSHA256)
	require.NoError(t, err)
	segs, err := segments.Build(unhexT(t, v.CompressedBody), segments.Layout{
		SegmentSize: v.SegmentSize, Hasher: h, Encoding: segments.EncodingSnappy, Parity: v.K,
	})
	require.NoError(t, err)
	require.NoError(t, segments.WithAttachedKey(segs, h))
	require.Equal(t, v.N, len(segs))
	for i, m := range segs {
		frame, err := m.MarshalAttached()
		require.NoError(t, err)
		sum := sha256.Sum256(frame)
		require.Equal(t, v.FrameSha256[i], hex.EncodeToString(sum[:]), "frame %d is not V2's", i)
	}
	require.Equal(t, v.GroupKey, hex.EncodeToString(segs[0].Group))
	return &aggregateGroup{key: bytesutil.ToBytes32(segs[0].Group), segs: segs, claim: unhexT(t, v.Claim), k: v.K}
}

// groupOf is the group of an aggregate as our publisher cuts it (segmentauth.SegmentMessagesForAggregate,
// which the frame's tests check against V2), with claim.
func groupOf(t *testing.T, signed *ethpb.SignedAggregateAttestationAndProofPQ, claim []byte) *aggregateGroup {
	t.Helper()
	segs, err := segmentauth.SegmentMessagesForAggregate(signed, segmentauth.DefaultParams())
	require.NoError(t, err)
	return &aggregateGroup{key: bytesutil.ToBytes32(segs[0].Group), segs: segs, claim: claim, k: int(segs[0].Descriptor.Required())}
}

// claimOf is the claim of an aggregate whose votes differ from the vectors' input in the aggregation
// bits alone: V1's claim with its bits replaced, as pq-silver's claim_of copies them (the claim is
// the version, the aggregator index, the attestation data, the committee bits, the aggregation bits
// zero-padded to 257 bytes, and the signature).
func claimOf(t *testing.T, v *aggregateSegmentVectors, aggregator uint64, bits []byte) []byte {
	t.Helper()
	claim := unhexT(t, v.Claim)
	binary.LittleEndian.PutUint64(claim[1:9], aggregator)
	at := len(claim) - 2404 - 257
	copy(claim[at:at+257], make([]byte, 257))
	copy(claim[at:], bits)
	return claim
}

// wire is segment m as a peer sends it on the aggregate segment topic, with attachment (none: nil).
func wire(t *testing.T, s *Service, m *segments.SegmentMessage, attachment []byte) *pubsub.Message {
	t.Helper()
	frame, err := m.MarshalAttached()
	require.NoError(t, err)
	return rawWire(s, frame, attachment)
}

func rawWire(s *Service, frame, attachment []byte) *pubsub.Message {
	msg := binary.LittleEndian.AppendUint16(nil, uint16(len(attachment)))
	msg = append(append(msg, attachment...), frame...)
	topic := s.addDigestToTopic(p2p.AggregateAndProofSegmentTopicFormat, s.currentForkDigest()) + encoderSuffix(s)
	return &pubsub.Message{Message: &pb.Message{Data: snappy.Encode(nil, msg), Topic: &topic}}
}

func encoderSuffix(s *Service) string { return s.cfg.p2p.Encoding().ProtocolSuffix() }

// pendingFor is the aggregates waiting for the block root.
func pendingFor(s *Service, root [32]byte) []ethpb.SignedAggregateAttAndProof {
	s.pendingAttsLock.RLock()
	defer s.pendingAttsLock.RUnlock()
	var out []ethpb.SignedAggregateAttAndProof
	for _, a := range s.blkRootToPendingAtts[root] {
		if agg, ok := a.(ethpb.SignedAggregateAttAndProof); ok {
			out = append(out, agg)
		}
	}
	return out
}

// TestAggregateSegmentValidatorOff: without the aggregates' reassembler every chunk is ignored as the
// path being off, and while the node syncs every chunk is ignored for that alone.
func TestAggregateSegmentValidatorOff(t *testing.T) {
	p := p2ptest.NewTestP2P(t)
	off := &Service{cfg: &config{p2p: p}}
	res, err := off.validateAggregateSegment(context.Background(), peer.ID("other"), &pubsub.Message{Message: &pb.Message{}})
	require.ErrorIs(t, err, errSegmentedAggregateGossipDisabled)
	require.Equal(t, pubsub.ValidationIgnore, res)

	r, err := segments.NewReassembler(segments.ReassemblerConfig{AllowUnauthenticated: true})
	require.NoError(t, err)
	syncing := &Service{cfg: &config{p2p: p, initialSync: &mockSync.Sync{IsSyncing: true}}, aggregateReassembler: r}
	res, err = syncing.validateAggregateSegment(context.Background(), peer.ID("other"), &pubsub.Message{Message: &pb.Message{}})
	require.NoError(t, err)
	require.Equal(t, pubsub.ValidationIgnore, res)
}

// TestAggregateSegmentValidatorRejectsLevel1: a frame with a wrong group key, proof or
// descriptor is rejected, and so is a message that is no attached message; none opens a group. The
// intact chunk is then accepted.
func TestAggregateSegmentValidatorRejectsLevel1(t *testing.T) {
	v := loadAggregateSegmentVectors(t)
	s, p := aggregateSegmentService(t, primitives.Slot(v.Input.Slot), aggregateFlags())
	g := v2Group(t, v)
	h, err := segments.HasherByID(segments.HashSHA256)
	require.NoError(t, err)
	ctx, from := context.Background(), peer.ID("t-from")
	clone := func(m *segments.SegmentMessage) *segments.SegmentMessage {
		c := *m
		d := *m.Descriptor
		c.Descriptor = &d
		c.Group = bytes.Clone(m.Group)
		c.Proof = make([][]byte, len(m.Proof))
		for i := range m.Proof {
			c.Proof[i] = bytes.Clone(m.Proof[i])
		}
		return &c
	}

	key := clone(g.segs[1])
	key.Group[5] ^= 1
	proof := clone(g.segs[1])
	proof.Proof[0][3] ^= 1
	// A coded group's count must exceed the count its length implies: at N segments' worth of
	// bytes it does not, whatever the key, which is recomputed.
	desc := clone(g.segs[1])
	desc.Descriptor.TotalLength = uint64(v.N) * uint64(v.SegmentSize)
	desc.Group = segments.AttachedGroupKey(desc.Descriptor.GroupID(h))
	for name, m := range map[string]*segments.SegmentMessage{"group key": key, "proof": proof, "descriptor": desc} {
		res, err := s.validateAggregateSegment(ctx, from, wire(t, s, m, g.claim))
		require.NotNil(t, err, name)
		require.Equal(t, pubsub.ValidationReject, res, name)
	}
	for name, data := range map[string][]byte{
		"not snappy":       {0xff, 0xff, 0xff},
		"does not split":   snappy.Encode(nil, []byte{9, 0, 1}),
		"frame too short":  snappy.Encode(nil, []byte{0, 0, 1, 2, 3}),
		"attachment short": snappy.Encode(nil, []byte{5}),
	} {
		topic := rawWire(s, nil, nil).GetTopic()
		res, err := s.validateAggregateSegment(ctx, from, &pubsub.Message{Message: &pb.Message{Data: data, Topic: &topic}})
		require.NotNil(t, err, name)
		require.Equal(t, pubsub.ValidationReject, res, name)
	}
	require.Equal(t, 0, len(p.SeenAggregateGroups()), "a group opened by a rejected chunk")

	res, err := s.validateAggregateSegment(ctx, from, wire(t, s, g.segs[1], g.claim))
	require.NoError(t, err)
	require.Equal(t, pubsub.ValidationAccept, res)
}

// TestAggregateSegmentValidatorRebuildsV2: the chunks of V2's group, the first with V1's claim
// and the rest with an empty attachment as Silver sends them to a peer once told, are each accepted.
// The first opens the group's record on the node's path with V1's claim, its count and threshold,
// on the topic and from the sender. The K-th rebuilds the aggregate, whose SSZ is the vectors' input,
// and takes it through the aggregate topic's checks (admitAggregateAndProof): with no block for its
// vote, it waits for the block. One line tells of the rebuild.
func TestAggregateSegmentValidatorRebuildsV2(t *testing.T) {
	v := loadAggregateSegmentVectors(t)
	s, p := aggregateSegmentService(t, primitives.Slot(v.Input.Slot), aggregateFlags())
	g := v2Group(t, v)
	block := bytesutil.ToBytes32(vectorAggregate(v, v.Input.AggregatorIndex, unhexT(t, v.Input.AggregationBits)).Message.Aggregate.Data.BeaconBlockRoot)
	ctx, from := context.Background(), peer.ID("t-from")
	hook := logTest.NewGlobal()

	for i, m := range g.segs[:g.k] {
		var attachment []byte
		if i == 0 {
			attachment = g.claim
		}
		msg := wire(t, s, m, attachment)
		res, err := s.validateAggregateSegment(ctx, from, msg)
		require.NoError(t, err, "chunk %d", i)
		require.Equal(t, pubsub.ValidationAccept, res, "chunk %d", i)
		require.NotNil(t, msg.ValidatorData, "chunk %d", i)
		if i < g.k-1 {
			require.Equal(t, 0, len(pendingFor(s, block)), "waiting at chunk %d of %d", i, g.k)
		}
	}
	seen := p.SeenAggregateGroups()
	require.Equal(t, true, len(seen) > 0)
	topic := wire(t, s, g.segs[0], nil).GetTopic()
	require.DeepEqual(t, p2ptest.SeenAggregateGroup{Group: g.key, Topic: topic, Claim: g.claim, Count: v.N, Threshold: v.K, From: from}, seen[0])

	pending := pendingFor(s, block)
	require.Equal(t, 1, len(pending), "the rebuilt aggregate does not wait for its block")
	signed, ok := pending[0].(*ethpb.SignedAggregateAttestationAndProofPQ)
	require.Equal(t, true, ok, "%T", pending[0])
	ssz, err := signed.MarshalSSZ()
	require.NoError(t, err)
	require.Equal(t, v.InputSSZLen, len(ssz))
	sum := sha256.Sum256(ssz)
	require.Equal(t, v.InputSSZSha256, hex.EncodeToString(sum[:]), "the rebuilt aggregate is not the vectors' input")

	var rebuilt []*logrus.Entry
	for _, e := range hook.AllEntries() {
		if e.Message == "Aggregate rebuilt from segments" {
			rebuilt = append(rebuilt, e)
		}
	}
	require.Equal(t, 1, len(rebuilt), "one line for the completed group")
	require.Equal(t, fmt.Sprintf("%#x", g.key), rebuilt[0].Data["group"])
	require.Equal(t, signed.Message.AggregatorIndex, rebuilt[0].Data["aggregator"])
	require.Equal(t, "ignore", rebuilt[0].Data["verdict"], "waiting for its block")

	for _, m := range g.segs[g.k:] {
		res, err := s.validateAggregateSegment(ctx, from, wire(t, s, m, nil))
		require.NoError(t, err)
		require.Equal(t, pubsub.ValidationAccept, res)
	}
	require.Equal(t, 1, len(pendingFor(s, block)), "a delivered group's aggregate taken again")
}

// TestAggregateSegmentValidatorHeldGroupDelivered: a group the rule holds is still collected,
// and its aggregate goes through the aggregate topic's checks as any other. V2's aggregate opens
// first; a second aggregate of its slot and committee with fewer votes (0b0111) opens after it and is
// held. Its K chunks rebuild it, and it waits for its block beside V2's.
func TestAggregateSegmentValidatorHeldGroupDelivered(t *testing.T) {
	v := loadAggregateSegmentVectors(t)
	s, p := aggregateSegmentService(t, primitives.Slot(v.Input.Slot), aggregateFlags())
	best := v2Group(t, v)
	ctx := context.Background()
	res, err := s.validateAggregateSegment(ctx, peer.ID("t-best"), wire(t, s, best.segs[0], best.claim))
	require.NoError(t, err)
	require.Equal(t, pubsub.ValidationAccept, res)

	fewer := vectorAggregate(v, v.Input.AggregatorIndex+1, bitfield.Bitlist{0b0111})
	g := groupOf(t, fewer, claimOf(t, v, v.Input.AggregatorIndex+1, []byte{0b0111}))
	block := bytesutil.ToBytes32(fewer.Message.Aggregate.Data.BeaconBlockRoot)
	for i, m := range g.segs[:g.k] {
		var attachment []byte
		if i == 0 {
			attachment = g.claim
		}
		res, err := s.validateAggregateSegment(ctx, peer.ID("t-fewer"), wire(t, s, m, attachment))
		require.NoError(t, err, "chunk %d", i)
		require.Equal(t, pubsub.ValidationAccept, res, "chunk %d", i)
		if i == 0 {
			held, ok := p.AggregateHeld(g.key)
			require.Equal(t, true, ok, "no record of the second group")
			require.Equal(t, true, held, "the group with fewer votes is not held")
		}
	}
	held, _ := p.AggregateHeld(g.key)
	require.Equal(t, true, held, "the group let go before its level 2")
	pending := pendingFor(s, block)
	require.Equal(t, 1, len(pending), "the held group's aggregate does not wait for its block")
	require.Equal(t, primitives.ValidatorIndex(v.Input.AggregatorIndex+1), pending[0].AggregateAttestationAndProof().GetAggregatorIndex())
}

// TestAggregateSegmentValidatorClaim: a claimless chunk of a group the node has no record of is
// ignored, with no fault of the sender (it took this node to have the claim), and opens nothing; the
// same chunk with the claim is then accepted and opens the group; a claimless chunk of the recorded
// group is accepted.
func TestAggregateSegmentValidatorClaim(t *testing.T) {
	v := loadAggregateSegmentVectors(t)
	s, p := aggregateSegmentService(t, primitives.Slot(v.Input.Slot), aggregateFlags())
	g := v2Group(t, v)
	ctx, from := context.Background(), peer.ID("t-from")

	res, _ := s.validateAggregateSegment(ctx, from, wire(t, s, g.segs[2], nil))
	require.Equal(t, pubsub.ValidationIgnore, res, "a claimless chunk of an unknown group")
	_, ok := p.AggregateHeld(g.key)
	require.Equal(t, false, ok, "opened by a claimless chunk")
	require.Equal(t, 0, len(p.SeenAggregateGroups()))

	res, err := s.validateAggregateSegment(ctx, from, wire(t, s, g.segs[2], g.claim))
	require.NoError(t, err)
	require.Equal(t, pubsub.ValidationAccept, res, "the chunk with the claim")
	_, ok = p.AggregateHeld(g.key)
	require.Equal(t, true, ok)

	res, err = s.validateAggregateSegment(ctx, from, wire(t, s, g.segs[3], nil))
	require.NoError(t, err)
	require.Equal(t, pubsub.ValidationAccept, res, "a claimless chunk of the recorded group")
}

// TestAggregateSegmentValidatorFreedGroup (the freeing on the receive path): once the node's
// path freed a group at its slot's end, a late chunk of it, claim and all, is ignored and opens
// nothing.
func TestAggregateSegmentValidatorFreedGroup(t *testing.T) {
	v := loadAggregateSegmentVectors(t)
	s, p := aggregateSegmentService(t, primitives.Slot(v.Input.Slot), aggregateFlags())
	g := v2Group(t, v)
	ctx, from := context.Background(), peer.ID("t-from")
	res, err := s.validateAggregateSegment(ctx, from, wire(t, s, g.segs[0], g.claim))
	require.NoError(t, err)
	require.Equal(t, pubsub.ValidationAccept, res)
	p.AdvanceAggregates(1)
	_, ok := p.AggregateHeld(g.key)
	require.Equal(t, false, ok, "the group was not freed")

	res, _ = s.validateAggregateSegment(ctx, from, wire(t, s, g.segs[1], g.claim))
	require.Equal(t, pubsub.ValidationIgnore, res, "a freed group's chunk")
	_, ok = p.AggregateHeld(g.key)
	require.Equal(t, false, ok, "a freed group opened again")
}

// TestAggregateSegmentValidatorAdmitsSixtyFourASlot (on the receive path): of the new groups of a
// wall slot, the first 64 are admitted and the 65th is ignored, with no fault of its sender, and
// opens nothing.
func TestAggregateSegmentValidatorAdmitsSixtyFourASlot(t *testing.T) {
	v := loadAggregateSegmentVectors(t)
	s, p := aggregateSegmentService(t, primitives.Slot(v.Input.Slot), aggregateFlags())
	ctx := context.Background()
	for i := range 65 {
		signed := vectorAggregate(v, uint64(100+i), bitfield.Bitlist{0b0111})
		signed.Message.Proof = signed.Message.Proof[:3000]
		g := groupOf(t, signed, claimOf(t, v, uint64(100+i), []byte{0b0111}))
		res, err := s.validateAggregateSegment(ctx, peer.ID(fmt.Sprintf("t-%d", i)), wire(t, s, g.segs[0], g.claim))
		if i < 64 {
			require.NoError(t, err, "group %d", i)
			require.Equal(t, pubsub.ValidationAccept, res, "group %d", i)
			continue
		}
		require.Equal(t, pubsub.ValidationIgnore, res, "the 65th group")
		_, ok := p.AggregateHeld(g.key)
		require.Equal(t, false, ok, "the 65th group opened")
	}
	require.Equal(t, 64, len(p.SeenAggregateGroups()))
}

// TestRebuiltAggregateWholeCopy (with the line's default): an aggregate the node rebuilt and
// accepted goes to the pool; it is sent on whole only with --seacast-whole-copies, so that by default
// the aggregates go as chunks only, as Silver's seacast_segments_only has it.
func TestRebuiltAggregateWholeCopy(t *testing.T) {
	v := loadAggregateSegmentVectors(t)
	for _, whole := range []bool{false, true} {
		t.Run(fmt.Sprintf("whole copies=%v", whole), func(t *testing.T) {
			flags := aggregateFlags()
			flags.SeacastWholeCopies = whole
			s, p := aggregateSegmentService(t, primitives.Slot(v.Input.Slot), flags)
			signed := vectorAggregate(v, v.Input.AggregatorIndex, unhexT(t, v.Input.AggregationBits))
			s.deliverRebuiltAggregate(signed)
			s.segmentWork.Wait()
			require.Equal(t, whole, p.BroadcastCalled.Load(), "a whole copy sent")
			require.Equal(t, 1, len(s.cfg.pqAttPool.Aggregates()), "the aggregate in the pool")
		})
	}
}
