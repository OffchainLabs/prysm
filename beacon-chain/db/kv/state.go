package kv

import (
	"bytes"
	"context"
	"fmt"

	"github.com/OffchainLabs/methodical-ssz/ssz"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	statenative "github.com/OffchainLabs/prysm/v7/beacon-chain/state/state-native"
	"github.com/OffchainLabs/prysm/v7/config/features"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	"github.com/OffchainLabs/prysm/v7/genesis"
	"github.com/OffchainLabs/prysm/v7/monitoring/tracing/trace"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/time"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"github.com/golang/snappy"
	"github.com/pkg/errors"
	bolt "go.etcd.io/bbolt"
)

// State returns the saved state using block's signing root,
// this particular block was used to generate the state.
func (s *Store) State(ctx context.Context, blockRoot [32]byte) (state.BeaconState, error) {
	ctx, span := trace.StartSpan(ctx, "BeaconDB.State")
	defer span.End()
	startTime := time.Now()

	// If state diff is enabled, we get the state from the state-diff db.
	if features.Get().EnableStateDiff {
		st, err := s.HotStateSnapshot(ctx, blockRoot)
		if err == nil {
			stateReadingTime.Observe(float64(time.Since(startTime).Milliseconds()))
			return st, nil
		}
		if !errors.Is(err, ErrNotFoundState) {
			return nil, err
		}

		st, err = s.getStateUsingStateDiff(ctx, blockRoot)
		if err != nil {
			return nil, err
		}
		stateReadingTime.Observe(float64(time.Since(startTime).Milliseconds()))
		return st, nil
	}

	enc, err := s.stateBytes(ctx, blockRoot)
	if err != nil {
		return nil, err
	}

	if len(enc) == 0 {
		return nil, nil
	}
	// get the validator entries of the state
	valEntries, valErr := s.validatorEntries(ctx, blockRoot)
	if valErr != nil {
		return nil, valErr
	}

	st, err := s.unmarshalState(ctx, enc, valEntries)
	if err != nil {
		return nil, err
	}
	stateReadingTime.Observe(float64(time.Since(startTime).Milliseconds()))
	return st, err
}

// StateOrError is just like State(), except it only returns a non-error response
// if the requested state is found in the database.
func (s *Store) StateOrError(ctx context.Context, blockRoot [32]byte) (state.BeaconState, error) {
	st, err := s.State(ctx, blockRoot)
	if err != nil {
		return nil, err
	}
	if st == nil || st.IsNil() {
		return nil, errors.Wrap(ErrNotFoundState, fmt.Sprintf("no state with blockroot=%#x", blockRoot))
	}
	return st, nil
}

func (s *Store) GenesisState(ctx context.Context) (state.BeaconState, error) {
	st, err := genesis.State()
	if errors.Is(err, genesis.ErrGenesisStateNotInitialized) {
		log.WithError(err).Error("genesis state not initialized, returning nil state. this should only happen in tests")
		return nil, nil
	}
	return st, err
}

// GenesisState returns the genesis state in beacon chain.
func (s *Store) LegacyGenesisState(ctx context.Context) (state.BeaconState, error) {
	ctx, span := trace.StartSpan(ctx, "BeaconDB.LegacyGenesisState")
	defer span.End()

	var err error
	var st state.BeaconState
	err = s.db.View(func(tx *bolt.Tx) error {
		// Retrieve genesis block's signing root from blocks bucket,
		// to look up what the genesis state is.
		bucket := tx.Bucket(blocksBucket)
		genesisBlockRoot := bucket.Get(genesisBlockRootKey)

		bucket = tx.Bucket(stateBucket)
		enc := bucket.Get(genesisBlockRoot)
		if enc == nil {
			return nil
		}
		// get the validator entries of the genesis state
		valEntries, valErr := s.validatorEntries(ctx, bytesutil.ToBytes32(genesisBlockRoot))
		if valErr != nil {
			return valErr
		}

		st, err = s.unmarshalState(ctx, enc, valEntries)
		return err
	})
	if err != nil {
		return nil, err
	}
	if st == nil || st.IsNil() {
		return nil, nil
	}
	return st, nil
}

// SaveState stores a state to the db using block's signing root which was used to generate the state.
func (s *Store) SaveState(ctx context.Context, st state.ReadOnlyBeaconState, blockRoot [32]byte) (err error) {
	ctx, span := trace.StartSpan(ctx, "BeaconDB.SaveState")
	defer span.End()

	startTime := time.Now()

	defer func() {
		if err == nil {
			stateSavingTime.Observe(float64(time.Since(startTime).Milliseconds()))
		}
	}()

	if features.Get().EnableStateDiff && s.stateDiffCache != nil {
		return s.saveStateByDiff(ctx, st)
	}

	ok, err := s.isStateValidatorMigrationOver()
	if err != nil {
		return err
	}
	if ok {
		return s.SaveStatesEfficient(ctx, []state.ReadOnlyBeaconState{st}, [][32]byte{blockRoot})
	}
	return s.SaveStates(ctx, []state.ReadOnlyBeaconState{st}, [][32]byte{blockRoot})
}

