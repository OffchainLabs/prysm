package blocks_test

import (
	"bytes"
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/signing"
	consensus_types "github.com/OffchainLabs/prysm/v7/consensus-types"
	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/testing/assert"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
	"google.golang.org/protobuf/proto"
)

func validExecutionPayloadEnvelope() *ethpb.ExecutionPayloadEnvelope {
	payload := &enginev1.ExecutionPayloadGloas{
		ParentHash:    bytes.Repeat([]byte{0x01}, 32),
		FeeRecipient:  bytes.Repeat([]byte{0x02}, 20),
		StateRoot:     bytes.Repeat([]byte{0x03}, 32),
		ReceiptsRoot:  bytes.Repeat([]byte{0x04}, 32),
		LogsBloom:     bytes.Repeat([]byte{0x05}, 256),
		PrevRandao:    bytes.Repeat([]byte{0x06}, 32),
		BlockNumber:   1,
		GasLimit:      2,
		GasUsed:       3,
		Timestamp:     4,
		BaseFeePerGas: bytes.Repeat([]byte{0x07}, 32),
		BlockHash:     bytes.Repeat([]byte{0x08}, 32),
		Transactions:  &enginev1.ProgressiveTransactionList{},
		Withdrawals:   []*enginev1.Withdrawal{},
		BlobGasUsed:   0,
		ExcessBlobGas: 0,
		SlotNumber:    9,
	}

	return &ethpb.ExecutionPayloadEnvelope{
		Payload: payload,
		ExecutionRequests: &enginev1.ExecutionRequestsGloas{
			Deposits: []*enginev1.DepositRequest{
				{
					Pubkey:                bytes.Repeat([]byte{0x09}, 48),
					WithdrawalCredentials: bytes.Repeat([]byte{0x0A}, 32),
					Signature:             bytes.Repeat([]byte{0x0B}, 96),
				},
			},
		},
		BuilderIndex:          10,
		BeaconBlockRoot:       bytes.Repeat([]byte{0xAA}, 32),
		ParentBeaconBlockRoot: bytes.Repeat([]byte{0xCC}, 32),
	}
}

func TestWrappedROExecutionPayloadEnvelope(t *testing.T) {
	t.Run("returns error on nil payload", func(t *testing.T) {
		invalid := validExecutionPayloadEnvelope()
		invalid.Payload = nil
		_, err := blocks.WrappedROExecutionPayloadEnvelope(invalid)
		require.Equal(t, consensus_types.ErrNilObjectWrapped, err)
	})

	t.Run("returns error on invalid beacon root length", func(t *testing.T) {
		invalid := validExecutionPayloadEnvelope()
		invalid.BeaconBlockRoot = []byte{0x01}
		_, err := blocks.WrappedROExecutionPayloadEnvelope(invalid)
		require.Equal(t, consensus_types.ErrNilObjectWrapped, err)
	})

	t.Run("wraps and exposes fields", func(t *testing.T) {
		env := validExecutionPayloadEnvelope()
		wrapped, err := blocks.WrappedROExecutionPayloadEnvelope(env)
		require.NoError(t, err)

		require.Equal(t, primitives.BuilderIndex(10), wrapped.BuilderIndex())
		require.Equal(t, primitives.Slot(9), wrapped.Slot())
		assert.DeepEqual(t, [32]byte(bytes.Repeat([]byte{0xAA}, 32)), wrapped.BeaconBlockRoot())

		reqs := wrapped.ExecutionRequests()
		require.NotNil(t, reqs)
		if len(reqs.Deposits) > 0 {
			reqs.Deposits[0].Pubkey[0] = 0xFF
			require.NotEqual(t, reqs.Deposits[0].Pubkey[0], env.ExecutionRequests.Deposits[0].Pubkey[0])
		}

		exec, err := wrapped.Execution()
		require.NoError(t, err)
		assert.DeepEqual(t, env.Payload.ParentHash, exec.ParentHash())

		require.Equal(t, false, wrapped.IsBlinded())
	})
}

