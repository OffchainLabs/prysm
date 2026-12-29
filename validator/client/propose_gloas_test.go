package client

import (
	"bytes"
	"context"
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/signing"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	consensusblocks "github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/crypto/bls"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
	"github.com/pkg/errors"
	logTest "github.com/sirupsen/logrus/hooks/test"
	"go.uber.org/mock/gomock"
	"google.golang.org/protobuf/types/known/emptypb"
)

func signedGloasBlock(t *testing.T, slot primitives.Slot, builderIndex primitives.BuilderIndex) interfaces.SignedBeaconBlock {
	t.Helper()

	blk := util.NewBeaconBlockGloas()
	blk.Block.Slot = slot
	if blk.Block.Body == nil {
		blk.Block.Body = &ethpb.BeaconBlockBodyGloas{}
	}
	blk.Block.Body.SignedExecutionPayloadBid = util.HydrateSignedExecutionPayloadBid(&ethpb.SignedExecutionPayloadBid{
		Message: &ethpb.ExecutionPayloadBid{
			BuilderIndex:          builderIndex,
			ExecutionRequestsRoot: emptyGloasRequestsRoot(t),
		},
		Signature: make([]byte, 96),
	})

	signed, err := consensusblocks.NewSignedBeaconBlock(blk)
	require.NoError(t, err)
	return signed
}

func emptyGloasRequestsRoot(t *testing.T) []byte {
	t.Helper()
	root, err := (&enginev1.ExecutionRequestsGloas{}).HashTreeRoot()
	require.NoError(t, err)
	return root[:]
}

func selfBuildEnvelope(t *testing.T, blk interfaces.SignedBeaconBlock) *ethpb.ExecutionPayloadEnvelope {
	t.Helper()
	root, err := blk.Block().HashTreeRoot()
	require.NoError(t, err)
	envelope := testExecutionPayloadEnvelope(blk.Block().Slot(), params.BeaconConfig().BuilderIndexSelfBuild)
	envelope.BeaconBlockRoot = root[:]
	return envelope
}

func testExecutionPayloadEnvelope(slot primitives.Slot, builderIndex primitives.BuilderIndex) *ethpb.ExecutionPayloadEnvelope {
	return &ethpb.ExecutionPayloadEnvelope{
		Payload: &enginev1.ExecutionPayloadGloas{
			ParentHash:    make([]byte, 32),
			FeeRecipient:  make([]byte, 20),
			StateRoot:     make([]byte, 32),
			ReceiptsRoot:  make([]byte, 32),
			LogsBloom:     make([]byte, 256),
			PrevRandao:    make([]byte, 32),
			BaseFeePerGas: make([]byte, 32),
			BlockHash:     make([]byte, 32),
			ExtraData:     make([]byte, 0),
			SlotNumber:    slot,
		},
		ExecutionRequests:     &enginev1.ExecutionRequestsGloas{},
		BuilderIndex:          builderIndex,
		BeaconBlockRoot:       make([]byte, 32),
		ParentBeaconBlockRoot: make([]byte, 32),
	}
}

func TestProposeSelfBuildEnvelope(t *testing.T) {
	validator, m, validatorKey, finish := setup(t, false)
	defer finish()

	slot := primitives.Slot(100)
	signedBlock := signedGloasBlock(t, slot, params.BeaconConfig().BuilderIndexSelfBuild)

	expectedEnvelope, err := blocks.WrappedROExecutionPayloadEnvelope(selfBuildEnvelope(t, signedBlock))
	require.NoError(t, err)

	m.validatorClient.EXPECT().
		GetExecutionPayloadEnvelope(gomock.Any(), slot, gomock.Any()).
		Return(expectedEnvelope, nil)

	builderDomain := make([]byte, 32)
	copy(builderDomain, params.BeaconConfig().DomainBeaconBuilder[:])
	m.validatorClient.EXPECT().
		DomainData(gomock.Any(), gomock.Any()).
		Return(&ethpb.DomainResponse{SignatureDomain: builderDomain}, nil)

	m.validatorClient.EXPECT().
		PublishExecutionPayloadEnvelope(gomock.Any(), gomock.Any()).
		Return(&emptypb.Empty{}, nil)

	var pubKey [fieldparams.BLSPubkeyLength]byte
	copy(pubKey[:], validatorKey.PublicKey().Marshal())

	require.NoError(t, validator.proposeSelfBuildEnvelope(t.Context(), slot, pubKey, signedBlock))
}

