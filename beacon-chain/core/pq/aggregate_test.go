package pq

import (
	"bytes"
	"testing"

	"github.com/OffchainLabs/go-bitfield"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/signing"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/validator/db/signingprotection"
	"github.com/OffchainLabs/prysm/v7/validator/xmsssigner"
	"google.golang.org/protobuf/proto"
	leanpq "leanvm.org/go"
)

// testAggregateAndProof returns a deterministic aggregate and proof at slot, with a proof of proofSize bytes.
func testAggregateAndProof(slot primitives.Slot, proofSize int) *ethpb.AggregateAttestationAndProofPQ {
	return &ethpb.AggregateAttestationAndProofPQ{
		AggregatorIndex: 42,
		Aggregate: &ethpb.AttestationPQ{
			AggregationBits: bitfield.NewBitlist(8),
			Data: &ethpb.AttestationData{
				Slot:            slot,
				BeaconBlockRoot: bytes.Repeat([]byte{0x01}, 32),
				Source:          &ethpb.Checkpoint{Root: bytes.Repeat([]byte{0x02}, 32)},
				Target:          &ethpb.Checkpoint{Epoch: 1, Root: bytes.Repeat([]byte{0x03}, 32)},
			},
			CommitteeBits: ethpb.NewCommitteeBitsPQ(),
		},
		Proof: testProof(proofSize),
	}
}

// signAggregate signs root with key, under domain, at the aggregate leaf of slot.
func signAggregate(t *testing.T, key *leanpq.XmssSecretKey, slot primitives.Slot, root [32]byte, domain []byte) []byte {
	signingRoot, err := signing.ComputeSigningRootForRoot(root, domain)
	require.NoError(t, err)
	leafIndex, err := xmsssigner.SlotLeafIndex(slot, signingprotection.AggregateAndProof)
	require.NoError(t, err)
	signature, err := key.Sign(signingRoot, leafIndex)
	require.NoError(t, err)
	return signature[:]
}

// TestAggregateHeader checks that the header of an aggregate replaces the proof with the root of its chunks.
func TestAggregateHeader(t *testing.T) {
	message := testAggregateAndProof(64, 200000)
	header := AggregateHeader(message)

	t.Run("fields", func(t *testing.T) {
		root := ComputeProofChunksRoot(message.Proof)
		require.Equal(t, message.AggregatorIndex, header.AggregatorIndex)
		require.Equal(t, true, proto.Equal(message.Aggregate, header.Aggregate))
		require.DeepEqual(t, root[:], header.ProofChunksRoot)
	})

	t.Run("root differs from the aggregate and proof root", func(t *testing.T) {
		headerRoot, err := header.HashTreeRoot()
		require.NoError(t, err)
		messageRoot, err := message.HashTreeRoot()
		require.NoError(t, err)
		require.NotEqual(t, messageRoot, headerRoot)
	})
}

// signedHeader returns the signed header of message, with signature.
func signedHeader(message *ethpb.AggregateAttestationAndProofPQ, signature []byte) *ethpb.SignedAggregateHeaderPQ {
	return &ethpb.SignedAggregateHeaderPQ{Message: AggregateHeader(message), Signature: signature}
}

// TestVerifyAggregatorSignature checks that the aggregator signature covers the header, and through it every proof byte.
func TestVerifyAggregatorSignature(t *testing.T) {
	const slot = primitives.Slot(64)

	key, err := leanpq.XmssSecretKeyFromSeed([32]byte{0x01})
	require.NoError(t, err)
	defer key.Close()

	pubkey, err := key.PublicKey()
	require.NoError(t, err)

	domain := bytes.Repeat([]byte{0x04}, 32)
	message := testAggregateAndProof(slot, 200000)
	headerRoot, err := AggregateHeader(message).HashTreeRoot()
	require.NoError(t, err)
	signature := signAggregate(t, key, slot, headerRoot, domain)

	t.Run("valid", func(t *testing.T) {
		signed := signedHeader(message, signature)
		require.NoError(t, VerifyAggregatorSignature(pubkey[:], domain, signed))
	})

	t.Run("signature over the aggregate and proof root", func(t *testing.T) {
		messageRoot, err := message.HashTreeRoot()
		require.NoError(t, err)
		signed := signedHeader(message, signAggregate(t, key, slot, messageRoot, domain))
		require.ErrorIs(t, VerifyAggregatorSignature(pubkey[:], domain, signed), ErrInvalidXMSSSignature)
	})

	t.Run("changed proof byte", func(t *testing.T) {
		changed := proto.Clone(message).(*ethpb.AggregateAttestationAndProofPQ)
		changed.Proof[len(changed.Proof)-1] ^= 1
		signed := signedHeader(changed, signature)
		require.ErrorIs(t, VerifyAggregatorSignature(pubkey[:], domain, signed), ErrInvalidXMSSSignature)
	})

	t.Run("other domain", func(t *testing.T) {
		signed := signedHeader(message, signature)
		require.ErrorIs(t, VerifyAggregatorSignature(pubkey[:], bytes.Repeat([]byte{0x05}, 32), signed), ErrInvalidXMSSSignature)
	})
}
