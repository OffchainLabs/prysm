package sync

import (
	"bytes"
	"context"
	"fmt"
	"testing"

	"github.com/OffchainLabs/methodical-ssz/ssz"
	mockChain "github.com/OffchainLabs/prysm/v7/beacon-chain/blockchain/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/cache"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/feed"
	payloadattestationpool "github.com/OffchainLabs/prysm/v7/beacon-chain/operations/payloadattestation"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/p2p"
	p2ptest "github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/startup"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	mockSync "github.com/OffchainLabs/prysm/v7/beacon-chain/sync/initial-sync/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/verification"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	payloadattestation "github.com/OffchainLabs/prysm/v7/consensus-types/payload-attestation"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/crypto/bls"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
	pubsub "github.com/libp2p/go-libp2p-pubsub"
	pubsubpb "github.com/libp2p/go-libp2p-pubsub/pb"
	"github.com/pkg/errors"
)

func izarPayloadAttestationMessage(slot primitives.Slot, index primitives.ValidatorIndex) *ethpb.PayloadAttestationMessageIzar {
	return &ethpb.PayloadAttestationMessageIzar{
		ValidatorIndex: index,
		Data:           &ethpb.PayloadAttestationData{BeaconBlockRoot: bytes.Repeat([]byte{0x0a}, fieldparams.RootLength), Slot: slot, PayloadPresent: true},
		Signature:      bytes.Repeat([]byte{0x0b}, fieldparams.XMSSSignatureLength),
	}
}

func payloadAttestationPubsub(t *testing.T, p *p2ptest.TestP2P, epoch primitives.Epoch, msg ssz.Marshaler) *pubsub.Message {
	buf := new(bytes.Buffer)
	_, err := p.Encoding().EncodeGossip(buf, msg)
	require.NoError(t, err)
	topic := fmt.Sprintf(p2p.PayloadAttestationMessageTopicFormat, params.ForkDigest(epoch)) + p.Encoding().ProtocolSuffix()
	return &pubsub.Message{Message: &pubsubpb.Message{Data: buf.Bytes(), Topic: &topic}}
}

type izarPayloadAttestationVerifier struct {
	verification.MockPayloadAttestation
	states []state.ReadOnlyBeaconState
}

func (v *izarPayloadAttestationVerifier) VerifySignature(st state.ReadOnlyBeaconState) error {
	v.states = append(v.states, st)
	return v.MockPayloadAttestation.VerifySignature(st)
}

type payloadAttestationReceiver struct {
	*mockChain.ChainService
	received []payloadattestation.Message
}

func (r *payloadAttestationReceiver) ReceivePayloadAttestationMessage(_ context.Context, msg payloadattestation.Message) error {
	r.received = append(r.received, msg)
	return nil
}

func izarPayloadAttestationService(t *testing.T, slot primitives.Slot, verifier verification.PayloadAttestationMsgVerifier) (*Service, *p2ptest.TestP2P, *mockChain.ChainService) {
	p := p2ptest.NewTestP2P(t)
	chain := &mockChain.ChainService{
		Genesis:             izarGossipGenesis(t, slot),
		ValidatorsRoot:      [32]byte{'A'},
		NotFinalized:        true,
		FinalizedCheckPoint: &ethpb.Checkpoint{},
	}
	s := &Service{
		payloadAttestationCache:    &cache.PayloadAttestationCache{},
		pendingPayloadAttestations: make(map[[32]byte][]payloadattestation.Message),
		seenPendingBlocks:          make(map[[32]byte]parentLink),
		cfg: &config{
			chain:       chain,
			p2p:         p,
			initialSync: &mockSync.Sync{},
			clock:       startup.NewClock(chain.Genesis, chain.ValidatorsRoot),
		},
	}
	s.newPayloadAttestationVerifier = func(payloadattestation.ROMessage, []verification.Requirement) verification.PayloadAttestationMsgVerifier {
		return verifier
	}
	require.Equal(t, slot, s.cfg.clock.CurrentSlot())
	return s, p, chain
}

