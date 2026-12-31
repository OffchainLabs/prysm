// Package utils allows for easy switching of chain configuration parameters in spec conformity unit tests.
package utils

import (
	"errors"
	"fmt"
	"testing"

	"github.com/OffchainLabs/prysm/v7/config/params"
)

// SetConfig sets the global params for spec tests depending on the option chosen.
// Provides reset function allowing to get back to the previous configuration at the end of a test.
func SetConfig(t testing.TB, config string) error {
	switch config {
	case "minimal":
		params.OverrideBeaconConfig(params.MinimalSpecConfig().Copy())
		return nil
	case "mainnet":
		// The orbit devnet sweeps the core size, the reference tests of the release keep a fixed core.
		cfg := params.MainnetConfig().Copy()
		cfg.CoreSize = 5120
		cfg.CoreSizeMax = 5120
		cfg.CoreSizeCycleEpochs = 1
		params.OverrideBeaconConfig(cfg)
		return nil
	case "":
		return errors.New("no config provided")
	default:
		return fmt.Errorf("did not receive a valid config, instead received this %s", config)
	}
}
