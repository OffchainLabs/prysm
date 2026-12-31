package beacon_api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	neturl "net/url"
	"testing"
	"time"

	"github.com/OffchainLabs/prysm/v7/api"
	"github.com/OffchainLabs/prysm/v7/api/rest"
	"github.com/OffchainLabs/prysm/v7/api/server/structs"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/config/proposer"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/testing/assert"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
	"github.com/OffchainLabs/prysm/v7/validator/client/beacon-api/mock"
	testhelpers "github.com/OffchainLabs/prysm/v7/validator/client/beacon-api/test-helpers"
	"github.com/OffchainLabs/prysm/v7/validator/client/cache"
	"github.com/OffchainLabs/prysm/v7/validator/client/iface"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"go.uber.org/mock/gomock"
)

// TestBeaconBlockV4_DecodeClosureCachesWinningResponse exercises the decode
// closure passed to blockFreshnessOptions: when the racing SSZ read accepts a
// candidate, that closure records the decoded block so beaconBlockV4 can reuse
// it instead of decoding the winning response a second time.
func TestBeaconBlockV4_DecodeClosureCachesWinningResponse(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	const slot = primitives.Slot(1)

	parentRoot := [32]byte{0x42}
	block := util.HydrateBeaconBlockGloas(&ethpb.BeaconBlockGloas{Slot: slot, ParentRoot: parentRoot[:]})
	sszData, err := block.MarshalSSZ()
	require.NoError(t, err)

	respHeader := http.Header{
		"Content-Type":                     []string{api.OctetStreamMediaType},
		api.ExecutionPayloadIncludedHeader: []string{"false"},
	}

	// A freshness hint announcing the block's parent root wires the decode
	// closure into the SSZ acceptance check.
	ctx := iface.WithHint(t.Context(), iface.Hint{
		Head:     func() (iface.Head, bool) { return iface.Head{Root: parentRoot, Slot: slot}, true },
		Deadline: time.Time{},
	})

	builderConfig := &ethpb.BuilderConfig{BuilderBoostFactor: uint64(proposer.NeutralBuilderBoostFactor)}
	expectedBody, err := builderConfig.MarshalSSZ()
	require.NoError(t, err)

	handler := mock.NewMockHandler(ctrl)
	handler.EXPECT().RequestSSZWithFallback(
		gomock.Any(),
		fmt.Sprintf("/eth/v4/validator/blocks/%d?include_payload=false", slot),
		gomock.Any(),
		gomock.Any(),
		gomock.Any(),
		gomock.Any(),
	).DoAndReturn(func(_ context.Context, _ string, _ map[string]string, sszFn, _ func() ([]byte, error), opts ...rest.QueryOption) ([]byte, http.Header, error) {
		body, err := sszFn()
		require.NoError(t, err)
		require.DeepEqual(t, expectedBody, body)
		// Simulate the racing handler applying the acceptance check to a
		// candidate response, which runs the decode closure under test.
		cfg := rest.ResolveOptions(opts...)
		require.Equal(t, true, cfg.SSZAccept(sszData, respHeader))
		return sszData, respHeader, nil
	}).Times(1)

	validatorClient := &beaconApiValidatorClient{handler: handler}
	got, err := validatorClient.beaconBlockV4(ctx, slot, neturl.Values{}, builderConfig)
	require.NoError(t, err)

	want := &ethpb.GenericBeaconBlock{Block: &ethpb.GenericBeaconBlock_Gloas{Gloas: block}}
	assert.DeepEqual(t, want, got)
}

// TestBeaconBlock_DecodeClosureCachesWinningResponse exercises the decode
// closure passed to blockFreshnessOptions on the pre-Gloas (v3) path: when the
// racing SSZ read runs the acceptance check, that closure records the decoded
// block so beaconBlock can reuse it instead of decoding the winning response
// a second time.
func TestBeaconBlock_DecodeClosureCachesWinningResponse(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	proto := testhelpers.GenerateProtoElectraBeaconBlockContents()
	sszData, err := proto.MarshalSSZ()
	require.NoError(t, err)

	const slot = primitives.Slot(1)
	randaoReveal := []byte{2}
	graffiti := bytesutil.PadTo([]byte{3}, 32)

	respHeader := http.Header{
		"Content-Type":                    []string{api.OctetStreamMediaType},
		api.VersionHeader:                 []string{"electra"},
		api.ExecutionPayloadBlindedHeader: []string{"false"},
	}

	// The generated block builds on this parent root; announcing it as the head
	// makes the SSZ acceptance check match the candidate.
	var parentRoot [32]byte
	copy(parentRoot[:], proto.Block.ParentRoot)

	// A freshness hint wires the decode closure into the SSZ acceptance check.
	ctx := iface.WithHint(t.Context(), iface.Hint{
		Head:     func() (iface.Head, bool) { return iface.Head{Root: parentRoot, Slot: slot}, true },
		Deadline: time.Time{},
	})

	handler := mock.NewMockHandler(ctrl)
	handler.EXPECT().GetSSZ(
		gomock.Any(),
		fmt.Sprintf("/eth/v3/validator/blocks/%d?graffiti=%s&randao_reveal=%s", slot, hexutil.Encode(graffiti), hexutil.Encode(randaoReveal)),
		gomock.Any(),
	).DoAndReturn(func(_ context.Context, _ string, opts ...rest.QueryOption) ([]byte, http.Header, error) {
		// Simulate the racing handler applying the acceptance check, which runs
		// the decode closure under test and records the decoded block. The block
		// builds on the announced head, so the candidate must be accepted.
		require.Equal(t, true, rest.ResolveOptions(opts...).SSZAccept(sszData, respHeader))
		return sszData, respHeader, nil
	}).Times(1)

	validatorClient := &beaconApiValidatorClient{handler: handler}
	got, err := validatorClient.beaconBlock(ctx, slot, randaoReveal, graffiti, nil)
	require.NoError(t, err)

	want := &ethpb.GenericBeaconBlock{Block: &ethpb.GenericBeaconBlock_Electra{Electra: proto}}
	assert.DeepEqual(t, want, got)
}

func TestGetBeaconBlock_RequestFailed(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	ctx := t.Context()

	handler := mock.NewMockHandler(ctrl)
	handler.EXPECT().GetSSZ(
		gomock.Any(),
		gomock.Any(),
	).Return(
		nil,
		nil,
		errors.New("foo error"),
	).Times(1)

	validatorClient := &beaconApiValidatorClient{handler: handler}
	_, err := validatorClient.beaconBlock(ctx, 1, []byte{1}, []byte{2}, nil)
	assert.ErrorContains(t, "foo error", err)
}

func TestGetBeaconBlock_GraffitiIs32Bytes(t *testing.T) {
	long := make([]byte, 40)
	for i := range long {
		long[i] = byte(i + 1)
	}
	tests := []struct {
		name     string
		graffiti []byte
		want     string
	}{
		{name: "short is padded", graffiti: []byte("hello"), want: "graffiti=" + hexutil.Encode(bytesutil.PadTo([]byte("hello"), 32)) + "&"},
		{name: "exact is unchanged", graffiti: long[:32], want: "graffiti=" + hexutil.Encode(long[:32]) + "&"},
		{name: "long is truncated", graffiti: long, want: "graffiti=" + hexutil.Encode(long[:32]) + "&"},
		{name: "empty is omitted", graffiti: nil, want: ""},
	}
	for _, tt := range tests {
		t.Run("v3 "+tt.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			handler := mock.NewMockHandler(ctrl)
			handler.EXPECT().GetSSZ(
				gomock.Any(),
				"/eth/v3/validator/blocks/1?"+tt.want+"randao_reveal=0x01",
				gomock.Any(),
			).Return(nil, nil, errors.New("stop")).Times(1)

			validatorClient := &beaconApiValidatorClient{handler: handler}
			_, err := validatorClient.beaconBlock(t.Context(), 1, []byte{1}, tt.graffiti, nil)
			require.ErrorContains(t, "stop", err)
		})
		t.Run("v4 "+tt.name, func(t *testing.T) {
			setupGloasConfig(t)
			ctrl := gomock.NewController(t)
			handler := mock.NewMockHandler(ctrl)
			handler.EXPECT().RequestSSZWithFallback(
				gomock.Any(),
				"/eth/v4/validator/blocks/1?"+tt.want+"include_payload=false&randao_reveal=0x01",
				gomock.Any(),
				gomock.Any(),
				gomock.Any(),
				gomock.Any(),
			).Return(nil, nil, errors.New("stop")).Times(1)

			validatorClient := &beaconApiValidatorClient{handler: handler}
			_, err := validatorClient.beaconBlock(t.Context(), 1, []byte{1}, tt.graffiti, &ethpb.BuilderConfig{})
			require.ErrorContains(t, "stop", err)
		})
	}
}

