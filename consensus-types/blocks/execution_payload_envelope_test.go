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
	"github.com/OffchainLabs/prysm/v7/testing/assert"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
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

func TestExecutionPayloadEnvelope_BuilderExitsAreCopies(t *testing.T) {
	message := validExecutionPayloadEnvelope()
	message.ExecutionRequests.BuilderExits = []*enginev1.BuilderExitRequest{
		{SourceAddress: bytes.Repeat([]byte{0x0C}, 20), Pubkey: bytes.Repeat([]byte{0x0D}, 48)},
	}
	full, err := blocks.WrappedROSignedExecutionPayloadEnvelope(&ethpb.SignedExecutionPayloadEnvelope{
		Message:   message,
		Signature: bytes.Repeat([]byte{0xEE}, 96),
	})
	require.NoError(t, err)
	env, err := full.Envelope()
	require.NoError(t, err)
	blinded, err := full.Blind()
	require.NoError(t, err)
	want, err := env.ExecutionRequestsRoot()
	require.NoError(t, err)

	for _, e := range []interfaces.ROBlindedExecutionPayloadEnvelope{env, blinded.Envelope()} {
		exits := e.BuilderExits()
		require.Equal(t, 1, len(exits))
		exits[0].SourceAddress[0] = 0xFF
		exits[0].Pubkey[0] = 0xFF
		exits[0] = nil

		exits = e.BuilderExits()
		require.DeepEqual(t, bytes.Repeat([]byte{0x0C}, 20), exits[0].SourceAddress)
		require.DeepEqual(t, bytes.Repeat([]byte{0x0D}, 48), exits[0].Pubkey)
		got, err := e.ExecutionRequestsRoot()
		require.NoError(t, err)
		require.Equal(t, want, got)
	}
}

func TestSignedExecutionPayloadEnvelope_BlindAndUnblind(t *testing.T) {
	signed := &ethpb.SignedExecutionPayloadEnvelope{
		Message:   validExecutionPayloadEnvelope(),
		Signature: bytes.Repeat([]byte{0xEE}, 96),
	}
	full, err := blocks.WrappedROSignedExecutionPayloadEnvelope(signed)
	require.NoError(t, err)
	env, err := full.Envelope()
	require.NoError(t, err)

	blinded, err := full.Blind()
	require.NoError(t, err)
	msg := blinded.Envelope()
	require.Equal(t, true, msg.IsBlinded())
	require.Equal(t, env.BlockHash(), msg.BlockHash())
	require.Equal(t, env.ParentBlockHash(), msg.ParentBlockHash())
	require.Equal(t, [32]byte(signed.Message.Payload.ParentHash), msg.ParentBlockHash())
	require.Equal(t, env.Slot(), msg.Slot())
	require.Equal(t, env.BuilderIndex(), msg.BuilderIndex())
	require.Equal(t, env.BeaconBlockRoot(), msg.BeaconBlockRoot())
	require.Equal(t, env.ParentBeaconBlockRoot(), msg.ParentBeaconBlockRoot())
	require.DeepEqual(t, env.ExecutionRequests(), msg.ExecutionRequests())

	encoded, err := blinded.MarshalSSZ()
	require.NoError(t, err)
	require.Equal(t, blinded.SizeSSZ(), len(encoded))
	decoded := &ethpb.SignedBlindedExecutionPayloadEnvelope{}
	require.NoError(t, decoded.UnmarshalSSZ(encoded))
	restored, err := blocks.WrappedROSignedBlindedExecutionPayloadEnvelope(decoded)
	require.NoError(t, err)

	unblinded, err := restored.Unblind(signed.Message.Payload)
	require.NoError(t, err)
	want, err := full.MarshalSSZ()
	require.NoError(t, err)
	got, err := unblinded.MarshalSSZ()
	require.NoError(t, err)
	require.DeepEqual(t, want, got)
	require.Equal(t, full.SizeSSZ(), len(got))

	_, err = restored.Unblind(nil)
	require.ErrorIs(t, err, consensus_types.ErrNilObjectWrapped)
	other := validExecutionPayloadEnvelope().Payload
	other.BlockHash = bytes.Repeat([]byte{0x77}, 32)
	_, err = restored.Unblind(other)
	require.ErrorContains(t, "does not match the envelope block hash", err)
}