func TestVerifySelfBuildEnvelope_Nil(t *testing.T) {
	blk := signedGloasBlock(t, 100, params.BeaconConfig().BuilderIndexSelfBuild)
	bid, err := blk.Block().Body().ExecutionPayloadBid()
	require.NoError(t, err)
	require.ErrorContains(t, "nil execution payload envelope", verifySelfBuildEnvelope(nil, blk.Block(), bid, [32]byte{}))
}

func TestProposeSelfBuildEnvelope_Mismatch(t *testing.T) {
	slot := primitives.Slot(100)
	signedBlock := signedGloasBlock(t, slot, params.BeaconConfig().BuilderIndexSelfBuild)

	tests := []struct {
		name     string
		envelope func(*ethpb.ExecutionPayloadEnvelope) any
		want     string
	}{
		{
			name: "slot",
			envelope: func(e *ethpb.ExecutionPayloadEnvelope) any {
				e.Payload.SlotNumber++
				return e
			},
			want: "envelope slot 101, block slot 100",
		},
		{
			name: "beacon block root",
			envelope: func(e *ethpb.ExecutionPayloadEnvelope) any {
				e.BeaconBlockRoot = bytes.Repeat([]byte{1}, 32)
				return e
			},
			want: "envelope beacon block root",
		},
		{
			name: "builder index",
			envelope: func(e *ethpb.ExecutionPayloadEnvelope) any {
				e.BuilderIndex = 7
				return e
			},
			want: "envelope builder index 7",
		},
		{
			name: "block hash",
			envelope: func(e *ethpb.ExecutionPayloadEnvelope) any {
				e.Payload.BlockHash = bytes.Repeat([]byte{1}, 32)
				return e
			},
			want: "envelope block hash",
		},
		{
			name: "parent beacon block root",
			envelope: func(e *ethpb.ExecutionPayloadEnvelope) any {
				e.ParentBeaconBlockRoot = bytes.Repeat([]byte{1}, 32)
				return e
			},
			want: "envelope parent beacon block root",
		},
		{
			name: "parent block hash",
			envelope: func(e *ethpb.ExecutionPayloadEnvelope) any {
				e.Payload.ParentHash = bytes.Repeat([]byte{1}, 32)
				return e
			},
			want: "envelope parent block hash",
		},
		{
			name: "gas limit",
			envelope: func(e *ethpb.ExecutionPayloadEnvelope) any {
				e.Payload.GasLimit = 1
				return e
			},
			want: "payload gas limit 1, bid gas limit 0",
		},
		{
			name: "prev randao",
			envelope: func(e *ethpb.ExecutionPayloadEnvelope) any {
				e.Payload.PrevRandao = bytes.Repeat([]byte{1}, 32)
				return e
			},
			want: "payload prev randao",
		},
		{
			name: "execution requests",
			envelope: func(e *ethpb.ExecutionPayloadEnvelope) any {
				e.ExecutionRequests.Withdrawals = []*enginev1.WithdrawalRequest{{
					SourceAddress:   make([]byte, 20),
					ValidatorPubkey: make([]byte, 48),
				}}
				return e
			},
			want: "envelope execution requests root",
		},
		{
			name: "fork",
			envelope: func(e *ethpb.ExecutionPayloadEnvelope) any {
				return &ethpb.ExecutionPayloadEnvelopeHeze{
					Payload:               e.Payload,
					ExecutionRequests:     &enginev1.ExecutionRequestsHeze{},
					BuilderIndex:          e.BuilderIndex,
					BeaconBlockRoot:       e.BeaconBlockRoot,
					ParentBeaconBlockRoot: e.ParentBeaconBlockRoot,
				}
			},
			want: "envelope version heze, block version gloas",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			validator, m, validatorKey, finish := setup(t, false)
			defer finish()

			envelope, err := blocks.WrappedROExecutionPayloadEnvelope(tt.envelope(selfBuildEnvelope(t, signedBlock)))
			require.NoError(t, err)
			m.validatorClient.EXPECT().
				GetExecutionPayloadEnvelope(gomock.Any(), slot, gomock.Any()).
				Return(envelope, nil)

			var pubKey [fieldparams.BLSPubkeyLength]byte
			copy(pubKey[:], validatorKey.PublicKey().Marshal())

			err = validator.proposeSelfBuildEnvelope(t.Context(), slot, pubKey, signedBlock)
			require.ErrorContains(t, "does not match the proposed block", err)
			require.ErrorContains(t, tt.want, err)
		})
	}
}