func TestGetBeaconBlock_Error(t *testing.T) {
	testCases := []struct {
		name                 string
		beaconBlock          any
		expectedErrorMessage string
		consensusVersion     string
		blinded              bool
	}{
		{
			name:                 "phase0 block decoding failed",
			expectedErrorMessage: "failed to convert phase0 block: could not decode ",
			consensusVersion:     "phase0",
		},
		{
			name:                 "altair block decoding failed",
			expectedErrorMessage: "failed to convert altair block: could not decode ",
			consensusVersion:     "altair",
		},
		{
			name:                 "bellatrix block decoding failed",
			expectedErrorMessage: "failed to convert bellatrix block: could not decode ",
			beaconBlock:          "foo",
			consensusVersion:     "bellatrix",
			blinded:              false,
		},
		{
			name:                 "blinded bellatrix block decoding failed",
			expectedErrorMessage: "failed to convert bellatrix block: could not decode ",
			beaconBlock:          "foo",
			consensusVersion:     "bellatrix",
			blinded:              true,
		},
		{
			name:                 "capella block decoding failed",
			expectedErrorMessage: "failed to convert capella block: could not decode ",
			beaconBlock:          "foo",
			consensusVersion:     "capella",
			blinded:              false,
		},
		{
			name:                 "blinded capella block decoding failed",
			expectedErrorMessage: "failed to convert capella block: could not decode ",
			beaconBlock:          "foo",
			consensusVersion:     "capella",
			blinded:              true,
		},
		{
			name:                 "deneb block decoding failed",
			expectedErrorMessage: "failed to convert deneb block: could not decode ",
			beaconBlock:          "foo",
			consensusVersion:     "deneb",
			blinded:              false,
		},
		{
			name:                 "blinded deneb block decoding failed",
			expectedErrorMessage: "failed to convert deneb block: could not decode ",
			beaconBlock:          "foo",
			consensusVersion:     "deneb",
			blinded:              true,
		},
		{
			name:                 "electra block decoding failed",
			expectedErrorMessage: "failed to convert electra block: could not decode ",
			beaconBlock:          "foo",
			consensusVersion:     "electra",
			blinded:              false,
		},
		{
			name:                 "blinded electra block decoding failed",
			expectedErrorMessage: "failed to convert electra block: could not decode ",
			beaconBlock:          "foo",
			consensusVersion:     "electra",
			blinded:              true,
		},
		{
			name:                 "fulu block decoding failed",
			expectedErrorMessage: "failed to convert fulu block: could not decode ",
			beaconBlock:          "foo",
			consensusVersion:     "fulu",
			blinded:              false,
		},
		{
			name:                 "blinded fulu block decoding failed",
			expectedErrorMessage: "failed to convert fulu block: could not decode ",
			beaconBlock:          "foo",
			consensusVersion:     "fulu",
			blinded:              true,
		},
		{
			name:                 "unsupported consensus version",
			expectedErrorMessage: "unsupported consensus version `foo`",
			consensusVersion:     "foo",
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			defer ctrl.Finish()

			ctx := t.Context()

			resp := structs.ProduceBlockV3Response{
				Version: testCase.consensusVersion,
				Data:    json.RawMessage(`{}`), // ← valid JSON object
			}

			b, err := json.Marshal(resp)
			require.NoError(t, err)
			handler := mock.NewMockHandler(ctrl)
			handler.EXPECT().GetSSZ(
				gomock.Any(),
				gomock.Any(),
			).Return(
				b,
				http.Header{"Content-Type": []string{"application/json"}},
				nil,
			).Times(1)

			validatorClient := &beaconApiValidatorClient{handler: handler}
			_, err = validatorClient.beaconBlock(ctx, 1, []byte{1}, []byte{2}, nil)
			assert.ErrorContains(t, testCase.expectedErrorMessage, err)
		})
	}
}

func TestGetBeaconBlock_Phase0Valid(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	proto := testhelpers.GenerateProtoPhase0BeaconBlock()
	block := testhelpers.GenerateJsonPhase0BeaconBlock()
	bytes, err := json.Marshal(block)
	require.NoError(t, err)

	const slot = primitives.Slot(1)
	randaoReveal := []byte{2}
	graffiti := bytesutil.PadTo([]byte{3}, 32)
	ctx := t.Context()

	b, err := json.Marshal(structs.ProduceBlockV3Response{
		Version: "phase0",
		Data:    bytes,
	})
	require.NoError(t, err)
	handler := mock.NewMockHandler(ctrl)
	handler.EXPECT().GetSSZ(
		gomock.Any(),
		fmt.Sprintf("/eth/v3/validator/blocks/%d?graffiti=%s&randao_reveal=%s", slot, hexutil.Encode(graffiti), hexutil.Encode(randaoReveal)),
	).Return(
		b,
		http.Header{"Content-Type": []string{"application/json"}},
		nil,
	).Times(1)

	validatorClient := &beaconApiValidatorClient{handler: handler}
	beaconBlock, err := validatorClient.beaconBlock(ctx, slot, randaoReveal, graffiti, nil)
	require.NoError(t, err)

	expectedBeaconBlock := &ethpb.GenericBeaconBlock{
		Block: &ethpb.GenericBeaconBlock_Phase0{
			Phase0: proto,
		},
	}

	assert.DeepEqual(t, expectedBeaconBlock, beaconBlock)
}

func TestSSZCodecs_OrderAndCoverage(t *testing.T) {
	// V3 only supports pre-Gloas forks; Gloas SSZ decoding is handled separately by V4.
	versions := version.Before(version.Gloas)
	require.NotEmpty(t, versions)

	expected := make([]int, 0, len(versions))
	for i := len(versions) - 1; i >= 0; i-- {
		expected = append(expected, versions[i])
	}

	require.Equal(t, len(expected), len(sszCodecs))

	for i, entry := range sszCodecs {
		assert.Equal(t, expected[i], entry.minVersion, "sszCodecs[%d] has wrong fork order", i)
		if i > 0 {
			require.Equal(t, true, entry.minVersion < sszCodecs[i-1].minVersion, "sszCodecs not strictly descending at index %d", i)
		}
	}
}

// Add SSZ test cases below this line

func TestGetBeaconBlock_SSZ_BellatrixValid(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	proto := testhelpers.GenerateProtoBellatrixBeaconBlock()
	bytes, err := proto.MarshalSSZ()
	require.NoError(t, err)

	const slot = primitives.Slot(1)
	randaoReveal := []byte{2}
	graffiti := bytesutil.PadTo([]byte{3}, 32)

	ctx := t.Context()

	handler := mock.NewMockHandler(ctrl)
	handler.EXPECT().GetSSZ(
		gomock.Any(),
		fmt.Sprintf("/eth/v3/validator/blocks/%d?graffiti=%s&randao_reveal=%s", slot, hexutil.Encode(graffiti), hexutil.Encode(randaoReveal)),
	).Return(
		bytes,
		http.Header{
			"Content-Type":                    []string{api.OctetStreamMediaType},
			api.VersionHeader:                 []string{"bellatrix"},
			api.ExecutionPayloadBlindedHeader: []string{"false"},
		},
		nil,
	).Times(1)

	validatorClient := &beaconApiValidatorClient{handler: handler}
	beaconBlock, err := validatorClient.beaconBlock(ctx, slot, randaoReveal, graffiti, nil)
	require.NoError(t, err)

	expectedBeaconBlock := &ethpb.GenericBeaconBlock{
		Block: &ethpb.GenericBeaconBlock_Bellatrix{
			Bellatrix: proto,
		},
		IsBlinded: false,
	}

	assert.DeepEqual(t, expectedBeaconBlock, beaconBlock)
}

