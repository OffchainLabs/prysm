package grpc_api

import (
	"context"
	"errors"
	"testing"
	"time"

	grpcutil "github.com/OffchainLabs/prysm/v7/api/grpc"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/signing"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	eth "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/assert"
	mock2 "github.com/OffchainLabs/prysm/v7/testing/mock"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
	"github.com/OffchainLabs/prysm/v7/validator/client/cache"
	validatorHelpers "github.com/OffchainLabs/prysm/v7/validator/helpers"
	validatorTesting "github.com/OffchainLabs/prysm/v7/validator/testing"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func TestToValidatorDutiesContainer_HappyPath(t *testing.T) {
	// Create a mock DutiesResponse with current and next duties.
	dutiesResp := &eth.DutiesResponse{
		CurrentEpochDuties: []*eth.DutiesResponse_Duty{
			{
				Committee:        []primitives.ValidatorIndex{100, 101},
				CommitteeIndex:   4,
				AttesterSlot:     200,
				ProposerSlots:    []primitives.Slot{400},
				PublicKey:        []byte{0xAA, 0xBB},
				Status:           eth.ValidatorStatus_ACTIVE,
				ValidatorIndex:   101,
				IsSyncCommittee:  false,
				CommitteesAtSlot: 2,
			},
		},
		NextEpochDuties: []*eth.DutiesResponse_Duty{
			{
				Committee:        []primitives.ValidatorIndex{300, 301},
				CommitteeIndex:   8,
				AttesterSlot:     600,
				ProposerSlots:    []primitives.Slot{700, 701},
				PublicKey:        []byte{0xCC, 0xDD},
				Status:           eth.ValidatorStatus_ACTIVE,
				ValidatorIndex:   301,
				IsSyncCommittee:  true,
				CommitteesAtSlot: 3,
			},
		},
	}

	gotContainer, err := toValidatorDutiesContainer(dutiesResp)
	require.NoError(t, err)

	// Validate we have the correct number of duties in current and next epochs.
	assert.Equal(t, len(gotContainer.CurrentEpochDuties), len(dutiesResp.CurrentEpochDuties))
	assert.Equal(t, len(gotContainer.NextEpochDuties), len(dutiesResp.NextEpochDuties))

	firstCurrentDuty := gotContainer.CurrentEpochDuties[0]
	expectedCurrentDuty := dutiesResp.CurrentEpochDuties[0]
	assert.DeepEqual(t, firstCurrentDuty.PublicKey, expectedCurrentDuty.PublicKey)
	assert.Equal(t, firstCurrentDuty.ValidatorIndex, expectedCurrentDuty.ValidatorIndex)
	assert.DeepEqual(t, firstCurrentDuty.ProposerSlots, expectedCurrentDuty.ProposerSlots)

	firstNextDuty := gotContainer.NextEpochDuties[0]
	expectedNextDuty := dutiesResp.NextEpochDuties[0]
	assert.DeepEqual(t, firstNextDuty.PublicKey, expectedNextDuty.PublicKey)
	assert.Equal(t, firstNextDuty.ValidatorIndex, expectedNextDuty.ValidatorIndex)
	assert.DeepEqual(t, firstNextDuty.ProposerSlots, expectedNextDuty.ProposerSlots)
}

func TestToValidatorDutiesContainerV2_HappyPath(t *testing.T) {
	// Create a mock DutiesResponse with current and next duties.
	dutiesResp := &eth.DutiesV2Response{
		CurrentEpochDuties: []*eth.DutiesV2Response_Duty{
			{
				CommitteeLength:         2,
				CommitteeIndex:          4,
				ValidatorCommitteeIndex: 1,
				AttesterSlot:            200,
				ProposerSlots:           []primitives.Slot{400},
				PublicKey:               []byte{0xAA, 0xBB},
				Status:                  eth.ValidatorStatus_ACTIVE,
				ValidatorIndex:          101,
				IsSyncCommittee:         false,
				CommitteesAtSlot:        2,
			},
		},
		NextEpochDuties: []*eth.DutiesV2Response_Duty{
			{
				CommitteeLength:         2,
				CommitteeIndex:          8,
				ValidatorCommitteeIndex: 1,
				AttesterSlot:            600,
				ProposerSlots:           []primitives.Slot{700, 701},
				PublicKey:               []byte{0xCC, 0xDD},
				Status:                  eth.ValidatorStatus_ACTIVE,
				ValidatorIndex:          301,
				IsSyncCommittee:         true,
				CommitteesAtSlot:        3,
			},
		},
	}

	gotContainer, err := toValidatorDutiesContainerV2(dutiesResp)
	require.NoError(t, err)

	// Validate we have the correct number of duties in current and next epochs.
	assert.Equal(t, len(gotContainer.CurrentEpochDuties), len(dutiesResp.CurrentEpochDuties))
	assert.Equal(t, len(gotContainer.NextEpochDuties), len(dutiesResp.NextEpochDuties))

	firstCurrentDuty := gotContainer.CurrentEpochDuties[0]
	expectedCurrentDuty := dutiesResp.CurrentEpochDuties[0]
	assert.DeepEqual(t, firstCurrentDuty.PublicKey, expectedCurrentDuty.PublicKey)
	assert.Equal(t, firstCurrentDuty.ValidatorIndex, expectedCurrentDuty.ValidatorIndex)
	assert.DeepEqual(t, firstCurrentDuty.ProposerSlots, expectedCurrentDuty.ProposerSlots)

	firstNextDuty := gotContainer.NextEpochDuties[0]
	expectedNextDuty := dutiesResp.NextEpochDuties[0]
	assert.DeepEqual(t, firstNextDuty.PublicKey, expectedNextDuty.PublicKey)
	assert.Equal(t, firstNextDuty.ValidatorIndex, expectedNextDuty.ValidatorIndex)
	assert.DeepEqual(t, firstNextDuty.ProposerSlots, expectedNextDuty.ProposerSlots)
}

func TestWaitForChainStart_StreamSetupFails(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	beaconNodeValidatorClient := mock2.NewMockBeaconNodeValidatorClient(ctrl)
	beaconNodeValidatorClient.EXPECT().WaitForChainStart(
		gomock.Any(),
		gomock.Any(),
	).Return(nil, errors.New("failed stream"))

	validatorClient := &grpcValidatorClient{
		grpcClientManager: newGrpcClientManager(
			validatorTesting.MockNodeConnection(),
			func(_ grpc.ClientConnInterface) eth.BeaconNodeValidatorClient {
				return beaconNodeValidatorClient
			},
		),
	}
	_, err := validatorClient.WaitForChainStart(t.Context(), &emptypb.Empty{})
	want := "could not setup beacon chain ChainStart streaming client"
	assert.ErrorContains(t, want, err)
}

func TestEnsureReady(t *testing.T) {
	tests := []struct {
		name           string
		hosts          []string
		healthResults  []error // one per GetHealth call in order
		expectedResult bool
		expectedIndex  int // expected provider index after EnsureReady
	}{
		{
			name:           "Single host ready",
			hosts:          []string{"host1:4000"},
			healthResults:  []error{nil},
			expectedResult: true,
			expectedIndex:  0,
		},
		{
			name:           "Single host not ready",
			hosts:          []string{"host1:4000"},
			healthResults:  []error{errors.New("not synced")},
			expectedResult: false,
			expectedIndex:  0,
		},
		{
			name:           "Multiple hosts first ready",
			hosts:          []string{"host1:4000", "host2:4000", "host3:4000"},
			healthResults:  []error{nil},
			expectedResult: true,
			expectedIndex:  0,
		},
		{
			name:           "Failover to second host",
			hosts:          []string{"host1:4000", "host2:4000", "host3:4000"},
			healthResults:  []error{errors.New("not synced"), nil},
			expectedResult: true,
			expectedIndex:  1,
		},
		{
			name:           "Failover to third host",
			hosts:          []string{"host1:4000", "host2:4000", "host3:4000"},
			healthResults:  []error{errors.New("not synced"), errors.New("not synced"), nil},
			expectedResult: true,
			expectedIndex:  2,
		},
		{
			name:           "All hosts down",
			hosts:          []string{"host1:4000", "host2:4000", "host3:4000"},
			healthResults:  []error{errors.New("not synced"), errors.New("not synced"), errors.New("not synced")},
			expectedResult: false,
			expectedIndex:  2,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)

			mockProvider := &grpcutil.MockGrpcProvider{
				MockHosts: tt.hosts,
			}
			conn, err := validatorHelpers.NewNodeConnection(
				validatorHelpers.WithGRPCProvider(mockProvider),
			)
			require.NoError(t, err)

			mockNodeClient := mock2.NewMockNodeClient(ctrl)
			for _, healthErr := range tt.healthResults {
				if healthErr != nil {
					mockNodeClient.EXPECT().GetHealth(gomock.Any(), gomock.Any()).Return(nil, healthErr)
				} else {
					mockNodeClient.EXPECT().GetHealth(gomock.Any(), gomock.Any()).Return(&emptypb.Empty{}, nil)
				}
			}

			client := &grpcValidatorClient{
				grpcClientManager: newGrpcClientManager(conn, func(_ grpc.ClientConnInterface) eth.BeaconNodeValidatorClient {
					return mock2.NewMockBeaconNodeValidatorClient(ctrl)
				}),
				nodeClient: &grpcNodeClient{
					grpcClientManager: newGrpcClientManager(conn, func(_ grpc.ClientConnInterface) eth.NodeClient {
						return mockNodeClient
					}),
				},
			}

			result := client.EnsureReady(t.Context())
			assert.Equal(t, tt.expectedResult, result)
			assert.Equal(t, tt.expectedIndex, mockProvider.CurrentIndex)
		})
	}
}

