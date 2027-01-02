package slasherkv

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"time"

	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"github.com/prometheus/client_golang/prometheus"
	bolt "go.etcd.io/bbolt"
)

const (
	pruneTimeout   = time.Minute
	pruneBatchSize = 10_000
)

// PruneAttestationsAtEpoch deletes all attestations from the slasher DB with target epoch
// less than or equal to the specified epoch.
func (s *Store) PruneAttestationsAtEpoch(
	ctx context.Context, maxEpoch primitives.Epoch,
) (uint, error) {
	encodedEndPruneEpoch := make([]byte, 8)
	binary.BigEndian.PutUint64(encodedEndPruneEpoch, uint64(maxEpoch))

	return s.pruneBucket(ctx, attestationDataRootsBucket, encodedEndPruneEpoch, slasherAttestationsPrunedTotal,
		func(tx *bolt.Tx, k, v []byte) error {
			if err := tx.Bucket(attestationDataRootsBucket).Delete(k); err != nil {
				return fmt.Errorf("delete attestation signing root: %w", err)
			}
			if err := tx.Bucket(attestationRecordsBucket).Delete(v); err != nil {
				return fmt.Errorf("delete attestation record: %w", err)
			}
			return nil
		},
	)
}

// PruneProposalsAtEpoch deletes all proposals from the slasher DB with epoch
// less than or equal to the specified epoch.
func (s *Store) PruneProposalsAtEpoch(
	ctx context.Context, maxEpoch primitives.Epoch,
) (uint, error) {
	endPruneSlot, err := slots.EpochEnd(maxEpoch)
	if err != nil {
		return 0, fmt.Errorf("epoch end: %w", err)
	}
	encodedEndPruneSlot := make([]byte, 8)
	binary.BigEndian.PutUint64(encodedEndPruneSlot, uint64(endPruneSlot))

	return s.pruneBucket(ctx, proposalRecordsBucket, encodedEndPruneSlot, slasherProposalsPrunedTotal,
		func(tx *bolt.Tx, k, _ []byte) error {
			if err := tx.Bucket(proposalRecordsBucket).Delete(k); err != nil {
				return fmt.Errorf("delete proposal: %w", err)
			}
			return nil
		},
	)
}

// pruneBucket deletes keys up to the 8 byte prefix end, one transaction per batch so that a timeout
// keeps the progress made and writers run between batches.
func (s *Store) pruneBucket(
	ctx context.Context,
	bucket, end []byte,
	counter prometheus.Counter,
	deleteFn func(tx *bolt.Tx, k, v []byte) error,
) (uint, error) {
	var hasWork bool
	if err := s.db.View(func(tx *bolt.Tx) error {
		k, _ := tx.Bucket(bucket).Cursor().First()
		hasWork = k != nil && !uint64PrefixGreaterThan(k, end)
		return nil
	}); err != nil {
		return 0, fmt.Errorf("find first key: %w", err)
	}
	// An empty bolt Update still writes the freelist and meta page and fsyncs.
	if !hasWork {
		return 0, nil
	}

	ctx, cancel := context.WithTimeout(ctx, pruneTimeout)
	defer cancel()

	var numPruned uint
	for {
		var (
			batchPruned int
			done        bool
		)
		if err := s.db.Update(func(tx *bolt.Tx) error {
			keys := make([][]byte, 0, pruneBatchSize)
			values := make([][]byte, 0, pruneBatchSize)
			c := tx.Bucket(bucket).Cursor()
			for k, v := c.First(); k != nil && len(keys) < pruneBatchSize; k, v = c.Next() {
				if uint64PrefixGreaterThan(k, end) {
					break
				}
				keys = append(keys, bytes.Clone(k))
				values = append(values, bytes.Clone(v))
			}
			done = len(keys) < pruneBatchSize
			for i := range keys {
				if err := deleteFn(tx, keys[i], values[i]); err != nil {
					return fmt.Errorf("key %#x: %w", keys[i], err)
				}
			}
			batchPruned = len(keys)
			return nil
		}); err != nil {
			return numPruned, fmt.Errorf("prune batch: %w", err)
		}
		numPruned += uint(batchPruned)
		counter.Add(float64(batchPruned))
		if done {
			return numPruned, nil
		}
		if ctx.Err() != nil {
			log.WithField("numPruned", numPruned).Warning("Pruning time budget exhausted, continuing at next slot")
			return numPruned, nil
		}
	}
}

func uint64PrefixGreaterThan(key, lessThan []byte) bool {
	enc := key[:8]
	return bytes.Compare(enc, lessThan) > 0
}
