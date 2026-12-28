package blockchain

import (
	"context"
	"fmt"
	"os"
	"sync"
	"time"

	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"github.com/sirupsen/logrus"
)

const (
	delayBlockImportEnv    = "PRYSM_DELAY_BLOCK_IMPORT" // Time into the slot before which a delayed block is not imported, like "12s".
	delayBlockImportPeriod = primitives.Epoch(4)        // Number of epochs between two delayed blocks.
)

// blockImportOffset returns the time into the slot set in the environment, or 0 if blocks must not be delayed.
var blockImportOffset = sync.OnceValue(func() time.Duration {
	value := os.Getenv(delayBlockImportEnv)
	if value == "" {
		return 0
	}

	offset, err := time.ParseDuration(value)
	if err != nil {
		log.WithError(err).WithField("variable", delayBlockImportEnv).Error("Could not parse duration, blocks are not delayed")
		return 0
	}

	return offset
})

// delayBlockImport blocks until the time into the slot set in the environment, if the block has to be delayed.
// It is only meant to reproduce the import of a block after the reception of its aggregated attestations.
func (s *Service) delayBlockImport(ctx context.Context, slot primitives.Slot, root [32]byte) error {
	offset := blockImportOffset()
	if offset <= 0 || !isBlockImportDelayed(slot) {
		return nil
	}

	startTime, err := slots.StartTime(s.genesisTime, slot)
	if err != nil {
		return fmt.Errorf("start time: %w", err)
	}

	// The wait is negative for old blocks: they are not delayed.
	wait := time.Until(startTime.Add(offset))
	if wait <= 0 {
		return nil
	}

	log.WithFields(logrus.Fields{
		"slot": slot,
		"root": bytesutil.ShortRoot(root[:]),
		"wait": wait,
	}).Warning("Delaying block import on purpose")

	select {
	case <-time.After(wait):
		return nil
	case <-ctx.Done():
		return fmt.Errorf("wait for delayed import: %w", ctx.Err())
	}
}

// isBlockImportDelayed returns true for the first slot of one epoch out of delayBlockImportPeriod.
func isBlockImportDelayed(slot primitives.Slot) bool {
	return slots.IsEpochStart(slot) && slots.ToEpoch(slot)%delayBlockImportPeriod == 0
}