func newTestGrpcValidatorClient(t *testing.T, client eth.BeaconNodeValidatorClient, stateless bool) *grpcValidatorClient {
	t.Helper()
	return &grpcValidatorClient{
		grpcClientManager: newGrpcClientManager(
			validatorTesting.MockNodeConnection(),
			func(_ grpc.ClientConnInterface) eth.BeaconNodeValidatorClient { return client },
		),
		stateless:     stateless,
		envelopeCache: cache.NewExecutionPayloadEnvelopeCache(),
	}
}

func TestBeaconBlock(t *testing.T) {
	slot := primitives.Slot(7)
	blockRoot := bytesutil.ToBytes32([]byte("beacon-block-root"))
	gloasBlock := util.NewBeaconBlockGloas().Block

	gloasContentsResp := &eth.GenericBeaconBlock{
		Block: &eth.GenericBeaconBlock_GloasContents{
			GloasContents: &eth.BeaconBlockContentsGloas{
				Block: gloasBlock,
				ExecutionPayloadEnvelope: &eth.ExecutionPayloadEnvelope{
					Payload:               &enginev1.ExecutionPayloadGloas{SlotNumber: slot, BlockHash: make([]byte, 32), ParentHash: make([]byte, 32)},
					BeaconBlockRoot:       blockRoot[:],
					ParentBeaconBlockRoot: make([]byte, 32),
					ExecutionRequests:     &enginev1.ExecutionRequestsGloas{},
				},
				Blobs:     [][]byte{[]byte("blob")},
				KzgProofs: [][]byte{[]byte("proof")},
			},
		},
	}
	blockOnlyResp := &eth.GenericBeaconBlock{Block: &eth.GenericBeaconBlock_Gloas{Gloas: gloasBlock}}
	hezeBlock := util.NewBeaconBlockHeze().Block
	hezeContentsResp := &eth.GenericBeaconBlock{
		Block: &eth.GenericBeaconBlock_HezeContents{
			HezeContents: &eth.BeaconBlockContentsHeze{
				Block: hezeBlock,
				ExecutionPayloadEnvelope: &eth.ExecutionPayloadEnvelopeHeze{
					Payload:               &enginev1.ExecutionPayloadGloas{SlotNumber: slot, BlockHash: make([]byte, 32), ParentHash: make([]byte, 32)},
					BeaconBlockRoot:       blockRoot[:],
					ParentBeaconBlockRoot: make([]byte, 32),
					ExecutionRequests:     &enginev1.ExecutionRequestsHeze{},
				},
				Blobs:     [][]byte{[]byte("blob")},
				KzgProofs: [][]byte{[]byte("proof")},
			},
		},
	}

	tests := []struct {
		name      string
		stateless bool
		resp      *eth.GenericBeaconBlock
		verify    func(t *testing.T, vc *grpcValidatorClient, got *eth.GenericBeaconBlock, err error)
	}{
		{
			name:      "stateless gloas contents are cached and unwrapped to a block-only response",
			stateless: true,
			resp:      gloasContentsResp,
			verify: func(t *testing.T, vc *grpcValidatorClient, got *eth.GenericBeaconBlock, err error) {
				require.NoError(t, err)
				// The proposer receives the block alone, matching the non-stateless response shape.
				gloas, ok := got.GetBlock().(*eth.GenericBeaconBlock_Gloas)
				require.Equal(t, true, ok)
				require.Equal(t, gloasBlock, gloas.Gloas)
				// The publisher's envelope + blobs were cached under the request slot.
				cachedEnv, blobs, proofs := vc.envelopeCache.Peek(slot)
				require.NotNil(t, cachedEnv)
				require.Equal(t, slot, cachedEnv.Slot())
				require.Equal(t, 1, len(blobs))
				require.Equal(t, 1, len(proofs))
			},
		},
		{
			name:      "stateless heze contents are cached and unwrapped to a block-only response",
			stateless: true,
			resp:      hezeContentsResp,
			verify: func(t *testing.T, vc *grpcValidatorClient, got *eth.GenericBeaconBlock, err error) {
				require.NoError(t, err)
				heze, ok := got.GetBlock().(*eth.GenericBeaconBlock_Heze)
				require.Equal(t, true, ok)
				require.Equal(t, hezeBlock, heze.Heze)
				cachedEnv, blobs, proofs := vc.envelopeCache.Peek(slot)
				require.NotNil(t, cachedEnv)
				require.Equal(t, slot, cachedEnv.Slot())
				require.Equal(t, 1, len(blobs))
				require.Equal(t, 1, len(proofs))
			},
		},
		{
			name:      "stateless contents without an envelope return an error",
			stateless: true,
			resp: &eth.GenericBeaconBlock{Block: &eth.GenericBeaconBlock_GloasContents{
				GloasContents: &eth.BeaconBlockContentsGloas{Block: gloasBlock},
			}},
			verify: func(t *testing.T, vc *grpcValidatorClient, _ *eth.GenericBeaconBlock, err error) {
				require.ErrorContains(t, "execution payload envelope", err)
				cachedEnv, _, _ := vc.envelopeCache.Peek(slot)
				require.IsNil(t, cachedEnv)
			},
		},
		{
			name:      "contents are unwrapped without caching when the client is not stateless",
			stateless: false,
			resp: &eth.GenericBeaconBlock{Block: &eth.GenericBeaconBlock_GloasContents{
				GloasContents: &eth.BeaconBlockContentsGloas{Block: gloasBlock},
			}},
			verify: func(t *testing.T, vc *grpcValidatorClient, got *eth.GenericBeaconBlock, err error) {
				require.NoError(t, err)
				gloas, ok := got.GetBlock().(*eth.GenericBeaconBlock_Gloas)
				require.Equal(t, true, ok)
				require.Equal(t, gloasBlock, gloas.Gloas)
				cachedEnv, _, _ := vc.envelopeCache.Peek(slot)
				require.IsNil(t, cachedEnv)
			},
		},
		{
			name:      "a non-contents response is returned unchanged and nothing is cached",
			stateless: false,
			resp:      blockOnlyResp,
			verify: func(t *testing.T, vc *grpcValidatorClient, got *eth.GenericBeaconBlock, err error) {
				require.NoError(t, err)
				require.Equal(t, blockOnlyResp, got)
				_, _, proofs := vc.envelopeCache.Peek(slot)
				require.IsNil(t, proofs)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			defer ctrl.Finish()
			client := mock2.NewMockBeaconNodeValidatorClient(ctrl)
			client.EXPECT().GetBeaconBlock(gomock.Any(), gomock.Any()).DoAndReturn(
				func(_ context.Context, in *eth.BlockRequest, _ ...grpc.CallOption) (*eth.GenericBeaconBlock, error) {
					// EagerPayloadStateRoot is set on the request iff the client is stateless.
					require.Equal(t, tt.stateless, in.EagerPayloadStateRoot)
					return tt.resp, nil
				})

			vc := newTestGrpcValidatorClient(t, client, tt.stateless)
			got, err := vc.BeaconBlock(t.Context(), &eth.BlockRequest{Slot: slot})
			tt.verify(t, vc, got, err)
		})
	}
}