func TestGetBeaconBlock_SSZ_BlindedBellatrixValid(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	proto := testhelpers.GenerateProtoBlindedBellatrixBeaconBlock()
	bytes, err := proto.MarshalSSZ()
	require.NoError(t, err)

	const slot = primitives.Slot(1)
	randaoReveal := []byte{2}
	graffiti := bytesutil.PadTo([]byte{3}, 32)

	ctx := t.Context()

	handler := mock.NewMockHandler(ctrl)
	handler.EXPECT().GetSSZ(
		gomock.Any(),
		fmt.Sprintf("/eth/v3/validator/blocks/%d?graffiti=%s&randao_reveal=%s", slot, hexutil.Encode(graffiti), hexutil.Encode(randaoReveal)),
	).Return(
		bytes,
		http.Header{
			"Content-Type":                    []string{api.OctetStreamMediaType},
			api.VersionHeader:                 []string{"bellatrix"},
			api.ExecutionPayloadBlindedHeader: []string{"true"},
		},
		nil,
	).Times(1)

	validatorClient := &beaconApiValidatorClient{handler: handler}
	beaconBlock, err := validatorClient.beaconBlock(ctx, slot, randaoReveal, graffiti, nil)
	require.NoError(t, err)

	expectedBeaconBlock := &ethpb.GenericBeaconBlock{
		Block: &ethpb.GenericBeaconBlock_BlindedBellatrix{
			BlindedBellatrix: proto,
		},
		IsBlinded: true,
	}

	assert.DeepEqual(t, expectedBeaconBlock, beaconBlock)
}

func TestGetBeaconBlock_SSZ_CapellaValid(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	proto := testhelpers.GenerateProtoCapellaBeaconBlock()
	bytes, err := proto.MarshalSSZ()
	require.NoError(t, err)

	const slot = primitives.Slot(1)
	randaoReveal := []byte{2}
	graffiti := bytesutil.PadTo([]byte{3}, 32)

	ctx := t.Context()

	handler := mock.NewMockHandler(ctrl)
	handler.EXPECT().GetSSZ(
		gomock.Any(),
		fmt.Sprintf("/eth/v3/validator/blocks/%d?graffiti=%s&randao_reveal=%s", slot, hexutil.Encode(graffiti), hexutil.Encode(randaoReveal)),
	).Return(
		bytes,
		http.Header{
			"Content-Type":                    []string{api.OctetStreamMediaType},
			api.VersionHeader:                 []string{"capella"},
			api.ExecutionPayloadBlindedHeader: []string{"false"},
		},
		nil,
	).Times(1)

	validatorClient := &beaconApiValidatorClient{handler: handler}
	beaconBlock, err := validatorClient.beaconBlock(ctx, slot, randaoReveal, graffiti, nil)
	require.NoError(t, err)

	expectedBeaconBlock := &ethpb.GenericBeaconBlock{
		Block: &ethpb.GenericBeaconBlock_Capella{
			Capella: proto,
		},
		IsBlinded: false,
	}

	assert.DeepEqual(t, expectedBeaconBlock, beaconBlock)
}

func TestGetBeaconBlock_SSZ_BlindedCapellaValid(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	proto := testhelpers.GenerateProtoBlindedCapellaBeaconBlock()
	bytes, err := proto.MarshalSSZ()
	require.NoError(t, err)

	const slot = primitives.Slot(1)
	randaoReveal := []byte{2}
	graffiti := bytesutil.PadTo([]byte{3}, 32)

	ctx := t.Context()

	handler := mock.NewMockHandler(ctrl)
	handler.EXPECT().GetSSZ(
		gomock.Any(),
		fmt.Sprintf("/eth/v3/validator/blocks/%d?graffiti=%s&randao_reveal=%s", slot, hexutil.Encode(graffiti), hexutil.Encode(randaoReveal)),
	).Return(
		bytes,
		http.Header{
			"Content-Type":                    []string{api.OctetStreamMediaType},
			api.VersionHeader:                 []string{"capella"},
			api.ExecutionPayloadBlindedHeader: []string{"true"},
		},
		nil,
	).Times(1)

	validatorClient := &beaconApiValidatorClient{handler: handler}
	beaconBlock, err := validatorClient.beaconBlock(ctx, slot, randaoReveal, graffiti, nil)
	require.NoError(t, err)

	expectedBeaconBlock := &ethpb.GenericBeaconBlock{
		Block: &ethpb.GenericBeaconBlock_BlindedCapella{
			BlindedCapella: proto,
		},
		IsBlinded: true,
	}

	assert.DeepEqual(t, expectedBeaconBlock, beaconBlock)
}

func TestGetBeaconBlock_SSZ_DenebValid(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	proto := testhelpers.GenerateProtoDenebBeaconBlockContents()
	bytes, err := proto.MarshalSSZ()
	require.NoError(t, err)

	const slot = primitives.Slot(1)
	randaoReveal := []byte{2}
	graffiti := bytesutil.PadTo([]byte{3}, 32)

	ctx := t.Context()

	handler := mock.NewMockHandler(ctrl)
	handler.EXPECT().GetSSZ(
		gomock.Any(),
		fmt.Sprintf("/eth/v3/validator/blocks/%d?graffiti=%s&randao_reveal=%s", slot, hexutil.Encode(graffiti), hexutil.Encode(randaoReveal)),
	).Return(
		bytes,
		http.Header{
			"Content-Type":                    []string{api.OctetStreamMediaType},
			api.VersionHeader:                 []string{"deneb"},
			api.ExecutionPayloadBlindedHeader: []string{"false"},
		},
		nil,
	).Times(1)

	validatorClient := &beaconApiValidatorClient{handler: handler}
	beaconBlock, err := validatorClient.beaconBlock(ctx, slot, randaoReveal, graffiti, nil)
	require.NoError(t, err)

	expectedBeaconBlock := &ethpb.GenericBeaconBlock{
		Block: &ethpb.GenericBeaconBlock_Deneb{
			Deneb: proto,
		},
		IsBlinded: false,
	}

	assert.DeepEqual(t, expectedBeaconBlock, beaconBlock)
}

func TestGetBeaconBlock_SSZ_BlindedDenebValid(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	proto := testhelpers.GenerateProtoBlindedDenebBeaconBlock()
	bytes, err := proto.MarshalSSZ()
	require.NoError(t, err)

	const slot = primitives.Slot(1)
	randaoReveal := []byte{2}
	graffiti := bytesutil.PadTo([]byte{3}, 32)

	ctx := t.Context()

	handler := mock.NewMockHandler(ctrl)
	handler.EXPECT().GetSSZ(
		gomock.Any(),
		fmt.Sprintf("/eth/v3/validator/blocks/%d?graffiti=%s&randao_reveal=%s", slot, hexutil.Encode(graffiti), hexutil.Encode(randaoReveal)),
	).Return(
		bytes,
		http.Header{
			"Content-Type":                    []string{api.OctetStreamMediaType},
			api.VersionHeader:                 []string{"deneb"},
			api.ExecutionPayloadBlindedHeader: []string{"true"},
		},
		nil,
	).Times(1)

	validatorClient := &beaconApiValidatorClient{handler: handler}
	beaconBlock, err := validatorClient.beaconBlock(ctx, slot, randaoReveal, graffiti, nil)
	require.NoError(t, err)

	expectedBeaconBlock := &ethpb.GenericBeaconBlock{
		Block: &ethpb.GenericBeaconBlock_BlindedDeneb{
			BlindedDeneb: proto,
		},
		IsBlinded: true,
	}

	assert.DeepEqual(t, expectedBeaconBlock, beaconBlock)
}

func TestGetBeaconBlock_SSZ_ElectraValid(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	proto := testhelpers.GenerateProtoElectraBeaconBlockContents()
	bytes, err := proto.MarshalSSZ()
	require.NoError(t, err)

	const slot = primitives.Slot(1)
	randaoReveal := []byte{2}
	graffiti := bytesutil.PadTo([]byte{3}, 32)

	ctx := t.Context()

	handler := mock.NewMockHandler(ctrl)
	handler.EXPECT().GetSSZ(
		gomock.Any(),
		fmt.Sprintf("/eth/v3/validator/blocks/%d?graffiti=%s&randao_reveal=%s", slot, hexutil.Encode(graffiti), hexutil.Encode(randaoReveal)),
	).Return(
		bytes,
		http.Header{
			"Content-Type":                    []string{api.OctetStreamMediaType},
			api.VersionHeader:                 []string{"electra"},
			api.ExecutionPayloadBlindedHeader: []string{"false"},
		},
		nil,
	).Times(1)

	validatorClient := &beaconApiValidatorClient{handler: handler}
	beaconBlock, err := validatorClient.beaconBlock(ctx, slot, randaoReveal, graffiti, nil)
	require.NoError(t, err)

	expectedBeaconBlock := &ethpb.GenericBeaconBlock{
		Block: &ethpb.GenericBeaconBlock_Electra{
			Electra: proto,
		},
		IsBlinded: false,
	}

	assert.DeepEqual(t, expectedBeaconBlock, beaconBlock)
}

