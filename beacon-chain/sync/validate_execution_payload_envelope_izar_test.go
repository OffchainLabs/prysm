package sync

import (
	"bytes"
	"context"
	"fmt"
	"testing"
	"time"

	mockChain "github.com/OffchainLabs/prysm/v7/beacon-chain/blockchain/testing"
	dbtest "github.com/OffchainLabs/prysm/v7/beacon-chain/db/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/p2p"
	p2ptest "github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/startup"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state/stateutil"
	mockSync "github.com/OffchainLabs/prysm/v7/beacon-chain/sync/initial-sync/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/verification"
	lruwrpr "github.com/OffchainLabs/prysm/v7/cache/lru"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
	pubsub "github.com/libp2p/go-libp2p-pubsub"
	pubsubpb "github.com/libp2p/go-libp2p-pubsub/pb"
	"github.com/pkg/errors"
)

type izarEnvelopeVerifier struct {
	mockExecutionPayloadEnvelopeVerifier
	pubkeys [][fieldparams.BLSPubkeyLength]byte
	states  []state.ReadOnlyBeaconState
}

func (v *izarEnvelopeVerifier) VerifySignature(_ context.Context, st state.ReadOnlyBeaconState) error {
	v.states = append(v.states, st)
	return nil
}

func (v *izarEnvelopeVerifier) VerifySignatureWithPubkey(pubkey [fieldparams.BLSPubkeyLength]byte, _ [32]byte) error {
	v.pubkeys = append(v.pubkeys, pubkey)
	return nil
}

func envelopeGossipService(t *testing.T, chain blockchainService, verifier verification.ExecutionPayloadEnvelopeVerifier) *Service {
	s := &Service{
		seenPayloadEnvelopeCache: lruwrpr.New(10),
		pendingPayloadEnvelopes:  make(map[[32]byte]map[uint64]interfaces.ROSignedExecutionPayloadEnvelope),
		cfg: &config{
			p2p:         p2ptest.NewTestP2P(t),
			initialSync: &mockSync.Sync{},
			chain:       chain,
			clock:       startup.NewClock(chain.GenesisTime(), chain.GenesisValidatorsRoot()),
		},
	}
	s.newExecutionPayloadEnvelopeVerifier = func(interfaces.ROSignedExecutionPayloadEnvelope, []verification.Requirement) verification.ExecutionPayloadEnvelopeVerifier {
		return verifier
	}
	return s
}

func izarEnvelopePubsub(t *testing.T, s *Service, slot primitives.Slot, builder primitives.BuilderIndex, root [32]byte) *pubsub.Message {
	env := &ethpb.SignedExecutionPayloadEnvelopeIzar{
		Message: &ethpb.ExecutionPayloadEnvelopeIzar{
			Payload: &enginev1.ExecutionPayloadGloas{
				ParentHash:    make([]byte, fieldparams.RootLength),
				FeeRecipient:  make([]byte, fieldparams.FeeRecipientLength),
				StateRoot:     make([]byte, fieldparams.RootLength),
				ReceiptsRoot:  make([]byte, fieldparams.RootLength),
				LogsBloom:     make([]byte, fieldparams.LogsBloomLength),
				PrevRandao:    make([]byte, fieldparams.RootLength),
				BaseFeePerGas: make([]byte, fieldparams.RootLength),
				BlockHash:     make([]byte, fieldparams.RootLength),
				Transactions:  &enginev1.ProgressiveTransactionList{},
				Withdrawals:   []*enginev1.Withdrawal{},
				SlotNumber:    slot,
			},
			ExecutionRequests:     &enginev1.ExecutionRequestsIzar{},
			BuilderIndex:          builder,
			BeaconBlockRoot:       root[:],
			ParentBeaconBlockRoot: make([]byte, fieldparams.RootLength),
		},
		Signature: bytes.Repeat([]byte{0xaa}, fieldparams.XMSSSignatureLength),
	}
	buf := new(bytes.Buffer)
	_, err := s.cfg.p2p.Encoding().EncodeGossip(buf, env)
	require.NoError(t, err)
	topic := fmt.Sprintf(p2p.ExecutionPayloadEnvelopeTopicFormat, s.currentForkDigest()) + s.cfg.p2p.Encoding().ProtocolSuffix()
	return &pubsub.Message{Message: &pubsubpb.Message{Data: buf.Bytes(), Topic: &topic}}
}