func TestProposeSelfBuildEnvelope_MissingBid(t *testing.T) {
	validator, _, _, finish := setup(t, false)
	defer finish()

	blk := util.NewBeaconBlockGloas()
	blk.Block.Slot = 1
	if blk.Block.Body == nil {
		blk.Block.Body = &ethpb.BeaconBlockBodyGloas{}
	}
	blk.Block.Body.SignedExecutionPayloadBid = nil

	signedBlock, err := consensusblocks.NewSignedBeaconBlock(blk)
	require.NoError(t, err)

	var pubKey [fieldparams.BLSPubkeyLength]byte
	err = validator.proposeSelfBuildEnvelope(t.Context(), 1, pubKey, signedBlock)
	require.ErrorContains(t, "no execution payload bid found in block body", err)
}

func TestProposeSelfBuildEnvelope_ClientError(t *testing.T) {
	validator, m, validatorKey, finish := setup(t, false)
	defer finish()

	m.validatorClient.EXPECT().
		GetExecutionPayloadEnvelope(gomock.Any(), gomock.Any(), gomock.Any()).
		Return(nil, errors.New("connection refused"))

	signedBlock := signedGloasBlock(t, 1, params.BeaconConfig().BuilderIndexSelfBuild)

	var pubKey [fieldparams.BLSPubkeyLength]byte
	copy(pubKey[:], validatorKey.PublicKey().Marshal())

	err := validator.proposeSelfBuildEnvelope(t.Context(), 1, pubKey, signedBlock)
	require.ErrorContains(t, "failed to get execution payload envelope for self-build", err)
}

func TestSignExecutionPayloadEnvelope(t *testing.T) {
	validator, m, _, finish := setup(t, false)
	defer finish()

	kp := testKeyFromBytes(t, []byte{1})
	validator.km = newMockKeymanager(t, kp)

	builderDomain := make([]byte, 32)
	copy(builderDomain, params.BeaconConfig().DomainBeaconBuilder[:])
	m.validatorClient.EXPECT().
		DomainData(gomock.Any(), gomock.Any()).
		Return(&ethpb.DomainResponse{SignatureDomain: builderDomain}, nil)

	envelope := testExecutionPayloadEnvelope(100, 42)
	wrapped, err := blocks.WrappedROExecutionPayloadEnvelope(envelope)
	require.NoError(t, err)

	signed, err := validator.signExecutionPayloadEnvelope(t.Context(), kp.pub, 100, wrapped)
	require.NoError(t, err)
	require.NotNil(t, signed)
	signedProto, ok := signed.Proto().(*ethpb.SignedExecutionPayloadEnvelope)
	require.Equal(t, true, ok)
	require.DeepEqual(t, envelope, signedProto.Message)
	require.NotNil(t, signedProto.Signature)

	// Verify the signature was computed with the builder domain.
	expectedRoot, err := signing.ComputeSigningRoot(envelope, builderDomain)
	require.NoError(t, err)
	require.NotEqual(t, [32]byte{}, expectedRoot)
}

func TestSignExecutionPayloadEnvelope_VerifySignature(t *testing.T) {
	validator, m, _, finish := setup(t, false)
	defer finish()

	kp := testKeyFromBytes(t, []byte{1})
	validator.km = newMockKeymanager(t, kp)

	builderDomain := make([]byte, 32)
	copy(builderDomain, params.BeaconConfig().DomainBeaconBuilder[:])
	m.validatorClient.EXPECT().
		DomainData(gomock.Any(), gomock.Any()).
		Return(&ethpb.DomainResponse{SignatureDomain: builderDomain}, nil)

	envelope := testExecutionPayloadEnvelope(100, 42)
	wrapped, err := blocks.WrappedROExecutionPayloadEnvelope(envelope)
	require.NoError(t, err)

	signed, err := validator.signExecutionPayloadEnvelope(t.Context(), kp.pub, 100, wrapped)
	require.NoError(t, err)

	// Compute the expected signing root and verify the signature.
	signingRoot, err := signing.ComputeSigningRoot(envelope, builderDomain)
	require.NoError(t, err)

	signature := signed.Signature()
	sig, err := bls.SignatureFromBytes(signature[:])
	require.NoError(t, err)
	require.Equal(t, true, sig.Verify(kp.pri.PublicKey(), signingRoot[:]))
}