func TestWrappedROSignedExecutionPayloadEnvelope(t *testing.T) {
	t.Run("returns error for invalid signature length", func(t *testing.T) {
		signed := &ethpb.SignedExecutionPayloadEnvelope{
			Message:   validExecutionPayloadEnvelope(),
			Signature: bytes.Repeat([]byte{0xAA}, 95),
		}
		_, err := blocks.WrappedROSignedExecutionPayloadEnvelope(signed)
		require.Equal(t, consensus_types.ErrNilObjectWrapped, err)
	})

	t.Run("returns error on nil envelope", func(t *testing.T) {
		_, err := blocks.WrappedROSignedExecutionPayloadEnvelope(nil)
		require.Equal(t, consensus_types.ErrNilObjectWrapped, err)
	})

	t.Run("returns error on nil message", func(t *testing.T) {
		signed := &ethpb.SignedExecutionPayloadEnvelope{
			Signature: bytes.Repeat([]byte{0xAA}, 96),
		}
		_, err := blocks.WrappedROSignedExecutionPayloadEnvelope(signed)
		require.Equal(t, consensus_types.ErrNilObjectWrapped, err)
	})

	t.Run("wraps and provides envelope/signing data", func(t *testing.T) {
		sig := bytes.Repeat([]byte{0xAB}, 96)
		signed := &ethpb.SignedExecutionPayloadEnvelope{
			Message:   validExecutionPayloadEnvelope(),
			Signature: sig,
		}

		wrapped, err := blocks.WrappedROSignedExecutionPayloadEnvelope(signed)
		require.NoError(t, err)

		gotSig := wrapped.Signature()
		assert.DeepEqual(t, [96]byte(sig), gotSig)

		env, err := wrapped.Envelope()
		require.NoError(t, err)
		assert.DeepEqual(t, [32]byte(bytes.Repeat([]byte{0xAA}, 32)), env.BeaconBlockRoot())

		domain := bytes.Repeat([]byte{0xCC}, 32)
		wantRoot, err := signing.ComputeSigningRoot(signed.Message, domain)
		require.NoError(t, err)
		gotRoot, err := wrapped.SigningRoot(domain)
		require.NoError(t, err)
		require.Equal(t, wantRoot, gotRoot)

		require.Equal(t, signed, wrapped.Proto())
	})
}

func gloasBlockWithBid(t *testing.T, parentRoot, parentBlockHash [32]byte) blocks.ROBlock {
	blk := util.NewBeaconBlockGloas()
	blk.Block.ParentRoot = parentRoot[:]
	blk.Block.Body.SignedExecutionPayloadBid.Message.ParentBlockHash = parentBlockHash[:]
	signed, err := blocks.NewSignedBeaconBlock(blk)
	require.NoError(t, err)
	ro, err := blocks.NewROBlock(signed)
	require.NoError(t, err)
	return ro
}

func signedEnvelopeFor(t *testing.T, beaconBlockRoot, blockHash [32]byte) interfaces.ROSignedExecutionPayloadEnvelope {
	env := validExecutionPayloadEnvelope()
	env.BeaconBlockRoot = beaconBlockRoot[:]
	env.Payload.BlockHash = blockHash[:]
	signed, err := blocks.WrappedROSignedExecutionPayloadEnvelope(&ethpb.SignedExecutionPayloadEnvelope{
		Message:   env,
		Signature: bytes.Repeat([]byte{0xAB}, 96),
	})
	require.NoError(t, err)
	return signed
}

