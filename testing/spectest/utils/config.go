// Package utils allows for easy switching of chain configuration parameters in spec conformity unit tests.
package utils

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/OffchainLabs/prysm/v7/build/bazel"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/testing/require"
)

// SetConfig sets the global params for spec tests depending on the option chosen.
// Provides reset function allowing to get back to the previous configuration at the end of a test.
func SetConfig(t testing.TB, config string) error {
	switch config {
	case "minimal":
		params.OverrideBeaconConfig(params.MinimalSpecConfig().Copy())
		return nil
	case "mainnet":
		params.OverrideBeaconConfig(params.MainnetConfig())
		return nil
	case "":
		return errors.New("no config provided")
	default:
		return fmt.Errorf("did not receive a valid config, instead received this %s", config)
	}
}

// CaseConfig returns base with the values of the case's config.yaml, or a copy of base when the
// case has none.
func CaseConfig(t testing.TB, base *params.BeaconChainConfig, casePath string) *params.BeaconChainConfig {
	cfg := base.Copy()
	dir, err := bazel.Runfile(casePath)
	require.NoError(t, err)

	// A missing runfile would fetch the whole archive, so look inside the case directory.
	raw, err := os.ReadFile(filepath.Join(dir, "config.yaml")) // #nosec G304 -- test-only path built from the spec test directory
	if errors.Is(err, fs.ErrNotExist) {
		return cfg
	}
	require.NoError(t, err)
	cfg, err = params.UnmarshalConfig(raw, cfg)
	require.NoError(t, err)
	return cfg
}