func TestGetExecutionPayloadEnvelope(t *testing.T) {
	slot := primitives.Slot(9)
	matchingRoot := bytesutil.ToBytes32([]byte("matching-root"))
	requestedRoot := bytesutil.ToBytes32([]byte("requested-root"))
	cachedEnvelope := &eth.ExecutionPayloadEnvelope{
		Payload:               &enginev1.ExecutionPayloadGloas{SlotNumber: slot, BlockHash: make([]byte, 32), ParentHash: make([]byte, 32)},
		BeaconBlockRoot:       matchingRoot[:],
		ParentBeaconBlockRoot: make([]byte, 32),
		ExecutionRequests:     &enginev1.ExecutionRequestsGloas{},
	}
	wrappedEnvelope, err := blocks.WrappedROExecutionPayloadEnvelope(cachedEnvelope)
	require.NoError(t, err)
	hezeEnvelope := &eth.ExecutionPayloadEnvelopeHeze{
		Payload:               cachedEnvelope.Payload,
		ExecutionRequests:     &enginev1.ExecutionRequestsHeze{},
		BeaconBlockRoot:       matchingRoot[:],
		ParentBeaconBlockRoot: make([]byte, 32),
	}

	tests := []struct {
		name    string
		root    [32]byte
		prepare func(vc *grpcValidatorClient, client *mock2.MockBeaconNodeValidatorClient)
		want    proto.Message
		wantErr string
	}{
		{
			name: "cache hit returns full envelope",
			root: matchingRoot,
			// No gRPC EXPECT: a cache hit must short-circuit before any network call.
			prepare: func(vc *grpcValidatorClient, _ *mock2.MockBeaconNodeValidatorClient) {
				vc.envelopeCache.Add(slot, wrappedEnvelope, nil, nil)
			},
		},
		{
			name: "cache hit with mismatched root errors",
			root: requestedRoot,
			prepare: func(vc *grpcValidatorClient, _ *mock2.MockBeaconNodeValidatorClient) {
				vc.envelopeCache.Add(slot, wrappedEnvelope, nil, nil)
			},
			wantErr: "cached execution payload envelope beacon_block_root does not match",
		},
		{
			name: "cache miss fetches envelope from the beacon node",
			root: matchingRoot,
			prepare: func(_ *grpcValidatorClient, client *mock2.MockBeaconNodeValidatorClient) {
				client.EXPECT().GetExecutionPayloadEnvelopeV2(gomock.Any(), &eth.ExecutionPayloadEnvelopeRequest{Slot: slot}).Return(
					&eth.ExecutionPayloadEnvelopeResponse{Envelope: &eth.ExecutionPayloadEnvelopeResponse_Gloas{Gloas: cachedEnvelope}}, nil)
			},
		},
		{
			name: "cache miss fetches a heze envelope from the beacon node",
			root: matchingRoot,
			prepare: func(_ *grpcValidatorClient, client *mock2.MockBeaconNodeValidatorClient) {
				client.EXPECT().GetExecutionPayloadEnvelopeV2(gomock.Any(), &eth.ExecutionPayloadEnvelopeRequest{Slot: slot}).Return(
					&eth.ExecutionPayloadEnvelopeResponse{Envelope: &eth.ExecutionPayloadEnvelopeResponse_Heze{Heze: hezeEnvelope}}, nil)
			},
			want: hezeEnvelope,
		},
		{
			name: "cache miss with mismatched root errors",
			root: requestedRoot,
			prepare: func(_ *grpcValidatorClient, client *mock2.MockBeaconNodeValidatorClient) {
				client.EXPECT().GetExecutionPayloadEnvelopeV2(gomock.Any(), gomock.Any()).Return(
					&eth.ExecutionPayloadEnvelopeResponse{Envelope: &eth.ExecutionPayloadEnvelopeResponse_Gloas{Gloas: cachedEnvelope}}, nil)
			},
			wantErr: "execution payload envelope beacon_block_root does not match",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			defer ctrl.Finish()
			client := mock2.NewMockBeaconNodeValidatorClient(ctrl)
			vc := newTestGrpcValidatorClient(t, client, true)
			tt.prepare(vc, client)

			envelope, err := vc.GetExecutionPayloadEnvelope(t.Context(), slot, tt.root)
			if tt.wantErr != "" {
				require.ErrorContains(t, tt.wantErr, err)
				return
			}
			require.NoError(t, err)
			var want proto.Message = cachedEnvelope
			if tt.want != nil {
				want = tt.want
			}
			require.Equal(t, true, proto.Equal(want, envelope.Proto()))
		})
	}
}

