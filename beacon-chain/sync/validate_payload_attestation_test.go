package sync

import (
	"bytes"
	"context"
	"reflect"
	"testing"
	"time"

	mock "github.com/OffchainLabs/prysm/v7/beacon-chain/blockchain/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/cache"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/p2p"
	p2ptest "github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/startup"
	mockSync "github.com/OffchainLabs/prysm/v7/beacon-chain/sync/initial-sync/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/verification"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	payloadattestation "github.com/OffchainLabs/prysm/v7/consensus-types/payload-attestation"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
	pubsub "github.com/libp2p/go-libp2p-pubsub"
	pb "github.com/libp2p/go-libp2p-pubsub/pb"
	"github.com/pkg/errors"
)

func TestValidatePayloadAttestationMessage_IncorrectTopic(t *testing.T) {
	ctx := context.Background()
	p := p2ptest.NewTestP2P(t)
	chainService := &mock.ChainService{Genesis: time.Unix(time.Now().Unix()-int64(params.BeaconConfig().SecondsPerSlot), 0)}
	s := &Service{
		payloadAttestationCache: &cache.PayloadAttestationCache{},
		cfg:                     &config{chain: chainService, p2p: p, initialSync: &mockSync.Sync{}, clock: startup.NewClock(chainService.Genesis, chainService.ValidatorsRoot)}}

	msg := util.HydratePayloadAttestation(&ethpb.PayloadAttestation{}) // Using payload attestation for message should fail.
	buf := new(bytes.Buffer)
	_, err := p.Encoding().EncodeGossip(buf, msg)
	require.NoError(t, err)

	topic := p2p.GossipTypeMapping[reflect.TypeFor[*ethpb.PayloadAttestation]()]
	digest := s.currentForkDigest()
	topic = s.addDigestToTopic(topic, digest)

	result, err := s.validatePayloadAttestation(ctx, "", &pubsub.Message{
		Message: &pb.Message{
			Data:  buf.Bytes(),
			Topic: &topic,
		}})
	require.ErrorContains(t, "extraction failed for topic", err)
	require.Equal(t, result, pubsub.ValidationReject)
}

func TestValidatePayloadAttestationMessage_ErrorPathsWithMock(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.FuluForkEpoch = 0
	cfg.GloasForkEpoch = 0
	params.OverrideBeaconConfig(cfg)
	tests := []struct {
		error    error
		verifier verification.NewPayloadAttestationMsgVerifier
		result   pubsub.ValidationResult
	}{
		{
			error: errors.New("incorrect slot"),
			verifier: func(pa payloadattestation.ROMessage, reqs []verification.Requirement) verification.PayloadAttestationMsgVerifier {
				return &verification.MockPayloadAttestation{ErrIncorrectPayloadAttSlot: errors.New("incorrect slot")}
			},
			result: pubsub.ValidationIgnore,
		},
		{
			error: errors.New("block slot mismatch"),
			verifier: func(pa payloadattestation.ROMessage, reqs []verification.Requirement) verification.PayloadAttestationMsgVerifier {
				return &verification.MockPayloadAttestation{ErrPayloadAttBlockSlotMismatch: errors.New("block slot mismatch")}
			},
			result: pubsub.ValidationIgnore,
		},
		{
			error: errors.New("block root invalid"),
			verifier: func(pa payloadattestation.ROMessage, reqs []verification.Requirement) verification.PayloadAttestationMsgVerifier {
				return &verification.MockPayloadAttestation{ErrPayloadAttBlockRootInvalid: errors.New("block root invalid")}
			},
			result: pubsub.ValidationReject,
		},
		{
			error: errors.New("validator not in PTC"),
			verifier: func(pa payloadattestation.ROMessage, reqs []verification.Requirement) verification.PayloadAttestationMsgVerifier {
				return &verification.MockPayloadAttestation{ErrIncorrectPayloadAttValidator: errors.New("validator not in PTC")}
			},
			result: pubsub.ValidationReject,
		},
		{
			error: errors.New("incorrect signature"),
			verifier: func(pa payloadattestation.ROMessage, reqs []verification.Requirement) verification.PayloadAttestationMsgVerifier {
				return &verification.MockPayloadAttestation{ErrInvalidMessageSignature: errors.New("incorrect signature")}
			},
			result: pubsub.ValidationReject,
		},
	}
	for _, tt := range tests {
		t.Run(tt.error.Error(), func(t *testing.T) {
			ctx := context.Background()
			p := p2ptest.NewTestP2P(t)
			st, err := util.NewBeaconState()
			require.NoError(t, err)
			chainService := &mock.ChainService{Genesis: time.Unix(time.Now().Unix()-int64(params.BeaconConfig().SecondsPerSlot), 0), State: st}
			s := &Service{
				payloadAttestationCache: &cache.PayloadAttestationCache{},
				cfg:                     &config{chain: chainService, p2p: p, initialSync: &mockSync.Sync{}, clock: startup.NewClock(chainService.Genesis, chainService.ValidatorsRoot)}}
			s.newPayloadAttestationVerifier = tt.verifier

			msg := newPayloadAttestationMessage()
			buf := new(bytes.Buffer)
			_, err = p.Encoding().EncodeGossip(buf, msg)
			require.NoError(t, err)

			topic := p2p.GossipTypeMapping[reflect.TypeFor[*ethpb.PayloadAttestationMessage]()]
			digest := s.currentForkDigest()
			topic = s.addDigestToTopic(topic, digest)

			result, err := s.validatePayloadAttestation(ctx, "", &pubsub.Message{
				Message: &pb.Message{
					Data:  buf.Bytes(),
					Topic: &topic,
				}})

			require.ErrorContains(t, tt.error.Error(), err)
			require.Equal(t, result, tt.result)
		})
	}
}

