package utils

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/OffchainLabs/prysm/v7/build/bazel"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/testing/require"
)

// Izar cases override config values such as the core size, each case carries the config it ran with.
func SetCaseConfig(t *testing.T, folderPath string) {
	dir, err := bazel.Runfile(folderPath)
	require.NoError(t, err)
	raw, err := os.ReadFile(filepath.Join(dir, "config.yaml")) // #nosec G304 -- test-only path built from the spec test directory
	if errors.Is(err, fs.ErrNotExist) {
		return
	}
	require.NoError(t, err)
	prev := params.BeaconConfig()
	cfg, err := params.UnmarshalConfig(raw, prev.Copy())
	require.NoError(t, err)
	cfg.ConfigName = prev.ConfigName
	// SetupTestConfigCleanup would restore the registered config, not the one the runner set.
	t.Cleanup(func() { params.OverrideBeaconConfig(prev) })
	params.OverrideBeaconConfig(cfg)
}