func TestWrappedROExecutionPayloadEnvelope_Invalid(t *testing.T) {
	tests := map[string]func(*ethpb.ExecutionPayloadEnvelope){
		"payload":                  func(e *ethpb.ExecutionPayloadEnvelope) { e.Payload = nil },
		"execution requests":       func(e *ethpb.ExecutionPayloadEnvelope) { e.ExecutionRequests = nil },
		"block hash":               func(e *ethpb.ExecutionPayloadEnvelope) { e.Payload.BlockHash = e.Payload.BlockHash[:31] },
		"parent hash":              func(e *ethpb.ExecutionPayloadEnvelope) { e.Payload.ParentHash = nil },
		"beacon block root":        func(e *ethpb.ExecutionPayloadEnvelope) { e.BeaconBlockRoot = e.BeaconBlockRoot[:31] },
		"parent beacon block root": func(e *ethpb.ExecutionPayloadEnvelope) { e.ParentBeaconBlockRoot = nil },
	}
	for name, breakIt := range tests {
		t.Run(name, func(t *testing.T) {
			e := validExecutionPayloadEnvelope()
			breakIt(e)
			_, err := blocks.WrappedROExecutionPayloadEnvelope(e)
			require.ErrorIs(t, err, consensus_types.ErrNilObjectWrapped)
		})
	}
}

func TestWrappedROSignedBlindedExecutionPayloadEnvelope_Invalid(t *testing.T) {
	valid := func() *ethpb.SignedBlindedExecutionPayloadEnvelope {
		return &ethpb.SignedBlindedExecutionPayloadEnvelope{
			Message: &ethpb.BlindedExecutionPayloadEnvelope{
				BlockHash:             bytes.Repeat([]byte{1}, 32),
				ExecutionRequests:     &enginev1.ExecutionRequestsGloas{},
				BeaconBlockRoot:       bytes.Repeat([]byte{2}, 32),
				ParentBlockHash:       bytes.Repeat([]byte{3}, 32),
				ParentBeaconBlockRoot: bytes.Repeat([]byte{4}, 32),
			},
			Signature: bytes.Repeat([]byte{5}, 96),
		}
	}
	_, err := blocks.WrappedROSignedBlindedExecutionPayloadEnvelope(valid())
	require.NoError(t, err)

	tests := map[string]func(*ethpb.SignedBlindedExecutionPayloadEnvelope){
		"signature":                func(s *ethpb.SignedBlindedExecutionPayloadEnvelope) { s.Signature = s.Signature[:95] },
		"message":                  func(s *ethpb.SignedBlindedExecutionPayloadEnvelope) { s.Message = nil },
		"execution requests":       func(s *ethpb.SignedBlindedExecutionPayloadEnvelope) { s.Message.ExecutionRequests = nil },
		"block hash":               func(s *ethpb.SignedBlindedExecutionPayloadEnvelope) { s.Message.BlockHash = nil },
		"parent block hash":        func(s *ethpb.SignedBlindedExecutionPayloadEnvelope) { s.Message.ParentBlockHash = nil },
		"beacon block root":        func(s *ethpb.SignedBlindedExecutionPayloadEnvelope) { s.Message.BeaconBlockRoot = nil },
		"parent beacon block root": func(s *ethpb.SignedBlindedExecutionPayloadEnvelope) { s.Message.ParentBeaconBlockRoot = nil },
	}
	for name, breakIt := range tests {
		t.Run(name, func(t *testing.T) {
			s := valid()
			breakIt(s)
			_, err := blocks.WrappedROSignedBlindedExecutionPayloadEnvelope(s)
			require.ErrorIs(t, err, consensus_types.ErrNilObjectWrapped)
		})
	}
	_, err = blocks.WrappedROSignedBlindedExecutionPayloadEnvelope(nil)
	require.ErrorIs(t, err, consensus_types.ErrNilObjectWrapped)
}