func TestGetBeaconBlock_SSZ_BlindedElectraValid(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	proto := testhelpers.GenerateProtoBlindedElectraBeaconBlock()
	bytes, err := proto.MarshalSSZ()
	require.NoError(t, err)

	const slot = primitives.Slot(1)
	randaoReveal := []byte{2}
	graffiti := bytesutil.PadTo([]byte{3}, 32)

	ctx := t.Context()

	handler := mock.NewMockHandler(ctrl)
	handler.EXPECT().GetSSZ(
		gomock.Any(),
		fmt.Sprintf("/eth/v3/validator/blocks/%d?graffiti=%s&randao_reveal=%s", slot, hexutil.Encode(graffiti), hexutil.Encode(randaoReveal)),
	).Return(
		bytes,
		http.Header{
			"Content-Type":                    []string{api.OctetStreamMediaType},
			api.VersionHeader:                 []string{"electra"},
			api.ExecutionPayloadBlindedHeader: []string{"true"},
		},
		nil,
	).Times(1)

	validatorClient := &beaconApiValidatorClient{handler: handler}
	beaconBlock, err := validatorClient.beaconBlock(ctx, slot, randaoReveal, graffiti, nil)
	require.NoError(t, err)

	expectedBeaconBlock := &ethpb.GenericBeaconBlock{
		Block: &ethpb.GenericBeaconBlock_BlindedElectra{
			BlindedElectra: proto,
		},
		IsBlinded: true,
	}

	assert.DeepEqual(t, expectedBeaconBlock, beaconBlock)
}

func TestGetBeaconBlock_SSZ_FuluValid(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	proto := testhelpers.GenerateProtoFuluBeaconBlockContents()
	bytes, err := proto.MarshalSSZ()
	require.NoError(t, err)

	const slot = primitives.Slot(1)
	randaoReveal := []byte{2}
	graffiti := bytesutil.PadTo([]byte{3}, 32)

	ctx := t.Context()

	handler := mock.NewMockHandler(ctrl)
	handler.EXPECT().GetSSZ(
		gomock.Any(),
		fmt.Sprintf("/eth/v3/validator/blocks/%d?graffiti=%s&randao_reveal=%s", slot, hexutil.Encode(graffiti), hexutil.Encode(randaoReveal)),
	).Return(
		bytes,
		http.Header{
			"Content-Type":                    []string{api.OctetStreamMediaType},
			api.VersionHeader:                 []string{"fulu"},
			api.ExecutionPayloadBlindedHeader: []string{"false"},
		},
		nil,
	).Times(1)

	validatorClient := &beaconApiValidatorClient{handler: handler}
	beaconBlock, err := validatorClient.beaconBlock(ctx, slot, randaoReveal, graffiti, nil)
	require.NoError(t, err)

	expectedBeaconBlock := &ethpb.GenericBeaconBlock{
		Block: &ethpb.GenericBeaconBlock_Fulu{
			Fulu: proto,
		},
		IsBlinded: false,
	}

	assert.DeepEqual(t, expectedBeaconBlock, beaconBlock)
}

func TestGetBeaconBlock_SSZ_BlindedFuluValid(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	proto := testhelpers.GenerateProtoBlindedFuluBeaconBlock()
	bytes, err := proto.MarshalSSZ()
	require.NoError(t, err)

	const slot = primitives.Slot(1)
	randaoReveal := []byte{2}
	graffiti := bytesutil.PadTo([]byte{3}, 32)

	ctx := t.Context()

	handler := mock.NewMockHandler(ctrl)
	handler.EXPECT().GetSSZ(
		gomock.Any(),
		fmt.Sprintf("/eth/v3/validator/blocks/%d?graffiti=%s&randao_reveal=%s", slot, hexutil.Encode(graffiti), hexutil.Encode(randaoReveal)),
	).Return(
		bytes,
		http.Header{
			"Content-Type":                    []string{api.OctetStreamMediaType},
			api.VersionHeader:                 []string{"fulu"},
			api.ExecutionPayloadBlindedHeader: []string{"true"},
		},
		nil,
	).Times(1)

	validatorClient := &beaconApiValidatorClient{handler: handler}
	beaconBlock, err := validatorClient.beaconBlock(ctx, slot, randaoReveal, graffiti, nil)
	require.NoError(t, err)

	expectedBeaconBlock := &ethpb.GenericBeaconBlock{
		Block: &ethpb.GenericBeaconBlock_BlindedFulu{
			BlindedFulu: proto,
		},
		IsBlinded: true,
	}

	assert.DeepEqual(t, expectedBeaconBlock, beaconBlock)
}

func TestGetBeaconBlock_SSZ_UnsupportedVersion(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	const slot = primitives.Slot(1)
	randaoReveal := []byte{2}
	graffiti := bytesutil.PadTo([]byte{3}, 32)

	ctx := t.Context()

	handler := mock.NewMockHandler(ctrl)
	handler.EXPECT().GetSSZ(
		gomock.Any(),
		fmt.Sprintf("/eth/v3/validator/blocks/%d?graffiti=%s&randao_reveal=%s", slot, hexutil.Encode(graffiti), hexutil.Encode(randaoReveal)),
	).Return(
		[]byte{},
		http.Header{
			"Content-Type":                    []string{api.OctetStreamMediaType},
			api.VersionHeader:                 []string{"unsupported"},
			api.ExecutionPayloadBlindedHeader: []string{"false"},
		},
		nil,
	).Times(1)

	validatorClient := &beaconApiValidatorClient{handler: handler}
	_, err := validatorClient.beaconBlock(ctx, slot, randaoReveal, graffiti, nil)
	assert.ErrorContains(t, "version name doesn't map to a known value in the enum", err)
}

func TestGetBeaconBlock_SSZ_InvalidBlindedHeader(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	proto := testhelpers.GenerateProtoBellatrixBeaconBlock()
	bytes, err := proto.MarshalSSZ()
	require.NoError(t, err)

	const slot = primitives.Slot(1)
	randaoReveal := []byte{2}
	graffiti := bytesutil.PadTo([]byte{3}, 32)

	ctx := t.Context()

	handler := mock.NewMockHandler(ctrl)
	handler.EXPECT().GetSSZ(
		gomock.Any(),
		fmt.Sprintf("/eth/v3/validator/blocks/%d?graffiti=%s&randao_reveal=%s", slot, hexutil.Encode(graffiti), hexutil.Encode(randaoReveal)),
	).Return(
		bytes,
		http.Header{
			"Content-Type":                    []string{api.OctetStreamMediaType},
			api.VersionHeader:                 []string{"bellatrix"},
			api.ExecutionPayloadBlindedHeader: []string{"invalid"},
		},
		nil,
	).Times(1)

	validatorClient := &beaconApiValidatorClient{handler: handler}
	_, err = validatorClient.beaconBlock(ctx, slot, randaoReveal, graffiti, nil)
	assert.ErrorContains(t, "strconv.ParseBool: parsing \"invalid\": invalid syntax", err)
}

func TestGetBeaconBlock_SSZ_InvalidVersionHeader(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	proto := testhelpers.GenerateProtoBellatrixBeaconBlock()
	bytes, err := proto.MarshalSSZ()
	require.NoError(t, err)

	const slot = primitives.Slot(1)
	randaoReveal := []byte{2}
	graffiti := bytesutil.PadTo([]byte{3}, 32)

	ctx := t.Context()

	handler := mock.NewMockHandler(ctrl)
	handler.EXPECT().GetSSZ(
		gomock.Any(),
		fmt.Sprintf("/eth/v3/validator/blocks/%d?graffiti=%s&randao_reveal=%s", slot, hexutil.Encode(graffiti), hexutil.Encode(randaoReveal)),
	).Return(
		bytes,
		http.Header{
			"Content-Type":                    []string{api.OctetStreamMediaType},
			api.VersionHeader:                 []string{"invalid"},
			api.ExecutionPayloadBlindedHeader: []string{"false"},
		},
		nil,
	).Times(1)

	validatorClient := &beaconApiValidatorClient{handler: handler}
	_, err = validatorClient.beaconBlock(ctx, slot, randaoReveal, graffiti, nil)
	assert.ErrorContains(t, "unsupported header version invalid", err)
}

