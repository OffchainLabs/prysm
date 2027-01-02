package kv

import (
	"bytes"
	"context"

	"github.com/OffchainLabs/methodical-ssz/ssz"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/db/iface"
	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	"github.com/OffchainLabs/prysm/v7/monitoring/tracing/trace"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/golang/snappy"
	"github.com/pkg/errors"
	bolt "go.etcd.io/bbolt"
)

// SaveExecutionPayloadEnvelope blinds and saves a signed execution payload envelope keyed by
// beacon block root. The envelope is stored in blinded form: the full execution payload is replaced
// with its block hash. The full payload can later be retrieved from the EL via
// engine_getPayloadBodiesByHash.
// A secondary index from BlockHash → BeaconBlockRoot is maintained so that
// envelopes can be looked up by execution block hash.
func (s *Store) SaveExecutionPayloadEnvelope(ctx context.Context, env interfaces.ROSignedExecutionPayloadEnvelope) error {
	_, span := trace.StartSpan(ctx, "BeaconDB.SaveExecutionPayloadEnvelope")
	defer span.End()

	if env == nil || env.IsNil() {
		return errors.New("cannot save nil execution payload envelope")
	}
	blinded, err := env.Blind()
	if err != nil {
		return errors.Wrap(err, "could not blind execution payload envelope")
	}
	enc, err := encodeBlindedEnvelope(blinded)
	if err != nil {
		return err
	}
	blockRoot := blinded.Envelope().BeaconBlockRoot()
	blockHash := blinded.Envelope().BlockHash()

	return s.db.Update(func(tx *bolt.Tx) error {
		if err := tx.Bucket(executionPayloadEnvelopesBucket).Put(blockRoot[:], enc); err != nil {
			return err
		}
		return tx.Bucket(executionPayloadEnvelopeBlockHashBucket).Put(blockHash[:], blockRoot[:])
	})
}

// SaveBlindedExecutionPayloadEnvelope saves an already-blinded signed execution payload envelope,
// performing the same primary and block-hash-index writes as SaveExecutionPayloadEnvelope.
// If an envelope is already stored for the same beacon block root, the existing entry is never
// overwritten: a byte-identical save is a no-op and a differing one reports a conflict.
func (s *Store) SaveBlindedExecutionPayloadEnvelope(ctx context.Context, env interfaces.ROSignedBlindedExecutionPayloadEnvelope) (iface.EnvelopeSaveOutcome, error) {
	_, span := trace.StartSpan(ctx, "BeaconDB.SaveBlindedExecutionPayloadEnvelope")
	defer span.End()

	if env == nil {
		return iface.EnvelopeSaveUnknown, errors.New("cannot save nil blinded execution payload envelope")
	}

	blockRoot := env.Envelope().BeaconBlockRoot()
	blockHash := env.Envelope().BlockHash()
	sszBytes, err := env.MarshalSSZ()
	if err != nil {
		return iface.EnvelopeSaveUnknown, errors.Wrap(err, "could not marshal blinded envelope")
	}

	outcome := iface.EnvelopeSaveUnknown
	err = s.db.Update(func(tx *bolt.Tx) error {
		bkt := tx.Bucket(executionPayloadEnvelopesBucket)
		if existing := bkt.Get(blockRoot[:]); existing != nil {
			// Compare decoded bytes rather than compressed bytes so the outcome does not
			// depend on the snappy encoder version that produced the stored entry.
			existingVersion, compressed := splitEnvelopeVersion(existing)
			dec, err := snappy.Decode(nil, compressed)
			if err != nil {
				return errors.Wrap(err, "could not snappy decode existing envelope")
			}
			if existingVersion == env.Envelope().Version() && bytes.Equal(dec, sszBytes) {
				outcome = iface.EnvelopeSaveByteIdentical
			} else {
				outcome = iface.EnvelopeSaveConflict
			}
			return nil
		}
		enc, err := compressEnvelope(env.Envelope().Version(), sszBytes)
		if err != nil {
			return err
		}
		if err := bkt.Put(blockRoot[:], enc); err != nil {
			return err
		}
		if err := tx.Bucket(executionPayloadEnvelopeBlockHashBucket).Put(blockHash[:], blockRoot[:]); err != nil {
			return err
		}
		outcome = iface.EnvelopeSaveInserted
		return nil
	})
	if err != nil {
		// A failed transaction is rolled back, so no outcome describes what was stored.
		return iface.EnvelopeSaveUnknown, err
	}
	return outcome, nil
}

// ExecutionPayloadEnvelope retrieves the blinded signed execution payload envelope by beacon block root.
func (s *Store) ExecutionPayloadEnvelope(ctx context.Context, blockRoot [32]byte) (interfaces.ROSignedBlindedExecutionPayloadEnvelope, error) {
	_, span := trace.StartSpan(ctx, "BeaconDB.ExecutionPayloadEnvelope")
	defer span.End()

	var enc []byte
	if err := s.db.View(func(tx *bolt.Tx) error {
		bkt := tx.Bucket(executionPayloadEnvelopesBucket)
		enc = bkt.Get(blockRoot[:])
		return nil
	}); err != nil {
		return nil, err
	}
	if enc == nil {
		return nil, errors.Wrap(ErrNotFound, "execution payload envelope not found")
	}
	return decodeBlindedEnvelope(enc)
}

