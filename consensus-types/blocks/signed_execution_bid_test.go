package blocks_test

import (
	"bytes"
	"testing"

	"github.com/OffchainLabs/go-bitfield"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/signing"
	consensus_types "github.com/OffchainLabs/prysm/v7/consensus-types"
	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/assert"
	"github.com/OffchainLabs/prysm/v7/testing/require"
)

func validExecutionPayloadBid() *ethpb.ExecutionPayloadBid {
	return &ethpb.ExecutionPayloadBid{
		ParentBlockHash:       bytes.Repeat([]byte{0x01}, 32),
		ParentBlockRoot:       bytes.Repeat([]byte{0x02}, 32),
		BlockHash:             bytes.Repeat([]byte{0x03}, 32),
		PrevRandao:            bytes.Repeat([]byte{0x04}, 32),
		GasLimit:              123,
		BuilderIndex:          5,
		Slot:                  6,
		Value:                 7,
		ExecutionPayment:      8,
		BlobKzgCommitments:    [][]byte{bytes.Repeat([]byte{0x05}, 48)},
		FeeRecipient:          bytes.Repeat([]byte{0x06}, 20),
		ExecutionRequestsRoot: bytes.Repeat([]byte{0x07}, 32),
	}
}

func TestWrappedROExecutionPayloadBid(t *testing.T) {
	t.Run("returns error on invalid lengths", func(t *testing.T) {
		testCases := []struct {
			name   string
			mutate func(*ethpb.ExecutionPayloadBid)
		}{
			{
				name:   "parent block hash",
				mutate: func(b *ethpb.ExecutionPayloadBid) { b.ParentBlockHash = []byte{0x01} },
			},
			{
				name:   "parent block root",
				mutate: func(b *ethpb.ExecutionPayloadBid) { b.ParentBlockRoot = []byte{0x02} },
			},
			{
				name:   "block hash",
				mutate: func(b *ethpb.ExecutionPayloadBid) { b.BlockHash = []byte{0x03} },
			},
			{
				name:   "prev randao",
				mutate: func(b *ethpb.ExecutionPayloadBid) { b.PrevRandao = []byte{0x04} },
			},
			{
				name:   "blob kzg commitments length",
				mutate: func(b *ethpb.ExecutionPayloadBid) { b.BlobKzgCommitments = [][]byte{[]byte{0x05}} },
			},
			{
				name:   "fee recipient",
				mutate: func(b *ethpb.ExecutionPayloadBid) { b.FeeRecipient = []byte{0x06} },
			},
			{
				name:   "execution requests root",
				mutate: func(b *ethpb.ExecutionPayloadBid) { b.ExecutionRequestsRoot = []byte{0x07} },
			},
		}

		for _, tc := range testCases {
			t.Run(tc.name, func(t *testing.T) {
				invalid := validExecutionPayloadBid()
				tc.mutate(invalid)

				_, err := blocks.WrappedROExecutionPayloadBid(invalid)
				require.Equal(t, consensus_types.ErrNilObjectWrapped, err)
			})
		}
	})

	t.Run("wraps and exposes fields", func(t *testing.T) {
		bid := validExecutionPayloadBid()
		wrapped, err := blocks.WrappedROExecutionPayloadBid(bid)
		require.NoError(t, err)

		require.Equal(t, primitives.BuilderIndex(5), wrapped.BuilderIndex())
		require.Equal(t, primitives.Slot(6), wrapped.Slot())
		require.Equal(t, primitives.Gwei(7), wrapped.Value())
		require.Equal(t, primitives.Gwei(8), wrapped.ExecutionPayment())
		assert.DeepEqual(t, [32]byte(bytes.Repeat([]byte{0x01}, 32)), wrapped.ParentBlockHash())
		assert.DeepEqual(t, [32]byte(bytes.Repeat([]byte{0x02}, 32)), wrapped.ParentBlockRoot())
		assert.DeepEqual(t, [32]byte(bytes.Repeat([]byte{0x03}, 32)), wrapped.BlockHash())
		assert.DeepEqual(t, [32]byte(bytes.Repeat([]byte{0x04}, 32)), wrapped.PrevRandao())
		assert.DeepEqual(t, [][]byte{bytes.Repeat([]byte{0x05}, 48)}, wrapped.BlobKzgCommitments())
		require.Equal(t, uint64(1), wrapped.BlobKzgCommitmentCount())
		assert.DeepEqual(t, [20]byte(bytes.Repeat([]byte{0x06}, 20)), wrapped.FeeRecipient())
	})
}

func TestWrappedROSignedExecutionPayloadBid(t *testing.T) {
	t.Run("returns error for invalid signature length", func(t *testing.T) {
		signed := &ethpb.SignedExecutionPayloadBid{
			Message:   validExecutionPayloadBid(),
			Signature: bytes.Repeat([]byte{0xAA}, 95),
		}
		_, err := blocks.WrappedROSignedExecutionPayloadBid(signed)
		require.Equal(t, consensus_types.ErrNilObjectWrapped, err)
	})

	t.Run("wraps and provides bid/signing data", func(t *testing.T) {
		sig := bytes.Repeat([]byte{0xAB}, 96)
		signed := &ethpb.SignedExecutionPayloadBid{
			Message:   validExecutionPayloadBid(),
			Signature: sig,
		}

		wrapped, err := blocks.WrappedROSignedExecutionPayloadBid(signed)
		require.NoError(t, err)

		require.Equal(t, primitives.Gwei(8), wrapped.Bid().ExecutionPayment())

		gotSig := wrapped.Signature()
		assert.DeepEqual(t, [96]byte(sig), gotSig)

		domain := bytes.Repeat([]byte{0xCC}, 32)
		wantRoot, err := signing.ComputeSigningRoot(signed.Message, domain)
		require.NoError(t, err)
		gotRoot, err := wrapped.SigningRoot(domain)
		require.NoError(t, err)
		require.Equal(t, wantRoot, gotRoot)

		wantHTR, err := signed.HashTreeRoot()
		require.NoError(t, err)
		gotHTR, err := wrapped.HashTreeRoot()
		require.NoError(t, err)
		require.Equal(t, wantHTR, gotHTR)
	})
}