// PublishExecutionPayloadEnvelope must pick the generic arm from the local cache state:
// contents when blobs/proofs were cached, bare signed_envelope otherwise.
func TestPublishExecutionPayloadEnvelope_ArmSelection(t *testing.T) {
	slot := primitives.Slot(9)
	message := &eth.ExecutionPayloadEnvelope{
		Payload:               &enginev1.ExecutionPayloadGloas{SlotNumber: slot, BlockHash: make([]byte, 32), ParentHash: make([]byte, 32)},
		ExecutionRequests:     &enginev1.ExecutionRequestsGloas{},
		BeaconBlockRoot:       make([]byte, 32),
		ParentBeaconBlockRoot: make([]byte, 32),
	}
	envelope, err := blocks.WrappedROExecutionPayloadEnvelope(message)
	require.NoError(t, err)
	signed, err := blocks.NewSignedExecutionPayloadEnvelope(envelope, make([]byte, 96))
	require.NoError(t, err)
	hezeEnvelope, err := blocks.WrappedROExecutionPayloadEnvelope(&eth.ExecutionPayloadEnvelopeHeze{
		Payload:               message.Payload,
		ExecutionRequests:     &enginev1.ExecutionRequestsHeze{},
		BeaconBlockRoot:       make([]byte, 32),
		ParentBeaconBlockRoot: make([]byte, 32),
	})
	require.NoError(t, err)
	hezeSigned, err := blocks.NewSignedExecutionPayloadEnvelope(hezeEnvelope, make([]byte, 96))
	require.NoError(t, err)

	t.Run("cache hit publishes contents", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()
		client := mock2.NewMockBeaconNodeValidatorClient(ctrl)
		client.EXPECT().PublishExecutionPayloadEnvelopeV2(gomock.Any(), gomock.Any()).DoAndReturn(
			func(_ context.Context, in *eth.GenericSignedExecutionPayloadEnvelope, _ ...grpc.CallOption) (*emptypb.Empty, error) {
				require.NotNil(t, in.GetContents())
				require.Equal(t, 1, len(in.GetContents().Blobs))
				return &emptypb.Empty{}, nil
			})
		vc := newTestGrpcValidatorClient(t, client, true)
		vc.envelopeCache.Add(slot, envelope, [][]byte{{1}}, [][]byte{{2}})
		_, err := vc.PublishExecutionPayloadEnvelope(t.Context(), signed)
		require.NoError(t, err)
	})

	t.Run("cache miss publishes bare signed envelope", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()
		client := mock2.NewMockBeaconNodeValidatorClient(ctrl)
		client.EXPECT().PublishExecutionPayloadEnvelopeV2(gomock.Any(), gomock.Any()).DoAndReturn(
			func(_ context.Context, in *eth.GenericSignedExecutionPayloadEnvelope, _ ...grpc.CallOption) (*emptypb.Empty, error) {
				require.IsNil(t, in.GetContents())
				require.NotNil(t, in.GetSignedEnvelope())
				return &emptypb.Empty{}, nil
			})
		vc := newTestGrpcValidatorClient(t, client, false)
		_, err := vc.PublishExecutionPayloadEnvelope(t.Context(), signed)
		require.NoError(t, err)
	})

	t.Run("heze cache hit publishes heze contents", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()
		client := mock2.NewMockBeaconNodeValidatorClient(ctrl)
		client.EXPECT().PublishExecutionPayloadEnvelopeV2(gomock.Any(), gomock.Any()).DoAndReturn(
			func(_ context.Context, in *eth.GenericSignedExecutionPayloadEnvelope, _ ...grpc.CallOption) (*emptypb.Empty, error) {
				require.NotNil(t, in.GetContentsHeze())
				require.Equal(t, 1, len(in.GetContentsHeze().Blobs))
				return &emptypb.Empty{}, nil
			})
		vc := newTestGrpcValidatorClient(t, client, true)
		vc.envelopeCache.Add(slot, hezeEnvelope, [][]byte{{1}}, [][]byte{{2}})
		_, err := vc.PublishExecutionPayloadEnvelope(t.Context(), hezeSigned)
		require.NoError(t, err)
	})

	t.Run("heze cache miss publishes bare signed heze envelope", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()
		client := mock2.NewMockBeaconNodeValidatorClient(ctrl)
		client.EXPECT().PublishExecutionPayloadEnvelopeV2(gomock.Any(), gomock.Any()).DoAndReturn(
			func(_ context.Context, in *eth.GenericSignedExecutionPayloadEnvelope, _ ...grpc.CallOption) (*emptypb.Empty, error) {
				require.IsNil(t, in.GetSignedEnvelope())
				require.NotNil(t, in.GetSignedEnvelopeHeze())
				return &emptypb.Empty{}, nil
			})
		vc := newTestGrpcValidatorClient(t, client, false)
		_, err := vc.PublishExecutionPayloadEnvelope(t.Context(), hezeSigned)
		require.NoError(t, err)
	})
}

