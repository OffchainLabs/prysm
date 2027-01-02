package beacon_api

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"

	"github.com/OffchainLabs/prysm/v7/api/server/structs"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/validator/client/beacon-api/mock"
	"github.com/OffchainLabs/prysm/v7/validator/izarkeys"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"go.uber.org/mock/gomock"
)

func TestIzarStateValidatorsProvider_StateValidators(t *testing.T) {
	// Each subtest schedules the Izar fork: a nested config override does not restore the config of its parent.
	registry, blsKey := testIzarRegistry(t)

	xmssKey, ok := registry.XMSSPubkey(blsKey)
	require.Equal(t, true, ok)

	vrfRoot := [fieldparams.VRFNodeLength]byte{0x01}
	blsHex, xmssHex, vrfRootHex := hexutil.Encode(blsKey[:]), hexutil.Encode(xmssKey[:]), hexutil.Encode(vrfRoot[:])
	otherXMSSHex := hexutil.Encode(make([]byte, fieldparams.XMSSPubkeyLength))

	t.Run("translates the public keys", func(t *testing.T) {
		setIzarForkEpoch(t, 0)

		handler := mock.NewMockHandler(gomock.NewController(t))
		expectPost(t, handler, "/eth/v1/beacon/states/head/validators", []string{"7", xmssHex}, []*structs.ValidatorContainerIzar{
			testValidatorIzar("3", xmssHex, vrfRootHex),
			testValidatorIzar("7", otherXMSSHex, vrfRootHex),
		})

		provider := izarStateValidatorsProvider{handler: handler, keys: registry}
		resp, err := provider.StateValidators(t.Context(), []string{blsHex}, []primitives.ValidatorIndex{7}, nil)
		require.NoError(t, err)
		require.Equal(t, true, resp.Finalized)
		require.Equal(t, 2, len(resp.Data))

		// One of the validators of the validator client: its client public key.
		require.Equal(t, "3", resp.Data[0].Index)
		require.Equal(t, "active_ongoing", resp.Data[0].Status)
		require.Equal(t, blsHex, resp.Data[0].Validator.Pubkey)
		require.Equal(t, "32000000000", resp.Data[0].Validator.EffectiveBalance)
		require.Equal(t, "4", resp.Data[0].Validator.ActivationEpoch)

		// Another validator, asked by index: its XMSS public key.
		require.Equal(t, "7", resp.Data[1].Index)
		require.Equal(t, otherXMSSHex, resp.Data[1].Validator.Pubkey)
	})

	t.Run("invalid VRF root", func(t *testing.T) {
		setIzarForkEpoch(t, 0)

		handler := mock.NewMockHandler(gomock.NewController(t))
		expectPost(t, handler, "/eth/v1/beacon/states/head/validators", []string{xmssHex}, []*structs.ValidatorContainerIzar{
			testValidatorIzar("3", xmssHex, "0x01"),
		})

		provider := izarStateValidatorsProvider{handler: handler, keys: registry}
		_, err := provider.StateValidators(t.Context(), []string{blsHex}, nil, nil)
		require.ErrorContains(t, "decode VRF root", err)
	})

	t.Run("asks nothing for unknown public keys", func(t *testing.T) {
		setIzarForkEpoch(t, 0)

		// The mock fails the test on any request.
		handler := mock.NewMockHandler(gomock.NewController(t))

		unknown := hexutil.Encode(make([]byte, fieldparams.BLSPubkeyLength))
		provider := izarStateValidatorsProvider{handler: handler, keys: registry}
		resp, err := provider.StateValidators(t.Context(), []string{unknown}, nil, nil)
		require.NoError(t, err)
		require.Equal(t, 0, len(resp.Data))
	})

	t.Run("invalid client public key", func(t *testing.T) {
		setIzarForkEpoch(t, 0)

		handler := mock.NewMockHandler(gomock.NewController(t))
		provider := izarStateValidatorsProvider{handler: handler, keys: registry}
		_, err := provider.StateValidators(t.Context(), []string{xmssHex}, nil, nil)
		require.ErrorContains(t, "decode client public key", err)
	})

	t.Run("head state still before the fork", func(t *testing.T) {
		setIzarForkEpoch(t, 0)

		handler := mock.NewMockHandler(gomock.NewController(t))
		expectPost(t, handler, "/eth/v1/beacon/states/head/validators", []string{"7"}, []*structs.ValidatorContainerIzar{
			testValidatorIzar("7", blsHex, ""),
		})

		provider := izarStateValidatorsProvider{handler: handler, keys: registry}
		resp, err := provider.StateValidatorsForHead(t.Context(), nil, []primitives.ValidatorIndex{7}, nil)
		require.NoError(t, err)
		require.Equal(t, 1, len(resp.Data))
		require.Equal(t, blsHex, resp.Data[0].Validator.Pubkey)
	})

	t.Run("head before the fork", func(t *testing.T) {
		setIzarForkEpoch(t, 2)

		// The handler mock fails the test on any request: the BLS provider answers.
		want := &structs.GetValidatorsResponse{Data: []*structs.ValidatorContainer{{Index: "3"}}}
		inner := mock.NewMockStateValidatorsProvider(gomock.NewController(t))
		inner.EXPECT().StateValidators(gomock.Any(), []string{blsHex}, []primitives.ValidatorIndex{7}, nil).Return(want, nil)
		inner.EXPECT().StateValidatorsForHead(gomock.Any(), []string{blsHex}, []primitives.ValidatorIndex{7}, nil).Return(want, nil)

		provider := izarStateValidatorsProvider{
			inner:           inner,
			genesisProvider: genesisEpochsAgo(t, 1),
			handler:         mock.NewMockHandler(gomock.NewController(t)),
			keys:            registry,
		}

		resp, err := provider.StateValidators(t.Context(), []string{blsHex}, []primitives.ValidatorIndex{7}, nil)
		require.NoError(t, err)
		require.Equal(t, want, resp)

		resp, err = provider.StateValidatorsForHead(t.Context(), []string{blsHex}, []primitives.ValidatorIndex{7}, nil)
		require.NoError(t, err)
		require.Equal(t, want, resp)
	})

	t.Run("head after the fork", func(t *testing.T) {
		setIzarForkEpoch(t, 2)

		handler := mock.NewMockHandler(gomock.NewController(t))
		expectPost(t, handler, "/eth/v1/beacon/states/head/validators", []string{xmssHex}, []*structs.ValidatorContainerIzar{
			testValidatorIzar("3", xmssHex, vrfRootHex),
		})

		// The inner mock fails the test on any request.
		provider := izarStateValidatorsProvider{
			inner:           mock.NewMockStateValidatorsProvider(gomock.NewController(t)),
			genesisProvider: genesisEpochsAgo(t, 2),
			handler:         handler,
			keys:            registry,
		}

		resp, err := provider.StateValidators(t.Context(), []string{blsHex}, nil, nil)
		require.NoError(t, err)
		require.Equal(t, 1, len(resp.Data))
		require.Equal(t, blsHex, resp.Data[0].Validator.Pubkey)
	})

	t.Run("state at a slot before the fork", func(t *testing.T) {
		setIzarForkEpoch(t, 2)
		lastSlot := 2*params.BeaconConfig().SlotsPerEpoch - 1

		// The handler mock fails the test on any request: the BLS provider answers.
		want := &structs.GetValidatorsResponse{Data: []*structs.ValidatorContainer{{Index: "3"}}}
		inner := mock.NewMockStateValidatorsProvider(gomock.NewController(t))
		inner.EXPECT().StateValidatorsForSlot(gomock.Any(), lastSlot, []string{blsHex}, nil, nil).Return(want, nil)

		provider := izarStateValidatorsProvider{inner: inner, handler: mock.NewMockHandler(gomock.NewController(t)), keys: registry}
		resp, err := provider.StateValidatorsForSlot(t.Context(), lastSlot, []string{blsHex}, nil, nil)
		require.NoError(t, err)
		require.Equal(t, want, resp)
	})

	t.Run("state at a slot", func(t *testing.T) {
		setIzarForkEpoch(t, 0)

		handler := mock.NewMockHandler(gomock.NewController(t))
		expectPost(t, handler, "/eth/v1/beacon/states/5/validators", []string{xmssHex}, []*structs.ValidatorContainerIzar{
			testValidatorIzar("3", xmssHex, vrfRootHex),
		})

		provider := izarStateValidatorsProvider{handler: handler, keys: registry}
		resp, err := provider.StateValidatorsForSlot(t.Context(), 5, []string{blsHex}, nil, nil)
		require.NoError(t, err)
		require.Equal(t, 1, len(resp.Data))
		require.Equal(t, blsHex, resp.Data[0].Validator.Pubkey)
	})
}