func validExecutionPayloadBidHeze() *ethpb.ExecutionPayloadBidHeze {
	g := validExecutionPayloadBid()
	return &ethpb.ExecutionPayloadBidHeze{
		ParentBlockHash:       g.ParentBlockHash,
		ParentBlockRoot:       g.ParentBlockRoot,
		BlockHash:             g.BlockHash,
		PrevRandao:            g.PrevRandao,
		GasLimit:              g.GasLimit,
		BuilderIndex:          g.BuilderIndex,
		Slot:                  g.Slot,
		Value:                 g.Value,
		ExecutionPayment:      g.ExecutionPayment,
		BlobKzgCommitments:    g.BlobKzgCommitments,
		FeeRecipient:          g.FeeRecipient,
		ExecutionRequestsRoot: g.ExecutionRequestsRoot,
		InclusionListBits:     []byte{0x05, 0x80},
		OmissionClaimsRoot:    bytes.Repeat([]byte{0x0e}, 32),
	}
}

func TestWrappedROSignedExecutionPayloadBidHeze(t *testing.T) {
	t.Run("returns error for invalid inclusion list bits length", func(t *testing.T) {
		bid := validExecutionPayloadBidHeze()
		bid.InclusionListBits = []byte{0x01}
		_, err := blocks.WrappedROSignedExecutionPayloadBidHeze(&ethpb.SignedExecutionPayloadBidHeze{
			Message:   bid,
			Signature: bytes.Repeat([]byte{0xAB}, 96),
		})
		require.Equal(t, consensus_types.ErrNilObjectWrapped, err)
	})

	t.Run("returns error for invalid omission claims root length", func(t *testing.T) {
		bid := validExecutionPayloadBidHeze()
		bid.OmissionClaimsRoot = make([]byte, 31)
		_, err := blocks.WrappedROSignedExecutionPayloadBidHeze(&ethpb.SignedExecutionPayloadBidHeze{
			Message:   bid,
			Signature: bytes.Repeat([]byte{0xAB}, 96),
		})
		require.Equal(t, consensus_types.ErrNilObjectWrapped, err)
	})

	t.Run("returns error for nil message", func(t *testing.T) {
		_, err := blocks.WrappedROSignedExecutionPayloadBidHeze(&ethpb.SignedExecutionPayloadBidHeze{Signature: bytes.Repeat([]byte{0xAB}, 96)})
		require.Equal(t, consensus_types.ErrNilObjectWrapped, err)
	})

	t.Run("hashes and signs the Heze bid", func(t *testing.T) {
		signed := &ethpb.SignedExecutionPayloadBidHeze{
			Message:   validExecutionPayloadBidHeze(),
			Signature: bytes.Repeat([]byte{0xAB}, 96),
		}
		wrapped, err := blocks.WrappedROSignedExecutionPayloadBidHeze(signed)
		require.NoError(t, err)

		bid := wrapped.Bid()
		assert.DeepEqual(t, bitfield.Bitvector16{0x05, 0x80}, bid.InclusionListBits())
		require.Equal(t, [32]byte(bytes.Repeat([]byte{0x0e}, 32)), bid.OmissionClaimsRoot())
		require.Equal(t, primitives.Gwei(8), bid.ExecutionPayment())

		wantRoot, err := signed.HashTreeRoot()
		require.NoError(t, err)
		gotRoot, err := wrapped.HashTreeRoot()
		require.NoError(t, err)
		require.Equal(t, wantRoot, gotRoot)

		domain := bytes.Repeat([]byte{0xCC}, 32)
		wantSigningRoot, err := signing.ComputeSigningRoot(signed.Message, domain)
		require.NoError(t, err)
		gotSigningRoot, err := wrapped.SigningRoot(domain)
		require.NoError(t, err)
		require.Equal(t, wantSigningRoot, gotSigningRoot)

		// The 14-field Heze bid must not hash like its 12-field Gloas projection.
		gloasRoot, err := validExecutionPayloadBid().HashTreeRoot()
		require.NoError(t, err)
		hezeRoot, err := signed.Message.HashTreeRoot()
		require.NoError(t, err)
		require.NotEqual(t, gloasRoot, hezeRoot)
	})

	t.Run("Gloas bid has no inclusion list bits", func(t *testing.T) {
		bid, err := blocks.WrappedROExecutionPayloadBid(validExecutionPayloadBid())
		require.NoError(t, err)
		require.IsNil(t, bid.InclusionListBits())
		require.Equal(t, [32]byte{}, bid.OmissionClaimsRoot())
	})

	t.Run("ExecutionPayloadBidHezeProto copies the omission claims root", func(t *testing.T) {
		g, err := blocks.WrappedROExecutionPayloadBid(validExecutionPayloadBid())
		require.NoError(t, err)
		root := [32]byte{0x0f}
		pb := blocks.ExecutionPayloadBidHezeProto(g, bitfield.NewBitvector16(), root)
		require.DeepEqual(t, root[:], pb.OmissionClaimsRoot)
		_, err = blocks.WrappedROExecutionPayloadBidHeze(pb)
		require.NoError(t, err)
	})
}