// SaveStates stores multiple states to the db using the provided corresponding roots.
func (s *Store) SaveStates(ctx context.Context, states []state.ReadOnlyBeaconState, blockRoots [][32]byte) error {
	ctx, span := trace.StartSpan(ctx, "BeaconDB.SaveStates")
	defer span.End()
	if states == nil {
		return errors.New("nil state")
	}
	multipleEncs := make([][]byte, len(states))
	for i, st := range states {
		stateBytes, err := marshalState(st)
		if err != nil {
			return err
		}
		multipleEncs[i] = stateBytes
	}

	if err := s.db.Update(func(tx *bolt.Tx) error {
		bucket := tx.Bucket(stateBucket)
		for i, rt := range blockRoots {
			indicesByBucket := createStateIndicesFromStateSlot(ctx, states[i].Slot())
			if err := updateValueForIndices(ctx, indicesByBucket, rt[:], tx); err != nil {
				return errors.Wrap(err, "could not update DB indices")
			}
			if err := bucket.Put(rt[:], multipleEncs[i]); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return err
	}
	return nil
}

// SaveStatesEfficient stores multiple states to the db (new schema) using the provided corresponding roots.
func (s *Store) SaveStatesEfficient(ctx context.Context, states []state.ReadOnlyBeaconState, blockRoots [][32]byte) error {
	ctx, span := trace.StartSpan(ctx, "BeaconDB.SaveStatesEfficient")
	defer span.End()
	if states == nil {
		return errors.New("nil state")
	}
	validatorKeys, validatorsEntries, err := getValidators(states)
	if err != nil {
		return err
	}

	if err := s.db.Update(func(tx *bolt.Tx) error {
		return s.saveStatesEfficientInternal(ctx, tx, blockRoots, states, validatorKeys, validatorsEntries)
	}); err != nil {
		return err
	}

	return nil
}

func getValidators(states []state.ReadOnlyBeaconState) ([][]byte, map[string]*ethpb.Validator, error) {
	validatorsEntries := make(map[string]*ethpb.Validator) // It's a map to make sure that you store only new validator entries.
	validatorKeys := make([][]byte, len(states))           // For every state, this stores a compressed list of validator keys.
	for i, st := range states {
		validators := st.Validators()

		// yank out the validators and store them in separate table to save space.
		var hashes []byte
		for _, val := range validators {
			// create the unique hash for that validator entry.
			hash, hashErr := val.HashTreeRoot()
			if hashErr != nil {
				return nil, nil, hashErr
			}
			hashes = append(hashes, hash[:]...)

			// note down the hash and the encoded validator entry
			hashStr := string(hash[:])
			validatorsEntries[hashStr] = val
		}
		validatorKeys[i] = snappy.Encode(nil, hashes)
	}
	return validatorKeys, validatorsEntries, nil
}

func (s *Store) saveStatesEfficientInternal(ctx context.Context, tx *bolt.Tx, blockRoots [][32]byte, states []state.ReadOnlyBeaconState, validatorKeys [][]byte, validatorsEntries map[string]*ethpb.Validator) error {
	bucket := tx.Bucket(stateBucket)
	valIdxBkt := tx.Bucket(blockRootValidatorHashesBucket)
	for i, rt := range blockRoots {
		indicesByBucket := createStateIndicesFromStateSlot(ctx, states[i].Slot())
		if err := updateValueForIndices(ctx, indicesByBucket, rt[:], tx); err != nil {
			return errors.Wrap(err, "could not update DB indices")
		}

		// There is a gap when the states that are passed are used outside this
		// thread. But while storing the state object, we should not store the
		// validator entries.To bring the gap closer, we empty the validators
		// just before Put() and repopulate that state with original validators.
		// look at issue https://github.com/prysmaticlabs/prysm/issues/9262.
		switch rawType := states[i].ToContainerUnsafe().(type) {
		case *ethpb.BeaconState:
			if err := s.processPhase0(ctx, rawType, rt[:], bucket, valIdxBkt, validatorKeys[i]); err != nil {
				return fmt.Errorf("save Phase0 state: %w", err)
			}
		case *ethpb.BeaconStateAltair:
			if err := s.processAltair(ctx, rawType, rt[:], bucket, valIdxBkt, validatorKeys[i]); err != nil {
				return fmt.Errorf("save Altair state: %w", err)
			}
		case *ethpb.BeaconStateBellatrix:
			if err := s.processBellatrix(ctx, rawType, rt[:], bucket, valIdxBkt, validatorKeys[i]); err != nil {
				return fmt.Errorf("save Bellatrix state: %w", err)
			}
		case *ethpb.BeaconStateCapella:
			if err := s.processCapella(ctx, rawType, rt[:], bucket, valIdxBkt, validatorKeys[i]); err != nil {
				return fmt.Errorf("save Capella state: %w", err)
			}
		case *ethpb.BeaconStateDeneb:
			if err := s.processDeneb(ctx, rawType, rt[:], bucket, valIdxBkt, validatorKeys[i]); err != nil {
				return fmt.Errorf("save Deneb state: %w", err)
			}
		case *ethpb.BeaconStateElectra:
			if err := s.processElectra(ctx, rawType, rt[:], bucket, valIdxBkt, validatorKeys[i]); err != nil {
				return fmt.Errorf("save Electra state: %w", err)
			}
		case *ethpb.BeaconStateFulu:
			if err := s.processFulu(ctx, rawType, rt[:], bucket, valIdxBkt, validatorKeys[i]); err != nil {
				return fmt.Errorf("save Fulu state: %w", err)
			}
		case *ethpb.BeaconStateGloas:
			if err := s.processGloas(ctx, rawType, rt[:], bucket, valIdxBkt, validatorKeys[i]); err != nil {
				return fmt.Errorf("save Gloas state: %w", err)
			}
		case *ethpb.BeaconStatePQ:
			if err := s.processPQ(rawType, rt[:], bucket, valIdxBkt, validatorKeys[i]); err != nil {
				return fmt.Errorf("save PQ state: %w", err)
			}
		case *ethpb.BeaconStateHeze:
			if err := s.processHeze(ctx, rawType, rt[:], bucket, valIdxBkt, validatorKeys[i]); err != nil {
				return fmt.Errorf("save Heze state: %w", err)
			}
		case *ethpb.BeaconStateDecoupled:
			if err := s.processDecoupled(ctx, rawType, rt[:], bucket, valIdxBkt, validatorKeys[i]); err != nil {
				return err
			}
		default:
			return errors.New("invalid state type")
		}
	}

	return s.storeValidatorEntriesSeparately(ctx, tx, validatorsEntries)
}

func (s *Store) processPhase0(ctx context.Context, pbState *ethpb.BeaconState, rootHash []byte, bucket, valIdxBkt *bolt.Bucket, validatorKey []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	valEntries := pbState.Validators
	pbState.Validators = make([]*ethpb.Validator, 0)
	rawObj, err := pbState.MarshalSSZ()
	pbState.Validators = valEntries
	if err != nil {
		return fmt.Errorf("marshal Phase0 state: %w", err)
	}
	encodedState := snappy.Encode(nil, rawObj)
	if err := bucket.Put(rootHash, encodedState); err != nil {
		return fmt.Errorf("put state: %w", err)
	}
	if err := valIdxBkt.Put(rootHash, validatorKey); err != nil {
		return fmt.Errorf("put validator index key: %w", err)
	}
	return nil
}

func (s *Store) processAltair(ctx context.Context, pbState *ethpb.BeaconStateAltair, rootHash []byte, bucket, valIdxBkt *bolt.Bucket, validatorKey []byte) error {
	valEntries := pbState.Validators
	pbState.Validators = make([]*ethpb.Validator, 0)
	encodedState, err := encodeContainerWithKey(version.Altair, pbState)
	if err != nil {
		return fmt.Errorf("encode Altair state: %w", err)
	}
	if err := bucket.Put(rootHash, encodedState); err != nil {
		return fmt.Errorf("put state: %w", err)
	}
	pbState.Validators = valEntries
	if err := valIdxBkt.Put(rootHash, validatorKey); err != nil {
		return fmt.Errorf("put validator index key: %w", err)
	}
	return nil
}

func (s *Store) processBellatrix(ctx context.Context, pbState *ethpb.BeaconStateBellatrix, rootHash []byte, bucket, valIdxBkt *bolt.Bucket, validatorKey []byte) error {
	valEntries := pbState.Validators
	pbState.Validators = make([]*ethpb.Validator, 0)
	encodedState, err := encodeContainerWithKey(version.Bellatrix, pbState)
	if err != nil {
		return fmt.Errorf("encode Bellatrix state: %w", err)
	}
	if err := bucket.Put(rootHash, encodedState); err != nil {
		return fmt.Errorf("put state: %w", err)
	}
	pbState.Validators = valEntries
	if err := valIdxBkt.Put(rootHash, validatorKey); err != nil {
		return fmt.Errorf("put validator index key: %w", err)
	}
	return nil
}

func (s *Store) processCapella(ctx context.Context, pbState *ethpb.BeaconStateCapella, rootHash []byte, bucket, valIdxBkt *bolt.Bucket, validatorKey []byte) error {
	valEntries := pbState.Validators
	pbState.Validators = make([]*ethpb.Validator, 0)
	encodedState, err := encodeContainerWithKey(version.Capella, pbState)
	if err != nil {
		return fmt.Errorf("encode Capella state: %w", err)
	}
	if err := bucket.Put(rootHash, encodedState); err != nil {
		return fmt.Errorf("put state: %w", err)
	}
	pbState.Validators = valEntries
	if err := valIdxBkt.Put(rootHash, validatorKey); err != nil {
		return fmt.Errorf("put validator index key: %w", err)
	}
	return nil
}

func (s *Store) processDeneb(ctx context.Context, pbState *ethpb.BeaconStateDeneb, rootHash []byte, bucket, valIdxBkt *bolt.Bucket, validatorKey []byte) error {
	valEntries := pbState.Validators
	pbState.Validators = make([]*ethpb.Validator, 0)
	encodedState, err := encodeContainerWithKey(version.Deneb, pbState)
	if err != nil {
		return fmt.Errorf("encode Deneb state: %w", err)
	}
	if err := bucket.Put(rootHash, encodedState); err != nil {
		return fmt.Errorf("put state: %w", err)
	}
	pbState.Validators = valEntries
	if err := valIdxBkt.Put(rootHash, validatorKey); err != nil {
		return fmt.Errorf("put validator index key: %w", err)
	}
	return nil
}

func (s *Store) processElectra(ctx context.Context, pbState *ethpb.BeaconStateElectra, rootHash []byte, bucket, valIdxBkt *bolt.Bucket, validatorKey []byte) error {
	valEntries := pbState.Validators
	pbState.Validators = make([]*ethpb.Validator, 0)
	encodedState, err := encodeContainerWithKey(version.Electra, pbState)
	if err != nil {
		return fmt.Errorf("encode Electra state: %w", err)
	}
	if err := bucket.Put(rootHash, encodedState); err != nil {
		return fmt.Errorf("put state: %w", err)
	}
	pbState.Validators = valEntries
	if err := valIdxBkt.Put(rootHash, validatorKey); err != nil {
		return fmt.Errorf("put validator index key: %w", err)
	}
	return nil
}

func (s *Store) processFulu(ctx context.Context, pbState *ethpb.BeaconStateFulu, rootHash []byte, bucket, valIdxBkt *bolt.Bucket, validatorKey []byte) error {
	valEntries := pbState.Validators
	pbState.Validators = make([]*ethpb.Validator, 0)
	encodedState, err := encodeContainerWithKey(version.Fulu, pbState)
	if err != nil {
		return fmt.Errorf("encode Fulu state: %w", err)
	}
	if err := bucket.Put(rootHash, encodedState); err != nil {
		return fmt.Errorf("put state: %w", err)
	}
	pbState.Validators = valEntries
	if err := valIdxBkt.Put(rootHash, validatorKey); err != nil {
		return fmt.Errorf("put validator index key: %w", err)
	}
	return nil
}

func (s *Store) processGloas(ctx context.Context, pbState *ethpb.BeaconStateGloas, rootHash []byte, bucket, valIdxBkt *bolt.Bucket, validatorKey []byte) error {
	valEntries := pbState.Validators
	pbState.Validators = make([]*ethpb.Validator, 0)
	encodedState, err := encodeContainerWithKey(version.Gloas, pbState)
	if err != nil {
		return fmt.Errorf("encode Gloas state: %w", err)
	}
	if err := bucket.Put(rootHash, encodedState); err != nil {
		return fmt.Errorf("put state: %w", err)
	}
	pbState.Validators = valEntries
	if err := valIdxBkt.Put(rootHash, validatorKey); err != nil {
		return fmt.Errorf("put validator index key: %w", err)
	}
	return nil
}

func (s *Store) processHeze(ctx context.Context, pbState *ethpb.BeaconStateHeze, rootHash []byte, bucket, valIdxBkt *bolt.Bucket, validatorKey []byte) error {
	valEntries := pbState.Validators
	pbState.Validators = make([]*ethpb.Validator, 0)
	encodedState, err := encodeContainerWithKey(version.Heze, pbState)
	if err != nil {
		return fmt.Errorf("encode Heze state: %w", err)
	}
	if err := bucket.Put(rootHash, encodedState); err != nil {
		return fmt.Errorf("put state: %w", err)
	}
	pbState.Validators = valEntries
	if err := valIdxBkt.Put(rootHash, validatorKey); err != nil {
		return fmt.Errorf("put validator index key: %w", err)
	}
	return nil
}

func (s *Store) processDecoupled(ctx context.Context, pbState *ethpb.BeaconStateDecoupled, rootHash []byte, bucket, valIdxBkt *bolt.Bucket, validatorKey []byte) error {
	valEntries := pbState.Validators
	pbState.Validators = make([]*ethpb.Validator, 0)
	encodedState, err := encodeContainerWithKey(version.Decoupled, pbState)
	if err != nil {
		return err
	}
	if err := bucket.Put(rootHash, encodedState); err != nil {
		return err
	}
	pbState.Validators = valEntries
	if err := valIdxBkt.Put(rootHash, validatorKey); err != nil {
		return err
	}
	return nil
}

func (s *Store) storeValidatorEntriesSeparately(ctx context.Context, tx *bolt.Tx, validatorsEntries map[string]*ethpb.Validator) error {
	valBkt := tx.Bucket(stateValidatorsBucket)
	for hashStr, validatorEntry := range validatorsEntries {
		key := []byte(hashStr)
		// if the entry is not in the cache and not in the DB,
		// then insert it in the DB and add to the cache.
		if _, ok := s.validatorEntryCache.Get(key); !ok {
			validatorEntryCacheMiss.Inc()
			if valEntry := valBkt.Get(key); valEntry == nil {
				valBytes, encodeErr := encode(ctx, validatorEntry)
				if encodeErr != nil {
					return encodeErr
				}
				if putErr := valBkt.Put(key, valBytes); putErr != nil {
					return putErr
				}
				s.validatorEntryCache.Set(key, validatorEntry, int64(len(valBytes)))
			}
		} else {
			validatorEntryCacheHit.Inc()
		}
	}
	return nil
}

// HasState checks if a state by root exists in the db.
func (s *Store) HasState(ctx context.Context, blockRoot [32]byte) bool {
	_, span := trace.StartSpan(ctx, "BeaconDB.HasState")
	defer span.End()

	if features.Get().EnableStateDiff {
		if s.HasHotStateSnapshot(ctx, blockRoot) {
			return true
		}
		hasState, err := s.hasStateUsingStateDiff(ctx, blockRoot)
		if err != nil {
			// Roots below the tree offset are expected on an archive node while it backfills.
			if errors.Is(err, ErrSlotBeforeOffset) {
				log.WithError(err).Debug("State not representable in the state-diff tree")
				return false
			}
			log.WithError(err).Error("Error checking state existence using state-diff")
			return false
		}
		return hasState
	}

	hasState := false
	err := s.db.View(func(tx *bolt.Tx) error {
		bkt := tx.Bucket(stateBucket)
		stBytes := bkt.Get(blockRoot[:])
		if len(stBytes) > 0 {
			hasState = true
		}
		return nil
	})
	if err != nil {
		panic(err) // lint:nopanic -- View never returns an error.
	}
	return hasState
}

// DeleteState by block root.
func (s *Store) DeleteState(ctx context.Context, blockRoot [32]byte) error {
	ctx, span := trace.StartSpan(ctx, "BeaconDB.DeleteState")
	defer span.End()

	return s.db.Update(func(tx *bolt.Tx) error {
		bkt := tx.Bucket(blocksBucket)
		genesisBlockRoot := bkt.Get(genesisBlockRootKey)

		bkt = tx.Bucket(checkpointBucket)
		enc := bkt.Get(finalizedCheckpointKey)
		finalized := &ethpb.Checkpoint{}
		if enc == nil {
			finalized = &ethpb.Checkpoint{Root: genesisBlockRoot}
		} else if err := decode(ctx, enc, finalized); err != nil {
			return err
		}

		enc = bkt.Get(justifiedCheckpointKey)
		justified := &ethpb.Checkpoint{}
		if enc == nil {
			justified = &ethpb.Checkpoint{Root: genesisBlockRoot}
		} else if err := decode(ctx, enc, justified); err != nil {
			return err
		}

		bkt = tx.Bucket(stateBucket)
		// Safeguard against deleting genesis, finalized, head state.
		if bytes.Equal(blockRoot[:], finalized.Root) || bytes.Equal(blockRoot[:], genesisBlockRoot) || bytes.Equal(blockRoot[:], justified.Root) {
			return ErrDeleteJustifiedAndFinalized
		}

		// Nothing to delete if state doesn't exist.
		enc = bkt.Get(blockRoot[:])
		if enc == nil {
			return nil
		}

		slot, err := s.SlotByBlockRoot(ctx, blockRoot)
		if err != nil {
			return err
		}
		indicesByBucket := createStateIndicesFromStateSlot(ctx, slot)
		if err := deleteValueForIndices(ctx, indicesByBucket, blockRoot[:], tx); err != nil {
			return errors.Wrap(err, "could not delete root for DB indices")
		}

		ok, err := s.isStateValidatorMigrationOver()
		if err != nil {
			return err
		}
		if ok {
			// remove the validator entry keys for the corresponding state.
			idxBkt := tx.Bucket(blockRootValidatorHashesBucket)
			compressedValidatorHashes := idxBkt.Get(blockRoot[:])
			err = idxBkt.Delete(blockRoot[:])
			if err != nil {
				return err
			}

			// remove the respective validator entries from the cache.
			if len(compressedValidatorHashes) == 0 {
				return errors.Errorf("invalid compressed validator keys length")
			}
			validatorHashes, sErr := snappy.Decode(nil, compressedValidatorHashes)
			if sErr != nil {
				return errors.Wrap(sErr, "failed to uncompress validator keys")
			}
			if len(validatorHashes)%hashLength != 0 {
				return errors.Errorf("invalid validator keys length: %d", len(validatorHashes))
			}
			for i := 0; i < len(validatorHashes); i += hashLength {
				key := validatorHashes[i : i+hashLength]
				s.validatorEntryCache.Del(key)
				validatorEntryCacheDelete.Inc()
			}
		}

		return bkt.Delete(blockRoot[:])
	})
}

// DeleteStates by block roots.
func (s *Store) DeleteStates(ctx context.Context, blockRoots [][32]byte) error {
	ctx, span := trace.StartSpan(ctx, "BeaconDB.DeleteStates")
	defer span.End()

	for _, r := range blockRoots {
		if err := s.DeleteState(ctx, r); err != nil {
			return err
		}
	}

	return nil
}

// unmarshal state from marshaled SSZ state bytes to versioned state struct type.
func (s *Store) unmarshalState(_ context.Context, enc []byte, validatorEntries []*ethpb.Validator) (state.BeaconState, error) {
	var err error
	enc, err = snappy.Decode(nil, enc)
	if err != nil {
		return nil, fmt.Errorf("decode snappy state: %w", err)
	}

	switch {
	case hasHezeKey(enc):
		container := &ethpb.BeaconStateHeze{}
		if err := container.UnmarshalSSZ(enc[len(hezeKey):]); err != nil {
			return nil, errors.Wrap(err, "failed to unmarshal encoding for Heze")
		}
		ok, err := s.isStateValidatorMigrationOver()
		if err != nil {
			return nil, fmt.Errorf("check state validator migration: %w", err)
		}
		if ok {
			container.Validators = validatorEntries
		}
		return statenative.NewUnsafe(container)
	case hasPQKey(enc):
		container := &ethpb.BeaconStatePQ{}
		if err := container.UnmarshalSSZ(enc[len(pqKey):]); err != nil {
			return nil, errors.Wrap(err, "failed to unmarshal encoding for PQ")
		}
		return statenative.NewUnsafe(container)
	case hasDecoupledKey(enc):
		protoState := &ethpb.BeaconStateDecoupled{}
		if err := protoState.UnmarshalSSZ(enc[len(decoupledKey):]); err != nil {
			return nil, errors.Wrap(err, "failed to unmarshal encoding for Decoupled")
		}
		ok, err := s.isStateValidatorMigrationOver()
		if err != nil {
			return nil, err
		}
		if ok {
			protoState.Validators = validatorEntries
		}
		return statenative.NewUnsafe(protoState)
	case hasGloasKey(enc):
		container := &ethpb.BeaconStateGloas{}
		if err := container.UnmarshalSSZ(enc[len(gloasKey):]); err != nil {
			return nil, errors.Wrap(err, "failed to unmarshal encoding for Gloas")
		}
		ok, err := s.isStateValidatorMigrationOver()
		if err != nil {
			return nil, fmt.Errorf("check state validator migration: %w", err)
		}
		if ok {
			container.Validators = validatorEntries
		}
		return statenative.NewUnsafe(container)
	case hasFuluKey(enc):
		container := &ethpb.BeaconStateFulu{}
		if err := container.UnmarshalSSZ(enc[len(fuluKey):]); err != nil {
			return nil, errors.Wrap(err, "failed to unmarshal encoding for Fulu")
		}
		ok, err := s.isStateValidatorMigrationOver()
		if err != nil {
			return nil, fmt.Errorf("check state validator migration: %w", err)
		}
		if ok {
			container.Validators = validatorEntries
		}
		return statenative.NewUnsafe(container)
	case HasElectraKey(enc):
		container := &ethpb.BeaconStateElectra{}
		if err := container.UnmarshalSSZ(enc[len(ElectraKey):]); err != nil {
			return nil, errors.Wrap(err, "failed to unmarshal encoding for Electra")
		}
		ok, err := s.isStateValidatorMigrationOver()
		if err != nil {
			return nil, fmt.Errorf("check state validator migration: %w", err)
		}
		if ok {
			container.Validators = validatorEntries
		}
		return statenative.NewUnsafe(container)
	case hasDenebKey(enc):
		container := &ethpb.BeaconStateDeneb{}
		if err := container.UnmarshalSSZ(enc[len(denebKey):]); err != nil {
			return nil, errors.Wrap(err, "failed to unmarshal encoding for Deneb")
		}
		ok, err := s.isStateValidatorMigrationOver()
		if err != nil {
			return nil, fmt.Errorf("check state validator migration: %w", err)
		}
		if ok {
			container.Validators = validatorEntries
		}
		return statenative.NewUnsafe(container)
	case hasCapellaKey(enc):
		// Marshal state bytes to capella beacon state.
		container := &ethpb.BeaconStateCapella{}
		if err := container.UnmarshalSSZ(enc[len(capellaKey):]); err != nil {
			return nil, errors.Wrap(err, "failed to unmarshal encoding for capella")
		}
		ok, err := s.isStateValidatorMigrationOver()
		if err != nil {
			return nil, fmt.Errorf("check state validator migration: %w", err)
		}
		if ok {
			container.Validators = validatorEntries
		}
		return statenative.NewUnsafe(container)
	case hasBellatrixKey(enc):
		// Marshal state bytes to bellatrix beacon state.
		container := &ethpb.BeaconStateBellatrix{}
		if err := container.UnmarshalSSZ(enc[len(bellatrixKey):]); err != nil {
			return nil, errors.Wrap(err, "failed to unmarshal encoding for bellatrix")
		}
		ok, err := s.isStateValidatorMigrationOver()
		if err != nil {
			return nil, fmt.Errorf("check state validator migration: %w", err)
		}
		if ok {
			container.Validators = validatorEntries
		}
		return statenative.NewUnsafe(container)
	case hasAltairKey(enc):
		// Marshal state bytes to altair beacon state.
		container := &ethpb.BeaconStateAltair{}
		if err := container.UnmarshalSSZ(enc[len(altairKey):]); err != nil {
			return nil, errors.Wrap(err, "failed to unmarshal encoding for altair")
		}
		ok, err := s.isStateValidatorMigrationOver()
		if err != nil {
			return nil, fmt.Errorf("check state validator migration: %w", err)
		}
		if ok {
			container.Validators = validatorEntries
		}
		return statenative.NewUnsafe(container)
	default:
		// Marshal state bytes to phase 0 beacon state.
		container := &ethpb.BeaconState{}
		if err := container.UnmarshalSSZ(enc); err != nil {
			return nil, errors.Wrap(err, "failed to unmarshal encoding")
		}
		ok, err := s.isStateValidatorMigrationOver()
		if err != nil {
			return nil, fmt.Errorf("check state validator migration: %w", err)
		}
		if ok {
			container.Validators = validatorEntries
		}
		return statenative.NewUnsafe(container)
	}
}

// marshal versioned state from struct type down to bytes.
func marshalState(st state.ReadOnlyBeaconState) ([]byte, error) {
	container, ok := st.ToContainerUnsafe().(ssz.Marshaler)
	if !ok {
		return nil, errors.New("non valid inner state")
	}
	// Phase0 entries in the state bucket carry no version key.
	if st.Version() == version.Phase0 {
		raw, err := container.MarshalSSZ()
		if err != nil {
			return nil, err
		}
		return snappy.Encode(nil, raw), nil
	}
	return encodeContainerWithKey(st.Version(), container)
}

// Retrieve the validator entries for a given block root. These entries are stored in a
// separate bucket to reduce state size.
func (s *Store) validatorEntries(ctx context.Context, blockRoot [32]byte) ([]*ethpb.Validator, error) {
	ok, err := s.isStateValidatorMigrationOver()
	if err != nil {
		return nil, err
	}
	if !ok {
		return make([]*ethpb.Validator, 0), nil
	}
	ctx, span := trace.StartSpan(ctx, "BeaconDB.validatorEntries")
	defer span.End()
	var validatorEntries []*ethpb.Validator
	err = s.db.View(func(tx *bolt.Tx) error {
		// get the validator keys from the index bucket
		idxBkt := tx.Bucket(blockRootValidatorHashesBucket)
		valKey := idxBkt.Get(blockRoot[:])
		if len(valKey) == 0 {
			return errors.Errorf("validator keys not found for given block root: %x", blockRoot)
		}

		// decompress the keys and check if they are of proper length.
		validatorKeys, sErr := snappy.Decode(nil, valKey)
		if sErr != nil {
			return errors.Wrap(sErr, "failed to uncompress validator keys")
		}
		if len(validatorKeys)%hashLength != 0 {
			return errors.Errorf("invalid validator keys length: %d", len(validatorKeys))
		}

		// get the corresponding validator entries from the validator bucket.
		valBkt := tx.Bucket(stateValidatorsBucket)
		for i := 0; i < len(validatorKeys); i += hashLength {
			key := validatorKeys[i : i+hashLength]
			// get the entry bytes from the cache or from the DB.
			v, ok := s.validatorEntryCache.Get(key)
			if ok {
				valEntry := v
				validatorEntries = append(validatorEntries, valEntry)
				validatorEntryCacheHit.Inc()
			} else {
				// not in cache, so get it from the DB, decode it and add to the entry list.
				valEntryBytes := valBkt.Get(key)
				if len(valEntryBytes) == 0 {
					return errors.New("could not find validator entry")
				}
				encValEntry := &ethpb.Validator{}
				decodeErr := decode(ctx, valEntryBytes, encValEntry)
				if decodeErr != nil {
					return errors.Wrap(decodeErr, "failed to decode validator entry keys")
				}
				validatorEntries = append(validatorEntries, encValEntry)
				validatorEntryCacheMiss.Inc()

				// should add here in cache
				s.validatorEntryCache.Set(key, encValEntry, int64(encValEntry.SizeSSZ()))
			}
		}
		return nil
	})
	return validatorEntries, err
}

// retrieves and assembles the state information from multiple buckets.
func (s *Store) stateBytes(ctx context.Context, blockRoot [32]byte) ([]byte, error) {
	_, span := trace.StartSpan(ctx, "BeaconDB.stateBytes")
	defer span.End()
	var dst []byte
	err := s.db.View(func(tx *bolt.Tx) error {
		bkt := tx.Bucket(stateBucket)
		stBytes := bkt.Get(blockRoot[:])
		if len(stBytes) == 0 {
			return nil
		}
		// Due to https://github.com/boltdb/bolt/issues/204, we need to
		// allocate a byte slice separately in the transaction or there
		// is the possibility of a panic when accessing that particular
		// area of memory.
		dst = make([]byte, len(stBytes))
		copy(dst, stBytes)
		return nil
	})
	return dst, err
}

// SlotByBlockRoot returns the slot of the input block root, based on state summary, block, or state.
// Check for state is only done if state diff feature is not enabled.
func (s *Store) SlotByBlockRoot(ctx context.Context, blockRoot [32]byte) (primitives.Slot, error) {
	ctx, span := trace.StartSpan(ctx, "BeaconDB.SlotByBlockRoot")
	defer span.End()

	// check state summary first
	stateSummary, err := s.StateSummary(ctx, blockRoot)
	if err != nil {
		return 0, err
	}
	if stateSummary != nil {
		return stateSummary.Slot, nil
	}

	// fall back to block if state summary is not found
	blk, err := s.Block(ctx, blockRoot)
	if err != nil {
		return 0, err
	}
	if blk != nil && !blk.IsNil() {
		return blk.Block().Slot(), nil
	}

	// fall back to state, only if state diff feature is not enabled
	if features.Get().EnableStateDiff {
		return 0, errors.New("neither state summary nor block found")
	}

	st, err := s.State(ctx, blockRoot)
	if err != nil {
		return 0, err
	}
	if st != nil && !st.IsNil() {
		return st.Slot(), nil
	}

	// neither state summary, block nor state found
	return 0, errors.New("neither state summary, block nor state found")
}

// HighestSlotStatesBelow returns the states with the highest slot below the input slot
// from the db. Ideally there should just be one state per slot, but given validator
// can double propose, a single slot could have multiple block roots and
// results states. This returns a list of states.
func (s *Store) HighestSlotStatesBelow(ctx context.Context, slot primitives.Slot) ([]state.ReadOnlyBeaconState, error) {
	ctx, span := trace.StartSpan(ctx, "BeaconDB.HighestSlotStatesBelow")
	defer span.End()

	var best []byte
	if err := s.db.View(func(tx *bolt.Tx) error {
		bkt := tx.Bucket(stateSlotIndicesBucket)
		c := bkt.Cursor()
		for s, root := c.First(); s != nil; s, root = c.Next() {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			key := bytesutil.BytesToSlotBigEndian(s)
			if root == nil {
				continue
			}
			if key >= slot {
				break
			}
			best = root
		}
		return nil
	}); err != nil {
		return nil, err
	}

	var st state.ReadOnlyBeaconState
	var err error
	if best != nil {
		st, err = s.State(ctx, bytesutil.ToBytes32(best))
		if err != nil {
			return nil, err
		}
	}
	if st == nil || st.IsNil() {
		st, err = s.GenesisState(ctx)
		if err != nil {
			return nil, err
		}
	}

	return []state.ReadOnlyBeaconState{st}, nil
}

// createStateIndicesFromStateSlot takes in a state slot and returns
// a map of bolt DB index buckets corresponding to each particular key for indices for
// data, such as (shard indices bucket -> shard 5).
func createStateIndicesFromStateSlot(ctx context.Context, slot primitives.Slot) map[string][]byte {
	_, span := trace.StartSpan(ctx, "BeaconDB.createStateIndicesFromState")
	defer span.End()
	indicesByBucket := make(map[string][]byte)
	// Every index has a unique bucket for fast, binary-search
	// range scans for filtering across keys.
	buckets := [][]byte{
		stateSlotIndicesBucket,
	}

	indices := [][]byte{
		bytesutil.SlotToBytesBigEndian(slot),
	}
	for i := range buckets {
		indicesByBucket[string(buckets[i])] = indices[i]
	}
	return indicesByBucket
}

// CleanUpDirtyStates removes states in DB that falls to under archived point interval rules.
// Only following states would be kept:
// 1.) state_slot % archived_interval == 0. (e.g. archived_interval=2048, states with slot 2048, 4096... etc)
// 2.) archived_interval - archived_interval/3 < state_slot % archived_interval
//
//	(e.g. archived_interval=2048, states with slots after 1365).
//	This is to tolerate skip slots. Not every state lays on the boundary.
//
// 3.) state with current finalized root
// 4.) unfinalized States
// 5.) not origin root
func (s *Store) CleanUpDirtyStates(ctx context.Context, slotsPerArchivedPoint primitives.Slot) error {
	ctx, span := trace.StartSpan(ctx, "BeaconDB. CleanUpDirtyStates")
	defer span.End()

	f, err := s.FinalizedCheckpoint(ctx)
	if err != nil {
		return err
	}
	finalizedSlot, err := slots.EpochStart(f.Epoch)
	if err != nil {
		return err
	}
	deletedRoots := make([][32]byte, 0)

	oRoot, err := s.OriginCheckpointBlockRoot(ctx)
	if err != nil && !errors.Is(err, ErrNotFoundOriginBlockRoot) {
		// If the node did not use checkpoint sync, there will be no origin block root.
		// Use zero hash which will never match any actual state root
		return err
	}

	err = s.db.View(func(tx *bolt.Tx) error {
		bkt := tx.Bucket(stateSlotIndicesBucket)
		return bkt.ForEach(func(k, v []byte) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}

			root := bytesutil.ToBytes32(v)
			slot := bytesutil.BytesToSlotBigEndian(k)
			mod := slot % slotsPerArchivedPoint

			if mod == 0 {
				return nil
			}

			if mod > slotsPerArchivedPoint-slotsPerArchivedPoint/3 {
				return nil
			}

			if bytesutil.ToBytes32(f.Root) == root {
				return nil
			}

			if slot > finalizedSlot {
				return nil
			}

			if oRoot == root {
				return nil
			}

			deletedRoots = append(deletedRoots, root)
			return nil
		})
	})
	if err != nil {
		return err
	}

	// Length of to be deleted roots is 0. Nothing to do.
	if len(deletedRoots) == 0 {
		return nil
	}

	log.WithField("count", len(deletedRoots)).Info("Cleaning up dirty states")
	if err := s.DeleteStates(ctx, deletedRoots); err != nil {
		return err
	}

	return err
}

