package sync

import (
	"bytes"
	"fmt"
	"testing"

	"github.com/OffchainLabs/methodical-ssz/ssz"
	mockChain "github.com/OffchainLabs/prysm/v7/beacon-chain/blockchain/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/cache"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/feed"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/transition"
	dbtest "github.com/OffchainLabs/prysm/v7/beacon-chain/db/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/p2p"
	p2ptest "github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/startup"
	mockSync "github.com/OffchainLabs/prysm/v7/beacon-chain/sync/initial-sync/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/verification"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
	pubsub "github.com/libp2p/go-libp2p-pubsub"
	pubsubpb "github.com/libp2p/go-libp2p-pubsub/pb"
	"github.com/pkg/errors"
)

func izarGossipPubsub(t *testing.T, p *p2ptest.TestP2P, format string, epoch primitives.Epoch, msg ssz.Marshaler) *pubsub.Message {
	buf := new(bytes.Buffer)
	_, err := p.Encoding().EncodeGossip(buf, msg)
	require.NoError(t, err)
	topic := fmt.Sprintf(format, params.ForkDigest(epoch)) + p.Encoding().ProtocolSuffix()
	return &pubsub.Message{Message: &pubsubpb.Message{Data: buf.Bytes(), Topic: &topic}}
}

func izarSignedBid(slot primitives.Slot) *ethpb.SignedExecutionPayloadBidIzar {
	return &ethpb.SignedExecutionPayloadBidIzar{
		Message:   util.GenerateTestSignedExecutionPayloadBid(slot).Message,
		Signature: bytes.Repeat([]byte{0x07}, fieldparams.XMSSSignatureLength),
	}
}

// The clock is at the upgrade slot and the bid is for the slot after it, on top of the head.
func izarBidGossipService(t *testing.T) (*Service, *p2ptest.TestP2P, *ethpb.SignedExecutionPayloadBidIzar) {
	cfg := izarGossipConfig(t)
	forkSlot := primitives.Slot(cfg.IzarForkEpoch) * cfg.SlotsPerEpoch
	p := p2ptest.NewTestP2P(t)

	st := izarProposerState(t, forkSlot, make([]byte, fieldparams.XMSSPubkeyLength))
	require.NoError(t, st.SetBuilders([]*ethpb.Builder{testBuilder(0), testBuilder(2 * cfg.GweiPerEth)}))
	signedBid := izarSignedBid(forkSlot + 1)
	parentRoot := bytesutil.ToBytes32(signedBid.Message.ParentBlockRoot)
	parentHash := bytesutil.ToBytes32(signedBid.Message.ParentBlockHash)
	dependentRoot := [32]byte{0x0d}

	chain := &mockChain.ChainService{
		Genesis:               izarGossipGenesis(t, forkSlot),
		ValidatorsRoot:        [32]byte{'A'},
		State:                 st,
		TargetRoot:            dependentRoot,
		Root:                  parentRoot[:],
		ForkchoiceRoots:       map[[32]byte]bool{parentRoot: true},
		ForkchoiceBlockHashes: map[[32]byte][32]byte{parentRoot: parentHash},
		ForkchoiceGasLimits:   map[[32]byte]uint64{parentRoot: 1},
	}
	require.NoError(t, transition.UpdateNextSlotCache(t.Context(), parentRoot[:], st))
	s := &Service{
		executionPayloadBidCounts:       newSlotAwareCache(10),
		highestExecutionPayloadBidCache: cache.NewHighestExecutionPayloadBidCache(),
		proposerPreferencesCache:        cache.NewProposerPreferencesCache(),
		newExecutionPayloadBidVerifier:  testNewExecutionPayloadBidVerifier(mockExecutionPayloadBidVerifier{}),
		cfg: &config{
			p2p:         p,
			initialSync: &mockSync.Sync{},
			chain:       chain,
			beaconDB:    dbtest.SetupDB(t),
			clock:       startup.NewClock(chain.Genesis, chain.ValidatorsRoot),
		},
	}
	require.Equal(t, forkSlot, s.cfg.clock.CurrentSlot())
	require.Equal(t, true, s.proposerPreferencesCache.Add(cache.ProposerPreference{
		DependentRoot:  dependentRoot,
		FeeRecipient:   bytesutil.ToBytes20(signedBid.Message.FeeRecipient),
		TargetGasLimit: signedBid.Message.GasLimit,
	}, signedBid.Message.Slot))
	return s, p, signedBid
}