func TestDecodePubsubMessage_PayloadAttestationMessageOfTheDigest(t *testing.T) {
	cfg := izarGossipConfig(t)
	forkSlot := primitives.Slot(cfg.IzarForkEpoch) * cfg.SlotsPerEpoch
	s, p, _ := izarPayloadAttestationService(t, forkSlot, &verification.MockPayloadAttestation{})

	izarMsg := izarPayloadAttestationMessage(forkSlot, 1)
	got, err := s.decodePubsubMessage(payloadAttestationPubsub(t, p, cfg.IzarForkEpoch, izarMsg))
	require.NoError(t, err)
	decoded, ok := got.(*ethpb.PayloadAttestationMessageIzar)
	require.Equal(t, true, ok)
	require.DeepEqual(t, izarMsg, decoded)

	blsMsg := &ethpb.PayloadAttestationMessage{ValidatorIndex: 1, Data: izarMsg.Data, Signature: make([]byte, fieldparams.BLSSignatureLength)}
	got, err = s.decodePubsubMessage(payloadAttestationPubsub(t, p, cfg.HezeForkEpoch, blsMsg))
	require.NoError(t, err)
	_, ok = got.(*ethpb.PayloadAttestationMessage)
	require.Equal(t, true, ok)
}

func TestValidatePayloadAttestation_Izar(t *testing.T) {
	cfg := izarGossipConfig(t)
	forkSlot := primitives.Slot(cfg.IzarForkEpoch) * cfg.SlotsPerEpoch

	t.Run("accepts an Izar message", func(t *testing.T) {
		s, p, chain := izarPayloadAttestationService(t, forkSlot, &verification.MockPayloadAttestation{})
		chain.State = izarProposerState(t, forkSlot, bytes.Repeat([]byte{0x01}, fieldparams.XMSSPubkeyLength))
		att := izarPayloadAttestationMessage(forkSlot, 5)
		msg := payloadAttestationPubsub(t, p, cfg.IzarForkEpoch, att)

		res, err := s.validatePayloadAttestation(t.Context(), "", msg)
		require.NoError(t, err)
		require.Equal(t, pubsub.ValidationAccept, res)
		got, ok := msg.ValidatorData.(*ethpb.PayloadAttestationMessageIzar)
		require.Equal(t, true, ok)
		require.DeepEqual(t, att, got)
		require.Equal(t, true, s.payloadAttestationCache.Seen(forkSlot, 5))
	})

	t.Run("rejects a slot before the upgrade", func(t *testing.T) {
		s, p, _ := izarPayloadAttestationService(t, forkSlot, &verification.MockPayloadAttestation{})
		msg := payloadAttestationPubsub(t, p, cfg.IzarForkEpoch, izarPayloadAttestationMessage(forkSlot-1, 5))

		res, err := s.validatePayloadAttestation(t.Context(), "", msg)
		require.ErrorContains(t, "before the Izar fork", err)
		require.Equal(t, pubsub.ValidationReject, res)
		require.Equal(t, nil, msg.ValidatorData)
	})

	t.Run("queues a message for an unseen block against the upgraded head", func(t *testing.T) {
		key := bytes.Repeat([]byte{0x01}, fieldparams.XMSSPubkeyLength)
		before, upgraded := izarProposerState(t, forkSlot-1, key), izarProposerState(t, forkSlot, key)
		verifier := &izarPayloadAttestationVerifier{MockPayloadAttestation: verification.MockPayloadAttestation{ErrPayloadAttBlockRootNotSeen: errors.New("not seen")}}
		s, p, chain := izarPayloadAttestationService(t, forkSlot, verifier)
		chain.State = before
		headChain := &izarHeadChain{ChainService: chain, target: upgraded}
		s.cfg.chain = headChain
		att := izarPayloadAttestationMessage(forkSlot, 5)

		res, err := s.validatePayloadAttestation(t.Context(), "", payloadAttestationPubsub(t, p, cfg.IzarForkEpoch, att))
		require.NoError(t, err)
		require.Equal(t, pubsub.ValidationIgnore, res)
		require.DeepEqual(t, []state.ReadOnlyBeaconState{upgraded}, verifier.states)
		require.Equal(t, 1, len(headChain.checkpoints))
		require.Equal(t, cfg.IzarForkEpoch, headChain.checkpoints[0].Epoch)
		queued := s.pendingPayloadAttestations[[32]byte(att.Data.BeaconBlockRoot)]
		require.Equal(t, 1, len(queued))
		require.DeepEqual(t, att, queued[0])
	})
}