func (s *Store) isStateValidatorMigrationOver() (bool, error) {
	// if flag is enabled, then always follow the new code path.
	if features.Get().EnableHistoricalSpaceRepresentation {
		return true, nil
	}

	// if the flag is not enabled, but the migration is over, then
	// follow the new code path as if the flag is enabled.
	returnFlag := false
	if err := s.db.View(func(tx *bolt.Tx) error {
		mb := tx.Bucket(migrationsBucket)
		b := mb.Get(migrationStateValidatorsKey)
		returnFlag = bytes.Equal(b, migrationCompleted)
		return nil
	}); err != nil {
		return returnFlag, err
	}
	return returnFlag, nil
}

func (s *Store) getStateUsingStateDiff(ctx context.Context, blockRoot [32]byte) (state.BeaconState, error) {
	stateSummary, err := s.StateSummary(ctx, blockRoot)
	if err != nil {
		return nil, err
	}
	var slot primitives.Slot
	var blk interfaces.ReadOnlySignedBeaconBlock
	if stateSummary == nil {
		blk, err = s.Block(ctx, blockRoot)
		if err != nil {
			return nil, err
		}
		if blk == nil || blk.IsNil() {
			return nil, ErrNotFoundState
		}
		slot = blk.Block().Slot()
	} else {
		slot = stateSummary.Slot
	}

	if uint64(slot) < s.getOffset() {
		return nil, ErrSlotBeforeOffset
	}

	if computeLevel(s.getOffset(), slot) == -1 {
		return nil, ErrNotFoundState
	}

	st, err := s.stateByDiff(ctx, slot)
	if err != nil {
		if errors.Is(err, errSnapshotNotFound) {
			// Let historical reads replay from older snapshots without relaxing startup validation.
			return nil, fmt.Errorf("%w: %w", ErrNotFoundState, err)
		}
		return nil, err
	}
	if st == nil || st.IsNil() {
		return nil, ErrNotFoundState
	}

	if blk == nil {
		blk, err = s.Block(ctx, blockRoot)
		if err != nil {
			return nil, err
		}
	}
	if blk == nil || blk.IsNil() {
		// Existing databases may have state summaries without corresponding blocks.
		// In that case we return the slot-derived state but mark the verification gap.
		log.WithField("blockRoot", fmt.Sprintf("%#x", blockRoot)).Warn("Block not found for state-diff root verification; returning unverified state")
		return st, nil
	}
	stateRoot, err := st.HashTreeRoot(ctx)
	if err != nil {
		return nil, err
	}
	if stateRoot != blk.Block().StateRoot() {
		return nil, errors.Wrap(ErrNotFoundState, "state root mismatch for block")
	}

	return st, nil
}