func TestValidateExecutionPayloadEnvelope_SelfBuildKey(t *testing.T) {
	const proposer = primitives.ValidatorIndex(3)

	t.Run("an Izar envelope takes the proposer key from the upgraded head", func(t *testing.T) {
		cfg := izarGossipConfig(t)
		slot := primitives.Slot(cfg.IzarForkEpoch) * cfg.SlotsPerEpoch
		key := bytes.Repeat([]byte{0x07}, fieldparams.XMSSPubkeyLength)
		before := izarProposerState(t, slot-1, bytes.Repeat([]byte{0x08}, fieldparams.XMSSPubkeyLength))
		upgraded, err := util.NewBeaconStateIzar(util.WithActiveValidatorsIzar(8, 32_000_000_000), func(s *ethpb.BeaconStateIzar) error {
			s.Slot = slot
			s.Validators[proposer].PublicKey = key
			return nil
		})
		require.NoError(t, err)

		db := dbtest.SetupDB(t)
		blk := util.HydrateSignedBeaconBlockIzar(&ethpb.SignedBeaconBlockIzar{Block: &ethpb.BeaconBlockIzar{Slot: slot, ProposerIndex: proposer}})
		blk.Block.Body.SignedExecutionPayloadBid.Message.Slot = slot
		blk.Block.Body.SignedExecutionPayloadBid.Message.BuilderIndex = cfg.BuilderIndexSelfBuild
		signed, err := blocks.NewSignedBeaconBlock(blk)
		require.NoError(t, err)
		root, err := blk.Block.HashTreeRoot()
		require.NoError(t, err)
		require.NoError(t, db.SaveBlock(t.Context(), signed))

		headRoot := [32]byte{0x0c}
		chain := &izarHeadChain{
			ChainService: &mockChain.ChainService{
				Genesis:             izarGossipGenesis(t, slot),
				ValidatorsRoot:      [32]byte{'A'},
				FinalizedCheckPoint: &ethpb.Checkpoint{},
				DB:                  db,
				State:               before,
				Root:                headRoot[:],
			},
			target: upgraded,
		}
		verifier := &izarEnvelopeVerifier{}
		s := envelopeGossipService(t, chain, verifier)
		s.cfg.beaconDB = db
		msg := izarEnvelopePubsub(t, s, slot, cfg.BuilderIndexSelfBuild, root)

		res, err := s.validateExecutionPayloadEnvelope(t.Context(), "", msg)
		require.NoError(t, err)
		require.Equal(t, pubsub.ValidationAccept, res)
		require.DeepEqual(t, [][fieldparams.BLSPubkeyLength]byte{stateutil.PadXMSSPubkey(key)}, verifier.pubkeys)
		require.DeepEqual(t, []*ethpb.Checkpoint{{Epoch: cfg.IzarForkEpoch, Root: headRoot[:]}}, chain.checkpoints)
		_, ok := msg.ValidatorData.(*ethpb.SignedExecutionPayloadEnvelopeIzar)
		require.Equal(t, true, ok)
	})

	t.Run("an envelope before Izar takes the proposer key from the head", func(t *testing.T) {
		gloasFromGenesis(t)
		db := dbtest.SetupDB(t)
		bid := util.GenerateTestSignedExecutionPayloadBid(1)
		bid.Message.BuilderIndex = params.BeaconConfig().BuilderIndexSelfBuild
		blk := util.NewBeaconBlockGloas()
		blk.Block.Slot = 1
		blk.Block.ProposerIndex = proposer
		blk.Block.Body.SignedExecutionPayloadBid = bid
		signed, err := blocks.NewSignedBeaconBlock(blk)
		require.NoError(t, err)
		root, err := blk.Block.HashTreeRoot()
		require.NoError(t, err)
		require.NoError(t, db.SaveBlock(t.Context(), signed))

		st, err := util.NewBeaconStateFulu()
		require.NoError(t, err)
		chain := &mockChain.ChainService{
			Genesis:             time.Unix(time.Now().Unix()-int64(params.BeaconConfig().SecondsPerSlot), 0),
			FinalizedCheckPoint: &ethpb.Checkpoint{},
			DB:                  db,
			State:               st,
			PublicKey:           [fieldparams.BLSPubkeyLength]byte{0x09},
		}
		verifier := &izarEnvelopeVerifier{}
		s := envelopeGossipService(t, chain, verifier)
		s.cfg.beaconDB = db
		env := testSignedExecutionPayloadEnvelope(t, 1, params.BeaconConfig().BuilderIndexSelfBuild, root, [32]byte(bid.Message.BlockHash))

		res, err := s.validateExecutionPayloadEnvelope(t.Context(), "", envelopeToPubsub(t, s, s.cfg.p2p, env))
		require.NoError(t, err)
		require.Equal(t, pubsub.ValidationAccept, res)
		require.DeepEqual(t, [][fieldparams.BLSPubkeyLength]byte{chain.PublicKey}, verifier.pubkeys)
	})
}

func TestQueuePendingPayloadEnvelope_IzarHeadBeforeTheUpgrade(t *testing.T) {
	cfg := izarGossipConfig(t)
	slot := primitives.Slot(cfg.IzarForkEpoch) * cfg.SlotsPerEpoch
	key := bytes.Repeat([]byte{0x07}, fieldparams.XMSSPubkeyLength)
	before, upgraded := izarProposerState(t, slot-1, key), izarProposerState(t, slot, key)
	chain := &izarHeadChain{
		ChainService: &mockChain.ChainService{
			Genesis:             izarGossipGenesis(t, slot),
			ValidatorsRoot:      [32]byte{'A'},
			FinalizedCheckPoint: &ethpb.Checkpoint{},
			State:               before,
		},
		target: upgraded,
	}
	verifier := &izarEnvelopeVerifier{mockExecutionPayloadEnvelopeVerifier: mockExecutionPayloadEnvelopeVerifier{errBlockRootSeen: errors.New("not seen")}}
	s := envelopeGossipService(t, chain, verifier)
	root := [32]byte{0x01}

	res, err := s.validateExecutionPayloadEnvelope(t.Context(), "", izarEnvelopePubsub(t, s, slot, 42, root))
	require.NoError(t, err)
	require.Equal(t, pubsub.ValidationIgnore, res)
	require.DeepEqual(t, []state.ReadOnlyBeaconState{upgraded}, verifier.states)
	require.Equal(t, 1, len(chain.checkpoints))
	_, queued := s.pendingPayloadEnvelopes[root][42]
	require.Equal(t, true, queued)
}
