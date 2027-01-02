package params_test

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/testing/require"
)

func TestSubnetValuesAtEpoch(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.IzarForkEpoch = 10
	params.OverrideBeaconConfig(cfg)
	cfg = params.BeaconConfig()

	require.Equal(t, uint64(64), cfg.AttestationSubnetCountAtEpoch(9))
	require.Equal(t, uint64(1), cfg.AttestationSubnetCountAtEpoch(10))
	require.Equal(t, uint64(2), cfg.SubnetsPerNodeAtEpoch(9))
	require.Equal(t, uint64(1), cfg.SubnetsPerNodeAtEpoch(10))
	require.Equal(t, uint64(6), cfg.AttestationSubnetPrefixBitsAtEpoch(9))
	require.Equal(t, uint64(0), cfg.AttestationSubnetPrefixBitsAtEpoch(10))
}

func TestAttestationSubnetPrefixBitsAtEpoch_CeilLog2(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.IzarForkEpoch = 0
	cfg.AttestationSubnetExtraBits = 3
	for count, want := range map[uint64]uint64{1: 3, 2: 4, 3: 5, 4: 5, 5: 6, 64: 9} {
		cfg.AttestationSubnetCountIzar = count
		require.Equal(t, want, cfg.AttestationSubnetPrefixBitsAtEpoch(0), "count %d", count)
	}
}