// ExecutionPayloadEnvelopeByBlockHash retrieves the blinded signed execution payload envelope
// by execution block hash. It uses the secondary BlockHash → BeaconBlockRoot index and then
// fetches the envelope from the primary bucket.
func (s *Store) ExecutionPayloadEnvelopeByBlockHash(ctx context.Context, blockHash [32]byte) (interfaces.ROSignedBlindedExecutionPayloadEnvelope, error) {
	_, span := trace.StartSpan(ctx, "BeaconDB.ExecutionPayloadEnvelopeByBlockHash")
	defer span.End()

	var enc []byte
	if err := s.db.View(func(tx *bolt.Tx) error {
		blockRoot := tx.Bucket(executionPayloadEnvelopeBlockHashBucket).Get(blockHash[:])
		if blockRoot == nil {
			return nil
		}
		enc = tx.Bucket(executionPayloadEnvelopesBucket).Get(blockRoot)
		return nil
	}); err != nil {
		return nil, err
	}
	if enc == nil {
		return nil, errors.Wrap(ErrNotFound, "execution payload envelope not found for block hash")
	}
	return decodeBlindedEnvelope(enc)
}

// HasExecutionPayloadEnvelope checks whether an execution payload envelope exists for the given beacon block root.
func (s *Store) HasExecutionPayloadEnvelope(ctx context.Context, blockRoot [32]byte) bool {
	_, span := trace.StartSpan(ctx, "BeaconDB.HasExecutionPayloadEnvelope")
	defer span.End()

	var exists bool
	if err := s.db.View(func(tx *bolt.Tx) error {
		bkt := tx.Bucket(executionPayloadEnvelopesBucket)
		exists = bkt.Get(blockRoot[:]) != nil
		return nil
	}); err != nil {
		return false
	}
	return exists
}

// DeleteExecutionPayloadEnvelope removes a signed execution payload envelope by beacon block root
// and cleans up the BlockHash index entry.
func (s *Store) DeleteExecutionPayloadEnvelope(ctx context.Context, blockRoot [32]byte) error {
	_, span := trace.StartSpan(ctx, "BeaconDB.DeleteExecutionPayloadEnvelope")
	defer span.End()

	return s.db.Update(func(tx *bolt.Tx) error {
		bkt := tx.Bucket(executionPayloadEnvelopesBucket)
		// Read the existing entry to find the BlockHash for index cleanup.
		enc := bkt.Get(blockRoot[:])
		if enc != nil {
			blinded, err := decodeBlindedEnvelope(enc)
			if err == nil {
				blockHash := blinded.Envelope().BlockHash()
				if err := tx.Bucket(executionPayloadEnvelopeBlockHashBucket).Delete(blockHash[:]); err != nil {
					return err
				}
			}
		}
		return bkt.Delete(blockRoot[:])
	})
}

// encodeBlindedEnvelope SSZ-encodes and snappy-compresses a blinded envelope for storage.
func encodeBlindedEnvelope(env interfaces.ROSignedBlindedExecutionPayloadEnvelope) ([]byte, error) {
	sszBytes, err := env.MarshalSSZ()
	if err != nil {
		return nil, errors.Wrap(err, "could not marshal blinded envelope")
	}
	return compressEnvelope(env.Envelope().Version(), sszBytes)
}

// compressEnvelope prefixes the compressed envelope with its fork key from Heze. A Gloas entry has
// no prefix: it is a snappy block, which starts with the varint of an uncompressed length of over
// 127 bytes, so its first byte has the high bit set and cannot be mistaken for a fork key.
func compressEnvelope(v int, sszBytes []byte) ([]byte, error) {
	compressed := snappy.Encode(nil, sszBytes)
	switch v {
	case version.Gloas:
		return compressed, nil
	case version.Heze:
		return append(bytes.Clone(hezeKey), compressed...), nil
	case version.Izar:
		return append(bytes.Clone(izarKey), compressed...), nil
	default:
		return nil, errors.Errorf("no storage format for a %s envelope", version.String(v))
	}
}

func splitEnvelopeVersion(enc []byte) (int, []byte) {
	if hasHezeKey(enc) {
		return version.Heze, enc[len(hezeKey):]
	}
	if hasIzarKey(enc) {
		return version.Izar, enc[len(izarKey):]
	}
	return version.Gloas, enc
}

// decodeBlindedEnvelope snappy-decompresses and SSZ-decodes a blinded envelope from storage.
func decodeBlindedEnvelope(enc []byte) (interfaces.ROSignedBlindedExecutionPayloadEnvelope, error) {
	v, compressed := splitEnvelopeVersion(enc)
	dec, err := snappy.Decode(nil, compressed)
	if err != nil {
		return nil, errors.Wrap(err, "could not snappy decode envelope")
	}
	var blinded ssz.Unmarshaler
	switch v {
	case version.Izar:
		blinded = &ethpb.SignedBlindedExecutionPayloadEnvelopeIzar{}
	case version.Heze:
		blinded = &ethpb.SignedBlindedExecutionPayloadEnvelopeHeze{}
	default:
		blinded = &ethpb.SignedBlindedExecutionPayloadEnvelope{}
	}
	if err := blinded.UnmarshalSSZ(dec); err != nil {
		return nil, errors.Wrap(err, "could not unmarshal blinded envelope")
	}
	return blocks.WrappedROSignedBlindedExecutionPayloadEnvelope(blinded)
}