func TestGetBeaconBlock_SSZ_GetSSZError(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	const slot = primitives.Slot(1)
	randaoReveal := []byte{2}
	graffiti := bytesutil.PadTo([]byte{3}, 32)

	ctx := t.Context()

	handler := mock.NewMockHandler(ctrl)
	handler.EXPECT().GetSSZ(
		gomock.Any(),
		fmt.Sprintf("/eth/v3/validator/blocks/%d?graffiti=%s&randao_reveal=%s", slot, hexutil.Encode(graffiti), hexutil.Encode(randaoReveal)),
	).Return(
		nil,
		nil,
		errors.New("get ssz error"),
	).Times(1)

	validatorClient := &beaconApiValidatorClient{handler: handler}
	_, err := validatorClient.beaconBlock(ctx, slot, randaoReveal, graffiti, nil)
	assert.ErrorContains(t, "get ssz error", err)
}

func TestGetBeaconBlock_SSZ_Phase0Valid(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	proto := testhelpers.GenerateProtoPhase0BeaconBlock()
	bytes, err := proto.MarshalSSZ()
	require.NoError(t, err)

	const slot = primitives.Slot(1)
	randaoReveal := []byte{2}
	graffiti := bytesutil.PadTo([]byte{3}, 32)

	ctx := t.Context()

	handler := mock.NewMockHandler(ctrl)
	handler.EXPECT().GetSSZ(
		gomock.Any(),
		fmt.Sprintf("/eth/v3/validator/blocks/%d?graffiti=%s&randao_reveal=%s", slot, hexutil.Encode(graffiti), hexutil.Encode(randaoReveal)),
	).Return(
		bytes,
		http.Header{
			"Content-Type":                    []string{api.OctetStreamMediaType},
			api.VersionHeader:                 []string{"phase0"},
			api.ExecutionPayloadBlindedHeader: []string{"false"},
		},
		nil,
	).Times(1)

	validatorClient := &beaconApiValidatorClient{handler: handler}
	beaconBlock, err := validatorClient.beaconBlock(ctx, slot, randaoReveal, graffiti, nil)
	require.NoError(t, err)

	expectedBeaconBlock := &ethpb.GenericBeaconBlock{
		Block: &ethpb.GenericBeaconBlock_Phase0{
			Phase0: proto,
		},
		IsBlinded: false,
	}

	assert.DeepEqual(t, expectedBeaconBlock, beaconBlock)
}

func TestGetBeaconBlock_SSZ_AltairValid(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	proto := testhelpers.GenerateProtoAltairBeaconBlock()
	bytes, err := proto.MarshalSSZ()
	require.NoError(t, err)

	const slot = primitives.Slot(1)
	randaoReveal := []byte{2}
	graffiti := bytesutil.PadTo([]byte{3}, 32)

	ctx := t.Context()

	handler := mock.NewMockHandler(ctrl)
	handler.EXPECT().GetSSZ(
		gomock.Any(),
		fmt.Sprintf("/eth/v3/validator/blocks/%d?graffiti=%s&randao_reveal=%s", slot, hexutil.Encode(graffiti), hexutil.Encode(randaoReveal)),
	).Return(
		bytes,
		http.Header{
			"Content-Type":                    []string{api.OctetStreamMediaType},
			api.VersionHeader:                 []string{"altair"},
			api.ExecutionPayloadBlindedHeader: []string{"false"},
		},
		nil,
	).Times(1)

	validatorClient := &beaconApiValidatorClient{handler: handler}
	beaconBlock, err := validatorClient.beaconBlock(ctx, slot, randaoReveal, graffiti, nil)
	require.NoError(t, err)

	expectedBeaconBlock := &ethpb.GenericBeaconBlock{
		Block: &ethpb.GenericBeaconBlock_Altair{
			Altair: proto,
		},
		IsBlinded: false,
	}

	assert.DeepEqual(t, expectedBeaconBlock, beaconBlock)
}

func TestGetBeaconBlock_AltairValid(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	proto := testhelpers.GenerateProtoAltairBeaconBlock()
	block := testhelpers.GenerateJsonAltairBeaconBlock()
	bytes, err := json.Marshal(block)
	require.NoError(t, err)

	const slot = primitives.Slot(1)
	randaoReveal := []byte{2}
	graffiti := bytesutil.PadTo([]byte{3}, 32)

	ctx := t.Context()

	b, err := json.Marshal(structs.ProduceBlockV3Response{
		Version: "altair",
		Data:    bytes,
	})
	require.NoError(t, err)
	handler := mock.NewMockHandler(ctrl)
	handler.EXPECT().GetSSZ(
		gomock.Any(),
		fmt.Sprintf("/eth/v3/validator/blocks/%d?graffiti=%s&randao_reveal=%s", slot, hexutil.Encode(graffiti), hexutil.Encode(randaoReveal)),
	).Return(
		b,
		http.Header{"Content-Type": []string{"application/json"}},
		nil,
	).Times(1)

	validatorClient := &beaconApiValidatorClient{handler: handler}
	beaconBlock, err := validatorClient.beaconBlock(ctx, slot, randaoReveal, graffiti, nil)
	require.NoError(t, err)

	expectedBeaconBlock := &ethpb.GenericBeaconBlock{
		Block: &ethpb.GenericBeaconBlock_Altair{
			Altair: proto,
		},
	}

	assert.DeepEqual(t, expectedBeaconBlock, beaconBlock)
}

func TestGetBeaconBlock_BellatrixValid(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	proto := testhelpers.GenerateProtoBellatrixBeaconBlock()
	block := testhelpers.GenerateJsonBellatrixBeaconBlock()
	bytes, err := json.Marshal(block)
	require.NoError(t, err)

	const slot = primitives.Slot(1)
	randaoReveal := []byte{2}
	graffiti := bytesutil.PadTo([]byte{3}, 32)

	ctx := t.Context()

	b, err := json.Marshal(structs.ProduceBlockV3Response{
		Version:                 "bellatrix",
		ExecutionPayloadBlinded: false,
		Data:                    bytes,
	})
	require.NoError(t, err)
	handler := mock.NewMockHandler(ctrl)
	handler.EXPECT().GetSSZ(
		gomock.Any(),
		fmt.Sprintf("/eth/v3/validator/blocks/%d?graffiti=%s&randao_reveal=%s", slot, hexutil.Encode(graffiti), hexutil.Encode(randaoReveal)),
	).Return(
		b,
		http.Header{"Content-Type": []string{"application/json"}},
		nil,
	).Times(1)

	validatorClient := &beaconApiValidatorClient{handler: handler}
	beaconBlock, err := validatorClient.beaconBlock(ctx, slot, randaoReveal, graffiti, nil)
	require.NoError(t, err)

	expectedBeaconBlock := &ethpb.GenericBeaconBlock{
		Block: &ethpb.GenericBeaconBlock_Bellatrix{
			Bellatrix: proto,
		},
		IsBlinded: false,
	}

	assert.DeepEqual(t, expectedBeaconBlock, beaconBlock)
}

func TestGetBeaconBlock_BlindedBellatrixValid(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	proto := testhelpers.GenerateProtoBlindedBellatrixBeaconBlock()
	block := testhelpers.GenerateJsonBlindedBellatrixBeaconBlock()
	bytes, err := json.Marshal(block)
	require.NoError(t, err)

	const slot = primitives.Slot(1)
	randaoReveal := []byte{2}
	graffiti := bytesutil.PadTo([]byte{3}, 32)

	ctx := t.Context()

	b, err := json.Marshal(structs.ProduceBlockV3Response{
		Version:                 "bellatrix",
		ExecutionPayloadBlinded: true,
		Data:                    bytes,
	})
	require.NoError(t, err)
	handler := mock.NewMockHandler(ctrl)
	handler.EXPECT().GetSSZ(
		gomock.Any(),
		fmt.Sprintf("/eth/v3/validator/blocks/%d?graffiti=%s&randao_reveal=%s", slot, hexutil.Encode(graffiti), hexutil.Encode(randaoReveal)),
	).Return(
		b,
		http.Header{"Content-Type": []string{"application/json"}},
		nil,
	).Times(1)

	validatorClient := &beaconApiValidatorClient{handler: handler}
	beaconBlock, err := validatorClient.beaconBlock(ctx, slot, randaoReveal, graffiti, nil)
	require.NoError(t, err)

	expectedBeaconBlock := &ethpb.GenericBeaconBlock{
		Block: &ethpb.GenericBeaconBlock_BlindedBellatrix{
			BlindedBellatrix: proto,
		},
		IsBlinded: true,
	}

	assert.DeepEqual(t, expectedBeaconBlock, beaconBlock)
}

