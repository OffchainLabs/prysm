package kv

import (
	"bytes"
	"context"
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/db/iface"
	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/testing/assert"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"google.golang.org/protobuf/proto"
)

func testEnvelope(t *testing.T) *ethpb.SignedExecutionPayloadEnvelope {
	t.Helper()
	return &ethpb.SignedExecutionPayloadEnvelope{
		Message: &ethpb.ExecutionPayloadEnvelope{
			Payload: &enginev1.ExecutionPayloadGloas{
				ParentHash:    bytesutil.PadTo([]byte("parent"), 32),
				FeeRecipient:  bytesutil.PadTo([]byte("fee"), 20),
				StateRoot:     bytesutil.PadTo([]byte("stateroot"), 32),
				ReceiptsRoot:  bytesutil.PadTo([]byte("receipts"), 32),
				LogsBloom:     bytesutil.PadTo([]byte{}, 256),
				PrevRandao:    bytesutil.PadTo([]byte("randao"), 32),
				BlockNumber:   100,
				GasLimit:      30000000,
				GasUsed:       21000,
				Timestamp:     1000,
				ExtraData:     []byte("extra"),
				BaseFeePerGas: bytesutil.PadTo([]byte{1}, 32),
				BlockHash:     bytesutil.PadTo([]byte("blockhash"), 32),
				Transactions:  txList(t, []byte("tx1"), []byte("tx2")),
				Withdrawals:   []*enginev1.Withdrawal{{Index: 1, ValidatorIndex: 2, Address: bytesutil.PadTo([]byte("addr"), 20), Amount: 100}},
				BlobGasUsed:   131072,
				ExcessBlobGas: 0,
				SlotNumber:    99,
			},
			ExecutionRequests:     &enginev1.ExecutionRequestsGloas{},
			BuilderIndex:          primitives.BuilderIndex(42),
			BeaconBlockRoot:       bytesutil.PadTo([]byte("beaconroot"), 32),
			ParentBeaconBlockRoot: make([]byte, 32),
		},
		Signature: bytesutil.PadTo([]byte("sig"), 96),
	}
}

// wrapEnvelope wraps a signed Gloas envelope in the read-only interface.
func wrapEnvelope(t *testing.T, env *ethpb.SignedExecutionPayloadEnvelope) interfaces.ROSignedExecutionPayloadEnvelope {
	t.Helper()
	w, err := blocks.WrappedROSignedExecutionPayloadEnvelope(env)
	require.NoError(t, err)
	return w
}

// blindEnvelope blinds a signed Gloas envelope.
func blindEnvelope(t *testing.T, env *ethpb.SignedExecutionPayloadEnvelope) *ethpb.SignedBlindedExecutionPayloadEnvelope {
	t.Helper()
	blinded, err := BlindEnvelope(wrapEnvelope(t, env))
	require.NoError(t, err)
	return gloasBlinded(t, blinded)
}

// wrapBlinded wraps a signed blinded envelope proto of either fork in the read-only interface.
func wrapBlinded(t *testing.T, m proto.Message) interfaces.ROSignedBlindedExecutionPayloadEnvelope {
	t.Helper()
	w, err := blocks.WrappedROSignedBlindedExecutionPayloadEnvelope(m)
	require.NoError(t, err)
	return w
}

// gloasBlinded returns the Gloas proto of a signed blinded envelope.
func gloasBlinded(t *testing.T, w interfaces.ROSignedBlindedExecutionPayloadEnvelope) *ethpb.SignedBlindedExecutionPayloadEnvelope {
	t.Helper()
	pb, ok := w.Proto().(*ethpb.SignedBlindedExecutionPayloadEnvelope)
	require.Equal(t, true, ok)
	return pb
}

// hezeBlinded returns the Heze proto of a signed blinded envelope.
func hezeBlinded(t *testing.T, w interfaces.ROSignedBlindedExecutionPayloadEnvelope) *ethpb.SignedBlindedExecutionPayloadEnvelopeHeze {
	t.Helper()
	pb, ok := w.Proto().(*ethpb.SignedBlindedExecutionPayloadEnvelopeHeze)
	require.Equal(t, true, ok)
	return pb
}