func TestBlockBuiltOnParentEnvelope(t *testing.T) {
	blockHash, parentRoot := [32]byte{0xaa}, [32]byte{0x01}

	for _, test := range []struct {
		name          string
		envRoot       [32]byte
		blkParentHash [32]byte
		wantBuiltOn   bool
	}{
		{name: "matching beacon parent root and execution hash returns true", envRoot: parentRoot, blkParentHash: blockHash, wantBuiltOn: true},
		{name: "ancestor root with matching execution hash returns false", envRoot: [32]byte{0x02}, blkParentHash: blockHash},
		{name: "matching beacon parent root with different execution hash returns false", envRoot: parentRoot, blkParentHash: [32]byte{0xbb}},
	} {
		t.Run(test.name, func(t *testing.T) {
			env := signedEnvelopeFor(t, test.envRoot, blockHash)
			blk := gloasBlockWithBid(t, parentRoot, test.blkParentHash)
			builtOn, err := blocks.BlockBuiltOnParentEnvelope(env, blk)
			require.NoError(t, err)
			require.Equal(t, test.wantBuiltOn, builtOn)
		})
	}
}

func TestUnblindExecutionPayloadEnvelope(t *testing.T) {
	env := validExecutionPayloadEnvelope()
	sig := bytes.Repeat([]byte{0xdd}, 96)
	claims := []*enginev1.OmissionClaim{{TransactionHash: bytes.Repeat([]byte{0x0c}, 32), EvaluationIndex: 4}}
	gloas := &ethpb.SignedBlindedExecutionPayloadEnvelope{
		Message: &ethpb.BlindedExecutionPayloadEnvelope{
			BlockHash:             env.Payload.BlockHash,
			ExecutionRequests:     env.ExecutionRequests,
			BuilderIndex:          env.BuilderIndex,
			BeaconBlockRoot:       env.BeaconBlockRoot,
			Slot:                  primitives.Slot(env.Payload.SlotNumber),
			ParentBlockHash:       env.Payload.ParentHash,
			ParentBeaconBlockRoot: env.ParentBeaconBlockRoot,
		},
		Signature: sig,
	}
	heze := func(claims []*enginev1.OmissionClaim) *ethpb.SignedBlindedExecutionPayloadEnvelopeHeze {
		m := gloas.Message
		return &ethpb.SignedBlindedExecutionPayloadEnvelopeHeze{
			Message: &ethpb.BlindedExecutionPayloadEnvelopeHeze{
				BlockHash:             m.BlockHash,
				ExecutionRequests:     m.ExecutionRequests,
				BuilderIndex:          m.BuilderIndex,
				BeaconBlockRoot:       m.BeaconBlockRoot,
				Slot:                  m.Slot,
				ParentBlockHash:       m.ParentBlockHash,
				ParentBeaconBlockRoot: m.ParentBeaconBlockRoot,
				OmissionClaims:        claims,
			},
			Signature: sig,
		}
	}
	wrap := func(t *testing.T, m proto.Message) interfaces.ROSignedBlindedExecutionPayloadEnvelope {
		w, err := blocks.WrappedROSignedBlindedExecutionPayloadEnvelope(m)
		require.NoError(t, err)
		return w
	}

	t.Run("Gloas blinded envelope gives a Gloas envelope", func(t *testing.T) {
		got, err := blocks.UnblindExecutionPayloadEnvelope(wrap(t, gloas), env.Payload)
		require.NoError(t, err)
		require.Equal(t, version.Gloas, got.Version())
		pb, ok := got.Proto().(*ethpb.SignedExecutionPayloadEnvelope)
		require.Equal(t, true, ok)
		require.DeepEqual(t, env, pb.Message)
	})

	t.Run("Heze blinded envelope gives a Heze envelope with the claims", func(t *testing.T) {
		got, err := blocks.UnblindExecutionPayloadEnvelope(wrap(t, heze(claims)), env.Payload)
		require.NoError(t, err)
		require.Equal(t, version.Heze, got.Version())
		pb, ok := got.Proto().(*ethpb.SignedExecutionPayloadEnvelopeHeze)
		require.Equal(t, true, ok)
		require.DeepEqual(t, blocks.ExecutionPayloadEnvelopeHezeFromGloas(env, claims), pb.Message)
		e, err := got.Envelope()
		require.NoError(t, err)
		require.Equal(t, version.Heze, e.Version())
		require.DeepSSZEqual(t, claims, e.OmissionClaims())
	})

	t.Run("Heze envelope without stored claims has an empty list", func(t *testing.T) {
		got, err := blocks.UnblindExecutionPayloadEnvelope(wrap(t, heze(nil)), env.Payload)
		require.NoError(t, err)
		pb, ok := got.Proto().(*ethpb.SignedExecutionPayloadEnvelopeHeze)
		require.Equal(t, true, ok)
		require.NotNil(t, pb.Message.OmissionClaims)
		require.Equal(t, 0, len(pb.Message.OmissionClaims))
	})

	t.Run("nil blinded envelope", func(t *testing.T) {
		_, err := blocks.UnblindExecutionPayloadEnvelope(nil, env.Payload)
		require.ErrorIs(t, err, consensus_types.ErrNilObjectWrapped)
	})
}

