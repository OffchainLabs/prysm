package kv

import (
	"context"
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/db/iface"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/testing/assert"
	"github.com/OffchainLabs/prysm/v7/testing/require"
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

func wrappedEnvelope(t *testing.T, env *ethpb.SignedExecutionPayloadEnvelope) interfaces.ROSignedExecutionPayloadEnvelope {
	t.Helper()
	wrapped, err := blocks.WrappedROSignedExecutionPayloadEnvelope(env)
	require.NoError(t, err)
	return wrapped
}

func blindedEnvelope(t *testing.T, env *ethpb.SignedExecutionPayloadEnvelope) interfaces.ROSignedBlindedExecutionPayloadEnvelope {
	t.Helper()
	blinded, err := wrappedEnvelope(t, env).Blind()
	require.NoError(t, err)
	return blinded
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
	require.NoError(t, db.SaveExecutionPayloadEnvelope(ctx, wrappedEnvelope(t, env)))

	// Should exist now.
	assert.Equal(t, true, db.HasExecutionPayloadEnvelope(ctx, blockRoot))

	// Load and verify it's blinded.
	loaded, err := db.ExecutionPayloadEnvelope(ctx, blockRoot)
	require.NoError(t, err)

	// Verify metadata is preserved.
	msg := loaded.Envelope()
	assert.Equal(t, primitives.Slot(env.Message.Payload.SlotNumber), msg.Slot())
	assert.Equal(t, env.Message.BuilderIndex, msg.BuilderIndex())
	assert.Equal(t, blockRoot, msg.BeaconBlockRoot())
	full, err := loaded.Unblind(env.Message.Payload)
	require.NoError(t, err)
	assert.Equal(t, bytesutil.ToBytes96(env.Signature), full.Signature())

	// BlockHash should be the payload's block hash (not a hash tree root).
	assert.Equal(t, bytesutil.ToBytes32(env.Message.Payload.BlockHash), msg.BlockHash())
	assert.Equal(t, bytesutil.ToBytes32(env.Message.Payload.ParentHash), msg.ParentBlockHash())
}

func TestStore_DeleteExecutionPayloadEnvelope(t *testing.T) {
	db := setupDB(t)
	ctx := context.Background()
	env := testEnvelope(t)
	blockRoot := bytesutil.ToBytes32(env.Message.BeaconBlockRoot)

	require.NoError(t, db.SaveExecutionPayloadEnvelope(ctx, wrappedEnvelope(t, env)))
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

func TestCompressEnvelope_UnknownVersion(t *testing.T) {
	_, err := compressEnvelope(version.Izar+1, []byte{1})
	require.ErrorContains(t, "no storage format", err)
	_, err = compressEnvelope(version.Fulu, []byte{1})
	require.ErrorContains(t, "no storage format", err)
}

func TestStore_ExecutionPayloadEnvelopeByBlockHash(t *testing.T) {
	db := setupDB(t)
	ctx := context.Background()
	env := testEnvelope(t)
	blockHash := bytesutil.ToBytes32(env.Message.Payload.BlockHash)

	// Save envelope — should populate both primary and BlockHash index.
	require.NoError(t, db.SaveExecutionPayloadEnvelope(ctx, wrappedEnvelope(t, env)))

	// Look up by block hash.
	loaded, err := db.ExecutionPayloadEnvelopeByBlockHash(ctx, blockHash)
	require.NoError(t, err)
	assert.Equal(t, primitives.Slot(env.Message.Payload.SlotNumber), loaded.Envelope().Slot())
	assert.Equal(t, blockHash, loaded.Envelope().BlockHash())
	assert.Equal(t, bytesutil.ToBytes32(env.Message.Payload.ParentHash), loaded.Envelope().ParentBlockHash())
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

	require.NoError(t, db.SaveExecutionPayloadEnvelope(ctx, wrappedEnvelope(t, env)))

	// Verify BlockHash lookup works before delete.
	_, err := db.ExecutionPayloadEnvelopeByBlockHash(ctx, blockHash)
	require.NoError(t, err)

	// Delete should clean up both buckets.
	require.NoError(t, db.DeleteExecutionPayloadEnvelope(ctx, blockRoot))

	_, err = db.ExecutionPayloadEnvelopeByBlockHash(ctx, blockHash)
	require.ErrorContains(t, "not found", err)
}

func TestStore_SaveBlindedExecutionPayloadEnvelope_Outcomes(t *testing.T) {
	db := setupDB(t)
	ctx := context.Background()
	env := testEnvelope(t)
	blinded := blindedEnvelope(t, env)
	blockRoot := bytesutil.ToBytes32(env.Message.BeaconBlockRoot)
	blockHash := bytesutil.ToBytes32(env.Message.Payload.BlockHash)

	// First save inserts and writes both the primary entry and the block hash index.
	outcome, err := db.SaveBlindedExecutionPayloadEnvelope(ctx, blinded)
	require.NoError(t, err)
	require.Equal(t, iface.EnvelopeSaveInserted, outcome)
	require.Equal(t, true, db.HasExecutionPayloadEnvelope(ctx, blockRoot))
	byHash, err := db.ExecutionPayloadEnvelopeByBlockHash(ctx, blockHash)
	require.NoError(t, err)
	require.Equal(t, blinded.Envelope().BlockHash(), byHash.Envelope().BlockHash())

	// Saving the identical envelope again is a no-op.
	outcome, err = db.SaveBlindedExecutionPayloadEnvelope(ctx, blinded)
	require.NoError(t, err)
	require.Equal(t, iface.EnvelopeSaveByteIdentical, outcome)

	// A differing envelope for the same block root reports a conflict and keeps the original.
	conflicting := testEnvelope(t)
	conflicting.Message.BuilderIndex++
	outcome, err = db.SaveBlindedExecutionPayloadEnvelope(ctx, blindedEnvelope(t, conflicting))
	require.NoError(t, err)
	require.Equal(t, iface.EnvelopeSaveConflict, outcome)
	stored, err := db.ExecutionPayloadEnvelope(ctx, blockRoot)
	require.NoError(t, err)
	require.Equal(t, blinded.Envelope().BuilderIndex(), stored.Envelope().BuilderIndex())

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
	require.NoError(t, db.SaveExecutionPayloadEnvelope(ctx, wrappedEnvelope(t, env)))
	outcome, err := db.SaveBlindedExecutionPayloadEnvelope(ctx, blindedEnvelope(t, env))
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

func testEnvelopeHeze(t *testing.T) *ethpb.SignedExecutionPayloadEnvelopeHeze {
	t.Helper()
	gloas := testEnvelope(t)
	requests := gloas.Message.ExecutionRequests.Heze()
	requests.ValidatorPqRegistrations = []*enginev1.ValidatorPQRegistrationRequest{{
		SourceAddress:   bytesutil.PadTo([]byte("address"), 20),
		ValidatorPubkey: bytesutil.PadTo([]byte("pubkey"), 48),
		PqData:          bytesutil.PadTo([]byte("pq"), 80),
		SweepThreshold:  []byte{1, 0},
	}}
	return &ethpb.SignedExecutionPayloadEnvelopeHeze{
		Message: &ethpb.ExecutionPayloadEnvelopeHeze{
			Payload:               gloas.Message.Payload,
			ExecutionRequests:     requests,
			BuilderIndex:          gloas.Message.BuilderIndex,
			BeaconBlockRoot:       bytesutil.PadTo([]byte("hezeroot"), 32),
			ParentBeaconBlockRoot: gloas.Message.ParentBeaconBlockRoot,
		},
		Signature: gloas.Signature,
	}
}

func TestStore_ExecutionPayloadEnvelope_Heze(t *testing.T) {
	db := setupDB(t)
	ctx := context.Background()
	env := testEnvelopeHeze(t)
	wrapped, err := blocks.WrappedROSignedExecutionPayloadEnvelope(env)
	require.NoError(t, err)
	blockRoot := bytesutil.ToBytes32(env.Message.BeaconBlockRoot)
	blockHash := bytesutil.ToBytes32(env.Message.Payload.BlockHash)
	gloas := testEnvelope(t)
	gloasRoot := bytesutil.ToBytes32(gloas.Message.BeaconBlockRoot)

	require.NoError(t, db.SaveExecutionPayloadEnvelope(ctx, wrapped))
	require.NoError(t, db.SaveExecutionPayloadEnvelope(ctx, wrappedEnvelope(t, gloas)))

	loaded, err := db.ExecutionPayloadEnvelope(ctx, blockRoot)
	require.NoError(t, err)
	require.Equal(t, version.Heze, loaded.Envelope().Version())
	requests, ok := loaded.Envelope().ExecutionRequests().(*enginev1.ExecutionRequestsHeze)
	require.Equal(t, true, ok)
	require.Equal(t, 1, len(requests.ValidatorPqRegistrations))
	full, err := loaded.Unblind(env.Message.Payload)
	require.NoError(t, err)
	require.DeepEqual(t, env, full.Proto())

	loadedGloas, err := db.ExecutionPayloadEnvelope(ctx, gloasRoot)
	require.NoError(t, err)
	require.Equal(t, version.Gloas, loadedGloas.Envelope().Version())

	// Both envelopes share a payload, so the block hash index points at the one saved last.
	byHash, err := db.ExecutionPayloadEnvelopeByBlockHash(ctx, blockHash)
	require.NoError(t, err)
	require.Equal(t, gloasRoot, byHash.Envelope().BeaconBlockRoot())

	blinded, err := wrapped.Blind()
	require.NoError(t, err)
	outcome, err := db.SaveBlindedExecutionPayloadEnvelope(ctx, blinded)
	require.NoError(t, err)
	require.Equal(t, iface.EnvelopeSaveByteIdentical, outcome)

	require.NoError(t, db.DeleteExecutionPayloadEnvelope(ctx, blockRoot))
	require.Equal(t, false, db.HasExecutionPayloadEnvelope(ctx, blockRoot))
	outcome, err = db.SaveBlindedExecutionPayloadEnvelope(ctx, blinded)
	require.NoError(t, err)
	require.Equal(t, iface.EnvelopeSaveInserted, outcome)
	loaded, err = db.ExecutionPayloadEnvelope(ctx, blockRoot)
	require.NoError(t, err)
	require.Equal(t, version.Heze, loaded.Envelope().Version())
}

func TestEnvelopeVersionKey(t *testing.T) {
	gloas, err := encodeBlindedEnvelope(blindedEnvelope(t, testEnvelope(t)))
	require.NoError(t, err)
	v, compressed := splitEnvelopeVersion(gloas)
	require.Equal(t, version.Gloas, v)
	require.DeepEqual(t, gloas, compressed)
	require.Equal(t, true, gloas[0] >= 0x80)

	wrapped, err := blocks.WrappedROSignedExecutionPayloadEnvelope(testEnvelopeHeze(t))
	require.NoError(t, err)
	blinded, err := wrapped.Blind()
	require.NoError(t, err)
	heze, err := encodeBlindedEnvelope(blinded)
	require.NoError(t, err)
	require.DeepEqual(t, hezeKey, heze[:len(hezeKey)])
	v, compressed = splitEnvelopeVersion(heze)
	require.Equal(t, version.Heze, v)
	require.DeepEqual(t, heze[len(hezeKey):], compressed)
}

func testEnvelopeIzar(t *testing.T) *ethpb.SignedExecutionPayloadEnvelopeIzar {
	t.Helper()
	gloas := testEnvelope(t)
	return &ethpb.SignedExecutionPayloadEnvelopeIzar{
		Message: &ethpb.ExecutionPayloadEnvelopeIzar{
			Payload: gloas.Message.Payload,
			ExecutionRequests: &enginev1.ExecutionRequestsIzar{
				BuilderExits: []*enginev1.BuilderExitRequest{{
					SourceAddress: bytesutil.PadTo([]byte("address"), 20),
					Pubkey:        bytesutil.PadTo([]byte("pubkey"), 48),
				}},
			},
			BuilderIndex:          gloas.Message.BuilderIndex,
			BeaconBlockRoot:       bytesutil.PadTo([]byte("izarroot"), 32),
			ParentBeaconBlockRoot: gloas.Message.ParentBeaconBlockRoot,
		},
		Signature: bytesutil.PadTo([]byte("xmss"), fieldparams.XMSSSignatureLength),
	}
}

func TestStore_ExecutionPayloadEnvelope_Izar(t *testing.T) {
	db := setupDB(t)
	ctx := context.Background()
	env := testEnvelopeIzar(t)
	wrapped, err := blocks.WrappedROSignedExecutionPayloadEnvelope(env)
	require.NoError(t, err)
	blockRoot := bytesutil.ToBytes32(env.Message.BeaconBlockRoot)
	blockHash := bytesutil.ToBytes32(env.Message.Payload.BlockHash)

	require.NoError(t, db.SaveExecutionPayloadEnvelope(ctx, wrapped))

	loaded, err := db.ExecutionPayloadEnvelope(ctx, blockRoot)
	require.NoError(t, err)
	require.Equal(t, version.Izar, loaded.Envelope().Version())
	full, err := loaded.Unblind(env.Message.Payload)
	require.NoError(t, err)
	require.DeepEqual(t, env, full.Proto())

	byHash, err := db.ExecutionPayloadEnvelopeByBlockHash(ctx, blockHash)
	require.NoError(t, err)
	require.Equal(t, blockRoot, byHash.Envelope().BeaconBlockRoot())

	blinded, err := wrapped.Blind()
	require.NoError(t, err)
	outcome, err := db.SaveBlindedExecutionPayloadEnvelope(ctx, blinded)
	require.NoError(t, err)
	require.Equal(t, iface.EnvelopeSaveByteIdentical, outcome)

	require.NoError(t, db.DeleteExecutionPayloadEnvelope(ctx, blockRoot))
	require.Equal(t, false, db.HasExecutionPayloadEnvelope(ctx, blockRoot))
	_, err = db.ExecutionPayloadEnvelopeByBlockHash(ctx, blockHash)
	require.ErrorIs(t, err, ErrNotFound)
}

func TestEnvelopeVersionKey_Izar(t *testing.T) {
	wrapped, err := blocks.WrappedROSignedExecutionPayloadEnvelope(testEnvelopeIzar(t))
	require.NoError(t, err)
	blinded, err := wrapped.Blind()
	require.NoError(t, err)
	enc, err := encodeBlindedEnvelope(blinded)
	require.NoError(t, err)
	require.DeepEqual(t, izarKey, enc[:len(izarKey)])
	v, compressed := splitEnvelopeVersion(enc)
	require.Equal(t, version.Izar, v)
	require.DeepEqual(t, enc[len(izarKey):], compressed)
}