func TestValidatePayloadAttestationMessage_BadBlockRejectedBeforeQueue(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.GloasForkEpoch = 0
	params.OverrideBeaconConfig(cfg)
	ctx := context.Background()
	p := p2ptest.NewTestP2P(t)
	st, err := util.NewBeaconState()
	require.NoError(t, err)
	chainService := &mock.ChainService{Genesis: time.Unix(time.Now().Unix()-int64(params.BeaconConfig().SecondsPerSlot), 0), State: st}
	s := &Service{
		payloadAttestationCache:    &cache.PayloadAttestationCache{},
		pendingPayloadAttestations: make(map[[32]byte][]*ethpb.PayloadAttestationMessage),
		cfg:                        &config{chain: chainService, p2p: p, initialSync: &mockSync.Sync{}, clock: startup.NewClock(chainService.Genesis, chainService.ValidatorsRoot)}}
	s.newPayloadAttestationVerifier = func(pa payloadattestation.ROMessage, reqs []verification.Requirement) verification.PayloadAttestationMsgVerifier {
		return &verification.MockPayloadAttestation{
			ErrPayloadAttBlockRootNotSeen: errors.New("block root not seen"),
			ErrPayloadAttBlockRootInvalid: errors.New("block root invalid"),
		}
	}

	msg := newPayloadAttestationMessage()
	buf := new(bytes.Buffer)
	_, err = p.Encoding().EncodeGossip(buf, msg)
	require.NoError(t, err)
	topic := p2p.GossipTypeMapping[reflect.TypeFor[*ethpb.PayloadAttestationMessage]()]
	topic = s.addDigestToTopic(topic, s.currentForkDigest())

	result, err := s.validatePayloadAttestation(ctx, "", &pubsub.Message{
		Message: &pb.Message{
			Data:  buf.Bytes(),
			Topic: &topic,
		}})
	require.ErrorContains(t, "block root invalid", err)
	require.Equal(t, pubsub.ValidationReject, result)
	require.Equal(t, 0, len(s.pendingPayloadAttestations))
}

