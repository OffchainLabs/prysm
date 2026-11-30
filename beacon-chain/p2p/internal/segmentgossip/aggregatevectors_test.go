package segmentgossip_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/OffchainLabs/go-bitfield"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
)

// aggregateVectors are the vectors of a PQ signed aggregate on the aggregate segment topic, as
// pq-silver f06eaec1c2 builds its chunks on seacast-rs 8bfb7ce645: the claim and its rank key,
// the group and its frames, frame 0's two messages and every chunk's id, and covers over a set of
// claims. testdata/aggregate_vectors_{minimal,mainnet}.json were written by a vector printer run
// against pq-silver f06eaec1c2 and seacast-rs 8bfb7ce645, not by this package.
// The tests call the claim and rank key (Claim, RankKey) V1; the compressed body and its group
// (CompressedBody, Descriptor, GroupID, GroupKey, FrameSha256, Frame0) V2; and frame 0's two
// messages and the ids (Message0Claimed, Message0Plain, ContentID0, MessageID0, MessageIDs) V3.
type aggregateVectors struct {
	Preset string `json:"preset"`
	Topic  string `json:"topic"`
	Input  struct {
		Slot            uint64 `json:"slot"`
		AggregatorIndex uint64 `json:"aggregator_index"`
		Committee       uint64 `json:"committee"`
		AggregationBits string `json:"aggregation_bits"`
		ProofBytes      int    `json:"proof_bytes"`
		SlotsPerEpoch   uint64 `json:"slots_per_epoch"`
	} `json:"input"`
	InputSSZLen       int      `json:"input_ssz_len"`
	InputSSZSha256    string   `json:"input_ssz_sha256"`
	InputSSZHead      string   `json:"input_ssz_head"`
	ClaimLen          int      `json:"claim_len"`
	Claim             string   `json:"claim"`
	RankKeyLen        int      `json:"rank_key_len"`
	RankKey           string   `json:"rank_key"`
	Votes             int      `json:"votes"`
	AttachedFixed     int      `json:"attached_fixed"`
	CompressedBodyLen int      `json:"compressed_body_len"`
	CompressedBody    string   `json:"compressed_body"`
	Descriptor        string   `json:"descriptor"`
	N                 int      `json:"n"`
	K                 int      `json:"k"`
	SegmentSize       int      `json:"segment_size"`
	GroupID           string   `json:"group_id"`
	GroupKey          string   `json:"group_key"`
	FrameSha256       []string `json:"frame_sha256"`
	Frame0            string   `json:"frame0"`
	Message0Claimed   string   `json:"message0_claimed"`
	Message0Plain     string   `json:"message0_plain"`
	ContentID0        string   `json:"content_id0"`
	MessageID0        string   `json:"message_id0"`
	MessageIDs        []string `json:"message_ids"`
	Claims            map[string]struct {
		RankKey string `json:"rank_key"`
		Votes   int    `json:"votes"`
	} `json:"claims"`
	Covers []struct {
		Held   string `json:"held"`
		New    string `json:"new"`
		Covers bool   `json:"covers"`
	} `json:"covers"`
}

// committeeBitsLen is the preset's width of committee_bits: 1 byte on minimal, 2 on mainnet.
func committeeBitsLen() int { return len(ethpb.NewCommitteeBitsPQ()) }

// loadAggregateVectors reads the vectors of the preset the test is built for.
func loadAggregateVectors(t *testing.T) *aggregateVectors {
	t.Helper()
	preset := "mainnet"
	if committeeBitsLen() == 1 {
		preset = "minimal"
	}
	raw, err := os.ReadFile(filepath.Join("testdata", "aggregate_vectors_"+preset+".json"))
	require.NoError(t, err)
	v := &aggregateVectors{}
	require.NoError(t, json.Unmarshal(raw, v))
	require.Equal(t, preset, v.Preset)
	return v
}

func unhex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	require.NoError(t, err)
	return b
}

// vectorAggregateWith is the vectors' input aggregate with its slot, committee and aggregation bits
// given: AttestationData at slot (index 0, beacon_block_root 0xa0^i, source epoch target-1 and
// root 0x50+i, target the slot's epoch and root 0x70+i), the aggregator of the vectors, a proof of
// i*31 % 251 and a signature of i % 256.
func vectorAggregateWith(v *aggregateVectors, slot primitives.Slot, committee uint64, bits bitfield.Bitlist) *ethpb.SignedAggregateAttestationAndProofPQ {
	seq := func(n int, f func(i int) byte) []byte {
		b := make([]byte, n)
		for i := range b {
			b[i] = f(i)
		}
		return b
	}
	target := primitives.Epoch(uint64(slot) / v.Input.SlotsPerEpoch)
	source := target
	if source > 0 {
		source--
	}
	committeeBits := ethpb.NewCommitteeBitsPQ()
	committeeBits.SetBitAt(committee, true)
	return &ethpb.SignedAggregateAttestationAndProofPQ{
		Message: &ethpb.AggregateAttestationAndProofPQ{
			AggregatorIndex: primitives.ValidatorIndex(v.Input.AggregatorIndex),
			Aggregate: &ethpb.AttestationPQ{
				AggregationBits: bits,
				Data: &ethpb.AttestationData{
					Slot:            slot,
					CommitteeIndex:  0,
					BeaconBlockRoot: seq(32, func(i int) byte { return 0xa0 ^ byte(i) }),
					Source:          &ethpb.Checkpoint{Epoch: source, Root: seq(32, func(i int) byte { return 0x50 + byte(i) })},
					Target:          &ethpb.Checkpoint{Epoch: target, Root: seq(32, func(i int) byte { return 0x70 + byte(i) })},
				},
				CommitteeBits: committeeBits,
			},
			Proof: seq(v.Input.ProofBytes, func(i int) byte { return byte(i * 31 % 251) }),
		},
		Signature: seq(2404, func(i int) byte { return byte(i % 256) }),
	}
}

// vectorAggregate is the vectors' input aggregate.
func vectorAggregate(t *testing.T, v *aggregateVectors) *ethpb.SignedAggregateAttestationAndProofPQ {
	t.Helper()
	return vectorAggregateWith(v, primitives.Slot(v.Input.Slot), v.Input.Committee, unhex(t, v.Input.AggregationBits))
}

// TestVectorAggregateIsTheVectorsInput pins the Go side of the input to the printer's: Prysm's SSZ
// of the aggregate the tests build is the one the vectors were made from.
func TestVectorAggregateIsTheVectorsInput(t *testing.T) {
	v := loadAggregateVectors(t)
	ssz, err := vectorAggregate(t, v).MarshalSSZ()
	require.NoError(t, err)
	require.Equal(t, v.InputSSZLen, len(ssz))
	sum := sha256.Sum256(ssz)
	require.Equal(t, v.InputSSZSha256, hex.EncodeToString(sum[:]))
	require.Equal(t, v.InputSSZHead, hex.EncodeToString(ssz[:len(ssz)-v.Input.ProofBytes]))
}