func TestHeadStateForSlot(t *testing.T) {
	cfg := izarGossipConfig(t)
	forkSlot := primitives.Slot(cfg.IzarForkEpoch) * cfg.SlotsPerEpoch
	key := bytes.Repeat([]byte{0x01}, fieldparams.XMSSPubkeyLength)
	before, upgraded := izarProposerState(t, forkSlot-1, key), izarProposerState(t, forkSlot, key)

	chain := &izarHeadChain{ChainService: &mockChain.ChainService{State: before}, target: upgraded}
	s := &Service{cfg: &config{chain: chain}}

	got, err := s.headStateForSlot(t.Context(), forkSlot-1)
	require.NoError(t, err)
	require.Equal(t, state.ReadOnlyBeaconState(before), got)
	require.Equal(t, 0, len(chain.checkpoints))

	got, err = s.headStateForSlot(t.Context(), forkSlot)
	require.NoError(t, err)
	require.Equal(t, state.ReadOnlyBeaconState(upgraded), got)
	require.Equal(t, 1, len(chain.checkpoints))
}

func TestPayloadAttestationSubscriber_Izar(t *testing.T) {
	st, _ := util.DeterministicGenesisStateGloas(t, 64)
	ptc, err := st.PayloadCommitteeReadOnly(0)
	require.NoError(t, err)
	require.NotEmpty(t, ptc)
	data := &ethpb.PayloadAttestationData{BeaconBlockRoot: make([]byte, fieldparams.RootLength)}

	for _, tt := range []struct {
		name   string
		msg    payloadattestation.Message
		events int
		pooled int
	}{
		{"a BLS message reaches the event feed and the pool", &ethpb.PayloadAttestationMessage{ValidatorIndex: ptc[0], Data: data, Signature: bls.NewAggregateSignature().Marshal()}, 1, 1},
		{"an Izar message reaches fork choice only", &ethpb.PayloadAttestationMessageIzar{ValidatorIndex: ptc[0], Data: data, Signature: make([]byte, fieldparams.XMSSSignatureLength)}, 0, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			chain := &payloadAttestationReceiver{ChainService: &mockChain.ChainService{State: st}}
			pool := payloadattestationpool.NewPool()
			notifier := &mockChain.MockOperationNotifier{}
			events := make(chan *feed.Event, 2)
			sub := notifier.OperationFeed().Subscribe(events)
			defer sub.Unsubscribe()
			s := &Service{
				payloadAttestationCache: &cache.PayloadAttestationCache{},
				cfg:                     &config{chain: chain, payloadAttestationPool: pool, operationNotifier: notifier},
			}

			require.NoError(t, s.payloadAttestationSubscriber(t.Context(), tt.msg))
			require.Equal(t, tt.events, len(events))
			require.Equal(t, tt.pooled, len(pool.PendingPayloadAttestations(0)))
			require.DeepEqual(t, []payloadattestation.Message{tt.msg}, chain.received)
			require.Equal(t, true, s.payloadAttestationCache.Seen(0, ptc[0]))
		})
	}

	t.Run("an Izar message without data", func(t *testing.T) {
		s := &Service{cfg: &config{chain: &mockChain.ChainService{}}}
		require.ErrorIs(t, s.payloadAttestationSubscriber(t.Context(), &ethpb.PayloadAttestationMessageIzar{}), errNilMessage)
	})
}

func TestProcessPendingPayloadAttestation_Izar(t *testing.T) {
	st, _ := util.DeterministicGenesisStateGloas(t, 64)
	ptc, err := st.PayloadCommitteeReadOnly(0)
	require.NoError(t, err)
	require.NotEmpty(t, ptc)

	chain := &payloadAttestationReceiver{ChainService: &mockChain.ChainService{State: st}}
	p := p2ptest.NewTestP2P(t)
	pool := payloadattestationpool.NewPool()
	s := &Service{
		payloadAttestationCache:    &cache.PayloadAttestationCache{},
		pendingPayloadAttestations: make(map[[32]byte][]payloadattestation.Message),
		cfg:                        &config{chain: chain, p2p: p, payloadAttestationPool: pool, operationNotifier: &mockChain.MockOperationNotifier{}},
	}
	att := izarPayloadAttestationMessage(0, ptc[0])
	root := [32]byte(att.Data.BeaconBlockRoot)
	s.pendingPayloadAttestations[root] = []payloadattestation.Message{&ethpb.PayloadAttestationMessageIzar{}, att}

	s.processPendingPayloadAttestation(t.Context(), root)

	require.Equal(t, 0, len(s.pendingPayloadAttestations))
	require.DeepEqual(t, []payloadattestation.Message{att}, chain.received)
	require.Equal(t, true, p.BroadcastCalled.Load())
	require.Equal(t, 0, len(pool.PendingPayloadAttestations(0)))
}