func TestWrappedROSignedBlindedExecutionPayloadEnvelope(t *testing.T) {
	env := validExecutionPayloadEnvelope()
	sig := bytes.Repeat([]byte{0xdd}, 96)
	claims := []*enginev1.OmissionClaim{{TransactionHash: bytes.Repeat([]byte{0x0c}, 32), EvaluationIndex: 4}}
	heze := &ethpb.SignedBlindedExecutionPayloadEnvelopeHeze{
		Message: &ethpb.BlindedExecutionPayloadEnvelopeHeze{
			BlockHash:             env.Payload.BlockHash,
			ExecutionRequests:     env.ExecutionRequests,
			BuilderIndex:          env.BuilderIndex,
			BeaconBlockRoot:       env.BeaconBlockRoot,
			Slot:                  9,
			ParentBlockHash:       env.Payload.ParentHash,
			ParentBeaconBlockRoot: env.ParentBeaconBlockRoot,
			OmissionClaims:        claims,
		},
		Signature: sig,
	}

	t.Run("Heze getters", func(t *testing.T) {
		w, err := blocks.WrappedROSignedBlindedExecutionPayloadEnvelope(heze)
		require.NoError(t, err)
		require.Equal(t, version.Heze, w.Version())
		require.Equal(t, [96]byte(sig), w.Signature())
		e, err := w.Envelope()
		require.NoError(t, err)
		require.Equal(t, version.Heze, e.Version())
		require.Equal(t, true, e.IsBlinded())
		require.Equal(t, primitives.Slot(9), e.Slot())
		require.Equal(t, primitives.BuilderIndex(10), e.BuilderIndex())
		require.Equal(t, [32]byte(env.Payload.BlockHash), e.BlockHash())
		require.DeepSSZEqual(t, claims, e.OmissionClaims())
		// OmissionClaims returns a copy.
		e.OmissionClaims()[0].EvaluationIndex = 99
		require.Equal(t, uint64(4), e.OmissionClaims()[0].EvaluationIndex)
	})

	t.Run("Gloas envelope has no claims", func(t *testing.T) {
		w, err := blocks.WrappedROSignedBlindedExecutionPayloadEnvelope(&ethpb.SignedBlindedExecutionPayloadEnvelope{
			Message: &ethpb.BlindedExecutionPayloadEnvelope{
				BlockHash:             env.Payload.BlockHash,
				BeaconBlockRoot:       env.BeaconBlockRoot,
				ParentBeaconBlockRoot: env.ParentBeaconBlockRoot,
			},
			Signature: sig,
		})
		require.NoError(t, err)
		require.Equal(t, version.Gloas, w.Version())
		e, err := w.Envelope()
		require.NoError(t, err)
		require.Equal(t, version.Gloas, e.Version())
		require.Equal(t, 0, len(e.OmissionClaims()))
	})

	t.Run("invalid input", func(t *testing.T) {
		for _, m := range []proto.Message{
			nil,
			(*ethpb.SignedBlindedExecutionPayloadEnvelopeHeze)(nil),
			&ethpb.SignedBlindedExecutionPayloadEnvelopeHeze{Signature: sig},
			&ethpb.SignedBlindedExecutionPayloadEnvelopeHeze{Message: heze.Message},
			&ethpb.SignedBlindedExecutionPayloadEnvelope{Signature: sig},
			&ethpb.BeaconBlock{},
		} {
			_, err := blocks.WrappedROSignedBlindedExecutionPayloadEnvelope(m)
			require.ErrorIs(t, err, consensus_types.ErrNilObjectWrapped)
		}
	})
}

