package execution

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	pb "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
)

func TestGetPayloadMethodAndMessage_Izar(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.GloasForkEpoch, cfg.HezeForkEpoch, cfg.IzarForkEpoch = 7, 8, 9
	params.OverrideBeaconConfig(cfg)
	spe := primitives.Slot(cfg.SlotsPerEpoch)

	method, msg := getPayloadMethodAndMessage(9*spe - 1)
	require.Equal(t, GetPayloadMethodV6, method)
	_, ok := msg.(*pb.ExecutionBundleHeze)
	require.Equal(t, true, ok)

	method, msg = getPayloadMethodAndMessage(9 * spe)
	require.Equal(t, GetPayloadMethodV6, method)
	_, ok = msg.(*pb.ExecutionBundleIzar)
	require.Equal(t, true, ok)
}
