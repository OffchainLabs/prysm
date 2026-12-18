//go:build kurtosis

package endtoend

import (
	"testing"
)

// TestEndToEnd_Kurtosis_MainnetMultiClient runs Prysm and Lighthouse in a Kurtosis enclave and checks them with Assertoor.
// Run locally with `make e2e kurtosis-multiclient`.
func TestEndToEnd_Kurtosis_MainnetMultiClient(t *testing.T) {
	verifyImageLoaded(t, "gcr.io/offchainlabs/prysm/beacon-chain:ci")
	verifyImageLoaded(t, "gcr.io/offchainlabs/prysm/validator:ci")

	suite := KurtosisTestSuites{
		enclaveName: "multiclient",
		configPath:  "testing/endtoend/network-config/mainnet-multiclient.yaml",
		epochsToRun: 6,
		playbooks: []string{
			"multiclient-playbooks/peers-connect.yaml",
			"playbooks/network-health-monitor.yaml",
			"playbooks/metrics.yaml",
			"playbooks/fork-transition-fulu.yaml",
			"playbooks/blobs-included.yaml",
			"playbooks/blob-limits.yaml",
			"playbooks/validators-sync-participation.yaml",
			"playbooks/fee-recipient.yaml",
			"playbooks/voluntary-exits.yaml",
		},
		assertoorConfig: map[string]any{"mainNodePattern": ".*"},
		// stability-check and block-proposal-check.
		builtinRuns: 2,
	}
	suite.Run(t)
}