func TestGetBeaconBlock_CapellaValid(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	proto := testhelpers.GenerateProtoCapellaBeaconBlock()
	block := testhelpers.GenerateJsonCapellaBeaconBlock()
	bytes, err := json.Marshal(block)
	require.NoError(t, err)

	const slot = primitives.Slot(1)
	randaoReveal := []byte{2}
	graffiti := bytesutil.PadTo([]byte{3}, 32)

	ctx := t.Context()

	b, err := json.Marshal(structs.ProduceBlockV3Response{
		Version:                 "capella",
		ExecutionPayloadBlinded: false,
		Data:                    bytes,
	})
	require.NoError(t, err)
	handler := mock.NewMockHandler(ctrl)
	handler.EXPECT().GetSSZ(
		gomock.Any(),
		fmt.Sprintf("/eth/v3/validator/blocks/%d?graffiti=%s&randao_reveal=%s", slot, hexutil.Encode(graffiti), hexutil.Encode(randaoReveal)),
	).Return(
		b,
		http.Header{"Content-Type": []string{"application/json"}},
		nil,
	).Times(1)

	validatorClient := &beaconApiValidatorClient{handler: handler}
	beaconBlock, err := validatorClient.beaconBlock(ctx, slot, randaoReveal, graffiti, nil)
	require.NoError(t, err)

	expectedBeaconBlock := &ethpb.GenericBeaconBlock{
		Block: &ethpb.GenericBeaconBlock_Capella{
			Capella: proto,
		},
		IsBlinded: false,
	}

	assert.DeepEqual(t, expectedBeaconBlock, beaconBlock)
}

func TestGetBeaconBlock_BlindedCapellaValid(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	proto := testhelpers.GenerateProtoBlindedCapellaBeaconBlock()
	block := testhelpers.GenerateJsonBlindedCapellaBeaconBlock()
	bytes, err := json.Marshal(block)
	require.NoError(t, err)

	const slot = primitives.Slot(1)
	randaoReveal := []byte{2}
	graffiti := bytesutil.PadTo([]byte{3}, 32)

	ctx := t.Context()

	b, err := json.Marshal(structs.ProduceBlockV3Response{
		Version:                 "capella",
		ExecutionPayloadBlinded: true,
		Data:                    bytes,
	})
	require.NoError(t, err)
	handler := mock.NewMockHandler(ctrl)
	handler.EXPECT().GetSSZ(
		gomock.Any(),
		fmt.Sprintf("/eth/v3/validator/blocks/%d?graffiti=%s&randao_reveal=%s", slot, hexutil.Encode(graffiti), hexutil.Encode(randaoReveal)),
	).Return(
		b,
		http.Header{"Content-Type": []string{"application/json"}},
		nil,
	).Times(1)

	validatorClient := &beaconApiValidatorClient{handler: handler}
	beaconBlock, err := validatorClient.beaconBlock(ctx, slot, randaoReveal, graffiti, nil)
	require.NoError(t, err)

	expectedBeaconBlock := &ethpb.GenericBeaconBlock{
		Block: &ethpb.GenericBeaconBlock_BlindedCapella{
			BlindedCapella: proto,
		},
		IsBlinded: true,
	}

	assert.DeepEqual(t, expectedBeaconBlock, beaconBlock)
}

func TestGetBeaconBlock_FuluValid(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	proto := testhelpers.GenerateProtoFuluBeaconBlockContents()
	block := testhelpers.GenerateJsonFuluBeaconBlockContents()
	bytes, err := json.Marshal(block)
	require.NoError(t, err)

	const slot = primitives.Slot(1)
	randaoReveal := []byte{2}
	graffiti := bytesutil.PadTo([]byte{3}, 32)

	ctx := t.Context()

	b, err := json.Marshal(structs.ProduceBlockV3Response{
		Version:                 "fulu",
		ExecutionPayloadBlinded: false,
		Data:                    bytes,
	})
	require.NoError(t, err)
	handler := mock.NewMockHandler(ctrl)
	handler.EXPECT().GetSSZ(
		gomock.Any(),
		fmt.Sprintf("/eth/v3/validator/blocks/%d?graffiti=%s&randao_reveal=%s", slot, hexutil.Encode(graffiti), hexutil.Encode(randaoReveal)),
	).Return(
		b,
		http.Header{"Content-Type": []string{"application/json"}},
		nil,
	).Times(1)

	validatorClient := &beaconApiValidatorClient{handler: handler}
	beaconBlock, err := validatorClient.beaconBlock(ctx, slot, randaoReveal, graffiti, nil)
	require.NoError(t, err)

	expectedBeaconBlock := &ethpb.GenericBeaconBlock{
		Block: &ethpb.GenericBeaconBlock_Fulu{
			Fulu: proto,
		},
		IsBlinded: false,
	}

	assert.DeepEqual(t, expectedBeaconBlock, beaconBlock)
}

func TestGetBeaconBlock_BlindedFuluValid(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	proto := testhelpers.GenerateProtoBlindedFuluBeaconBlock()
	block := testhelpers.GenerateJsonBlindedFuluBeaconBlock()
	bytes, err := json.Marshal(block)
	require.NoError(t, err)

	const slot = primitives.Slot(1)
	randaoReveal := []byte{2}
	graffiti := bytesutil.PadTo([]byte{3}, 32)

	ctx := t.Context()

	b, err := json.Marshal(structs.ProduceBlockV3Response{
		Version:                 "fulu",
		ExecutionPayloadBlinded: true,
		Data:                    bytes,
	})
	require.NoError(t, err)
	handler := mock.NewMockHandler(ctrl)
	handler.EXPECT().GetSSZ(
		gomock.Any(),
		fmt.Sprintf("/eth/v3/validator/blocks/%d?graffiti=%s&randao_reveal=%s", slot, hexutil.Encode(graffiti), hexutil.Encode(randaoReveal)),
	).Return(
		b,
		http.Header{"Content-Type": []string{"application/json"}},
		nil,
	).Times(1)

	validatorClient := &beaconApiValidatorClient{handler: handler}
	beaconBlock, err := validatorClient.beaconBlock(ctx, slot, randaoReveal, graffiti, nil)
	require.NoError(t, err)

	expectedBeaconBlock := &ethpb.GenericBeaconBlock{
		Block: &ethpb.GenericBeaconBlock_BlindedFulu{
			BlindedFulu: proto,
		},
		IsBlinded: true,
	}

	assert.DeepEqual(t, expectedBeaconBlock, beaconBlock)
}

func TestGetBeaconBlock_DenebValid(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	proto := testhelpers.GenerateProtoDenebBeaconBlockContents()
	block := testhelpers.GenerateJsonDenebBeaconBlockContents()
	bytes, err := json.Marshal(block)
	require.NoError(t, err)

	const slot = primitives.Slot(1)
	randaoReveal := []byte{2}
	graffiti := bytesutil.PadTo([]byte{3}, 32)

	ctx := t.Context()

	b, err := json.Marshal(structs.ProduceBlockV3Response{
		Version:                 "deneb",
		ExecutionPayloadBlinded: false,
		Data:                    bytes,
	})
	require.NoError(t, err)
	handler := mock.NewMockHandler(ctrl)
	handler.EXPECT().GetSSZ(
		gomock.Any(),
		fmt.Sprintf("/eth/v3/validator/blocks/%d?graffiti=%s&randao_reveal=%s", slot, hexutil.Encode(graffiti), hexutil.Encode(randaoReveal)),
	).Return(
		b,
		http.Header{"Content-Type": []string{"application/json"}},
		nil,
	).Times(1)

	validatorClient := &beaconApiValidatorClient{handler: handler}
	beaconBlock, err := validatorClient.beaconBlock(ctx, slot, randaoReveal, graffiti, nil)
	require.NoError(t, err)

	expectedBeaconBlock := &ethpb.GenericBeaconBlock{
		Block: &ethpb.GenericBeaconBlock_Deneb{
			Deneb: proto,
		},
		IsBlinded: false,
	}

	assert.DeepEqual(t, expectedBeaconBlock, beaconBlock)
}