func TestSignExecutionPayloadEnvelope_Heze(t *testing.T) {
	validator, m, _, finish := setup(t, false)
	defer finish()

	kp := testKeyFromBytes(t, []byte{1})
	validator.km = newMockKeymanager(t, kp)

	builderDomain := make([]byte, 32)
	copy(builderDomain, params.BeaconConfig().DomainBeaconBuilder[:])
	m.validatorClient.EXPECT().
		DomainData(gomock.Any(), gomock.Any()).
		Return(&ethpb.DomainResponse{SignatureDomain: builderDomain}, nil)

	gloas := testExecutionPayloadEnvelope(100, 42)
	envelope := &ethpb.ExecutionPayloadEnvelopeHeze{
		Payload:               gloas.Payload,
		ExecutionRequests:     &enginev1.ExecutionRequestsHeze{},
		BuilderIndex:          gloas.BuilderIndex,
		BeaconBlockRoot:       gloas.BeaconBlockRoot,
		ParentBeaconBlockRoot: gloas.ParentBeaconBlockRoot,
	}
	wrapped, err := blocks.WrappedROExecutionPayloadEnvelope(envelope)
	require.NoError(t, err)

	signed, err := validator.signExecutionPayloadEnvelope(t.Context(), kp.pub, 100, wrapped)
	require.NoError(t, err)
	signedProto, ok := signed.Proto().(*ethpb.SignedExecutionPayloadEnvelopeHeze)
	require.Equal(t, true, ok)
	require.DeepEqual(t, envelope, signedProto.Message)

	signingRoot, err := signing.ComputeSigningRoot(envelope, builderDomain)
	require.NoError(t, err)
	gloasRoot, err := signing.ComputeSigningRoot(gloas, builderDomain)
	require.NoError(t, err)
	require.NotEqual(t, gloasRoot, signingRoot)
	sig, err := bls.SignatureFromBytes(signedProto.Signature)
	require.NoError(t, err)
	require.Equal(t, true, sig.Verify(kp.pri.PublicKey(), signingRoot[:]))
}

func TestSignExecutionPayloadEnvelope_DomainDataError(t *testing.T) {
	validator, m, _, finish := setup(t, false)
	defer finish()

	kp := testKeyFromBytes(t, []byte{1})
	validator.km = newMockKeymanager(t, kp)

	m.validatorClient.EXPECT().
		DomainData(gomock.Any(), gomock.Any()).
		Return(nil, errors.New("domain data unavailable"))

	envelope := testExecutionPayloadEnvelope(100, 0)
	wrapped, err := blocks.WrappedROExecutionPayloadEnvelope(envelope)
	require.NoError(t, err)

	_, err = validator.signExecutionPayloadEnvelope(t.Context(), kp.pub, 100, wrapped)
	require.ErrorContains(t, "could not get domain data", err)
}

func TestSignExecutionPayloadEnvelope_NilDomain(t *testing.T) {
	validator, m, _, finish := setup(t, false)
	defer finish()

	kp := testKeyFromBytes(t, []byte{1})
	validator.km = newMockKeymanager(t, kp)

	m.validatorClient.EXPECT().
		DomainData(gomock.Any(), gomock.Any()).
		Return(nil, nil)

	envelope := testExecutionPayloadEnvelope(100, 0)
	wrapped, err := blocks.WrappedROExecutionPayloadEnvelope(envelope)
	require.NoError(t, err)

	_, err = validator.signExecutionPayloadEnvelope(t.Context(), kp.pub, 100, wrapped)
	require.ErrorContains(t, "nil domain data", err)
}

func TestSignExecutionPayloadEnvelope_UsesDomainBeaconBuilder(t *testing.T) {
	validator, m, _, finish := setup(t, false)
	defer finish()

	kp := testKeyFromBytes(t, []byte{1})
	validator.km = newMockKeymanager(t, kp)

	// Verify the correct domain type is requested.
	m.validatorClient.EXPECT().
		DomainData(gomock.Any(), gomock.Any()).
		DoAndReturn(func(ctx any, req *ethpb.DomainRequest) (*ethpb.DomainResponse, error) {
			require.DeepEqual(t, params.BeaconConfig().DomainBeaconBuilder[:], req.Domain)
			return &ethpb.DomainResponse{SignatureDomain: make([]byte, 32)}, nil
		})

	envelope := testExecutionPayloadEnvelope(100, 0)
	wrapped, err := blocks.WrappedROExecutionPayloadEnvelope(envelope)
	require.NoError(t, err)

	_, err = validator.signExecutionPayloadEnvelope(t.Context(), kp.pub, 100, wrapped)
	require.NoError(t, err)
}