func TestValidatePayloadAttestationMessage_Accept(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.FuluForkEpoch = 0
	cfg.GloasForkEpoch = 0
	params.OverrideBeaconConfig(cfg)
	ctx := context.Background()
	p := p2ptest.NewTestP2P(t)
	st, err := util.NewBeaconState()
	require.NoError(t, err)
	chainService := &mock.ChainService{Genesis: time.Unix(time.Now().Unix()-int64(params.BeaconConfig().SecondsPerSlot), 0), State: st}
	s := &Service{
		payloadAttestationCache: &cache.PayloadAttestationCache{},
		cfg:                     &config{chain: chainService, p2p: p, initialSync: &mockSync.Sync{}, clock: startup.NewClock(chainService.Genesis, chainService.ValidatorsRoot)}}
	s.newPayloadAttestationVerifier = func(pa payloadattestation.ROMessage, reqs []verification.Requirement) verification.PayloadAttestationMsgVerifier {
		return &verification.MockPayloadAttestation{}
	}

	msg := newPayloadAttestationMessage()
	buf := new(bytes.Buffer)
	_, err = p.Encoding().EncodeGossip(buf, msg)
	require.NoError(t, err)

	topic := p2p.GossipTypeMapping[reflect.TypeFor[*ethpb.PayloadAttestationMessage]()]
	digest := s.currentForkDigest()
	topic = s.addDigestToTopic(topic, digest)

	result, err := s.validatePayloadAttestation(ctx, "", &pubsub.Message{
		Message: &pb.Message{
			Data:  buf.Bytes(),
			Topic: &topic,
		}})
	require.NoError(t, err)
	require.Equal(t, result, pubsub.ValidationAccept)

	// A conflicting vote from the same validator is ignored before the subscriber runs for the first one.
	conflicting := newPayloadAttestationMessage()
	conflicting.Data.PayloadPresent = !msg.Data.PayloadPresent
	buf = new(bytes.Buffer)
	_, err = p.Encoding().EncodeGossip(buf, conflicting)
	require.NoError(t, err)
	result, err = s.validatePayloadAttestation(ctx, "", &pubsub.Message{
		Message: &pb.Message{
			Data:  buf.Bytes(),
			Topic: &topic,
		}})
	require.ErrorIs(t, err, errAlreadySeenPayloadAttestation)
	require.Equal(t, pubsub.ValidationIgnore, result)
}

func TestValidatePayloadAttestationMessage_PreGloasSlotRejected(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.FuluForkEpoch = 0
	cfg.GloasForkEpoch = 1
	params.OverrideBeaconConfig(cfg)
	ctx := context.Background()
	p := p2ptest.NewTestP2P(t)
	st, err := util.NewBeaconState()
	require.NoError(t, err)
	chainService := &mock.ChainService{Genesis: time.Unix(time.Now().Unix()-int64(params.BeaconConfig().SecondsPerSlot), 0), State: st}
	s := &Service{
		payloadAttestationCache: &cache.PayloadAttestationCache{},
		cfg:                     &config{chain: chainService, p2p: p, initialSync: &mockSync.Sync{}, clock: startup.NewClock(chainService.Genesis, chainService.ValidatorsRoot)}}
	s.newPayloadAttestationVerifier = func(pa payloadattestation.ROMessage, reqs []verification.Requirement) verification.PayloadAttestationMsgVerifier {
		return &verification.MockPayloadAttestation{ErrIncorrectPayloadAttSlot: errors.New("incorrect slot")}
	}

	msg := newPayloadAttestationMessage()
	buf := new(bytes.Buffer)
	_, err = p.Encoding().EncodeGossip(buf, msg)
	require.NoError(t, err)
	topic := p2p.GossipTypeMapping[reflect.TypeFor[*ethpb.PayloadAttestationMessage]()]
	topic = s.addDigestToTopic(topic, s.currentForkDigest())

	result, err := s.validatePayloadAttestation(ctx, "", &pubsub.Message{
		Message: &pb.Message{
			Data:  buf.Bytes(),
			Topic: &topic,
		}})
	require.ErrorContains(t, "before the Gloas fork", err)
	require.Equal(t, pubsub.ValidationReject, result)
}

func newPayloadAttestationMessage() *ethpb.PayloadAttestationMessage {
	return &ethpb.PayloadAttestationMessage{
		ValidatorIndex: 0,
		Data:           util.HydratePayloadAttestationData(&ethpb.PayloadAttestationData{Slot: 1}),
		Signature:      make([]byte, fieldparams.BLSSignatureLength),
	}
}