func TestGetBeaconBlock_BlindedDenebValid(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	proto := testhelpers.GenerateProtoBlindedDenebBeaconBlock()
	block := testhelpers.GenerateJsonBlindedDenebBeaconBlock()
	bytes, err := json.Marshal(block)
	require.NoError(t, err)

	const slot = primitives.Slot(1)
	randaoReveal := []byte{2}
	graffiti := bytesutil.PadTo([]byte{3}, 32)

	ctx := t.Context()

	b, err := json.Marshal(structs.ProduceBlockV3Response{
		Version:                 "deneb",
		ExecutionPayloadBlinded: true,
		Data:                    bytes,
	})
	require.NoError(t, err)
	handler := mock.NewMockHandler(ctrl)
	handler.EXPECT().GetSSZ(
		gomock.Any(),
		fmt.Sprintf("/eth/v3/validator/blocks/%d?graffiti=%s&randao_reveal=%s", slot, hexutil.Encode(graffiti), hexutil.Encode(randaoReveal)),
	).Return(
		b,
		http.Header{"Content-Type": []string{"application/json"}},
		nil,
	).Times(1)

	validatorClient := &beaconApiValidatorClient{handler: handler}
	beaconBlock, err := validatorClient.beaconBlock(ctx, slot, randaoReveal, graffiti, nil)
	require.NoError(t, err)

	expectedBeaconBlock := &ethpb.GenericBeaconBlock{
		Block: &ethpb.GenericBeaconBlock_BlindedDeneb{
			BlindedDeneb: proto,
		},
		IsBlinded: true,
	}

	assert.DeepEqual(t, expectedBeaconBlock, beaconBlock)
}

func TestGetBeaconBlock_ElectraValid(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	proto := testhelpers.GenerateProtoElectraBeaconBlockContents()
	block := testhelpers.GenerateJsonElectraBeaconBlockContents()
	bytes, err := json.Marshal(block)
	require.NoError(t, err)

	const slot = primitives.Slot(1)
	randaoReveal := []byte{2}
	graffiti := bytesutil.PadTo([]byte{3}, 32)

	ctx := t.Context()

	b, err := json.Marshal(structs.ProduceBlockV3Response{
		Version:                 "electra",
		ExecutionPayloadBlinded: false,
		Data:                    bytes,
	})
	require.NoError(t, err)
	handler := mock.NewMockHandler(ctrl)
	handler.EXPECT().GetSSZ(
		gomock.Any(),
		fmt.Sprintf("/eth/v3/validator/blocks/%d?graffiti=%s&randao_reveal=%s", slot, hexutil.Encode(graffiti), hexutil.Encode(randaoReveal)),
	).Return(
		b,
		http.Header{"Content-Type": []string{"application/json"}},
		nil,
	).Times(1)

	validatorClient := &beaconApiValidatorClient{handler: handler}
	beaconBlock, err := validatorClient.beaconBlock(ctx, slot, randaoReveal, graffiti, nil)
	require.NoError(t, err)

	expectedBeaconBlock := &ethpb.GenericBeaconBlock{
		Block: &ethpb.GenericBeaconBlock_Electra{
			Electra: proto,
		},
		IsBlinded: false,
	}

	assert.DeepEqual(t, expectedBeaconBlock, beaconBlock)
}

func TestGetBeaconBlock_BlindedElectraValid(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	proto := testhelpers.GenerateProtoBlindedElectraBeaconBlock()
	block := testhelpers.GenerateJsonBlindedElectraBeaconBlock()
	bytes, err := json.Marshal(block)
	require.NoError(t, err)

	const slot = primitives.Slot(1)
	randaoReveal := []byte{2}
	graffiti := bytesutil.PadTo([]byte{3}, 32)

	ctx := t.Context()

	b, err := json.Marshal(structs.ProduceBlockV3Response{
		Version:                 "electra",
		ExecutionPayloadBlinded: true,
		Data:                    bytes,
	})
	require.NoError(t, err)
	handler := mock.NewMockHandler(ctrl)
	handler.EXPECT().GetSSZ(
		gomock.Any(),
		fmt.Sprintf("/eth/v3/validator/blocks/%d?graffiti=%s&randao_reveal=%s", slot, hexutil.Encode(graffiti), hexutil.Encode(randaoReveal)),
	).Return(
		b,
		http.Header{"Content-Type": []string{"application/json"}},
		nil,
	).Times(1)

	validatorClient := &beaconApiValidatorClient{handler: handler}
	beaconBlock, err := validatorClient.beaconBlock(ctx, slot, randaoReveal, graffiti, nil)
	require.NoError(t, err)

	expectedBeaconBlock := &ethpb.GenericBeaconBlock{
		Block: &ethpb.GenericBeaconBlock_BlindedElectra{
			BlindedElectra: proto,
		},
		IsBlinded: true,
	}

	assert.DeepEqual(t, expectedBeaconBlock, beaconBlock)
}

func setupGloasConfig(t *testing.T) {
	t.Helper()
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.GloasForkEpoch = 0
	params.OverrideBeaconConfig(cfg)
}

func TestGetBeaconBlock_GloasValid_SSZ_WithPayload(t *testing.T) {
	setupGloasConfig(t)
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	proto := testhelpers.GenerateProtoGloasBeaconBlock()
	contents := &ethpb.BeaconBlockContentsGloas{
		Block:                    proto,
		ExecutionPayloadEnvelope: testhelpers.GenerateProtoExecutionPayloadEnvelope(),
	}
	sszBytes, err := contents.MarshalSSZ()
	require.NoError(t, err)

	const slot = primitives.Slot(1)
	randaoReveal := []byte{2}
	graffiti := bytesutil.PadTo([]byte{3}, 32)

	ctx := t.Context()

	handler := mock.NewMockHandler(ctrl)
	handler.EXPECT().RequestSSZWithFallback(
		gomock.Any(),
		fmt.Sprintf("/eth/v4/validator/blocks/%d?graffiti=%s&include_payload=true&randao_reveal=%s", slot, hexutil.Encode(graffiti), hexutil.Encode(randaoReveal)),
		gomock.Any(),
		gomock.Any(),
		gomock.Any(),
		gomock.Any(),
	).Return(
		sszBytes,
		http.Header{
			"Content-Type":                     []string{api.OctetStreamMediaType},
			api.VersionHeader:                  []string{"gloas"},
			api.ExecutionPayloadIncludedHeader: []string{"true"},
		},
		nil,
	).Times(1)

	validatorClient := &beaconApiValidatorClient{
		handler:       handler,
		stateless:     true,
		envelopeCache: cache.NewExecutionPayloadEnvelopeCache(),
	}
	beaconBlock, err := validatorClient.beaconBlock(ctx, slot, randaoReveal, graffiti, testClientBuilderConfig())
	require.NoError(t, err)

	expectedBeaconBlock := &ethpb.GenericBeaconBlock{
		Block: &ethpb.GenericBeaconBlock_Gloas{
			Gloas: proto,
		},
	}

	assert.DeepEqual(t, expectedBeaconBlock, beaconBlock)
	cached, _, _ := validatorClient.envelopeCache.Take(slot)
	require.NotNil(t, cached)
	assert.Equal(t, [32]byte(contents.ExecutionPayloadEnvelope.BeaconBlockRoot), cached.BeaconBlockRoot())
}

func TestGetBeaconBlock_GloasValid_SSZ_WithoutPayload(t *testing.T) {
	setupGloasConfig(t)
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	proto := testhelpers.GenerateProtoGloasBeaconBlock()
	sszBytes, err := proto.MarshalSSZ()
	require.NoError(t, err)

	const slot = primitives.Slot(1)
	randaoReveal := []byte{2}
	graffiti := bytesutil.PadTo([]byte{3}, 32)

	ctx := t.Context()

	handler := mock.NewMockHandler(ctrl)
	handler.EXPECT().RequestSSZWithFallback(
		gomock.Any(),
		fmt.Sprintf("/eth/v4/validator/blocks/%d?graffiti=%s&include_payload=false&randao_reveal=%s", slot, hexutil.Encode(graffiti), hexutil.Encode(randaoReveal)),
		gomock.Any(),
		gomock.Any(),
		gomock.Any(),
		gomock.Any(),
	).Return(
		sszBytes,
		http.Header{
			"Content-Type":                     []string{api.OctetStreamMediaType},
			api.VersionHeader:                  []string{"gloas"},
			api.ExecutionPayloadIncludedHeader: []string{"false"},
		},
		nil,
	).Times(1)

	validatorClient := &beaconApiValidatorClient{
		handler:       handler,
		envelopeCache: cache.NewExecutionPayloadEnvelopeCache(),
	}
	beaconBlock, err := validatorClient.beaconBlock(ctx, slot, randaoReveal, graffiti, testClientBuilderConfig())
	require.NoError(t, err)

	expectedBeaconBlock := &ethpb.GenericBeaconBlock{
		Block: &ethpb.GenericBeaconBlock_Gloas{
			Gloas: proto,
		},
	}

	assert.DeepEqual(t, expectedBeaconBlock, beaconBlock)
}

