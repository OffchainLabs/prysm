//go:build !minimal

package pq

import (
	"testing"

	"github.com/OffchainLabs/go-bitfield"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
)

// TestWireSizes checks the sizes the EIP gives for its containers against their generated SSZ encoding.
// The EIP gives mainnet sizes: under the minimal preset, the committee bits are one byte shorter.
func TestWireSizes(t *testing.T) {
	// header returns a signed header for a committee of n validators.
	header := func(n uint64) *ethpb.SignedAggregateHeaderPQ {
		return &ethpb.SignedAggregateHeaderPQ{
			Message: &ethpb.AggregateHeaderPQ{
				Aggregate: &ethpb.AttestationPQ{
					AggregationBits: bitfield.NewBitlist(n),
					Data: &ethpb.AttestationData{
						BeaconBlockRoot: make([]byte, 32),
						Source:          &ethpb.Checkpoint{Root: make([]byte, 32)},
						Target:          &ethpb.Checkpoint{Root: make([]byte, 32)},
					},
					CommitteeBits: make([]byte, 2),
				},
				ProofChunksRoot: make([]byte, 32),
			},
			Signature: make([]byte, 2404),
		}
	}

	t.Run("header of a committee of 2048", func(t *testing.T) {
		require.Equal(t, 2843, header(2048).SizeSSZ())
	})

	t.Run("largest header", func(t *testing.T) {
		require.Equal(t, MaxSignedAggregateHeaderSize, header(32768).SizeSSZ())
	})

	t.Run("aggregate ID", func(t *testing.T) {
		require.Equal(t, 48, (&ethpb.AggregateID{HeaderRoot: make([]byte, 32)}).SizeSSZ())
	})

	t.Run("largest piece", func(t *testing.T) {
		piece := &ethpb.AggregatePiece{
			SignedHeader: []*ethpb.SignedAggregateHeaderPQ{header(32768)},
			Chunk: &ethpb.ProofChunk{
				Index:               []byte{0},
				Chunk:               make([]byte, MaxProofChunkSize),
				ChunkInclusionProof: make([][]byte, ProofChunkInclusionProofDepth),
			},
		}
		for i := range piece.Chunk.ChunkInclusionProof {
			piece.Chunk.ChunkInclusionProof[i] = make([]byte, 32)
		}
		require.Equal(t, 23276, piece.SizeSSZ())

		enc, err := piece.MarshalSSZ()
		require.NoError(t, err)
		decoded := &ethpb.AggregatePiece{}
		require.NoError(t, decoded.UnmarshalSSZ(enc))
		require.Equal(t, 1, len(decoded.SignedHeader))
	})

	t.Run("piece without header", func(t *testing.T) {
		piece := &ethpb.AggregatePiece{Chunk: &ethpb.ProofChunk{Index: []byte{0}, ChunkInclusionProof: make([][]byte, ProofChunkInclusionProofDepth)}}
		for i := range piece.Chunk.ChunkInclusionProof {
			piece.Chunk.ChunkInclusionProof[i] = make([]byte, 32)
		}
		enc, err := piece.MarshalSSZ()
		require.NoError(t, err)
		decoded := &ethpb.AggregatePiece{}
		require.NoError(t, decoded.UnmarshalSSZ(enc))
		require.Equal(t, 0, len(decoded.SignedHeader))
	})

	t.Run("two headers are refused", func(t *testing.T) {
		piece := &ethpb.AggregatePiece{
			SignedHeader: []*ethpb.SignedAggregateHeaderPQ{header(8), header(8)},
			Chunk:        &ethpb.ProofChunk{Index: []byte{0}, ChunkInclusionProof: make([][]byte, ProofChunkInclusionProofDepth)},
		}
		for i := range piece.Chunk.ChunkInclusionProof {
			piece.Chunk.ChunkInclusionProof[i] = make([]byte, 32)
		}
		_, err := piece.MarshalSSZ()
		require.NotNil(t, err)
	})
}