func TestValidateExecutionPayloadBidGossip_Izar(t *testing.T) {
	t.Run("accepts an Izar bid and counts it", func(t *testing.T) {
		s, p, signedBid := izarBidGossipService(t)
		msg := izarGossipPubsub(t, p, p2p.ExecutionPayloadBidTopicFormat, params.BeaconConfig().IzarForkEpoch, signedBid)

		res, err := s.validateExecutionPayloadBidGossip(t.Context(), "", msg)
		require.NoError(t, err)
		require.Equal(t, pubsub.ValidationAccept, res)
		got, ok := msg.ValidatorData.(*ethpb.SignedExecutionPayloadBidIzar)
		require.Equal(t, true, ok)
		require.DeepEqual(t, signedBid, got)

		wrapped, err := blocks.WrappedROSignedExecutionPayloadBidIzar(signedBid)
		require.NoError(t, err)
		require.Equal(t, uint64(1), s.executionPayloadBidCount(executionPayloadBidTupleKey(wrapped.Bid())))
	})

	t.Run("the verifier is given the Izar bid", func(t *testing.T) {
		s, p, signedBid := izarBidGossipService(t)
		var verified []byte
		s.newExecutionPayloadBidVerifier = func(b interfaces.ROSignedExecutionPayloadBid, _ []verification.Requirement) verification.ExecutionPayloadBidVerifier {
			verified = b.XMSSSignature()
			return &mockExecutionPayloadBidVerifier{}
		}
		msg := izarGossipPubsub(t, p, p2p.ExecutionPayloadBidTopicFormat, params.BeaconConfig().IzarForkEpoch, signedBid)

		res, err := s.validateExecutionPayloadBidGossip(t.Context(), "", msg)
		require.NoError(t, err)
		require.Equal(t, pubsub.ValidationAccept, res)
		require.DeepEqual(t, signedBid.Signature, verified)
	})

	t.Run("rejects an invalid signature", func(t *testing.T) {
		s, p, signedBid := izarBidGossipService(t)
		s.newExecutionPayloadBidVerifier = testNewExecutionPayloadBidVerifier(mockExecutionPayloadBidVerifier{errSignature: errors.New("bad signature")})
		msg := izarGossipPubsub(t, p, p2p.ExecutionPayloadBidTopicFormat, params.BeaconConfig().IzarForkEpoch, signedBid)

		res, err := s.validateExecutionPayloadBidGossip(t.Context(), "", msg)
		require.ErrorContains(t, "bad signature", err)
		require.Equal(t, pubsub.ValidationReject, res)
		require.Equal(t, nil, msg.ValidatorData)
	})

	t.Run("ignores a bid that is not higher than a cached Izar bid", func(t *testing.T) {
		s, p, signedBid := izarBidGossipService(t)
		require.NoError(t, s.executionPayloadBidSubscriber(t.Context(), signedBid))

		same := izarSignedBid(signedBid.Message.Slot)
		res, err := s.validateExecutionPayloadBidGossip(t.Context(), "", izarGossipPubsub(t, p, p2p.ExecutionPayloadBidTopicFormat, params.BeaconConfig().IzarForkEpoch, same))
		require.NoError(t, err)
		require.Equal(t, pubsub.ValidationIgnore, res)

		higher := izarSignedBid(signedBid.Message.Slot)
		higher.Message.Value++
		res, err = s.validateExecutionPayloadBidGossip(t.Context(), "", izarGossipPubsub(t, p, p2p.ExecutionPayloadBidTopicFormat, params.BeaconConfig().IzarForkEpoch, higher))
		require.NoError(t, err)
		require.Equal(t, pubsub.ValidationAccept, res)
	})

	t.Run("a BLS bid does not decode on the Izar digest", func(t *testing.T) {
		s, p, signedBid := izarBidGossipService(t)
		msg := izarGossipPubsub(t, p, p2p.ExecutionPayloadBidTopicFormat, params.BeaconConfig().IzarForkEpoch, util.GenerateTestSignedExecutionPayloadBid(signedBid.Message.Slot))

		res, err := s.validateExecutionPayloadBidGossip(t.Context(), "", msg)
		require.NotNil(t, err)
		require.Equal(t, pubsub.ValidationReject, res)
	})
}

func TestExecutionPayloadBidSubscriber_Izar(t *testing.T) {
	notifier := &mockChain.MockOperationNotifier{}
	events := make(chan *feed.Event, 2)
	sub := notifier.OperationFeed().Subscribe(events)
	defer sub.Unsubscribe()
	s := &Service{
		cfg:                             &config{operationNotifier: notifier},
		highestExecutionPayloadBidCache: cache.NewHighestExecutionPayloadBidCache(),
	}

	signedBid := izarSignedBid(9)
	require.NoError(t, s.executionPayloadBidSubscriber(t.Context(), signedBid))
	m := signedBid.Message
	got, ok := s.highestExecutionPayloadBidCache.Get(m.Slot, bytesutil.ToBytes32(m.ParentBlockHash), bytesutil.ToBytes32(m.ParentBlockRoot))
	require.Equal(t, true, ok)
	require.DeepEqual(t, signedBid, got)
	require.Equal(t, 0, len(events))

	require.ErrorIs(t, s.executionPayloadBidSubscriber(t.Context(), &ethpb.SignedExecutionPayloadBidIzar{}), errNilMessage)
	require.ErrorIs(t, s.executionPayloadBidSubscriber(t.Context(), &ethpb.SignedProposerPreferencesIzar{}), errWrongMessage)

	blsBid := util.GenerateTestSignedExecutionPayloadBid(10)
	require.NoError(t, s.executionPayloadBidSubscriber(t.Context(), blsBid))
	require.Equal(t, 1, len(events))
}
