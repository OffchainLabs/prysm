package structs

import (
	"encoding/json"
	"strings"
	"testing"

	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	eth "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"google.golang.org/protobuf/proto"
)

func testEnvelopeHezeProto() *eth.ExecutionPayloadEnvelopeHeze {
	gloas := testEnvelopeProto()
	gloas.Payload.Transactions = &enginev1.ProgressiveTransactionList{}
	gloas.Payload.Withdrawals = []*enginev1.Withdrawal{}
	gloas.Payload.ExtraData = []byte{}
	gloas.Payload.BlockAccessList = []byte{}
	requests := &enginev1.ExecutionRequestsHeze{
		Deposits:        []*enginev1.DepositRequest{},
		Withdrawals:     []*enginev1.WithdrawalRequest{},
		Consolidations:  []*enginev1.ConsolidationRequest{},
		BuilderDeposits: []*enginev1.BuilderDepositRequest{},
		BuilderExits:    []*enginev1.BuilderExitRequest{},
		ValidatorPqRegistrations: []*enginev1.ValidatorPQRegistrationRequest{{
			SourceAddress:   fillByteSlice(20, 0x01),
			ValidatorPubkey: fillByteSlice(48, 0x02),
			PqData:          fillByteSlice(80, 0x03),
			SweepThreshold:  []byte{0x34, 0x12},
		}},
		BuilderPqRegistrations: []*enginev1.BuilderPQRegistrationRequest{{
			SourceAddress: fillByteSlice(20, 0x04),
			BuilderPubkey: fillByteSlice(48, 0x05),
			PqData:        fillByteSlice(40, 0x06),
		}},
	}
	return &eth.ExecutionPayloadEnvelopeHeze{
		Payload:               gloas.Payload,
		ExecutionRequests:     requests,
		BuilderIndex:          gloas.BuilderIndex,
		BeaconBlockRoot:       gloas.BeaconBlockRoot,
		ParentBeaconBlockRoot: gloas.ParentBeaconBlockRoot,
	}
}

func TestExecutionPayloadEnvelopeHeze_RoundTrip(t *testing.T) {
	envelope := testEnvelopeHezeProto()
	want, err := envelope.HashTreeRoot()
	require.NoError(t, err)

	data, err := ExecutionPayloadEnvelopeJSON(envelope)
	require.NoError(t, err)
	var decoded ExecutionPayloadEnvelopeHeze
	require.NoError(t, json.Unmarshal(data, &decoded))
	require.Equal(t, "4660", decoded.ExecutionRequests.ValidatorPQRegistrations[0].SweepThreshold)

	got, err := ExecutionPayloadEnvelopeFromJSON(version.Heze, data)
	require.NoError(t, err)
	heze, ok := got.(*eth.ExecutionPayloadEnvelopeHeze)
	require.Equal(t, true, ok)
	root, err := heze.HashTreeRoot()
	require.NoError(t, err)
	require.Equal(t, want, root)

	asGloas, err := ExecutionPayloadEnvelopeFromJSON(version.Gloas, data)
	require.NoError(t, err)
	gloas, ok := asGloas.(*eth.ExecutionPayloadEnvelope)
	require.Equal(t, true, ok)
	gloasRoot, err := gloas.HashTreeRoot()
	require.NoError(t, err)
	require.NotEqual(t, want, gloasRoot)

	_, err = ExecutionPayloadEnvelopeJSON(&eth.SignedExecutionPayloadEnvelope{})
	require.ErrorContains(t, "unsupported execution payload envelope type", err)
}

func TestExecutionPayloadEnvelope_RequestErrorsNameTheFieldOnce(t *testing.T) {
	data, err := ExecutionPayloadEnvelopeJSON(testEnvelopeHezeProto())
	require.NoError(t, err)
	var heze ExecutionPayloadEnvelopeHeze
	require.NoError(t, json.Unmarshal(data, &heze))
	heze.ExecutionRequests.ValidatorPQRegistrations[0].SweepThreshold = "not a number"
	_, err = heze.ToConsensus()
	require.ErrorContains(t, "ExecutionRequests.ValidatorPQRegistrations[0].SweepThreshold", err)
	require.Equal(t, false, strings.Contains(err.Error(), "ExecutionRequests.ExecutionRequests"))

	data, err = ExecutionPayloadEnvelopeJSON(testEnvelopeProto())
	require.NoError(t, err)
	var gloas ExecutionPayloadEnvelope
	require.NoError(t, json.Unmarshal(data, &gloas))
	gloas.ExecutionRequests.Deposits = []*DepositRequest{{Pubkey: "not hex"}}
	_, err = gloas.ToConsensus()
	require.ErrorContains(t, "ExecutionRequests.Deposits[0]", err)
	require.Equal(t, false, strings.Contains(err.Error(), "ExecutionRequests.ExecutionRequests"))
}

