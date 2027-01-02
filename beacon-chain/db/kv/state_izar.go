package kv

import (
	"context"
	"fmt"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	statenative "github.com/OffchainLabs/prysm/v7/beacon-chain/state/state-native"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/pkg/errors"
	bolt "go.etcd.io/bbolt"
)

func (s *Store) processIzar(pbState *ethpb.BeaconStateIzar, rootHash []byte, bucket, valIdxBkt *bolt.Bucket, validatorKey []byte) error {
	// The validators go to the shared table, and this container is a copy the state does not read back.
	pbState.Validators = nil
	encodedState, err := encodeContainerWithKey(version.Izar, pbState)
	if err != nil {
		return fmt.Errorf("encode Izar state: %w", err)
	}
	if err := bucket.Put(rootHash, encodedState); err != nil {
		return fmt.Errorf("put state: %w", err)
	}
	if err := valIdxBkt.Put(rootHash, validatorKey); err != nil {
		return fmt.Errorf("put validator index key: %w", err)
	}
	return nil
}

func (s *Store) unmarshalStateIzar(ctx context.Context, enc []byte, blockRoot [32]byte) (state.BeaconState, error) {
	container := &ethpb.BeaconStateIzar{}
	if err := container.UnmarshalSSZ(enc[len(izarKey):]); err != nil {
		return nil, errors.Wrap(err, "failed to unmarshal encoding for Izar")
	}
	ok, err := s.isStateValidatorMigrationOver()
	if err != nil {
		return nil, fmt.Errorf("check state validator migration: %w", err)
	}
	if ok {
		container.Validators, err = loadValidatorEntries[ethpb.ValidatorIzar](ctx, s, blockRoot)
		if err != nil {
			return nil, err
		}
	}
	return statenative.NewUnsafe(container)
}