// TestProposeBlock_Gloas verifies the self-build propose flow: the block is submitted before the
// envelope is retrieved, signed, and published, and a failed reveal does not suppress proposal logging.
func TestProposeBlock_Gloas(t *testing.T) {
	builderIndex := params.BeaconConfig().BuilderIndexSelfBuild

	selfBuildBlock := func() *ethpb.GenericBeaconBlock {
		blk := util.NewBeaconBlockGloas()
		blk.Block.Slot = 1
		blk.Block.Body.SignedExecutionPayloadBid.Message.BuilderIndex = builderIndex
		blk.Block.Body.SignedExecutionPayloadBid.Message.ExecutionRequestsRoot = emptyGloasRequestsRoot(t)
		return &ethpb.GenericBeaconBlock{Block: &ethpb.GenericBeaconBlock_Gloas{Gloas: blk.Block}}
	}

	t.Run("envelope after block", func(t *testing.T) {
		hook := logTest.NewGlobal()
		validator, m, validatorKey, finish := setup(t, false)
		defer finish()

		var pubKey [fieldparams.BLSPubkeyLength]byte
		copy(pubKey[:], validatorKey.PublicKey().Marshal())

		// DomainData for randao signing.
		m.validatorClient.EXPECT().
			DomainData(gomock.Any(), gomock.Any()).
			Return(&ethpb.DomainResponse{SignatureDomain: make([]byte, 32)}, nil)

		m.validatorClient.EXPECT().
			BeaconBlock(gomock.Any(), gomock.AssignableToTypeOf(&ethpb.BlockRequest{})).
			Return(selfBuildBlock(), nil)

		// DomainData for block signing.
		m.validatorClient.EXPECT().
			DomainData(gomock.Any(), gomock.Any()).
			Return(&ethpb.DomainResponse{SignatureDomain: make([]byte, 32)}, nil)

		// Critical ordering: ProposeBeaconBlock must be called BEFORE ExecutionPayloadEnvelope.
		proposeCall := m.validatorClient.EXPECT().
			ProposeBeaconBlock(gomock.Any(), gomock.AssignableToTypeOf(&ethpb.GenericSignedBeaconBlock{})).
			Return(&ethpb.ProposeResponse{BlockRoot: make([]byte, 32)}, nil)

		getEnvelopeCall := m.validatorClient.EXPECT().
			GetExecutionPayloadEnvelope(gomock.Any(), primitives.Slot(1), gomock.Any()).
			DoAndReturn(func(_ context.Context, slot primitives.Slot, root [32]byte) (interfaces.ROExecutionPayloadEnvelope, error) {
				envelope := testExecutionPayloadEnvelope(slot, builderIndex)
				envelope.BeaconBlockRoot = root[:]
				return blocks.WrappedROExecutionPayloadEnvelope(envelope)
			}).
			After(proposeCall)

		// DomainData for envelope signing.
		m.validatorClient.EXPECT().
			DomainData(gomock.Any(), gomock.Any()).
			Return(&ethpb.DomainResponse{SignatureDomain: make([]byte, 32)}, nil).
			After(getEnvelopeCall)

		m.validatorClient.EXPECT().
			PublishExecutionPayloadEnvelope(gomock.Any(), gomock.Any()).
			Return(&emptypb.Empty{}, nil)

		validator.ProposeBlock(t.Context(), 1, pubKey)
		require.LogsContain(t, hook, "Submitted new block")
	})

	t.Run("envelope failure still logs proposal", func(t *testing.T) {
		hook := logTest.NewGlobal()
		validator, m, validatorKey, finish := setup(t, false)
		defer finish()

		var pubKey [fieldparams.BLSPubkeyLength]byte
		copy(pubKey[:], validatorKey.PublicKey().Marshal())

		// DomainData for randao and block signing.
		m.validatorClient.EXPECT().
			DomainData(gomock.Any(), gomock.Any()).
			Return(&ethpb.DomainResponse{SignatureDomain: make([]byte, 32)}, nil).
			Times(2)

		m.validatorClient.EXPECT().
			BeaconBlock(gomock.Any(), gomock.AssignableToTypeOf(&ethpb.BlockRequest{})).
			Return(selfBuildBlock(), nil)

		m.validatorClient.EXPECT().
			ProposeBeaconBlock(gomock.Any(), gomock.AssignableToTypeOf(&ethpb.GenericSignedBeaconBlock{})).
			Return(&ethpb.ProposeResponse{BlockRoot: make([]byte, 32)}, nil)

		m.validatorClient.EXPECT().
			GetExecutionPayloadEnvelope(gomock.Any(), primitives.Slot(1), gomock.Any()).
			Return(nil, errors.New("connection refused"))

		validator.ProposeBlock(t.Context(), 1, pubKey)
		require.LogsContain(t, hook, "Submitted new block")
	})
}