func (s *Store) hasStateUsingStateDiff(ctx context.Context, blockRoot [32]byte) (bool, error) {
	if s.stateDiffCache == nil {
		return false, nil
	}
	stateSummary, err := s.StateSummary(ctx, blockRoot)
	if err != nil {
		return false, err
	}
	var slot primitives.Slot
	if stateSummary == nil {
		blk, err := s.Block(ctx, blockRoot)
		if err != nil {
			return false, err
		}
		if blk == nil || blk.IsNil() {
			return false, nil
		}
		slot = blk.Block().Slot()
	} else {
		slot = stateSummary.Slot
	}

	if uint64(slot) < s.getOffset() {
		return false, ErrSlotBeforeOffset
	}

	stateLvl := computeLevel(s.getOffset(), slot)
	if stateLvl == -1 {
		return false, nil
	}

	if !s.stateDiffCache.levelHasData(stateLvl) {
		return false, nil
	}

	hasState := false
	err = s.db.View(func(tx *bolt.Tx) error {
		bucket := tx.Bucket(stateDiffBucket)
		if bucket == nil {
			return errors.New("state diff bucket not found")
		}

		if stateLvl == 0 {
			hasState = bucket.Get(makeKeyForStateDiffTree(stateLvl, uint64(slot))) != nil
			return nil
		}

		hasState = hasCompleteDiffAtLevelSlot(bucket, stateLvl, uint64(slot))

		return nil
	})

	if err != nil {
		return false, err
	}
	return hasState, nil
}
