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

// setIzarForkEpoch schedules the Izar fork at `epoch` for the duration of the test.
func setIzarForkEpoch(t *testing.T, epoch primitives.Epoch) {
	params.SetupTestConfigCleanup(t)
	config := params.BeaconConfig().Copy()
	config.IzarForkEpoch = epoch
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

func TestIsIzarEpoch(t *testing.T) {
	t.Run("not scheduled", func(t *testing.T) {
		setIzarForkEpoch(t, params.BeaconConfig().FarFutureEpoch)
		require.Equal(t, false, isIzarEpoch(0))
		require.Equal(t, false, isIzarEpoch(1_000_000))
	})

	t.Run("scheduled", func(t *testing.T) {
		setIzarForkEpoch(t, 2)
		require.Equal(t, false, isIzarEpoch(1))
		require.Equal(t, true, isIzarEpoch(2))
		require.Equal(t, true, isIzarEpoch(3))
	})
}

func TestIsIzarForkActive(t *testing.T) {
	t.Run("not scheduled", func(t *testing.T) {
		setIzarForkEpoch(t, params.BeaconConfig().FarFutureEpoch)

		// The mock fails the test on any request.
		isIzar, err := isIzarForkActive(t.Context(), mock.NewMockGenesisProvider(gomock.NewController(t)))
		require.NoError(t, err)
		require.Equal(t, false, isIzar)
	})

	t.Run("at genesis", func(t *testing.T) {
		setIzarForkEpoch(t, 0)

		// The mock fails the test on any request.
		isIzar, err := isIzarForkActive(t.Context(), mock.NewMockGenesisProvider(gomock.NewController(t)))
		require.NoError(t, err)
		require.Equal(t, true, isIzar)
	})

	t.Run("before the fork", func(t *testing.T) {
		setIzarForkEpoch(t, 2)

		isIzar, err := isIzarForkActive(t.Context(), genesisEpochsAgo(t, 1))
		require.NoError(t, err)
		require.Equal(t, false, isIzar)
	})

	t.Run("after the fork", func(t *testing.T) {
		setIzarForkEpoch(t, 2)

		isIzar, err := isIzarForkActive(t.Context(), genesisEpochsAgo(t, 2))
		require.NoError(t, err)
		require.Equal(t, true, isIzar)
	})

	t.Run("genesis error", func(t *testing.T) {
		setIzarForkEpoch(t, 2)

		provider := mock.NewMockGenesisProvider(gomock.NewController(t))
		provider.EXPECT().Genesis(gomock.Any()).Return(nil, errors.New("boom"))

		_, err := isIzarForkActive(t.Context(), provider)
		require.ErrorContains(t, "boom", err)
	})
}
