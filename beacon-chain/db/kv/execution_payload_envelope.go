package kv

import (
	"bytes"
	"context"
	"fmt"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/db/iface"
	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"

	"github.com/OffchainLabs/prysm/v7/monitoring/tracing/trace"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/golang/snappy"
	"github.com/pkg/errors"
	bolt "go.etcd.io/bbolt"
	"google.golang.org/protobuf/proto"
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

	blinded, err := BlindEnvelope(env)
	if err != nil {
		return fmt.Errorf("failed to blind envelope: %w", err)
	}
	e, err := blinded.Envelope()
	if err != nil {
		return fmt.Errorf("failed to get envelope from blinded: %w", err)
	}
	blockRoot := e.BeaconBlockRoot()
	blockHash := e.BlockHash()

	raw, err := blindedEnvelopeBytes(blinded)
	if err != nil {
		return fmt.Errorf("failed to get blinded envelope bytes: %w", err)
	}
	enc := snappy.Encode(nil, raw)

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

	if env == nil || env.IsNil() {
		return iface.EnvelopeSaveUnknown, errors.New("cannot save nil blinded execution payload envelope")
	}
	e, err := env.Envelope()
	if err != nil {
		return iface.EnvelopeSaveUnknown, fmt.Errorf("failed to get envelope from blinded: %w", err)
	}
	blockRoot := e.BeaconBlockRoot()
	blockHash := e.BlockHash()
	sszBytes, err := blindedEnvelopeBytes(env)
	if err != nil {
		return iface.EnvelopeSaveUnknown, fmt.Errorf("failed to get blinded envelope bytes: %w", err)
	}

	outcome := iface.EnvelopeSaveUnknown
	err = s.db.Update(func(tx *bolt.Tx) error {
		bkt := tx.Bucket(executionPayloadEnvelopesBucket)
		if existing := bkt.Get(blockRoot[:]); existing != nil {
			// Compare decoded bytes rather than compressed bytes so the outcome does not
			// depend on the snappy encoder version that produced the stored entry.
			dec, err := snappy.Decode(nil, existing)
			if err != nil {
				return errors.Wrap(err, "could not snappy decode existing envelope")
			}
			if bytes.Equal(dec, sszBytes) {
				outcome = iface.EnvelopeSaveByteIdentical
			} else {
				outcome = iface.EnvelopeSaveConflict
			}
			return nil
		}
		if err := bkt.Put(blockRoot[:], snappy.Encode(nil, sszBytes)); err != nil {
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
				if e, err := blinded.Envelope(); err == nil {
					blockHash := e.BlockHash()
					if err := tx.Bucket(executionPayloadEnvelopeBlockHashBucket).Delete(blockHash[:]); err != nil {
						return fmt.Errorf("failed to delete block hash index: %w", err)
					}
				}
			}
		}
		return bkt.Delete(blockRoot[:])
	})
}

// BlindEnvelope replaces the payload with its block hash, in the blinded form of the envelope's fork.
func BlindEnvelope(signed interfaces.ROSignedExecutionPayloadEnvelope) (interfaces.ROSignedBlindedExecutionPayloadEnvelope, error) {
	env, err := signed.Envelope()
	if err != nil {
		return nil, errors.Wrap(err, "could not get envelope")
	}
	payload, err := env.Execution()
	if err != nil {
		return nil, errors.Wrap(err, "could not get execution payload")
	}
	blockHash := env.BlockHash()
	blockRoot := env.BeaconBlockRoot()
	parentRoot := env.ParentBeaconBlockRoot()
	sig := signed.Signature()
	if signed.Version() >= version.Heze {
		return blocks.WrappedROSignedBlindedExecutionPayloadEnvelope(&ethpb.SignedBlindedExecutionPayloadEnvelopeHeze{
			Message: &ethpb.BlindedExecutionPayloadEnvelopeHeze{
				BlockHash:             blockHash[:],
				ExecutionRequests:     env.ExecutionRequests(),
				BuilderIndex:          env.BuilderIndex(),
				BeaconBlockRoot:       blockRoot[:],
				Slot:                  env.Slot(),
				ParentBlockHash:       payload.ParentHash(),
				ParentBeaconBlockRoot: parentRoot[:],
				OmissionClaims:        env.OmissionClaims(),
			},
			Signature: sig[:],
		})
	}
	return blocks.WrappedROSignedBlindedExecutionPayloadEnvelope(&ethpb.SignedBlindedExecutionPayloadEnvelope{
		Message: &ethpb.BlindedExecutionPayloadEnvelope{
			BlockHash:             blockHash[:],
			ExecutionRequests:     env.ExecutionRequests(),
			BuilderIndex:          env.BuilderIndex(),
			BeaconBlockRoot:       blockRoot[:],
			Slot:                  env.Slot(),
			ParentBlockHash:       payload.ParentHash(),
			ParentBeaconBlockRoot: parentRoot[:],
		},
		Signature: sig[:],
	})
}

// blindedEnvelopeBytes returns the SSZ encoding, prefixed with the Heze key from Heze. Gloas has no prefix, as before.
func blindedEnvelopeBytes(env interfaces.ROSignedBlindedExecutionPayloadEnvelope) ([]byte, error) {
	m, ok := env.Proto().(interface{ MarshalSSZ() ([]byte, error) })
	if !ok {
		return nil, errors.New("blinded envelope does not support SSZ")
	}
	enc, err := m.MarshalSSZ()
	if err != nil {
		return nil, errors.Wrap(err, "could not marshal blinded envelope")
	}
	if env.Version() >= version.Heze {
		return append(append([]byte{}, hezeKey...), enc...), nil
	}
	return enc, nil
}

// decodeBlindedEnvelope snappy-decompresses and SSZ-decodes a blinded envelope of either fork from storage.
func decodeBlindedEnvelope(enc []byte) (interfaces.ROSignedBlindedExecutionPayloadEnvelope, error) {
	dec, err := snappy.Decode(nil, enc)
	if err != nil {
		return nil, errors.Wrap(err, "could not snappy decode envelope")
	}
	var blinded interface {
		proto.Message
		UnmarshalSSZ([]byte) error
	}
	if hasHezeKey(dec) {
		dec = dec[len(hezeKey):]
		blinded = &ethpb.SignedBlindedExecutionPayloadEnvelopeHeze{}
	} else {
		blinded = &ethpb.SignedBlindedExecutionPayloadEnvelope{}
	}
	if err := blinded.UnmarshalSSZ(dec); err != nil {
		return nil, errors.Wrap(err, "could not unmarshal blinded envelope")
	}
	return blocks.WrappedROSignedBlindedExecutionPayloadEnvelope(blinded)
}