// testEnvelopeHeze returns a signed Heze envelope with the fields of testEnvelope and the given omission claims.
func testEnvelopeHeze(t *testing.T, claims []*enginev1.OmissionClaim) interfaces.ROSignedExecutionPayloadEnvelope {
	t.Helper()
	env := testEnvelope(t)
	w, err := blocks.WrappedROSignedExecutionPayloadEnvelopeHeze(&ethpb.SignedExecutionPayloadEnvelopeHeze{
		Message:   blocks.ExecutionPayloadEnvelopeHezeFromGloas(env.Message, claims),
		Signature: env.Signature,
	})
	require.NoError(t, err)
	return w
}

func TestStore_SaveAndRetrieveExecutionPayloadEnvelope(t *testing.T) {
	db := setupDB(t)
	ctx := context.Background()
	env := testEnvelope(t)

	// Keyed by beacon block root.
	blockRoot := bytesutil.ToBytes32(env.Message.BeaconBlockRoot)

	// Initially should not exist.
	assert.Equal(t, false, db.HasExecutionPayloadEnvelope(ctx, blockRoot))

	// Save (always blinds internally).
	require.NoError(t, db.SaveExecutionPayloadEnvelope(ctx, wrapEnvelope(t, env)))

	// Should exist now.
	assert.Equal(t, true, db.HasExecutionPayloadEnvelope(ctx, blockRoot))

	// Load and verify it's blinded.
	loaded, err := db.ExecutionPayloadEnvelope(ctx, blockRoot)
	require.NoError(t, err)

	// Verify metadata is preserved.
	assert.Equal(t, primitives.Slot(env.Message.Payload.SlotNumber), gloasBlinded(t, loaded).Message.Slot)
	assert.Equal(t, env.Message.BuilderIndex, gloasBlinded(t, loaded).Message.BuilderIndex)
	assert.DeepEqual(t, env.Message.BeaconBlockRoot, gloasBlinded(t, loaded).Message.BeaconBlockRoot)
	assert.DeepEqual(t, env.Signature, gloasBlinded(t, loaded).Signature)

	// BlockHash should be the payload's block hash (not a hash tree root).
	assert.DeepEqual(t, env.Message.Payload.BlockHash, gloasBlinded(t, loaded).Message.BlockHash)
	assert.Equal(t, true, bytes.Equal(env.Message.Payload.ParentHash, gloasBlinded(t, loaded).Message.ParentBlockHash))
}

func TestStore_DeleteExecutionPayloadEnvelope(t *testing.T) {
	db := setupDB(t)
	ctx := context.Background()
	env := testEnvelope(t)
	blockRoot := bytesutil.ToBytes32(env.Message.BeaconBlockRoot)

	require.NoError(t, db.SaveExecutionPayloadEnvelope(ctx, wrapEnvelope(t, env)))
	assert.Equal(t, true, db.HasExecutionPayloadEnvelope(ctx, blockRoot))

	require.NoError(t, db.DeleteExecutionPayloadEnvelope(ctx, blockRoot))
	assert.Equal(t, false, db.HasExecutionPayloadEnvelope(ctx, blockRoot))
}

func TestStore_ExecutionPayloadEnvelope_NotFound(t *testing.T) {
	db := setupDB(t)
	ctx := context.Background()
	nonExistent := bytesutil.ToBytes32([]byte("nonexistent"))

	_, err := db.ExecutionPayloadEnvelope(ctx, nonExistent)
	require.ErrorContains(t, "not found", err)
}

func TestStore_SaveExecutionPayloadEnvelope_NilRejected(t *testing.T) {
	db := setupDB(t)
	ctx := context.Background()

	err := db.SaveExecutionPayloadEnvelope(ctx, nil)
	require.ErrorContains(t, "nil", err)
}

func TestStore_ExecutionPayloadEnvelopeByBlockHash(t *testing.T) {
	db := setupDB(t)
	ctx := context.Background()
	env := testEnvelope(t)
	blockHash := bytesutil.ToBytes32(env.Message.Payload.BlockHash)

	// Save envelope — should populate both primary and BlockHash index.
	require.NoError(t, db.SaveExecutionPayloadEnvelope(ctx, wrapEnvelope(t, env)))

	// Look up by block hash.
	loaded, err := db.ExecutionPayloadEnvelopeByBlockHash(ctx, blockHash)
	require.NoError(t, err)
	assert.Equal(t, primitives.Slot(env.Message.Payload.SlotNumber), gloasBlinded(t, loaded).Message.Slot)
	assert.DeepEqual(t, env.Message.Payload.BlockHash, gloasBlinded(t, loaded).Message.BlockHash)
	assert.Equal(t, true, bytes.Equal(env.Message.Payload.ParentHash, gloasBlinded(t, loaded).Message.ParentBlockHash))
}