func TestGenericSignedExecutionPayloadEnvelope_FromJSONAndSSZ(t *testing.T) {
	signature := fillByteSlice(fieldparams.BLSSignatureLength, 0x77)
	heze := &eth.SignedExecutionPayloadEnvelopeHeze{Message: testEnvelopeHezeProto(), Signature: signature}
	gloasMessage := testEnvelopeProto()
	gloasMessage.Payload = heze.Message.Payload
	gloas := &eth.SignedExecutionPayloadEnvelope{Message: gloasMessage, Signature: signature}
	izar := &eth.SignedExecutionPayloadEnvelopeIzar{Message: testEnvelopeIzarProto(), Signature: testXMSSSignature(0x78)}
	blobs := [][]byte{fillByteSlice(fieldparams.BlobSize, 0x08)}
	proofs := [][]byte{fillByteSlice(48, 0x09)}

	tests := []struct {
		name      string
		version   int
		withBlobs bool
		signed    proto.Message
		ssz       func() ([]byte, error)
		json      func() (any, error)
		unpack    func(*eth.GenericSignedExecutionPayloadEnvelope) (proto.Message, [][]byte, [][]byte)
	}{
		{
			name: "gloas", version: version.Gloas, signed: gloas, ssz: gloas.MarshalSSZ,
			json: func() (any, error) { return SignedExecutionPayloadEnvelopeFromConsensus(gloas) },
			unpack: func(g *eth.GenericSignedExecutionPayloadEnvelope) (proto.Message, [][]byte, [][]byte) {
				return g.GetSignedEnvelope(), nil, nil
			},
		},
		{
			name: "gloas contents", version: version.Gloas, withBlobs: true, signed: gloas,
			ssz:  (&eth.SignedExecutionPayloadEnvelopeContents{SignedExecutionPayloadEnvelope: gloas, KzgProofs: proofs, Blobs: blobs}).MarshalSSZ,
			json: func() (any, error) { return SignedExecutionPayloadEnvelopeContentsFromConsensus(gloas, proofs, blobs) },
			unpack: func(g *eth.GenericSignedExecutionPayloadEnvelope) (proto.Message, [][]byte, [][]byte) {
				return g.GetContents().GetSignedExecutionPayloadEnvelope(), g.GetContents().GetKzgProofs(), g.GetContents().GetBlobs()
			},
		},
		{
			name: "heze", version: version.Heze, signed: heze, ssz: heze.MarshalSSZ,
			json: func() (any, error) { return SignedExecutionPayloadEnvelopeHezeFromConsensus(heze) },
			unpack: func(g *eth.GenericSignedExecutionPayloadEnvelope) (proto.Message, [][]byte, [][]byte) {
				return g.GetSignedEnvelopeHeze(), nil, nil
			},
		},
		{
			name: "heze contents", version: version.Heze, withBlobs: true, signed: heze,
			ssz: (&eth.SignedExecutionPayloadEnvelopeContentsHeze{SignedExecutionPayloadEnvelope: heze, KzgProofs: proofs, Blobs: blobs}).MarshalSSZ,
			json: func() (any, error) {
				return SignedExecutionPayloadEnvelopeContentsHezeFromConsensus(heze, proofs, blobs)
			},
			unpack: func(g *eth.GenericSignedExecutionPayloadEnvelope) (proto.Message, [][]byte, [][]byte) {
				return g.GetContentsHeze().GetSignedExecutionPayloadEnvelope(), g.GetContentsHeze().GetKzgProofs(), g.GetContentsHeze().GetBlobs()
			},
		},
		{
			name: "izar", version: version.Izar, signed: izar, ssz: izar.MarshalSSZ,
			json: func() (any, error) { return SignedExecutionPayloadEnvelopeIzarFromConsensus(izar) },
			unpack: func(g *eth.GenericSignedExecutionPayloadEnvelope) (proto.Message, [][]byte, [][]byte) {
				return g.GetSignedEnvelopeIzar(), nil, nil
			},
		},
		{
			name: "izar contents", version: version.Izar, withBlobs: true, signed: izar,
			ssz: (&eth.SignedExecutionPayloadEnvelopeContentsIzar{SignedExecutionPayloadEnvelope: izar, KzgProofs: proofs, Blobs: blobs}).MarshalSSZ,
			json: func() (any, error) {
				return SignedExecutionPayloadEnvelopeContentsIzarFromConsensus(izar, proofs, blobs)
			},
			unpack: func(g *eth.GenericSignedExecutionPayloadEnvelope) (proto.Message, [][]byte, [][]byte) {
				return g.GetContentsIzar().GetSignedExecutionPayloadEnvelope(), g.GetContentsIzar().GetKzgProofs(), g.GetContentsIzar().GetBlobs()
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			wantSSZ, err := tt.signed.(interface{ MarshalSSZ() ([]byte, error) }).MarshalSSZ()
			require.NoError(t, err)
			check := func(generic *eth.GenericSignedExecutionPayloadEnvelope) {
				signed, gotProofs, gotBlobs := tt.unpack(generic)
				gotSSZ, err := signed.(interface{ MarshalSSZ() ([]byte, error) }).MarshalSSZ()
				require.NoError(t, err)
				require.DeepEqual(t, wantSSZ, gotSSZ)
				if tt.withBlobs {
					require.DeepEqual(t, proofs, gotProofs)
					require.DeepEqual(t, blobs, gotBlobs)
				}
			}

			sszBody, err := tt.ssz()
			require.NoError(t, err)
			generic, err := GenericSignedExecutionPayloadEnvelopeFromSSZ(tt.version, tt.withBlobs, sszBody)
			require.NoError(t, err)
			check(generic)

			jsonValue, err := tt.json()
			require.NoError(t, err)
			jsonBody, err := json.Marshal(jsonValue)
			require.NoError(t, err)
			generic, err = GenericSignedExecutionPayloadEnvelopeFromJSON(tt.version, tt.withBlobs, jsonBody)
			require.NoError(t, err)
			check(generic)

			other := version.Heze
			if tt.version == version.Heze {
				other = version.Gloas
			}
			_, err = GenericSignedExecutionPayloadEnvelopeFromSSZ(other, tt.withBlobs, sszBody)
			require.NotNil(t, err)
		})
	}
}