func TestWrappedROSignedExecutionPayloadEnvelopeHeze(t *testing.T) {
	claims := []*enginev1.OmissionClaim{{TransactionHash: bytes.Repeat([]byte{0x0c}, 32), EvaluationIndex: 4}}
	signed := &ethpb.SignedExecutionPayloadEnvelopeHeze{
		Message:   blocks.ExecutionPayloadEnvelopeHezeFromGloas(validExecutionPayloadEnvelope(), claims),
		Signature: bytes.Repeat([]byte{0xdd}, 96),
	}

	t.Run("getters", func(t *testing.T) {
		w, err := blocks.WrappedROSignedExecutionPayloadEnvelopeHeze(signed)
		require.NoError(t, err)
		require.Equal(t, version.Heze, w.Version())
		e, err := w.Envelope()
		require.NoError(t, err)
		require.Equal(t, primitives.BuilderIndex(10), e.BuilderIndex())
		require.Equal(t, primitives.Slot(9), e.Slot())
		require.DeepSSZEqual(t, claims, e.OmissionClaims())
		// OmissionClaims returns a copy.
		e.OmissionClaims()[0].EvaluationIndex = 99
		require.Equal(t, uint64(4), e.OmissionClaims()[0].EvaluationIndex)
	})

	t.Run("signing root covers the omission claims", func(t *testing.T) {
		w, err := blocks.WrappedROSignedExecutionPayloadEnvelopeHeze(signed)
		require.NoError(t, err)
		g, err := blocks.WrappedROSignedExecutionPayloadEnvelope(&ethpb.SignedExecutionPayloadEnvelope{Message: validExecutionPayloadEnvelope(), Signature: signed.Signature})
		require.NoError(t, err)
		domain := make([]byte, 32)
		hezeRoot, err := w.SigningRoot(domain)
		require.NoError(t, err)
		gloasRoot, err := g.SigningRoot(domain)
		require.NoError(t, err)
		require.NotEqual(t, gloasRoot, hezeRoot)
	})

	t.Run("ForVersion dispatches by type", func(t *testing.T) {
		w, err := blocks.WrappedROSignedExecutionPayloadEnvelopeForVersion(signed)
		require.NoError(t, err)
		require.Equal(t, version.Heze, w.Version())
		w, err = blocks.WrappedROSignedExecutionPayloadEnvelopeForVersion(&ethpb.SignedExecutionPayloadEnvelope{Message: validExecutionPayloadEnvelope(), Signature: signed.Signature})
		require.NoError(t, err)
		require.Equal(t, version.Gloas, w.Version())
		_, err = blocks.WrappedROSignedExecutionPayloadEnvelopeForVersion(&ethpb.BeaconBlock{})
		require.NotNil(t, err)
	})

	t.Run("nil message", func(t *testing.T) {
		_, err := blocks.WrappedROSignedExecutionPayloadEnvelopeHeze(&ethpb.SignedExecutionPayloadEnvelopeHeze{Signature: signed.Signature})
		require.ErrorIs(t, err, consensus_types.ErrNilObjectWrapped)
	})

	t.Run("HezeFromGloas with nil claims has an empty list", func(t *testing.T) {
		h := blocks.ExecutionPayloadEnvelopeHezeFromGloas(validExecutionPayloadEnvelope(), nil)
		require.NotNil(t, h.OmissionClaims)
		require.Equal(t, 0, len(h.OmissionClaims))
		require.Equal(t, true, blocks.ExecutionPayloadEnvelopeHezeFromGloas(nil, claims) == nil)
	})
}
