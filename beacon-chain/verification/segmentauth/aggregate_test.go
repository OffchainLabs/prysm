package segmentauth

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/container/segments"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/golang/snappy"
)

// aggregateGroupVectors is the part of the aggregate vectors (beacon-chain/p2p/internal/segmentgossip/testdata,
// written from pq-silver f06eaec1c2 and seacast-rs 8bfb7ce645) that describes the group: the body as
// Rust compressed it, and the descriptor, ids and frames seacast-rs's build_group and
// Layout::Attached made of it.
type aggregateGroupVectors struct {
	Preset         string   `json:"preset"`
	InputSSZLen    int      `json:"input_ssz_len"`
	CompressedBody string   `json:"compressed_body"`
	Descriptor     string   `json:"descriptor"`
	N              int      `json:"n"`
	K              int      `json:"k"`
	SegmentSize    int      `json:"segment_size"`
	GroupID        string   `json:"group_id"`
	GroupKey       string   `json:"group_key"`
	FrameSha256    []string `json:"frame_sha256"`
	Frame0         string   `json:"frame0"`
}

func loadAggregateGroupVectors(t *testing.T) *aggregateGroupVectors {
	t.Helper()
	preset := "mainnet"
	if len(ethpb.NewCommitteeBitsPQ()) == 1 {
		preset = "minimal"
	}
	path := filepath.Join("..", "..", "p2p", "internal", "segmentgossip", "testdata", "aggregate_vectors_"+preset+".json")
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	v := &aggregateGroupVectors{}
	require.NoError(t, json.Unmarshal(raw, v))
	require.Equal(t, preset, v.Preset)
	return v
}

// From the body Rust compressed, the aggregate's group is seacast-rs's byte for byte: the
// descriptor, the group id, the attached group key, and every frame.
func TestAggregateGroupVectors(t *testing.T) {
	v := loadAggregateGroupVectors(t)
	committed, err := hex.DecodeString(v.CompressedBody)
	require.NoError(t, err)
	segs, err := segmentAttached(v.InputSSZLen, committed, DefaultParams())
	require.NoError(t, err)
	require.Equal(t, v.N, len(segs))

	h, err := segments.HasherByID(segments.HashSHA256)
	require.NoError(t, err)
	d := segs[0].Descriptor
	require.Equal(t, v.Descriptor, hex.EncodeToString(d.MarshalCanonical()))
	require.Equal(t, uint32(v.K), d.Required())
	require.Equal(t, uint32(v.SegmentSize), d.SegmentSize)
	require.Equal(t, v.GroupID, hex.EncodeToString(d.GroupID(h)))
	for i, m := range segs {
		require.Equal(t, v.GroupKey, hex.EncodeToString(m.Group), "segment %d", i)
		frame, err := m.MarshalAttached()
		require.NoError(t, err)
		sum := sha256.Sum256(frame)
		require.Equal(t, v.FrameSha256[i], hex.EncodeToString(sum[:]), "frame %d", i)
		if i == 0 {
			require.Equal(t, v.Frame0, hex.EncodeToString(frame))
		}
	}
}

// testAggregatePQ is a signed PQ aggregate of one committee with a proof of proofLen bytes.
func testAggregatePQ(proofLen int) *ethpb.SignedAggregateAttestationAndProofPQ {
	committee := ethpb.NewCommitteeBitsPQ()
	committee.SetBitAt(1, true)
	proof := make([]byte, proofLen)
	for i := range proof {
		proof[i] = byte(i * 7 % 253)
	}
	return &ethpb.SignedAggregateAttestationAndProofPQ{
		Message: &ethpb.AggregateAttestationAndProofPQ{
			AggregatorIndex: 3,
			Aggregate: &ethpb.AttestationPQ{
				AggregationBits: []byte{0b10111},
				Data: &ethpb.AttestationData{
					Slot:            primitives.Slot(17),
					BeaconBlockRoot: bytes.Repeat([]byte{0x11}, 32),
					Source:          &ethpb.Checkpoint{Root: bytes.Repeat([]byte{0x22}, 32)},
					Target:          &ethpb.Checkpoint{Epoch: 1, Root: bytes.Repeat([]byte{0x33}, 32)},
				},
				CommitteeBits: committee,
			},
			Proof: proof,
		},
		Signature: bytes.Repeat([]byte{0x44}, 2404),
	}
}

// A signed aggregate is cut as Silver cuts it: compressed, K data segments for its SSZ length at
// 16 KiB and as many parity segments, every chunk keyed by sha256(0x03 || group_id) with no slot
// and no block root; the group reassembles into the aggregate's compressed SSZ.
func TestSegmentMessagesForAggregate(t *testing.T) {
	signed := testAggregatePQ(300_000)
	ssz, err := signed.MarshalSSZ()
	require.NoError(t, err)
	segs, err := SegmentMessagesForAggregate(signed, DefaultParams())
	require.NoError(t, err)
	k := (len(ssz) + DefaultSegmentSize - 1) / DefaultSegmentSize
	require.Equal(t, 2*k, len(segs))

	h, err := segments.HasherByID(segments.HashSHA256)
	require.NoError(t, err)
	d := segs[0].Descriptor
	require.Equal(t, segments.VersionCoded, d.Version)
	require.Equal(t, segments.EncodingSnappy, d.Encoding)
	key := segments.AttachedGroupKey(d.GroupID(h))
	var body []byte
	for i, m := range segs {
		require.Equal(t, uint32(i), m.Index)
		require.DeepEqual(t, key, m.Group)
		require.Equal(t, uint64(0), m.Slot)
		require.Equal(t, 0, len(m.BeaconBlockRoot))
		require.NoError(t, m.Verify(h))
		require.NoError(t, m.VerifyAttachedGroupKey(h))
		if i < k {
			body = append(body, m.Data...)
		}
	}
	got, err := snappy.Decode(nil, body[:d.TotalLength])
	require.NoError(t, err)
	require.DeepEqual(t, ssz, got)

	for _, bad := range []*ethpb.SignedAggregateAttestationAndProofPQ{
		nil,
		{},
		{Message: &ethpb.AggregateAttestationAndProofPQ{}},
	} {
		_, err := SegmentMessagesForAggregate(bad, DefaultParams())
		require.ErrorIs(t, err, ErrEnvelopeMalformed)
	}
}