func TestGetBeaconBlock_GloasValid_JSON_WithoutPayload(t *testing.T) {
	setupGloasConfig(t)
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	proto := testhelpers.GenerateProtoGloasBeaconBlock()
	block := testhelpers.GenerateJsonGloasBeaconBlock()
	dataBytes, err := json.Marshal(block)
	require.NoError(t, err)

	const slot = primitives.Slot(1)
	randaoReveal := []byte{2}
	graffiti := bytesutil.PadTo([]byte{3}, 32)

	b, err := json.Marshal(structs.ProduceBlockV4Response{
		Version:                  "gloas",
		ConsensusBlockValue:      "0",
		ExecutionPayloadIncluded: false,
		Data:                     dataBytes,
	})
	require.NoError(t, err)
	handler := mock.NewMockHandler(ctrl)
	handler.EXPECT().RequestSSZWithFallback(
		gomock.Any(),
		fmt.Sprintf("/eth/v4/validator/blocks/%d?graffiti=%s&include_payload=false&randao_reveal=%s", slot, hexutil.Encode(graffiti), hexutil.Encode(randaoReveal)),
		gomock.Any(),
		gomock.Any(),
		gomock.Any(),
		gomock.Any(),
	).Return(
		b,
		http.Header{"Content-Type": []string{"application/json"}},
		nil,
	).Times(1)

	validatorClient := &beaconApiValidatorClient{
		handler:       handler,
		envelopeCache: cache.NewExecutionPayloadEnvelopeCache(),
	}
	beaconBlock, err := validatorClient.beaconBlock(t.Context(), slot, randaoReveal, graffiti, testClientBuilderConfig())
	require.NoError(t, err)

	assert.DeepEqual(t, &ethpb.GenericBeaconBlock{Block: &ethpb.GenericBeaconBlock_Gloas{Gloas: proto}}, beaconBlock)
}

func TestGetBeaconBlock_GloasRejectsJSONWithPayload(t *testing.T) {
	setupGloasConfig(t)
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	const slot = primitives.Slot(1)
	randaoReveal := []byte{2}
	graffiti := bytesutil.PadTo([]byte{3}, 32)

	handler := mock.NewMockHandler(ctrl)
	handler.EXPECT().RequestSSZWithFallback(
		gomock.Any(),
		fmt.Sprintf("/eth/v4/validator/blocks/%d?graffiti=%s&include_payload=true&randao_reveal=%s", slot, hexutil.Encode(graffiti), hexutil.Encode(randaoReveal)),
		gomock.Any(),
		gomock.Any(),
		gomock.Any(),
		gomock.Any(),
	).Return(
		[]byte("{}"),
		http.Header{
			"Content-Type":                     []string{"application/json"},
			api.ExecutionPayloadIncludedHeader: []string{"true"},
		},
		nil,
	).Times(1)

	validatorClient := &beaconApiValidatorClient{
		handler:       handler,
		stateless:     true,
		envelopeCache: cache.NewExecutionPayloadEnvelopeCache(),
	}
	_, err := validatorClient.beaconBlock(t.Context(), slot, randaoReveal, graffiti, testClientBuilderConfig())
	assert.ErrorContains(t, "must be SSZ", err)
}

func testClientBuilderConfig() *ethpb.BuilderConfig {
	return &ethpb.BuilderConfig{
		MinBid:             1,
		BuilderBoostFactor: 100,
		Builders: []*ethpb.BuilderEntry{{
			Url: []byte("http://builder.example"),
			Auth: &ethpb.SignedBuilderRequestAuth{
				Message:   &ethpb.BuilderRequestAuth{Data: []byte{0xaa}, Slot: 1},
				Signature: make([]byte, 96),
			},
			BuilderPubkeys:      [][]byte{make([]byte, 48)},
			MaxExecutionPayment: 1000,
			MinBid:              2,
			BuilderBoostFactor:  90,
		}},
	}
}

func TestBeaconBlockV4_PostWithBuilderConfig(t *testing.T) {
	setupGloasConfig(t)
	const slot = primitives.Slot(1)
	builderConfig := testClientBuilderConfig()
	expectedSSZBody, err := builderConfig.MarshalSSZ()
	require.NoError(t, err)
	expectedHeaders := map[string]string{api.VersionHeader: "gloas"}

	t.Run("ssz response carries builder url", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()

		proto := testhelpers.GenerateProtoGloasBeaconBlock()
		sszBytes, err := proto.MarshalSSZ()
		require.NoError(t, err)

		handler := mock.NewMockHandler(ctrl)
		handler.EXPECT().RequestSSZWithFallback(
			gomock.Any(),
			fmt.Sprintf("/eth/v4/validator/blocks/%d?include_payload=false", slot),
			expectedHeaders,
			gomock.Any(),
			gomock.Any(),
			gomock.Any(),
		).DoAndReturn(func(_ context.Context, _ string, _ map[string]string, sszFn, _ func() ([]byte, error), _ ...rest.QueryOption) ([]byte, http.Header, error) {
			body, err := sszFn()
			require.NoError(t, err)
			require.DeepEqual(t, expectedSSZBody, body)
			return sszBytes, http.Header{
				"Content-Type":                     []string{api.OctetStreamMediaType},
				api.VersionHeader:                  []string{"gloas"},
				api.ExecutionPayloadIncludedHeader: []string{"false"},
				api.BuilderUrlHeader:               []string{"http://builder.example"},
			}, nil
		}).Times(1)

		validatorClient := &beaconApiValidatorClient{handler: handler, envelopeCache: cache.NewExecutionPayloadEnvelopeCache()}
		block, err := validatorClient.beaconBlockV4(t.Context(), slot, neturl.Values{}, builderConfig)
		require.NoError(t, err)
		assert.Equal(t, "http://builder.example", block.BuilderUrl)
		assert.DeepEqual(t, proto, block.GetGloas())
	})

	t.Run("self-built contents response caches envelope", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()

		contents := &ethpb.BeaconBlockContentsGloas{
			Block:                    testhelpers.GenerateProtoGloasBeaconBlock(),
			ExecutionPayloadEnvelope: testhelpers.GenerateProtoExecutionPayloadEnvelope(),
		}
		sszBytes, err := contents.MarshalSSZ()
		require.NoError(t, err)

		handler := mock.NewMockHandler(ctrl)
		handler.EXPECT().RequestSSZWithFallback(
			gomock.Any(),
			fmt.Sprintf("/eth/v4/validator/blocks/%d?include_payload=true", slot),
			expectedHeaders,
			gomock.Any(),
			gomock.Any(),
			gomock.Any(),
		).Return(sszBytes, http.Header{
			"Content-Type":                     []string{api.OctetStreamMediaType},
			api.VersionHeader:                  []string{"gloas"},
			api.ExecutionPayloadIncludedHeader: []string{"true"},
		}, nil).Times(1)

		validatorClient := &beaconApiValidatorClient{handler: handler, stateless: true, envelopeCache: cache.NewExecutionPayloadEnvelopeCache()}
		block, err := validatorClient.beaconBlockV4(t.Context(), slot, neturl.Values{}, builderConfig)
		require.NoError(t, err)
		assert.Equal(t, "", block.BuilderUrl)
		cached, _, _ := validatorClient.envelopeCache.Take(slot)
		require.NotNil(t, cached)
	})

	t.Run("post error is surfaced", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()

		handler := mock.NewMockHandler(ctrl)
		handler.EXPECT().RequestSSZWithFallback(
			gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(),
		).Return(nil, nil, errors.New("boom")).Times(1)

		validatorClient := &beaconApiValidatorClient{handler: handler, envelopeCache: cache.NewExecutionPayloadEnvelopeCache()}
		_, err := validatorClient.beaconBlockV4(t.Context(), slot, neturl.Values{}, builderConfig)
		assert.ErrorContains(t, "could not post v4 block request", err)
	})

	t.Run("nil builder config is rejected", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()

		validatorClient := &beaconApiValidatorClient{handler: mock.NewMockHandler(ctrl)}
		_, err := validatorClient.beaconBlockV4(t.Context(), slot, neturl.Values{}, nil)
		assert.ErrorContains(t, "builder config is required", err)
	})
}
