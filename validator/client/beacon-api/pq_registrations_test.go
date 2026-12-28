package beacon_api

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"

	"github.com/OffchainLabs/prysm/v7/api/server/structs"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/validator/client/beacon-api/mock"
	"github.com/OffchainLabs/prysm/v7/validator/client/iface"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/pkg/errors"
	"go.uber.org/mock/gomock"
)

func TestBeaconApiValidatorClient_ValidatorPQRegistrations(t *testing.T) {
	var (
		blsPubkey     = [fieldparams.BLSPubkeyLength]byte{0xb3, 0x84}
		xmssPubkey    = [fieldparams.XMSSPubkeyLength]byte{0x45, 0xd1}
		vrfRoot       = [fieldparams.VRFNodeLength]byte{0x4f, 0x79}
		sourceAddress = [fieldparams.FeeRecipientLength]byte{0x5b, 0x38}
	)

	// registration returns the JSON registration of the validator of index `index`, with `pqData` as its PQ data.
	registration := func(index, pqData string) *structs.ValidatorPQRegistrationInfo {
		return &structs.ValidatorPQRegistrationInfo{
			ValidatorIndex:  index,
			ValidatorPubkey: hexutil.Encode(blsPubkey[:]),
			SourceAddress:   hexutil.Encode(sourceAddress[:]),
			PqData:          pqData,
		}
	}

	validPQData := hexutil.Encode(append(xmssPubkey[:], vrfRoot[:]...))

	// expectRequest expects one registrations request for `ids`, answered with `response`, or failing with `err`.
	expectRequest := func(t *testing.T, ids []string, response *structs.GetValidatorPQRegistrationsResponse, err error) *mock.MockHandler {
		handler := mock.NewMockHandler(gomock.NewController(t))
		handler.EXPECT().Post(gomock.Any(), "/eth/v1/beacon/states/head/validator_pq_registrations", nil, gomock.Any(), gomock.Any()).DoAndReturn(
			func(_ context.Context, _ string, _ map[string]string, data *bytes.Buffer, resp any) error {
				var request structs.GetValidatorPQRegistrationsRequest
				require.NoError(t, json.Unmarshal(data.Bytes(), &request))
				require.DeepEqual(t, ids, request.Ids)

				if err != nil {
					return err
				}

				*resp.(*structs.GetValidatorPQRegistrationsResponse) = *response
				return nil
			},
		)

		return handler
	}

	t.Run("registrations", func(t *testing.T) {
		// Validator 5 has no registration: it is absent from the response.
		response := &structs.GetValidatorPQRegistrationsResponse{Data: []*structs.ValidatorPQRegistrationInfo{registration("3", validPQData)}}
		client := &beaconApiValidatorClient{handler: expectRequest(t, []string{"3", "5"}, response, nil)}

		registrations, err := client.ValidatorPQRegistrations(t.Context(), []primitives.ValidatorIndex{3, 5})
		require.NoError(t, err)
		require.DeepEqual(t, []*iface.ValidatorPQRegistration{{
			Index:         3,
			BLSPubkey:     blsPubkey,
			XMSSPubkey:    xmssPubkey,
			VRFRoot:       vrfRoot,
			SourceAddress: sourceAddress,
		}}, registrations)
	})

	t.Run("no index", func(t *testing.T) {
		// The mock fails the test on any request.
		client := &beaconApiValidatorClient{handler: mock.NewMockHandler(gomock.NewController(t))}

		registrations, err := client.ValidatorPQRegistrations(t.Context(), nil)
		require.NoError(t, err)
		require.Equal(t, 0, len(registrations))
	})

	t.Run("request error", func(t *testing.T) {
		client := &beaconApiValidatorClient{handler: expectRequest(t, []string{"3"}, nil, errors.New("boom"))}

		_, err := client.ValidatorPQRegistrations(t.Context(), []primitives.ValidatorIndex{3})
		require.ErrorContains(t, "boom", err)
	})

	t.Run("no data", func(t *testing.T) {
		client := &beaconApiValidatorClient{handler: expectRequest(t, []string{"3"}, &structs.GetValidatorPQRegistrationsResponse{}, nil)}

		_, err := client.ValidatorPQRegistrations(t.Context(), []primitives.ValidatorIndex{3})
		require.ErrorContains(t, "no data", err)
	})

	t.Run("invalid PQ data", func(t *testing.T) {
		// The PQ data holds the leanXMSS public key only, without the VRF root.
		response := &structs.GetValidatorPQRegistrationsResponse{
			Data: []*structs.ValidatorPQRegistrationInfo{registration("3", hexutil.Encode(xmssPubkey[:]))},
		}
		client := &beaconApiValidatorClient{handler: expectRequest(t, []string{"3"}, response, nil)}

		_, err := client.ValidatorPQRegistrations(t.Context(), []primitives.ValidatorIndex{3})
		require.ErrorContains(t, "decode PQ data", err)
	})

	t.Run("invalid validator index", func(t *testing.T) {
		response := &structs.GetValidatorPQRegistrationsResponse{Data: []*structs.ValidatorPQRegistrationInfo{registration("three", validPQData)}}
		client := &beaconApiValidatorClient{handler: expectRequest(t, []string{"3"}, response, nil)}

		_, err := client.ValidatorPQRegistrations(t.Context(), []primitives.ValidatorIndex{3})
		require.ErrorContains(t, "parse validator index", err)
	})
}
