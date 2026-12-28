package beacon_api

import (
	"strconv"
	"testing"
	"time"

	"github.com/OffchainLabs/prysm/v7/api/server/structs"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/validator/client/beacon-api/mock"
	"github.com/pkg/errors"
	"go.uber.org/mock/gomock"
)

// setPQForkEpoch schedules the PQ fork at `epoch` for the duration of the test.
func setPQForkEpoch(t *testing.T, epoch primitives.Epoch) {
	params.SetupTestConfigCleanup(t)
	config := params.BeaconConfig().Copy()
	config.PQForkEpoch = epoch
	params.OverrideBeaconConfig(config)
}

// genesisEpochsAgo returns a genesis provider whose chain started `epochs` epochs ago, plus one slot.
func genesisEpochsAgo(t *testing.T, epochs uint64) *mock.MockGenesisProvider {
	elapsed := time.Duration(epochs*uint64(params.BeaconConfig().SlotsPerEpoch)+1) * params.BeaconConfig().SlotDuration()
	genesisTime := time.Now().Add(-elapsed).Unix()

	provider := mock.NewMockGenesisProvider(gomock.NewController(t))
	provider.EXPECT().Genesis(gomock.Any()).Return(&structs.Genesis{GenesisTime: strconv.FormatInt(genesisTime, 10)}, nil).AnyTimes()

	return provider
}

func TestIsPQEpoch(t *testing.T) {
	t.Run("not scheduled", func(t *testing.T) {
		setPQForkEpoch(t, params.BeaconConfig().FarFutureEpoch)
		require.Equal(t, false, isPQEpoch(0))
		require.Equal(t, false, isPQEpoch(1_000_000))
	})

	t.Run("scheduled", func(t *testing.T) {
		setPQForkEpoch(t, 2)
		require.Equal(t, false, isPQEpoch(1))
		require.Equal(t, true, isPQEpoch(2))
		require.Equal(t, true, isPQEpoch(3))
	})
}

func TestIsPQForkActive(t *testing.T) {
	t.Run("not scheduled", func(t *testing.T) {
		setPQForkEpoch(t, params.BeaconConfig().FarFutureEpoch)

		// The mock fails the test on any request.
		isPQ, err := isPQForkActive(t.Context(), mock.NewMockGenesisProvider(gomock.NewController(t)))
		require.NoError(t, err)
		require.Equal(t, false, isPQ)
	})

	t.Run("at genesis", func(t *testing.T) {
		setPQForkEpoch(t, 0)

		// The mock fails the test on any request.
		isPQ, err := isPQForkActive(t.Context(), mock.NewMockGenesisProvider(gomock.NewController(t)))
		require.NoError(t, err)
		require.Equal(t, true, isPQ)
	})

	t.Run("before the fork", func(t *testing.T) {
		setPQForkEpoch(t, 2)

		isPQ, err := isPQForkActive(t.Context(), genesisEpochsAgo(t, 1))
		require.NoError(t, err)
		require.Equal(t, false, isPQ)
	})

	t.Run("after the fork", func(t *testing.T) {
		setPQForkEpoch(t, 2)

		isPQ, err := isPQForkActive(t.Context(), genesisEpochsAgo(t, 2))
		require.NoError(t, err)
		require.Equal(t, true, isPQ)
	})

	t.Run("genesis error", func(t *testing.T) {
		setPQForkEpoch(t, 2)

		provider := mock.NewMockGenesisProvider(gomock.NewController(t))
		provider.EXPECT().Genesis(gomock.Any()).Return(nil, errors.New("boom"))

		_, err := isPQForkActive(t.Context(), provider)
		require.ErrorContains(t, "boom", err)
	})
}