func TestStore_ExecutionPayloadEnvelopeByBlockHash_NotFound(t *testing.T) {
	db := setupDB(t)
	ctx := context.Background()
	nonExistent := bytesutil.ToBytes32([]byte("nonexistent"))

	_, err := db.ExecutionPayloadEnvelopeByBlockHash(ctx, nonExistent)
	require.ErrorContains(t, "not found", err)
}

func TestStore_DeleteExecutionPayloadEnvelope_CleansBlockHashIndex(t *testing.T) {
	db := setupDB(t)
	ctx := context.Background()
	env := testEnvelope(t)
	blockRoot := bytesutil.ToBytes32(env.Message.BeaconBlockRoot)
	blockHash := bytesutil.ToBytes32(env.Message.Payload.BlockHash)

	require.NoError(t, db.SaveExecutionPayloadEnvelope(ctx, wrapEnvelope(t, env)))

	// Verify BlockHash lookup works before delete.
	_, err := db.ExecutionPayloadEnvelopeByBlockHash(ctx, blockHash)
	require.NoError(t, err)

	// Delete should clean up both buckets.
	require.NoError(t, db.DeleteExecutionPayloadEnvelope(ctx, blockRoot))

	_, err = db.ExecutionPayloadEnvelopeByBlockHash(ctx, blockHash)
	require.ErrorContains(t, "not found", err)
}

func TestBlindEnvelope_PreservesBlockHash(t *testing.T) {
	env := testEnvelope(t)

	blinded := blindEnvelope(t, env)

	// Should contain the block hash from the payload, not a hash tree root.
	assert.DeepEqual(t, env.Message.Payload.BlockHash, blinded.Message.BlockHash)
	assert.Equal(t, true, bytes.Equal(env.Message.Payload.ParentHash, blinded.Message.ParentBlockHash))

	// Metadata should be preserved.
	assert.Equal(t, env.Message.BuilderIndex, blinded.Message.BuilderIndex)
	assert.Equal(t, primitives.Slot(env.Message.Payload.SlotNumber), blinded.Message.Slot)
	assert.DeepEqual(t, env.Message.BeaconBlockRoot, blinded.Message.BeaconBlockRoot)
	assert.DeepEqual(t, env.Signature, blinded.Signature)
}

func TestBlindEnvelope_Heze(t *testing.T) {
	claims := []*enginev1.OmissionClaim{
		{TransactionHash: bytesutil.PadTo([]byte("tx1"), 32), EvaluationIndex: 3},
		{TransactionHash: bytesutil.PadTo([]byte("tx2"), 32), EvaluationIndex: 9},
	}

	t.Run("keeps omission claims", func(t *testing.T) {
		blinded, err := BlindEnvelope(testEnvelopeHeze(t, claims))
		require.NoError(t, err)
		require.Equal(t, version.Heze, blinded.Version())
		require.DeepSSZEqual(t, claims, hezeBlinded(t, blinded).Message.OmissionClaims)
		require.DeepEqual(t, testEnvelope(t).Message.Payload.BlockHash, hezeBlinded(t, blinded).Message.BlockHash)
	})

	t.Run("Gloas envelope gives the Gloas blinded form", func(t *testing.T) {
		blinded, err := BlindEnvelope(wrapEnvelope(t, testEnvelope(t)))
		require.NoError(t, err)
		require.Equal(t, version.Gloas, blinded.Version())
	})

	t.Run("save and load keeps omission claims", func(t *testing.T) {
		db := setupDB(t)
		ctx := context.Background()
		require.NoError(t, db.SaveExecutionPayloadEnvelope(ctx, testEnvelopeHeze(t, claims)))
		loaded, err := db.ExecutionPayloadEnvelope(ctx, bytesutil.ToBytes32(testEnvelope(t).Message.BeaconBlockRoot))
		require.NoError(t, err)
		require.Equal(t, version.Heze, loaded.Version())
		require.DeepSSZEqual(t, claims, hezeBlinded(t, loaded).Message.OmissionClaims)
	})

	t.Run("stored with the Heze key and found by block hash", func(t *testing.T) {
		db := setupDB(t)
		ctx := context.Background()
		require.NoError(t, db.SaveExecutionPayloadEnvelope(ctx, testEnvelopeHeze(t, claims)))
		blinded, err := BlindEnvelope(testEnvelopeHeze(t, claims))
		require.NoError(t, err)
		raw, err := blindedEnvelopeBytes(blinded)
		require.NoError(t, err)
		require.Equal(t, true, hasHezeKey(raw))
		loaded, err := db.ExecutionPayloadEnvelopeByBlockHash(ctx, bytesutil.ToBytes32(testEnvelope(t).Message.Payload.BlockHash))
		require.NoError(t, err)
		require.Equal(t, version.Heze, loaded.Version())
	})

	t.Run("blinded save matches the full save path", func(t *testing.T) {
		db := setupDB(t)
		ctx := context.Background()
		require.NoError(t, db.SaveExecutionPayloadEnvelope(ctx, testEnvelopeHeze(t, claims)))
		blinded, err := BlindEnvelope(testEnvelopeHeze(t, claims))
		require.NoError(t, err)
		outcome, err := db.SaveBlindedExecutionPayloadEnvelope(ctx, blinded)
		require.NoError(t, err)
		require.Equal(t, iface.EnvelopeSaveByteIdentical, outcome)
	})
}

