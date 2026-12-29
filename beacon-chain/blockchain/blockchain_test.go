package blockchain

import (
	"io"
	"os"
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/transition"
	"github.com/sirupsen/logrus"
)

func TestMain(m *testing.M) {
	logrus.SetLevel(logrus.DebugLevel)
	logrus.SetOutput(io.Discard)

	// Genesis states of different tests can share the same skip slot cache key.
	transition.SkipSlotCache.Disable()

	os.Exit(m.Run())
}
