package beacon_api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"github.com/OffchainLabs/prysm/v7/api"
	"github.com/OffchainLabs/prysm/v7/api/server/structs"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/validator/client/beacon-api/mock"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"go.uber.org/mock/gomock"
)

func testAttestationData() *ethpb.AttestationData {
	return &ethpb.AttestationData{
		Slot:            10,
		CommitteeIndex:  1,
		BeaconBlockRoot: make([]byte, fieldparams.RootLength),
		Source:          &ethpb.Checkpoint{Epoch: 0, Root: make([]byte, fieldparams.RootLength)},
		Target:          &ethpb.Checkpoint{Epoch: 1, Root: make([]byte, fieldparams.RootLength)},
	}
}

func TestBeaconApiValidatorClient_SubmitAttestationsPQ(t *testing.T) {
	handler := mock.NewMockHandler(gomock.NewController(t))
	attestation := &ethpb.SingleAttestationPQ{
		CommitteeId:   2,
		AttesterIndex: 3,
		Data:          testAttestationData(),
		Signature:     bytes.Repeat([]byte{0x01}, fieldparams.XMSSSignatureLength),
	}

	handler.EXPECT().Post(gomock.Any(), "/eth/v2/beacon/pool/attestations", map[string]string{api.VersionHeader: "pq"}, gomock.Any(), nil).DoAndReturn(
		func(_ context.Context, _ string, _ map[string]string, data *bytes.Buffer, _ any) error {
			var attestations []*structs.SingleAttestation
			require.NoError(t, json.Unmarshal(data.Bytes(), &attestations))
			require.Equal(t, 1, len(attestations))
			require.Equal(t, "2", attestations[0].CommitteeIndex)
			require.Equal(t, "3", attestations[0].AttesterIndex)
			require.Equal(t, hexutil.Encode(attestation.Signature), attestations[0].Signature)
			return nil
		},
	)

	c := &beaconApiValidatorClient{handler: handler}
	require.NoError(t, c.SubmitAttestationsPQ(t.Context(), []*ethpb.SingleAttestationPQ{attestation}))
}

func TestBeaconApiValidatorClient_ProduceBlockPQ(t *testing.T) {
	handler := mock.NewMockHandler(gomock.NewController(t))
	randaoReveal := bytes.Repeat([]byte{0x07}, fieldparams.VRFProofLength*fieldparams.RootLength)

	handler.EXPECT().Post(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, endpoint string, headers map[string]string, data *bytes.Buffer, _ any) error {
			path, query, ok := strings.Cut(endpoint, "?")
			require.Equal(t, true, ok)
			require.Equal(t, "/eth/v4/validator/blocks/12", path)

			params, err := url.ParseQuery(query)
			require.NoError(t, err)
			require.Equal(t, hexutil.Encode(randaoReveal), params.Get("randao_reveal"))
			require.Equal(t, "true", params.Get("include_payload"))
			require.Equal(t, hexutil.Encode([]byte("graffiti")), params.Get("graffiti"))

			require.Equal(t, "pq", headers[api.VersionHeader])
			require.Equal(t, pqEmptyBuilderConfig, data.String())

			// The beacon node answers with a block of another fork.
			return nil
		},
	)

	c := &beaconApiValidatorClient{handler: handler}
	_, err := c.ProduceBlockPQ(t.Context(), 12, randaoReveal, []byte("graffiti"))
	require.ErrorContains(t, `block of version ""`, err)
}

func TestBeaconApiValidatorClient_SubmitProposerPreferencesPQ(t *testing.T) {
	handler := mock.NewMockHandler(gomock.NewController(t))
	preferences := &ethpb.SignedProposerPreferencesPQ{
		Message: &ethpb.ProposerPreferences{
			DependentRoot:  make([]byte, fieldparams.RootLength),
			ProposalSlot:   primitives.Slot(20),
			ValidatorIndex: 3,
			FeeRecipient:   make([]byte, fieldparams.FeeRecipientLength),
			TargetGasLimit: 60_000_000,
		},
		Signature: bytes.Repeat([]byte{0x01}, fieldparams.XMSSSignatureLength),
	}

	handler.EXPECT().Post(gomock.Any(), "/eth/v1/validator/proposer_preferences", map[string]string{api.VersionHeader: "pq"}, gomock.Any(), nil).DoAndReturn(
		func(_ context.Context, _ string, _ map[string]string, data *bytes.Buffer, _ any) error {
			var decoded []*structs.SignedProposerPreferences
			require.NoError(t, json.Unmarshal(data.Bytes(), &decoded))
			require.Equal(t, 1, len(decoded))
			require.Equal(t, "20", decoded[0].Message.ProposalSlot)
			require.Equal(t, hexutil.Encode(preferences.Signature), decoded[0].Signature)
			return nil
		},
	)

	c := &beaconApiValidatorClient{handler: handler}
	require.NoError(t, c.SubmitProposerPreferencesPQ(t.Context(), []*ethpb.SignedProposerPreferencesPQ{preferences}))
}

func TestBeaconApiValidatorClient_PublishEnvelopePQ(t *testing.T) {
	handler := mock.NewMockHandler(gomock.NewController(t))

	handler.EXPECT().Post(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), nil).DoAndReturn(
		func(_ context.Context, endpoint string, headers map[string]string, _ *bytes.Buffer, _ any) error {
			require.Equal(t, "/eth/v1/beacon/execution_payload_envelopes?broadcast_validation=consensus", endpoint)
			require.Equal(t, "pq", headers[api.VersionHeader])
			require.Equal(t, "true", headers[api.BlobDataIncludedHeader])
			return nil
		},
	)

	c := &beaconApiValidatorClient{handler: handler}
	err := c.PublishEnvelopePQ(t.Context(), testSignedEnvelopePQ(), nil, nil)
	require.NoError(t, err)
}

func testSignedEnvelopePQ() *ethpb.SignedExecutionPayloadEnvelopePQ {
	return &ethpb.SignedExecutionPayloadEnvelopePQ{
		Message: &ethpb.ExecutionPayloadEnvelopePQ{
			Payload:               &enginev1.ExecutionPayloadGloas{},
			ExecutionRequests:     &enginev1.ExecutionRequestsPQ{},
			BeaconBlockRoot:       make([]byte, fieldparams.RootLength),
			ParentBeaconBlockRoot: make([]byte, fieldparams.RootLength),
		},
		Signature: bytes.Repeat([]byte{0x01}, fieldparams.XMSSSignatureLength),
	}
}