func testIzarRegistry(t *testing.T) (*izarkeys.Registry, [fieldparams.BLSPubkeyLength]byte) {
	registry := izarkeys.NewRegistry(izarkeys.Config{
		Seed:       make([]byte, 32),
		ChainID:    1,
		XMSSLeaves: izarkeys.Range{Last: 1},
		VRFSlots:   izarkeys.Range{Last: 1},
	})
	require.NoError(t, registry.Load(t.Context()))

	return registry, registry.Pubkeys()[0]
}

// expectPost expects one state validators request to `endpoint` for `ids`, answered with `validators`.
func expectPost(t *testing.T, handler *mock.MockHandler, endpoint string, ids []string, validators []*structs.ValidatorContainerIzar) {
	handler.EXPECT().Post(gomock.Any(), endpoint, nil, gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, _ string, _ map[string]string, data *bytes.Buffer, resp any) error {
			var req structs.GetValidatorsRequest
			require.NoError(t, json.Unmarshal(data.Bytes(), &req))
			require.DeepEqual(t, ids, req.Ids)

			*resp.(*structs.GetValidatorsResponseIzar) = structs.GetValidatorsResponseIzar{Finalized: true, Data: validators}
			return nil
		},
	)
}

func testValidatorIzar(index, pubkey, vrfRoot string) *structs.ValidatorContainerIzar {
	return &structs.ValidatorContainerIzar{
		Index:   index,
		Balance: "32000000000",
		Status:  "active_ongoing",
		Validator: &structs.ValidatorIzar{
			Pubkey:                     pubkey,
			VrfRoot:                    vrfRoot,
			EffectiveBalance:           "32000000000",
			ActivationEligibilityEpoch: "3",
			ActivationEpoch:            "4",
			ExitEpoch:                  "18446744073709551615",
			WithdrawableEpoch:          "18446744073709551615",
		},
	}
}