func TestGrpcValidatorClient_ConnectionGeneration(t *testing.T) {
	conn, err := validatorHelpers.NewNodeConnection(
		validatorHelpers.WithGRPCProvider(&grpcutil.MockGrpcProvider{MockHosts: []string{"mock:4000"}, ConnCounter: 7}),
	)
	require.NoError(t, err)
	c := &grpcValidatorClient{
		grpcClientManager: newGrpcClientManager(conn, func(_ grpc.ClientConnInterface) eth.BeaconNodeValidatorClient { return nil }),
	}
	require.Equal(t, uint64(7), c.ConnectionGeneration())
}

func TestDomainData(t *testing.T) {
	cfg := params.BeaconConfig()
	gvr := bytesutil.PadTo([]byte("genesis-validators-root"), 32)

	newClient := func(t *testing.T, nodeClient eth.NodeClient) *grpcValidatorClient {
		ctrl := gomock.NewController(t)
		// No expectation is set on the beacon node validator client: any call to the
		// DomainData RPC fails the test.
		beaconNodeValidatorClient := mock2.NewMockBeaconNodeValidatorClient(ctrl)
		conn := validatorTesting.MockNodeConnection()
		return &grpcValidatorClient{
			grpcClientManager: newGrpcClientManager(conn, func(_ grpc.ClientConnInterface) eth.BeaconNodeValidatorClient {
				return beaconNodeValidatorClient
			}),
			nodeClient: &grpcNodeClient{
				grpcClientManager: newGrpcClientManager(conn, func(_ grpc.ClientConnInterface) eth.NodeClient {
					return nodeClient
				}),
			},
		}
	}

	t.Run("computes the domain locally and caches genesis", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		nodeClient := mock2.NewMockNodeClient(ctrl)
		nodeClient.EXPECT().GetGenesis(gomock.Any(), gomock.Any()).Return(&eth.Genesis{
			GenesisTime:           timestamppb.New(time.Unix(0, 0)),
			GenesisValidatorsRoot: gvr,
		}, nil).Times(1)
		client := newClient(t, nodeClient)

		for _, domainType := range [][4]byte{cfg.DomainSyncCommittee, cfg.DomainBeaconProposer} {
			resp, err := client.DomainData(t.Context(), &eth.DomainRequest{Epoch: cfg.AltairForkEpoch, Domain: domainType[:]})
			require.NoError(t, err)

			want, err := signing.ComputeDomain(domainType, cfg.AltairForkVersion, gvr)
			require.NoError(t, err)
			require.DeepEqual(t, want, resp.SignatureDomain)
		}
	})

	t.Run("invalid domain type length", func(t *testing.T) {
		client := newClient(t, mock2.NewMockNodeClient(gomock.NewController(t)))
		_, err := client.DomainData(t.Context(), &eth.DomainRequest{Domain: []byte{1, 2, 3}})
		require.ErrorContains(t, "invalid domain type length", err)
	})

	t.Run("genesis error is not cached", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		nodeClient := mock2.NewMockNodeClient(ctrl)
		gomock.InOrder(
			nodeClient.EXPECT().GetGenesis(gomock.Any(), gomock.Any()).Return(nil, errors.New("foo error")),
			nodeClient.EXPECT().GetGenesis(gomock.Any(), gomock.Any()).Return(&eth.Genesis{
				GenesisTime:           timestamppb.New(time.Unix(0, 0)),
				GenesisValidatorsRoot: gvr,
			}, nil),
		)
		client := newClient(t, nodeClient)
		req := &eth.DomainRequest{Epoch: cfg.AltairForkEpoch, Domain: cfg.DomainSyncCommittee[:]}

		_, err := client.DomainData(t.Context(), req)
		require.ErrorContains(t, "foo error", err)

		_, err = client.DomainData(t.Context(), req)
		require.NoError(t, err)
	})
}