func TestStore_SaveBlindedExecutionPayloadEnvelope_Outcomes(t *testing.T) {
	db := setupDB(t)
	ctx := context.Background()
	env := testEnvelope(t)
	blinded := blindEnvelope(t, env)
	blockRoot := bytesutil.ToBytes32(env.Message.BeaconBlockRoot)
	blockHash := bytesutil.ToBytes32(env.Message.Payload.BlockHash)

	// First save inserts and writes both the primary entry and the block hash index.
	outcome, err := db.SaveBlindedExecutionPayloadEnvelope(ctx, wrapBlinded(t, blinded))
	require.NoError(t, err)
	require.Equal(t, iface.EnvelopeSaveInserted, outcome)
	require.Equal(t, true, db.HasExecutionPayloadEnvelope(ctx, blockRoot))
	byHash, err := db.ExecutionPayloadEnvelopeByBlockHash(ctx, blockHash)
	require.NoError(t, err)
	require.DeepEqual(t, blinded.Message.BlockHash, gloasBlinded(t, byHash).Message.BlockHash)

	// Saving the identical envelope again is a no-op.
	outcome, err = db.SaveBlindedExecutionPayloadEnvelope(ctx, wrapBlinded(t, blinded))
	require.NoError(t, err)
	require.Equal(t, iface.EnvelopeSaveByteIdentical, outcome)

	// A differing envelope for the same block root reports a conflict and keeps the original.
	conflicting := blindEnvelope(t, testEnvelope(t))
	conflicting.Message.BuilderIndex++
	outcome, err = db.SaveBlindedExecutionPayloadEnvelope(ctx, wrapBlinded(t, conflicting))
	require.NoError(t, err)
	require.Equal(t, iface.EnvelopeSaveConflict, outcome)
	stored, err := db.ExecutionPayloadEnvelope(ctx, blockRoot)
	require.NoError(t, err)
	require.Equal(t, blinded.Message.BuilderIndex, gloasBlinded(t, stored).Message.BuilderIndex)

	// A failed save never reports an outcome that reads as success.
	outcome, err = db.SaveBlindedExecutionPayloadEnvelope(ctx, nil)
	require.NotNil(t, err)
	require.Equal(t, iface.EnvelopeSaveUnknown, outcome)
}

func TestStore_SaveBlindedExecutionPayloadEnvelope_MatchesFullSavePath(t *testing.T) {
	db := setupDB(t)
	ctx := context.Background()
	env := testEnvelope(t)
	blockRoot := bytesutil.ToBytes32(env.Message.BeaconBlockRoot)

	// Blinding and saving must be byte-identical to the full-envelope save path.
	require.NoError(t, db.SaveExecutionPayloadEnvelope(ctx, wrapEnvelope(t, env)))
	outcome, err := db.SaveBlindedExecutionPayloadEnvelope(ctx, wrapBlinded(t, blindEnvelope(t, env)))
	require.NoError(t, err)
	require.Equal(t, iface.EnvelopeSaveByteIdentical, outcome)
	require.Equal(t, true, db.HasExecutionPayloadEnvelope(ctx, blockRoot))
}

// txList builds a serialized transaction list from fixture transactions.
func txList(t *testing.T, txs ...[]byte) *enginev1.ProgressiveTransactionList {
	t.Helper()
	l, err := enginev1.NewProgressiveTransactionList(txs)
	require.NoError(t, err)
	return l
}
