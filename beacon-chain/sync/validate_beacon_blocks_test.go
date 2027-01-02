package sync

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	mock "github.com/OffchainLabs/prysm/v7/beacon-chain/blockchain/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/feed"
	opfeed "github.com/OffchainLabs/prysm/v7/beacon-chain/core/feed/operation"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/signing"
	coreTime "github.com/OffchainLabs/prysm/v7/beacon-chain/core/time"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/transition"
	dbtest "github.com/OffchainLabs/prysm/v7/beacon-chain/db/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/execution/blockhash"
	doublylinkedtree "github.com/OffchainLabs/prysm/v7/beacon-chain/forkchoice/doubly-linked-tree"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/operations/attestations"
	slashingsmock "github.com/OffchainLabs/prysm/v7/beacon-chain/operations/slashings/mock"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/p2p"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/peers"
	p2ptest "github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/testing"
	p2ptypes "github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/types"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/startup"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state/stategen"
	mockSync "github.com/OffchainLabs/prysm/v7/beacon-chain/sync/initial-sync/testing"
	lruwrpr "github.com/OffchainLabs/prysm/v7/cache/lru"
	"github.com/OffchainLabs/prysm/v7/config/features"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/crypto/bls"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/assert"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"github.com/ethereum/go-ethereum/p2p/enr"
	pubsub "github.com/libp2p/go-libp2p-pubsub"
	pubsubpb "github.com/libp2p/go-libp2p-pubsub/pb"
	"github.com/libp2p/go-libp2p/core/network"
	"github.com/libp2p/go-libp2p/core/protocol"
	gcache "github.com/patrickmn/go-cache"
	logTest "github.com/sirupsen/logrus/hooks/test"
)

// General note for writing validation tests: Use a random value for any field
// on the beacon block to avoid hitting shared global cache conditions across
// tests in this package.

func TestValidateBeaconBlockPubSub_InvalidSignature(t *testing.T) {
	db := dbtest.SetupDB(t)
	p := p2ptest.NewTestP2P(t)
	ctx := t.Context()
	beaconState, privKeys := util.DeterministicGenesisState(t, 100)
	parentBlock := util.NewBeaconBlock()
	util.SaveBlock(t, ctx, db, parentBlock)
	bRoot, err := parentBlock.Block.HashTreeRoot()
	require.NoError(t, err)
	require.NoError(t, db.SaveState(ctx, beaconState, bRoot))
	require.NoError(t, db.SaveStateSummary(ctx, &ethpb.StateSummary{Root: bRoot[:]}))
	copied := beaconState.Copy()
	require.NoError(t, copied.SetSlot(1))
	proposerIdx, err := helpers.BeaconProposerIndex(ctx, copied)
	require.NoError(t, err)
	msg := util.NewBeaconBlock()
	msg.Block.ParentRoot = bRoot[:]
	msg.Block.Slot = 1
	msg.Block.ProposerIndex = proposerIdx
	badPrivKeyIdx := proposerIdx + 1 // We generate a valid signature from a wrong private key which fails to verify
	msg.Signature, err = signing.ComputeDomainAndSign(beaconState, 0, msg.Block, params.BeaconConfig().DomainBeaconProposer, privKeys[badPrivKeyIdx])
	require.NoError(t, err)

	stateGen := stategen.New(db, doublylinkedtree.New())
	chainService := &mock.ChainService{Genesis: time.Unix(time.Now().Unix()-int64(params.BeaconConfig().SecondsPerSlot), 0),
		FinalizedCheckPoint: &ethpb.Checkpoint{
			Epoch: 0,
			Root:  make([]byte, 32),
		},
		DB:    db,
		State: beaconState,
		Root:  bRoot[:],
	}
	r := &Service{
		cfg: &config{
			beaconDB:          db,
			p2p:               p,
			initialSync:       &mockSync.Sync{IsSyncing: false},
			chain:             chainService,
			clock:             startup.NewClock(chainService.Genesis, chainService.ValidatorsRoot),
			blockNotifier:     chainService.BlockNotifier(),
			operationNotifier: chainService.OperationNotifier(),
			stateGen:          stateGen,
		},
		seenBlockCache: lruwrpr.New(10),
		badBlockCache:  lruwrpr.New(10),
	}
	opChannel := make(chan *feed.Event, 1)
	opSub := r.cfg.operationNotifier.OperationFeed().Subscribe(opChannel)
	defer opSub.Unsubscribe()

	buf := new(bytes.Buffer)
	_, err = p.Encoding().EncodeGossip(buf, msg)
	require.NoError(t, err)
	topic := p2p.GossipTypeMapping[reflect.TypeFor[*ethpb.SignedBeaconBlock]()]
	digest := r.currentForkDigest()
	topic = r.addDigestToTopic(topic, digest)
	m := &pubsub.Message{
		Message: &pubsubpb.Message{
			Data:  buf.Bytes(),
			Topic: &topic,
		},
	}
	res, err := r.validateBeaconBlockPubSub(ctx, "", m)
	require.ErrorContains(t, "invalid signature", err)
	result := res == pubsub.ValidationReject
	assert.Equal(t, true, result)

	select {
	case event := <-opChannel:
		assert.NotEqual(t, opfeed.BlockGossipReceived, event.Type, "BlockGossipReceived event should not be sent")
	default:
		// this case is needed, otherwise the test will never finish
	}
}

func TestValidateBeaconBlockPubSub_InvalidSignature_DownscoresPeer(t *testing.T) {
	db := dbtest.SetupDB(t)
	p := p2ptest.NewTestP2P(t)
	attacker := p2ptest.NewTestP2P(t)
	ctx := t.Context()
	beaconState, privKeys := util.DeterministicGenesisState(t, 100)
	parentBlock := util.NewBeaconBlock()
	util.SaveBlock(t, ctx, db, parentBlock)
	bRoot, err := parentBlock.Block.HashTreeRoot()
	require.NoError(t, err)
	require.NoError(t, db.SaveState(ctx, beaconState, bRoot))
	require.NoError(t, db.SaveStateSummary(ctx, &ethpb.StateSummary{Root: bRoot[:]}))
	copied := beaconState.Copy()
	require.NoError(t, copied.SetSlot(1))
	proposerIdx, err := helpers.BeaconProposerIndex(ctx, copied)
	require.NoError(t, err)
	msg := util.NewBeaconBlock()
	msg.Block.ParentRoot = bRoot[:]
	msg.Block.Slot = 1
	msg.Block.ProposerIndex = proposerIdx
	badPrivKeyIdx := proposerIdx + 1
	msg.Signature, err = signing.ComputeDomainAndSign(beaconState, 0, msg.Block, params.BeaconConfig().DomainBeaconProposer, privKeys[badPrivKeyIdx])
	require.NoError(t, err)

	stateGen := stategen.New(db, doublylinkedtree.New())
	chainService := &mock.ChainService{Genesis: time.Unix(time.Now().Unix()-int64(params.BeaconConfig().SecondsPerSlot), 0),
		FinalizedCheckPoint: &ethpb.Checkpoint{
			Epoch: 0,
			Root:  make([]byte, 32),
		},
		DB:    db,
		State: beaconState,
		Root:  bRoot[:],
	}
	r := &Service{
		cfg: &config{
			beaconDB:          db,
			p2p:               p,
			initialSync:       &mockSync.Sync{IsSyncing: false},
			chain:             chainService,
			clock:             startup.NewClock(chainService.Genesis, chainService.ValidatorsRoot),
			blockNotifier:     chainService.BlockNotifier(),
			operationNotifier: chainService.OperationNotifier(),
			stateGen:          stateGen,
		},
		seenBlockCache: lruwrpr.New(10),
		badBlockCache:  lruwrpr.New(10),
	}
	opChannel := make(chan *feed.Event, 1)
	opSub := r.cfg.operationNotifier.OperationFeed().Subscribe(opChannel)
	defer opSub.Unsubscribe()

	buf := new(bytes.Buffer)
	_, err = p.Encoding().EncodeGossip(buf, msg)
	require.NoError(t, err)
	topic := p2p.GossipTypeMapping[reflect.TypeFor[*ethpb.SignedBeaconBlock]()]
	digest := r.currentForkDigest()
	topic = r.addDigestToTopic(topic, digest)
	m := &pubsub.Message{
		Message: &pubsubpb.Message{
			Data:  buf.Bytes(),
			Topic: &topic,
		},
	}
	res, err := r.validateBeaconBlockPubSub(ctx, attacker.PeerID(), m)
	require.ErrorContains(t, "invalid signature", err)
	assert.Equal(t, pubsub.ValidationReject, res)

	count, err := p.Peers().Scorers().BadResponsesScorer().Count(attacker.PeerID())
	require.NoError(t, err)
	assert.Equal(t, 1, count, "peer should be downscored on invalid signature")

	select {
	case event := <-opChannel:
		assert.NotEqual(t, opfeed.BlockGossipReceived, event.Type, "BlockGossipReceived event should not be sent")
	default:
	}
}

func TestValidateBeaconBlockPubSub_OutOfRangeProposerIndex(t *testing.T) {
	db := dbtest.SetupDB(t)
	p := p2ptest.NewTestP2P(t)
	ctx := t.Context()
	beaconState, _ := util.DeterministicGenesisState(t, 100)
	parentBlock := util.NewBeaconBlock()
	util.SaveBlock(t, ctx, db, parentBlock)
	bRoot, err := parentBlock.Block.HashTreeRoot()
	require.NoError(t, err)
	require.NoError(t, db.SaveState(ctx, beaconState, bRoot))
	require.NoError(t, db.SaveStateSummary(ctx, &ethpb.StateSummary{Root: bRoot[:]}))

	msg := util.NewBeaconBlock()
	msg.Block.ParentRoot = bRoot[:]
	msg.Block.Slot = 1
	msg.Block.ProposerIndex = 1 << 40 // out of range for the 100-validator registry
	blockRoot, err := msg.Block.HashTreeRoot()
	require.NoError(t, err)

	chainService := &mock.ChainService{Genesis: time.Unix(time.Now().Unix()-int64(params.BeaconConfig().SecondsPerSlot), 0),
		FinalizedCheckPoint: &ethpb.Checkpoint{Epoch: 0, Root: make([]byte, 32)},
		DB:                  db,
		State:               beaconState,
		Root:                bRoot[:],
	}
	r := &Service{
		cfg: &config{
			beaconDB:          db,
			p2p:               p,
			initialSync:       &mockSync.Sync{IsSyncing: false},
			chain:             chainService,
			clock:             startup.NewClock(chainService.Genesis, chainService.ValidatorsRoot),
			blockNotifier:     chainService.BlockNotifier(),
			operationNotifier: chainService.OperationNotifier(),
			stateGen:          stategen.New(db, doublylinkedtree.New()),
		},
		seenBlockCache: lruwrpr.New(10),
		badBlockCache:  lruwrpr.New(10),
	}

	buf := new(bytes.Buffer)
	_, err = p.Encoding().EncodeGossip(buf, msg)
	require.NoError(t, err)
	digest := r.currentForkDigest()
	topic := r.addDigestToTopic(p2p.GossipTypeMapping[reflect.TypeFor[*ethpb.SignedBeaconBlock]()], digest)
	m := &pubsub.Message{Message: &pubsubpb.Message{Data: buf.Bytes(), Topic: &topic}}

	res, err := r.validateBeaconBlockPubSub(ctx, "", m)
	require.ErrorContains(t, "invalid proposer index", err)
	assert.Equal(t, pubsub.ValidationReject, res)
	// rejected via gossip scoring, not the bad-block cache
	assert.Equal(t, false, r.hasBadBlock(blockRoot))
}

func TestValidateBeaconBlockPubSub_BlockAlreadyPresentInDB(t *testing.T) {
	db := dbtest.SetupDB(t)
	ctx := t.Context()

	p := p2ptest.NewTestP2P(t)
	msg := util.NewBeaconBlock()
	msg.Block.Slot = 100
	msg.Block.ParentRoot = util.Random32Bytes(t)
	util.SaveBlock(t, t.Context(), db, msg)

	chainService := &mock.ChainService{Genesis: time.Now()}
	r := &Service{
		cfg: &config{
			beaconDB:          db,
			p2p:               p,
			initialSync:       &mockSync.Sync{IsSyncing: false},
			chain:             chainService,
			clock:             startup.NewClock(chainService.Genesis, chainService.ValidatorsRoot),
			blockNotifier:     chainService.BlockNotifier(),
			operationNotifier: chainService.OperationNotifier(),
		},
		seenBlockCache: lruwrpr.New(10),
		badBlockCache:  lruwrpr.New(10),
	}
	opChannel := make(chan *feed.Event, 1)
	opSub := r.cfg.operationNotifier.OperationFeed().Subscribe(opChannel)
	defer opSub.Unsubscribe()

	buf := new(bytes.Buffer)
	_, err := p.Encoding().EncodeGossip(buf, msg)
	require.NoError(t, err)

	topic := p2p.GossipTypeMapping[reflect.TypeFor[*ethpb.SignedBeaconBlock]()]
	digest := r.currentForkDigest()
	topic = r.addDigestToTopic(topic, digest)
	m := &pubsub.Message{
		Message: &pubsubpb.Message{
			Data:  buf.Bytes(),
			Topic: &topic,
		},
	}
	res, err := r.validateBeaconBlockPubSub(ctx, "", m)
	assert.NoError(t, err)
	assert.Equal(t, res, pubsub.ValidationIgnore, "block present in DB should be ignored")

	select {
	case event := <-opChannel:
		assert.NotEqual(t, opfeed.BlockGossipReceived, event.Type, "BlockGossipReceived event should not be sent")
	default:
		// this case is needed, otherwise the test will never finish
	}
}

func TestValidateBeaconBlockPubSub_CanRecoverStateSummary(t *testing.T) {
	db := dbtest.SetupDB(t)
	p := p2ptest.NewTestP2P(t)
	ctx := t.Context()
	beaconState, privKeys := util.DeterministicGenesisState(t, 100)
	parentBlock := util.NewBeaconBlock()
	util.SaveBlock(t, ctx, db, parentBlock)
	bRoot, err := parentBlock.Block.HashTreeRoot()
	require.NoError(t, err)
	require.NoError(t, db.SaveState(ctx, beaconState, bRoot))
	copied := beaconState.Copy()
	require.NoError(t, copied.SetSlot(1))
	proposerIdx, err := helpers.BeaconProposerIndex(ctx, copied)
	require.NoError(t, err)
	msg := util.NewBeaconBlock()
	msg.Block.ParentRoot = bRoot[:]
	msg.Block.Slot = 1
	msg.Block.ProposerIndex = proposerIdx
	msg.Signature, err = signing.ComputeDomainAndSign(beaconState, 0, msg.Block, params.BeaconConfig().DomainBeaconProposer, privKeys[proposerIdx])
	require.NoError(t, err)

	stateGen := stategen.New(db, doublylinkedtree.New())
	chainService := &mock.ChainService{Genesis: time.Unix(time.Now().Unix()-int64(params.BeaconConfig().SecondsPerSlot), 0),
		State: beaconState,
		FinalizedCheckPoint: &ethpb.Checkpoint{
			Epoch: 0,
			Root:  make([]byte, 32),
		},
		DB: db,
	}
	r := &Service{
		cfg: &config{
			beaconDB:          db,
			p2p:               p,
			initialSync:       &mockSync.Sync{IsSyncing: false},
			chain:             chainService,
			clock:             startup.NewClock(chainService.Genesis, chainService.ValidatorsRoot),
			blockNotifier:     chainService.BlockNotifier(),
			operationNotifier: chainService.OperationNotifier(),
			stateGen:          stateGen,
		},
		seenBlockCache:      lruwrpr.New(10),
		badBlockCache:       lruwrpr.New(10),
		slotToPendingBlocks: gcache.New(time.Second, 2*time.Second),
		seenPendingBlocks:   make(map[[32]byte]parentLink),
	}
	opChannel := make(chan *feed.Event, 1)
	opSub := r.cfg.operationNotifier.OperationFeed().Subscribe(opChannel)
	defer opSub.Unsubscribe()

	buf := new(bytes.Buffer)
	_, err = p.Encoding().EncodeGossip(buf, msg)
	require.NoError(t, err)
	topic := p2p.GossipTypeMapping[reflect.TypeFor[*ethpb.SignedBeaconBlock]()]
	digest := r.currentForkDigest()
	topic = r.addDigestToTopic(topic, digest)
	m := &pubsub.Message{
		Message: &pubsubpb.Message{
			Data:  buf.Bytes(),
			Topic: &topic,
		},
	}
	res, err := r.validateBeaconBlockPubSub(ctx, "", m)
	assert.NoError(t, err)
	result := res == pubsub.ValidationAccept
	assert.Equal(t, true, result)
	assert.NotNil(t, m.ValidatorData, "Decoded message was not set on the message validator data")

	blockGossipFound := false
	select {
	case event := <-opChannel:
		if event.Type == opfeed.BlockGossipReceived {
			blockGossipFound = true
		}
	default:
		// this case is needed, otherwise the test will never finish
	}
	assert.Equal(t, true, blockGossipFound, "BlockGossipReceived event should be sent")
}

func TestValidateBeaconBlockPubSub_IsInCache(t *testing.T) {
	db := dbtest.SetupDB(t)
	p := p2ptest.NewTestP2P(t)
	ctx := t.Context()
	beaconState, privKeys := util.DeterministicGenesisState(t, 100)
	parentBlock := util.NewBeaconBlock()
	bRoot, err := parentBlock.Block.HashTreeRoot()
	require.NoError(t, err)
	require.NoError(t, db.SaveState(ctx, beaconState, bRoot))
	require.NoError(t, db.SaveStateSummary(ctx, &ethpb.StateSummary{Root: bRoot[:]}))
	copied := beaconState.Copy()
	require.NoError(t, copied.SetSlot(1))
	proposerIdx, err := helpers.BeaconProposerIndex(t.Context(), copied)
	require.NoError(t, err)
	msg := util.NewBeaconBlock()
	msg.Block.ParentRoot = bRoot[:]
	msg.Block.Slot = 1
	msg.Block.ProposerIndex = proposerIdx
	msg.Signature, err = signing.ComputeDomainAndSign(beaconState, 0, msg.Block, params.BeaconConfig().DomainBeaconProposer, privKeys[proposerIdx])
	require.NoError(t, err)

	stateGen := stategen.New(db, doublylinkedtree.New())
	chainService := &mock.ChainService{Genesis: time.Unix(time.Now().Unix()-int64(params.BeaconConfig().SecondsPerSlot), 0),
		State: beaconState,
		FinalizedCheckPoint: &ethpb.Checkpoint{
			Epoch: 0,
			Root:  make([]byte, 32),
		},
		InitSyncBlockRoots: map[[32]byte]bool{bRoot: true},
		DB:                 db,
	}
	r := &Service{
		cfg: &config{
			beaconDB:          db,
			p2p:               p,
			initialSync:       &mockSync.Sync{IsSyncing: false},
			chain:             chainService,
			clock:             startup.NewClock(chainService.Genesis, chainService.ValidatorsRoot),
			blockNotifier:     chainService.BlockNotifier(),
			operationNotifier: chainService.OperationNotifier(),
			stateGen:          stateGen,
		},
		seenBlockCache:      lruwrpr.New(10),
		badBlockCache:       lruwrpr.New(10),
		slotToPendingBlocks: gcache.New(time.Second, 2*time.Second),
		seenPendingBlocks:   make(map[[32]byte]parentLink),
	}
	opChannel := make(chan *feed.Event, 1)
	opSub := r.cfg.operationNotifier.OperationFeed().Subscribe(opChannel)
	defer opSub.Unsubscribe()

	buf := new(bytes.Buffer)
	_, err = p.Encoding().EncodeGossip(buf, msg)
	require.NoError(t, err)
	topic := p2p.GossipTypeMapping[reflect.TypeFor[*ethpb.SignedBeaconBlock]()]
	digest := r.currentForkDigest()
	topic = r.addDigestToTopic(topic, digest)
	m := &pubsub.Message{
		Message: &pubsubpb.Message{
			Data:  buf.Bytes(),
			Topic: &topic,
		},
	}
	res, err := r.validateBeaconBlockPubSub(ctx, "", m)
	assert.NoError(t, err)
	result := res == pubsub.ValidationAccept
	assert.Equal(t, true, result)
	assert.NotNil(t, m.ValidatorData, "Decoded message was not set on the message validator data")

	blockGossipFound := false
	select {
	case event := <-opChannel:
		if event.Type == opfeed.BlockGossipReceived {
			blockGossipFound = true
		}
	default:
		// this case is needed, otherwise the test will never finish
	}
	assert.Equal(t, true, blockGossipFound, "BlockGossipReceived event should be sent")
}

func TestValidateBeaconBlockPubSub_ValidProposerSignature(t *testing.T) {
	db := dbtest.SetupDB(t)
	p := p2ptest.NewTestP2P(t)
	ctx := t.Context()
	beaconState, privKeys := util.DeterministicGenesisState(t, 100)
	parentBlock := util.NewBeaconBlock()
	util.SaveBlock(t, ctx, db, parentBlock)
	bRoot, err := parentBlock.Block.HashTreeRoot()
	require.NoError(t, err)
	require.NoError(t, db.SaveState(ctx, beaconState, bRoot))
	require.NoError(t, db.SaveStateSummary(ctx, &ethpb.StateSummary{Root: bRoot[:]}))
	copied := beaconState.Copy()
	require.NoError(t, copied.SetSlot(1))
	proposerIdx, err := helpers.BeaconProposerIndex(ctx, copied)
	require.NoError(t, err)
	msg := util.NewBeaconBlock()
	msg.Block.ParentRoot = bRoot[:]
	msg.Block.Slot = 1
	msg.Block.ProposerIndex = proposerIdx
	msg.Signature, err = signing.ComputeDomainAndSign(beaconState, 0, msg.Block, params.BeaconConfig().DomainBeaconProposer, privKeys[proposerIdx])
	require.NoError(t, err)

	signedMsg, err := blocks.NewSignedBeaconBlock(msg)
	require.NoError(t, err)

	stateGen := stategen.New(db, doublylinkedtree.New())
	chainService := &mock.ChainService{Genesis: time.Unix(time.Now().Unix()-int64(params.BeaconConfig().SecondsPerSlot), 0),
		State: beaconState,
		Block: signedMsg,
		FinalizedCheckPoint: &ethpb.Checkpoint{
			Epoch: 0,
			Root:  make([]byte, 32),
		},
		DB: db,
	}
	r := &Service{
		cfg: &config{
			beaconDB:          db,
			p2p:               p,
			initialSync:       &mockSync.Sync{IsSyncing: false},
			chain:             chainService,
			clock:             startup.NewClock(chainService.Genesis, chainService.ValidatorsRoot),
			blockNotifier:     chainService.BlockNotifier(),
			operationNotifier: chainService.OperationNotifier(),
			stateGen:          stateGen,
			slashingPool:      &slashingsmock.PoolMock{},
		},
		seenBlockCache:      lruwrpr.New(10),
		badBlockCache:       lruwrpr.New(10),
		slotToPendingBlocks: gcache.New(time.Second, 2*time.Second),
		seenPendingBlocks:   make(map[[32]byte]parentLink),
	}
	opChannel := make(chan *feed.Event, 1)
	opSub := r.cfg.operationNotifier.OperationFeed().Subscribe(opChannel)
	defer opSub.Unsubscribe()

	buf := new(bytes.Buffer)
	_, err = p.Encoding().EncodeGossip(buf, msg)
	require.NoError(t, err)
	topic := p2p.GossipTypeMapping[reflect.TypeFor[*ethpb.SignedBeaconBlock]()]
	digest := r.currentForkDigest()
	topic = r.addDigestToTopic(topic, digest)
	m := &pubsub.Message{
		Message: &pubsubpb.Message{
			Data:  buf.Bytes(),
			Topic: &topic,
		},
	}
	res, err := r.validateBeaconBlockPubSub(ctx, "", m)
	assert.NoError(t, err)
	result := res == pubsub.ValidationAccept
	assert.Equal(t, true, result)
	assert.NotNil(t, m.ValidatorData, "Decoded message was not set on the message validator data")

	blockGossipFound := false
	select {
	case event := <-opChannel:
		if event.Type == opfeed.BlockGossipReceived {
			blockGossipFound = true
		}
	default:
		// this case is needed, otherwise the test will never finish
	}
	assert.Equal(t, true, blockGossipFound, "BlockGossipReceived event should be sent")

	// The validator marks the proposer and slot as seen, not only the subscriber.
	assert.Equal(t, true, r.hasSeenBlockIndexSlot(msg.Block.Slot, msg.Block.ProposerIndex), "proposer and slot should be seen after ACCEPT")

	// A conflicting block of the same proposer and slot is ignored.
	variant := util.NewBeaconBlock()
	variant.Block.ParentRoot = bRoot[:]
	variant.Block.Slot = 1
	variant.Block.ProposerIndex = proposerIdx
	variant.Block.Body.Graffiti = bytes.Repeat([]byte{1}, 32)
	variant.Signature, err = signing.ComputeDomainAndSign(beaconState, 0, variant.Block, params.BeaconConfig().DomainBeaconProposer, privKeys[proposerIdx])
	require.NoError(t, err)
	buf = new(bytes.Buffer)
	_, err = p.Encoding().EncodeGossip(buf, variant)
	require.NoError(t, err)
	m2 := &pubsub.Message{
		Message: &pubsubpb.Message{
			Data:  buf.Bytes(),
			Topic: &topic,
		},
	}
	res, err = r.validateBeaconBlockPubSub(ctx, "", m2)
	assert.NoError(t, err)
	assert.Equal(t, pubsub.ValidationIgnore, res, "conflicting block should be ignored")
}

func TestValidateBeaconBlockPubSub_RejectAttesterSlashings(t *testing.T) {
	att := func() *ethpb.IndexedAttestationElectra {
		return util.HydrateIndexedAttestationElectra(&ethpb.IndexedAttestationElectra{AttestingIndices: []uint64{5}})
	}
	slashing := &ethpb.AttesterSlashingElectra{Attestation_1: att(), Attestation_2: att()}

	disabledEpoch := params.BeaconConfig().AttesterSlashingsDisabledEpoch
	require.Equal(t, true, disabledEpoch < params.BeaconConfig().GloasForkEpoch)
	start, err := slots.EpochStart(disabledEpoch)
	require.NoError(t, err)

	tests := []struct {
		name     string
		slot     primitives.Slot
		gloas    bool
		disabled bool
		reject   bool
	}{
		{name: "gloas", gloas: true, slot: 1, reject: true},
		{name: "gloas with the feature disabled", gloas: true, slot: 1, disabled: true},
		{name: "pre-gloas", slot: 1},
		{name: "pre-gloas before the disabled epoch", slot: start - 1},
		{name: "pre-gloas at the disabled epoch", slot: start, reject: true},
		{name: "pre-gloas at the disabled epoch with the feature disabled", slot: start, disabled: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetCfg := features.InitWithReset(&features.Flags{RejectAttesterSlashings: !tt.disabled})
			defer resetCfg()
			params.SetupTestConfigCleanup(t)
			cfg := params.BeaconConfig().Copy()
			cfg.FuluForkEpoch = 0
			if tt.gloas {
				cfg.GloasForkEpoch = 0
				cfg.AttesterSlashingsDisabledEpoch = 0
			}
			params.OverrideBeaconConfig(cfg)

			db := dbtest.SetupDB(t)
			p := p2ptest.NewTestP2P(t)
			chainService := &mock.ChainService{
				Genesis: time.Unix(time.Now().Unix()-int64(tt.slot)*int64(params.BeaconConfig().SecondsPerSlot), 0),
				FinalizedCheckPoint: &ethpb.Checkpoint{
					Epoch: 0,
					Root:  make([]byte, 32),
				},
				DB: db,
			}
			r := &Service{
				cfg: &config{
					beaconDB:          db,
					p2p:               p,
					initialSync:       &mockSync.Sync{IsSyncing: false},
					chain:             chainService,
					clock:             startup.NewClock(chainService.Genesis, chainService.ValidatorsRoot),
					blockNotifier:     chainService.BlockNotifier(),
					operationNotifier: chainService.OperationNotifier(),
				},
				chainStarted:        &atomic.Bool{},
				seenBlockCache:      lruwrpr.New(10),
				badBlockCache:       lruwrpr.New(10),
				slotToPendingBlocks: gcache.New(time.Second, 2*time.Second),
				seenPendingBlocks:   make(map[[32]byte]parentLink),
			}

			var msg any
			if tt.gloas {
				b := util.NewBeaconBlockGloas()
				b.Block.Slot = tt.slot
				b.Block.Body.AttesterSlashings = []*ethpb.AttesterSlashingGloas{ethpb.AttesterSlashingElectraToGloas(slashing)}
				msg = b
			} else {
				b := util.NewBeaconBlockFulu()
				b.Block.Slot = tt.slot
				b.Block.Body.AttesterSlashings = []*ethpb.AttesterSlashingElectra{slashing}
				msg = b
			}
			wsb, err := blocks.NewSignedBeaconBlock(msg)
			require.NoError(t, err)
			require.Equal(t, 1, len(wsb.Block().Body().AttesterSlashings()))
			root, err := wsb.Block().HashTreeRoot()
			require.NoError(t, err)
			r.setBadBlock(t.Context(), wsb.Block().ParentRoot())
			buf := new(bytes.Buffer)
			_, err = p.Encoding().EncodeGossip(buf, wsb)
			require.NoError(t, err)
			topic := p2p.GossipTypeMapping[reflect.TypeFor[*ethpb.SignedBeaconBlock]()]
			topic = r.addDigestToTopic(topic, r.currentForkDigest())
			m := &pubsub.Message{
				Message: &pubsubpb.Message{
					Data:  buf.Bytes(),
					Topic: &topic,
				},
			}

			res, err := r.validateBeaconBlockPubSub(t.Context(), "", m)
			require.Equal(t, pubsub.ValidationReject, res)
			require.Equal(t, true, r.hasBadBlock(root))
			require.Equal(t, tt.reject, errors.Is(err, errRejectAttesterSlashings))
			if !tt.reject {
				require.ErrorContains(t, "has an invalid parent", err)
			}
		})
	}
}

func TestValidateBeaconBlockPubSub_WithLookahead(t *testing.T) {
	db := dbtest.SetupDB(t)
	p := p2ptest.NewTestP2P(t)
	ctx := t.Context()
	beaconState, privKeys := util.DeterministicGenesisState(t, 100)
	parentBlock := util.NewBeaconBlock()
	util.SaveBlock(t, ctx, db, parentBlock)
	bRoot, err := parentBlock.Block.HashTreeRoot()
	require.NoError(t, err)
	require.NoError(t, db.SaveState(ctx, beaconState, bRoot))
	require.NoError(t, db.SaveStateSummary(ctx, &ethpb.StateSummary{Root: bRoot[:]}))
	copied := beaconState.Copy()
	// The next block is only 1 epoch ahead so as to not induce a new seed.
	blkSlot := params.BeaconConfig().SlotsPerEpoch.Mul(uint64(coreTime.NextEpoch(copied)))
	copied, err = transition.ProcessSlots(t.Context(), copied, blkSlot)
	require.NoError(t, err)
	proposerIdx, err := helpers.BeaconProposerIndex(ctx, copied)
	require.NoError(t, err)
	msg := util.NewBeaconBlock()
	msg.Block.ProposerIndex = proposerIdx
	msg.Block.Slot = blkSlot
	msg.Block.ParentRoot = bRoot[:]
	msg.Signature, err = signing.ComputeDomainAndSign(beaconState, 0, msg.Block, params.BeaconConfig().DomainBeaconProposer, privKeys[proposerIdx])
	require.NoError(t, err)

	stateGen := stategen.New(db, doublylinkedtree.New())
	offset := int64(blkSlot.Mul(params.BeaconConfig().SecondsPerSlot))
	chainService := &mock.ChainService{Genesis: time.Unix(time.Now().Unix()-offset, 0),
		DB:    db,
		State: beaconState,
		FinalizedCheckPoint: &ethpb.Checkpoint{
			Epoch: 0,
		}}
	r := &Service{
		cfg: &config{
			beaconDB:          db,
			p2p:               p,
			initialSync:       &mockSync.Sync{IsSyncing: false},
			chain:             chainService,
			clock:             startup.NewClock(chainService.Genesis, chainService.ValidatorsRoot),
			blockNotifier:     chainService.BlockNotifier(),
			operationNotifier: chainService.OperationNotifier(),
			stateGen:          stateGen,
		},
		seenBlockCache:      lruwrpr.New(10),
		badBlockCache:       lruwrpr.New(10),
		slotToPendingBlocks: gcache.New(time.Second, 2*time.Second),
		seenPendingBlocks:   make(map[[32]byte]parentLink),
		subHandler:          newSubTopicHandler(),
	}
	opChannel := make(chan *feed.Event, 1)
	opSub := r.cfg.operationNotifier.OperationFeed().Subscribe(opChannel)
	defer opSub.Unsubscribe()

	buf := new(bytes.Buffer)
	_, err = p.Encoding().EncodeGossip(buf, msg)
	require.NoError(t, err)
	topic := p2p.GossipTypeMapping[reflect.TypeFor[*ethpb.SignedBeaconBlock]()]
	digest := r.currentForkDigest()
	topic = r.addDigestToTopic(topic, digest)
	m := &pubsub.Message{
		Message: &pubsubpb.Message{
			Data:  buf.Bytes(),
			Topic: &topic,
		},
	}
	res, err := r.validateBeaconBlockPubSub(ctx, "", m)
	assert.NoError(t, err)
	result := res == pubsub.ValidationAccept
	assert.Equal(t, true, result)
	assert.NotNil(t, m.ValidatorData, "Decoded message was not set on the message validator data")

	blockGossipFound := false
	select {
	case event := <-opChannel:
		if event.Type == opfeed.BlockGossipReceived {
			blockGossipFound = true
		}
	default:
		// this case is needed, otherwise the test will never finish
	}
	assert.Equal(t, true, blockGossipFound, "BlockGossipReceived event should be sent")
}

func TestValidateBeaconBlockPubSub_AdvanceEpochsForState(t *testing.T) {
	db := dbtest.SetupDB(t)
	p := p2ptest.NewTestP2P(t)
	ctx := t.Context()
	beaconState, privKeys := util.DeterministicGenesisState(t, 100)
	parentBlock := util.NewBeaconBlock()
	util.SaveBlock(t, ctx, db, parentBlock)
	bRoot, err := parentBlock.Block.HashTreeRoot()
	require.NoError(t, err)
	require.NoError(t, db.SaveState(ctx, beaconState, bRoot))
	require.NoError(t, db.SaveStateSummary(ctx, &ethpb.StateSummary{Root: bRoot[:]}))
	copied := beaconState.Copy()
	// The next block is at least 2 epochs ahead to induce shuffling and a new seed.
	blkSlot := params.BeaconConfig().SlotsPerEpoch * 2
	copied, err = transition.ProcessSlots(t.Context(), copied, blkSlot)
	require.NoError(t, err)
	proposerIdx, err := helpers.BeaconProposerIndex(ctx, copied)
	require.NoError(t, err)
	msg := util.NewBeaconBlock()
	msg.Block.ProposerIndex = proposerIdx
	msg.Block.Slot = blkSlot
	msg.Block.ParentRoot = bRoot[:]
	msg.Signature, err = signing.ComputeDomainAndSign(beaconState, 0, msg.Block, params.BeaconConfig().DomainBeaconProposer, privKeys[proposerIdx])
	require.NoError(t, err)

	stateGen := stategen.New(db, doublylinkedtree.New())
	offset := int64(blkSlot.Mul(params.BeaconConfig().SecondsPerSlot))
	chainService := &mock.ChainService{Genesis: time.Unix(time.Now().Unix()-offset, 0),
		DB:    db,
		State: beaconState,
		FinalizedCheckPoint: &ethpb.Checkpoint{
			Epoch: 0,
		}}
	r := &Service{
		cfg: &config{
			beaconDB:          db,
			p2p:               p,
			initialSync:       &mockSync.Sync{IsSyncing: false},
			chain:             chainService,
			clock:             startup.NewClock(chainService.Genesis, chainService.ValidatorsRoot),
			blockNotifier:     chainService.BlockNotifier(),
			operationNotifier: chainService.OperationNotifier(),
			stateGen:          stateGen,
		},
		seenBlockCache:      lruwrpr.New(10),
		badBlockCache:       lruwrpr.New(10),
		slotToPendingBlocks: gcache.New(time.Second, 2*time.Second),
		seenPendingBlocks:   make(map[[32]byte]parentLink),
	}
	opChannel := make(chan *feed.Event, 1)
	opSub := r.cfg.operationNotifier.OperationFeed().Subscribe(opChannel)
	defer opSub.Unsubscribe()

	buf := new(bytes.Buffer)
	_, err = p.Encoding().EncodeGossip(buf, msg)
	require.NoError(t, err)
	topic := p2p.GossipTypeMapping[reflect.TypeFor[*ethpb.SignedBeaconBlock]()]
	digest := r.currentForkDigest()
	topic = r.addDigestToTopic(topic, digest)
	m := &pubsub.Message{
		Message: &pubsubpb.Message{
			Data:  buf.Bytes(),
			Topic: &topic,
		},
	}
	res, err := r.validateBeaconBlockPubSub(ctx, "", m)
	assert.NoError(t, err)
	result := res == pubsub.ValidationAccept
	assert.Equal(t, true, result)
	assert.NotNil(t, m.ValidatorData, "Decoded message was not set on the message validator data")

	blockGossipFound := false
	select {
	case event := <-opChannel:
		if event.Type == opfeed.BlockGossipReceived {
			blockGossipFound = true
		}
	default:
		// this case is needed, otherwise the test will never finish
	}
	assert.Equal(t, true, blockGossipFound, "BlockGossipReceived event should be sent")
}

func TestValidateBeaconBlockPubSub_Syncing(t *testing.T) {
	db := dbtest.SetupDB(t)
	p := p2ptest.NewTestP2P(t)
	ctx := t.Context()
	b := []byte("sk")
	b32 := bytesutil.ToBytes32(b)
	sk, err := bls.SecretKeyFromBytes(b32[:])
	require.NoError(t, err)
	msg := util.NewBeaconBlock()
	msg.Block.ParentRoot = util.Random32Bytes(t)
	msg.Signature = sk.Sign([]byte("data")).Marshal()
	chainService := &mock.ChainService{
		Genesis: time.Now(),
		FinalizedCheckPoint: &ethpb.Checkpoint{
			Epoch: 0,
		}}
	r := &Service{
		cfg: &config{
			beaconDB:          db,
			p2p:               p,
			initialSync:       &mockSync.Sync{IsSyncing: true},
			chain:             chainService,
			blockNotifier:     chainService.BlockNotifier(),
			operationNotifier: chainService.OperationNotifier(),
		},
	}
	opChannel := make(chan *feed.Event, 1)
	opSub := r.cfg.operationNotifier.OperationFeed().Subscribe(opChannel)
	defer opSub.Unsubscribe()

	buf := new(bytes.Buffer)
	_, err = p.Encoding().EncodeGossip(buf, msg)
	require.NoError(t, err)
	topic := p2p.GossipTypeMapping[reflect.TypeFor[*ethpb.SignedBeaconBlock]()]
	m := &pubsub.Message{
		Message: &pubsubpb.Message{
			Data:  buf.Bytes(),
			Topic: &topic,
		},
	}
	res, err := r.validateBeaconBlockPubSub(ctx, "", m)
	assert.NoError(t, err)
	assert.Equal(t, res, pubsub.ValidationIgnore, "block is ignored until fully synced")

	select {
	case event := <-opChannel:
		assert.NotEqual(t, opfeed.BlockGossipReceived, event.Type, "BlockGossipReceived event should not be sent")
	default:
		// this case is needed, otherwise the test will never finish
	}
}

func TestValidateBeaconBlockPubSub_RejectBlocksFromFuture(t *testing.T) {
	db := dbtest.SetupDB(t)
	p := p2ptest.NewTestP2P(t)
	ctx := t.Context()
	b := []byte("sk")
	b32 := bytesutil.ToBytes32(b)
	sk, err := bls.SecretKeyFromBytes(b32[:])
	require.NoError(t, err)
	msg := util.NewBeaconBlock()
	msg.Block.Slot = 10
	msg.Block.ParentRoot = util.Random32Bytes(t)
	msg.Signature = sk.Sign([]byte("data")).Marshal()

	chainService := &mock.ChainService{Genesis: time.Now()}
	r := &Service{
		cfg: &config{
			p2p:               p,
			beaconDB:          db,
			initialSync:       &mockSync.Sync{IsSyncing: false},
			chain:             chainService,
			clock:             startup.NewClock(chainService.Genesis, chainService.ValidatorsRoot),
			blockNotifier:     chainService.BlockNotifier(),
			operationNotifier: chainService.OperationNotifier(),
		},
		chainStarted:        &atomic.Bool{},
		seenBlockCache:      lruwrpr.New(10),
		badBlockCache:       lruwrpr.New(10),
		slotToPendingBlocks: gcache.New(time.Second, 2*time.Second),
		seenPendingBlocks:   make(map[[32]byte]parentLink),
	}
	opChannel := make(chan *feed.Event, 1)
	opSub := r.cfg.operationNotifier.OperationFeed().Subscribe(opChannel)
	defer opSub.Unsubscribe()

	buf := new(bytes.Buffer)
	_, err = p.Encoding().EncodeGossip(buf, msg)
	require.NoError(t, err)
	topic := p2p.GossipTypeMapping[reflect.TypeFor[*ethpb.SignedBeaconBlock]()]
	digest := r.currentForkDigest()
	topic = r.addDigestToTopic(topic, digest)
	m := &pubsub.Message{
		Message: &pubsubpb.Message{
			Data:  buf.Bytes(),
			Topic: &topic,
		},
	}
	res, err := r.validateBeaconBlockPubSub(ctx, "", m)
	assert.NoError(t, err)
	assert.Equal(t, res, pubsub.ValidationIgnore, "block from the future should be ignored")

	select {
	case event := <-opChannel:
		assert.NotEqual(t, opfeed.BlockGossipReceived, event.Type, "BlockGossipReceived event should not be sent")
	default:
		// this case is needed, otherwise the test will never finish
	}
}

func TestValidateBeaconBlockPubSub_RejectBlocksFromThePast(t *testing.T) {
	db := dbtest.SetupDB(t)
	b := []byte("sk")
	b32 := bytesutil.ToBytes32(b)
	p := p2ptest.NewTestP2P(t)
	ctx := t.Context()
	sk, err := bls.SecretKeyFromBytes(b32[:])
	require.NoError(t, err)
	msg := util.NewBeaconBlock()
	msg.Block.ParentRoot = util.Random32Bytes(t)
	msg.Block.Slot = 10
	msg.Signature = sk.Sign([]byte("data")).Marshal()

	genesisTime := time.Now()
	chainService := &mock.ChainService{
		Genesis: time.Unix(genesisTime.Unix()-1000, 0),
		FinalizedCheckPoint: &ethpb.Checkpoint{
			Epoch: 1,
		},
	}
	r := &Service{
		cfg: &config{
			beaconDB:          db,
			p2p:               p,
			initialSync:       &mockSync.Sync{IsSyncing: false},
			chain:             chainService,
			clock:             startup.NewClock(chainService.Genesis, chainService.ValidatorsRoot),
			blockNotifier:     chainService.BlockNotifier(),
			operationNotifier: chainService.OperationNotifier(),
		},
		seenBlockCache: lruwrpr.New(10),
		badBlockCache:  lruwrpr.New(10),
	}
	opChannel := make(chan *feed.Event, 1)
	opSub := r.cfg.operationNotifier.OperationFeed().Subscribe(opChannel)
	defer opSub.Unsubscribe()

	buf := new(bytes.Buffer)
	_, err = p.Encoding().EncodeGossip(buf, msg)
	require.NoError(t, err)
	topic := p2p.GossipTypeMapping[reflect.TypeFor[*ethpb.SignedBeaconBlock]()]
	digest := r.currentForkDigest()
	topic = r.addDigestToTopic(topic, digest)
	m := &pubsub.Message{
		Message: &pubsubpb.Message{
			Data:  buf.Bytes(),
			Topic: &topic,
		},
	}
	res, err := r.validateBeaconBlockPubSub(ctx, "", m)
	require.ErrorContains(t, "greater or equal to block slot", err)
	assert.Equal(t, res, pubsub.ValidationIgnore, "block from the past should be ignored")

	select {
	case event := <-opChannel:
		assert.NotEqual(t, opfeed.BlockGossipReceived, event.Type, "BlockGossipReceived event should not be sent")
	default:
		// this case is needed, otherwise the test will never finish
	}
}

func TestValidateBeaconBlockPubSub_SeenProposerSlot(t *testing.T) {
	db := dbtest.SetupDB(t)
	p := p2ptest.NewTestP2P(t)
	ctx := t.Context()
	beaconState, privKeys := util.DeterministicGenesisState(t, 100)
	parentBlock := util.NewBeaconBlock()
	util.SaveBlock(t, ctx, db, parentBlock)
	bRoot, err := parentBlock.Block.HashTreeRoot()
	require.NoError(t, err)
	require.NoError(t, db.SaveState(ctx, beaconState, bRoot))
	proposerIdx, err := helpers.BeaconProposerIndex(ctx, beaconState)
	require.NoError(t, err)

	msg := util.NewBeaconBlock()
	msg.Block.Slot = 1
	msg.Block.ProposerIndex = proposerIdx
	msg.Block.ParentRoot = bRoot[:]
	msg.Signature, err = signing.ComputeDomainAndSign(beaconState, 0, msg.Block, params.BeaconConfig().DomainBeaconProposer, privKeys[proposerIdx])
	require.NoError(t, err)

	// Create a clone of the same block (same signature, not an equivocation)
	msgClone := util.NewBeaconBlock()
	msgClone.Block.Slot = 1
	msgClone.Block.ProposerIndex = proposerIdx
	msgClone.Block.ParentRoot = bRoot[:]
	msgClone.Signature = msg.Signature // Use the same signature

	signedBlock, err := blocks.NewSignedBeaconBlock(msg)
	require.NoError(t, err)

	slashingPool := &slashingsmock.PoolMock{}
	chainService := &mock.ChainService{
		Genesis: time.Unix(time.Now().Unix()-int64(params.BeaconConfig().SecondsPerSlot), 0),
		State:   beaconState,
		Block:   signedBlock, // Set the first block as the head block
		FinalizedCheckPoint: &ethpb.Checkpoint{
			Epoch: 0,
			Root:  make([]byte, 32),
		},
	}
	r := &Service{
		cfg: &config{
			beaconDB:          db,
			p2p:               p,
			initialSync:       &mockSync.Sync{IsSyncing: false},
			chain:             chainService,
			clock:             startup.NewClock(chainService.Genesis, chainService.ValidatorsRoot),
			blockNotifier:     chainService.BlockNotifier(),
			operationNotifier: chainService.OperationNotifier(),
			slashingPool:      slashingPool,
		},
		seenBlockCache:      lruwrpr.New(10),
		badBlockCache:       lruwrpr.New(10),
		slotToPendingBlocks: gcache.New(time.Second, 2*time.Second),
		seenPendingBlocks:   make(map[[32]byte]parentLink),
	}
	opChannel := make(chan *feed.Event, 1)
	opSub := r.cfg.operationNotifier.OperationFeed().Subscribe(opChannel)
	defer opSub.Unsubscribe()

	// Mark the proposer/slot as seen
	r.setSeenBlockIndexSlot(msg.Block.Slot, msg.Block.ProposerIndex)

	// Prepare and validate the second message (clone)
	buf := new(bytes.Buffer)
	_, err = p.Encoding().EncodeGossip(buf, msgClone)
	require.NoError(t, err)
	topic := p2p.GossipTypeMapping[reflect.TypeFor[*ethpb.SignedBeaconBlock]()]
	digest := r.currentForkDigest()
	topic = r.addDigestToTopic(topic, digest)
	m := &pubsub.Message{
		Message: &pubsubpb.Message{
			Data:  buf.Bytes(),
			Topic: &topic,
		},
	}

	// Since this is not an equivocation (same signature), it should be ignored
	// Wait for the cached value to propagate through buffers
	require.Eventually(t, func() bool {
		res, err := r.validateBeaconBlockPubSub(ctx, "", m)
		return err == nil && res == pubsub.ValidationIgnore
	}, time.Second, 10*time.Millisecond, "block with same signature should be ignored")

	// Verify no slashings were created
	assert.Equal(t, 0, len(slashingPool.PendingPropSlashings), "Expected no slashings for same signature")

	select {
	case event := <-opChannel:
		assert.NotEqual(t, opfeed.BlockGossipReceived, event.Type, "BlockGossipReceived event should not be sent")
	default:
		// this case is needed, otherwise the test will never finish
	}
}

func TestValidateBeaconBlockPubSub_FilterByFinalizedEpoch(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	params.BeaconConfig().InitializeForkSchedule()
	hook := logTest.NewGlobal()
	db := dbtest.SetupDB(t)
	p := p2ptest.NewTestP2P(t)

	parent := util.NewBeaconBlock()
	util.SaveBlock(t, t.Context(), db, parent)
	parentRoot, err := parent.Block.HashTreeRoot()
	require.NoError(t, err)
	chain := &mock.ChainService{Genesis: time.Unix(time.Now().Unix()-int64(params.BeaconConfig().SecondsPerSlot), 0),
		FinalizedCheckPoint: &ethpb.Checkpoint{
			Epoch: 1,
		},
		ValidatorsRoot: params.BeaconConfig().GenesisValidatorsRoot,
	}

	r := &Service{
		cfg: &config{
			beaconDB:          db,
			p2p:               p,
			chain:             chain,
			clock:             startup.NewClock(chain.Genesis, chain.ValidatorsRoot),
			blockNotifier:     chain.BlockNotifier(),
			operationNotifier: chain.OperationNotifier(),
			attPool:           attestations.NewPool(),
			initialSync:       &mockSync.Sync{IsSyncing: false},
		},
		seenBlockCache: lruwrpr.New(10),
		badBlockCache:  lruwrpr.New(10),
	}
	opChannel := make(chan *feed.Event, 1)
	opSub := r.cfg.operationNotifier.OperationFeed().Subscribe(opChannel)
	defer opSub.Unsubscribe()

	b := util.NewBeaconBlock()
	b.Block.Slot = 1
	b.Block.ParentRoot = parentRoot[:]
	buf := new(bytes.Buffer)
	_, err = p.Encoding().EncodeGossip(buf, b)
	require.NoError(t, err)
	digest, err := signing.ComputeForkDigest(params.BeaconConfig().GenesisForkVersion, params.BeaconConfig().GenesisValidatorsRoot[:])
	assert.NoError(t, err)
	topic := fmt.Sprintf(p2p.GossipTypeMapping[reflect.TypeFor[*ethpb.SignedBeaconBlock]()], digest)
	m := &pubsub.Message{
		Message: &pubsubpb.Message{
			Data:  buf.Bytes(),
			Topic: &topic,
		},
	}

	res, err := r.validateBeaconBlockPubSub(t.Context(), "", m)
	_ = err
	assert.Equal(t, pubsub.ValidationIgnore, res)

	// The finalized slot check now runs before the bad parent check, so this block is ignored, not rejected.
	r.setBadBlock(t.Context(), parentRoot)
	res, err = r.validateBeaconBlockPubSub(t.Context(), "", m)
	assert.ErrorContains(t, "finalized slot", err)
	assert.Equal(t, pubsub.ValidationIgnore, res)

	hook.Reset()
	b.Block.Slot = params.BeaconConfig().SlotsPerEpoch
	buf = new(bytes.Buffer)
	_, err = p.Encoding().EncodeGossip(buf, b)
	require.NoError(t, err)
	m = &pubsub.Message{
		Message: &pubsubpb.Message{
			Data:  buf.Bytes(),
			Topic: &topic,
		},
	}

	res, err = r.validateBeaconBlockPubSub(t.Context(), "", m)
	assert.NoError(t, err)
	assert.Equal(t, pubsub.ValidationIgnore, res)

	select {
	case event := <-opChannel:
		assert.NotEqual(t, opfeed.BlockGossipReceived, event.Type, "BlockGossipReceived event should not be sent")
	default:
		// this case is needed, otherwise the test will never finish
	}
}

func TestValidateBeaconBlockPubSub_ParentNotFinalizedDescendant(t *testing.T) {
	db := dbtest.SetupDB(t)
	p := p2ptest.NewTestP2P(t)
	ctx := t.Context()
	beaconState, privKeys := util.DeterministicGenesisState(t, 100)
	parentBlock := util.NewBeaconBlock()
	util.SaveBlock(t, ctx, db, parentBlock)
	bRoot, err := parentBlock.Block.HashTreeRoot()
	require.NoError(t, err)
	require.NoError(t, db.SaveState(ctx, beaconState, bRoot))
	require.NoError(t, db.SaveStateSummary(ctx, &ethpb.StateSummary{Root: bRoot[:]}))
	copied := beaconState.Copy()
	require.NoError(t, copied.SetSlot(1))
	proposerIdx, err := helpers.BeaconProposerIndex(ctx, copied)
	require.NoError(t, err)
	msg := util.NewBeaconBlock()
	msg.Block.Slot = 1
	msg.Block.ProposerIndex = proposerIdx
	msg.Block.ParentRoot = bRoot[:]
	msg.Signature, err = signing.ComputeDomainAndSign(beaconState, 0, msg.Block, params.BeaconConfig().DomainBeaconProposer, privKeys[proposerIdx])
	require.NoError(t, err)

	stateGen := stategen.New(db, doublylinkedtree.New())
	chainService := &mock.ChainService{
		Genesis:      time.Unix(time.Now().Unix()-int64(params.BeaconConfig().SecondsPerSlot), 0),
		NotFinalized: true,
		State:        beaconState,
		FinalizedCheckPoint: &ethpb.Checkpoint{
			Epoch: 0,
			Root:  make([]byte, 32),
		},
		VerifyBlkDescendantErr: errors.New("not part of finalized chain"),
		DB:                     db,
	}
	r := &Service{
		cfg: &config{
			beaconDB:          db,
			p2p:               p,
			initialSync:       &mockSync.Sync{IsSyncing: false},
			chain:             chainService,
			clock:             startup.NewClock(chainService.Genesis, chainService.ValidatorsRoot),
			blockNotifier:     chainService.BlockNotifier(),
			operationNotifier: chainService.OperationNotifier(),
			stateGen:          stateGen,
		},
		seenBlockCache:      lruwrpr.New(10),
		badBlockCache:       lruwrpr.New(10),
		slotToPendingBlocks: gcache.New(time.Second, 2*time.Second),
		seenPendingBlocks:   make(map[[32]byte]parentLink),
	}
	opChannel := make(chan *feed.Event, 1)
	opSub := r.cfg.operationNotifier.OperationFeed().Subscribe(opChannel)
	defer opSub.Unsubscribe()

	buf := new(bytes.Buffer)
	_, err = p.Encoding().EncodeGossip(buf, msg)
	require.NoError(t, err)
	topic := p2p.GossipTypeMapping[reflect.TypeFor[*ethpb.SignedBeaconBlock]()]
	digest := r.currentForkDigest()
	topic = r.addDigestToTopic(topic, digest)
	m := &pubsub.Message{
		Message: &pubsubpb.Message{
			Data:  buf.Bytes(),
			Topic: &topic,
		},
	}
	res, err := r.validateBeaconBlockPubSub(ctx, "", m)
	assert.Equal(t, pubsub.ValidationReject, res, "Wrong validation result returned")
	require.ErrorContains(t, "not descendant of finalized checkpoint", err)

	select {
	case event := <-opChannel:
		assert.NotEqual(t, opfeed.BlockGossipReceived, event.Type, "BlockGossipReceived event should not be sent")
	default:
		// this case is needed, otherwise the test will never finish
	}
}

func TestValidateBeaconBlockPubSub_InvalidParentBlock(t *testing.T) {
	db := dbtest.SetupDB(t)
	p := p2ptest.NewTestP2P(t)
	ctx := t.Context()
	beaconState, privKeys := util.DeterministicGenesisState(t, 100)
	parentBlock := util.NewBeaconBlock()
	util.SaveBlock(t, ctx, db, parentBlock)
	bRoot, err := parentBlock.Block.HashTreeRoot()
	require.NoError(t, err)
	require.NoError(t, db.SaveState(ctx, beaconState, bRoot))
	require.NoError(t, db.SaveStateSummary(ctx, &ethpb.StateSummary{Root: bRoot[:]}))
	copied := beaconState.Copy()
	require.NoError(t, copied.SetSlot(1))
	proposerIdx, err := helpers.BeaconProposerIndex(ctx, copied)
	require.NoError(t, err)
	msg := util.NewBeaconBlock()
	msg.Block.ProposerIndex = proposerIdx
	msg.Block.Slot = 1
	msg.Block.ParentRoot = bRoot[:]
	msg.Signature, err = signing.ComputeDomainAndSign(beaconState, 0, msg.Block, params.BeaconConfig().DomainBeaconProposer, privKeys[proposerIdx])
	require.NoError(t, err)

	// Mutate Signature
	copy(msg.Signature[:4], []byte{1, 2, 3, 4})
	currBlockRoot, err := msg.Block.HashTreeRoot()
	require.NoError(t, err)

	stateGen := stategen.New(db, doublylinkedtree.New())
	chainService := &mock.ChainService{Genesis: time.Unix(time.Now().Unix()-int64(params.BeaconConfig().SecondsPerSlot), 0),
		State: beaconState,
		FinalizedCheckPoint: &ethpb.Checkpoint{
			Epoch: 0,
		}}
	r := &Service{
		cfg: &config{
			beaconDB:          db,
			p2p:               p,
			initialSync:       &mockSync.Sync{IsSyncing: false},
			chain:             chainService,
			clock:             startup.NewClock(chainService.Genesis, chainService.ValidatorsRoot),
			blockNotifier:     chainService.BlockNotifier(),
			operationNotifier: chainService.OperationNotifier(),
			stateGen:          stateGen,
		},
		seenBlockCache:      lruwrpr.New(10),
		badBlockCache:       lruwrpr.New(10),
		slotToPendingBlocks: gcache.New(time.Second, 2*time.Second),
		seenPendingBlocks:   make(map[[32]byte]parentLink),
	}
	opChannel := make(chan *feed.Event, 1)
	opSub := r.cfg.operationNotifier.OperationFeed().Subscribe(opChannel)
	defer opSub.Unsubscribe()

	buf := new(bytes.Buffer)
	_, err = p.Encoding().EncodeGossip(buf, msg)
	require.NoError(t, err)
	topic := p2p.GossipTypeMapping[reflect.TypeFor[*ethpb.SignedBeaconBlock]()]
	digest := r.currentForkDigest()
	topic = r.addDigestToTopic(topic, digest)
	m := &pubsub.Message{
		Message: &pubsubpb.Message{
			Data:  buf.Bytes(),
			Topic: &topic,
		},
	}
	res, err := r.validateBeaconBlockPubSub(ctx, "", m)
	require.ErrorContains(t, "invalid signature", err)
	assert.Equal(t, res, pubsub.ValidationReject, "block with invalid signature should be rejected")

	require.NoError(t, copied.SetSlot(2))
	proposerIdx, err = helpers.BeaconProposerIndex(ctx, copied)
	require.NoError(t, err)

	msg = util.NewBeaconBlock()
	msg.Block.Slot = 2
	msg.Block.ProposerIndex = proposerIdx
	msg.Block.ParentRoot = currBlockRoot[:]
	msg.Signature, err = signing.ComputeDomainAndSign(beaconState, 0, msg.Block, params.BeaconConfig().DomainBeaconProposer, privKeys[proposerIdx])
	require.NoError(t, err)

	buf = new(bytes.Buffer)
	_, err = p.Encoding().EncodeGossip(buf, msg)
	require.NoError(t, err)
	m = &pubsub.Message{
		Message: &pubsubpb.Message{
			Data:  buf.Bytes(),
			Topic: &topic,
		},
	}
	chainService = &mock.ChainService{Genesis: time.Unix(time.Now().Unix()-int64(2*params.BeaconConfig().SecondsPerSlot), 0),
		State: beaconState,
		FinalizedCheckPoint: &ethpb.Checkpoint{
			Epoch: 0,
		}}
	r.cfg.chain = chainService
	r.cfg.clock = startup.NewClock(chainService.Genesis, chainService.ValidatorsRoot)

	res, err = r.validateBeaconBlockPubSub(ctx, "", m)
	require.ErrorContains(t, "unknown parent for block", err)
	assert.Equal(t, res, pubsub.ValidationIgnore, "block with unknown parent should be ignored")

	select {
	case event := <-opChannel:
		assert.NotEqual(t, opfeed.BlockGossipReceived, event.Type, "BlockGossipReceived event should not be sent")
	default:
		// this case is needed, otherwise the test will never finish
	}
}

func TestValidateBeaconBlockPubSub_InsertValidPendingBlock(t *testing.T) {
	db := dbtest.SetupDB(t)
	p := p2ptest.NewTestP2P(t)
	ctx := t.Context()
	beaconState, privKeys := util.DeterministicGenesisState(t, 100)
	parentBlock := util.NewBeaconBlock()
	util.SaveBlock(t, ctx, db, parentBlock)
	bRoot, err := parentBlock.Block.HashTreeRoot()
	require.NoError(t, err)
	require.NoError(t, db.SaveState(ctx, beaconState, bRoot))
	require.NoError(t, db.SaveStateSummary(ctx, &ethpb.StateSummary{Root: bRoot[:]}))
	copied := beaconState.Copy()
	require.NoError(t, copied.SetSlot(1))
	proposerIdx, err := helpers.BeaconProposerIndex(ctx, copied)
	require.NoError(t, err)
	msg := util.NewBeaconBlock()
	msg.Block.ProposerIndex = proposerIdx
	msg.Block.Slot = 1
	msg.Block.ParentRoot = bRoot[:]
	msg.Signature, err = signing.ComputeDomainAndSign(beaconState, 0, msg.Block, params.BeaconConfig().DomainBeaconProposer, privKeys[proposerIdx])
	require.NoError(t, err)

	stateGen := stategen.New(db, doublylinkedtree.New())
	chainService := &mock.ChainService{Genesis: time.Unix(time.Now().Unix()-int64(params.BeaconConfig().SecondsPerSlot), 0),
		State: beaconState,
		FinalizedCheckPoint: &ethpb.Checkpoint{
			Epoch: 0,
		}}
	r := &Service{
		cfg: &config{
			beaconDB:          db,
			p2p:               p,
			initialSync:       &mockSync.Sync{IsSyncing: false},
			chain:             chainService,
			clock:             startup.NewClock(chainService.Genesis, chainService.ValidatorsRoot),
			blockNotifier:     chainService.BlockNotifier(),
			operationNotifier: chainService.OperationNotifier(),
			stateGen:          stateGen,
		},
		seenBlockCache:      lruwrpr.New(10),
		badBlockCache:       lruwrpr.New(10),
		slotToPendingBlocks: gcache.New(time.Second, 2*time.Second),
		seenPendingBlocks:   make(map[[32]byte]parentLink),
	}
	opChannel := make(chan *feed.Event, 1)
	opSub := r.cfg.operationNotifier.OperationFeed().Subscribe(opChannel)
	defer opSub.Unsubscribe()

	buf := new(bytes.Buffer)
	_, err = p.Encoding().EncodeGossip(buf, msg)
	require.NoError(t, err)
	topic := p2p.GossipTypeMapping[reflect.TypeFor[*ethpb.SignedBeaconBlock]()]
	digest := r.currentForkDigest()
	topic = r.addDigestToTopic(topic, digest)
	m := &pubsub.Message{
		Message: &pubsubpb.Message{
			Data:  buf.Bytes(),
			Topic: &topic,
		},
	}
	res, err := r.validateBeaconBlockPubSub(ctx, "", m)
	require.ErrorContains(t, "unknown parent for block", err)
	assert.Equal(t, res, pubsub.ValidationIgnore, "block with unknown parent should be ignored")
	bRoot, err = msg.Block.HashTreeRoot()
	assert.NoError(t, err)
	assert.Equal(t, true, r.hasPendingBlock(bRoot))

	select {
	case event := <-opChannel:
		assert.NotEqual(t, opfeed.BlockGossipReceived, event.Type, "BlockGossipReceived event should not be sent")
	default:
		// this case is needed, otherwise the test will never finish
	}
}

func TestValidateBeaconBlockPubSub_RequestsUnknownParentBlock(t *testing.T) {
	gap := [32]byte{'g'}

	testCases := []struct {
		name          string
		pendingParent bool
	}{
		{name: "parent"},
		{name: "first missing ancestor of a pending parent", pendingParent: true},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			db := dbtest.SetupDB(t)
			p1 := p2ptest.NewTestP2P(t)
			p2 := p2ptest.NewTestP2P(t)
			p1.Connect(p2)
			assert.Equal(t, 1, len(p1.BHost.Network().Peers()), "Expected peers to be connected")
			ctx := t.Context()

			beaconState, privKeys := util.DeterministicGenesisState(t, 100)
			parentBlock := util.NewBeaconBlock()
			if tc.pendingParent {
				parentBlock.Block.ParentRoot = gap[:]
			}
			util.SaveBlock(t, ctx, db, parentBlock)
			parentRoot, err := parentBlock.Block.HashTreeRoot()
			require.NoError(t, err)

			expected := parentRoot
			if tc.pendingParent {
				expected = gap
			}
			require.NoError(t, db.SaveState(ctx, beaconState, parentRoot))
			require.NoError(t, db.SaveStateSummary(ctx, &ethpb.StateSummary{Root: parentRoot[:]}))

			copied := beaconState.Copy()
			require.NoError(t, copied.SetSlot(1))
			proposerIdx, err := helpers.BeaconProposerIndex(ctx, copied)
			require.NoError(t, err)
			msg := util.NewBeaconBlock()
			msg.Block.ProposerIndex = proposerIdx
			msg.Block.Slot = 1
			msg.Block.ParentRoot = parentRoot[:]
			msg.Signature, err = signing.ComputeDomainAndSign(beaconState, 0, msg.Block, params.BeaconConfig().DomainBeaconProposer, privKeys[proposerIdx])
			require.NoError(t, err)

			chainService := &mock.ChainService{
				Genesis:             time.Unix(time.Now().Unix()-int64(params.BeaconConfig().SecondsPerSlot), 0),
				State:               beaconState,
				FinalizedCheckPoint: &ethpb.Checkpoint{Epoch: 0, Root: make([]byte, 32)},
			}
			r := &Service{
				ctx: ctx,
				cfg: &config{
					beaconDB:      db,
					p2p:           p1,
					initialSync:   &mockSync.Sync{IsSyncing: false},
					chain:         chainService,
					blockNotifier: chainService.BlockNotifier(),
					clock:         startup.NewClock(chainService.Genesis, chainService.ValidatorsRoot),
					stateGen:      stategen.New(db, doublylinkedtree.New()),
				},
				slotToPendingBlocks: gcache.New(time.Second, 2*time.Second),
				seenPendingBlocks:   make(map[[32]byte]parentLink),
			}
			r.initCaches()

			if tc.pendingParent {
				signedParent, err := blocks.NewSignedBeaconBlock(parentBlock)
				require.NoError(t, err)
				r.pendingQueueLock.Lock()
				require.NoError(t, r.insertBlockToPendingQueue(signedParent.Block().Slot(), signedParent, parentRoot))
				r.pendingQueueLock.Unlock()
			}

			p1.Peers().Add(new(enr.Record), p2.PeerID(), nil, network.DirOutbound)
			p1.Peers().SetConnectionState(p2.PeerID(), peers.Connected)
			p1.Peers().SetChainState(p2.PeerID(), &ethpb.StatusV2{FinalizedEpoch: 2})

			pcl := protocol.ID("/eth2/beacon_chain/req/beacon_blocks_by_root/1/ssz_snappy")
			var wg sync.WaitGroup
			wg.Add(1)
			var once sync.Once
			p2.BHost.SetStreamHandler(pcl, func(stream network.Stream) {
				defer once.Do(wg.Done)
				var out p2ptypes.BeaconBlockByRootsReq
				assert.NoError(t, p2.Encoding().DecodeWithMaxLength(stream, &out))
				assert.DeepEqual(t, p2ptypes.BeaconBlockByRootsReq{expected}, out, "Expected a by-root request for the first missing ancestor")
				_, err := stream.Write([]byte{responseCodeSuccess})
				assert.NoError(t, err)
				_, err = p2.Encoding().EncodeWithMaxLength(stream, parentBlock)
				assert.NoError(t, err)
				assert.NoError(t, stream.Close())
			})

			buf := new(bytes.Buffer)
			_, err = p1.Encoding().EncodeGossip(buf, msg)
			require.NoError(t, err)
			topic := p2p.GossipTypeMapping[reflect.TypeFor[*ethpb.SignedBeaconBlock]()]
			digest := r.currentForkDigest()
			topic = r.addDigestToTopic(topic, digest)
			m := &pubsub.Message{
				Message: &pubsubpb.Message{
					Data:  buf.Bytes(),
					Topic: &topic,
				},
			}

			// The head state does not expect this proposer, so the parent is requested only from the sender.
			res, err := r.validateBeaconBlockPubSub(ctx, p2.PeerID(), m)
			require.ErrorContains(t, "unknown parent for block", err)
			require.Equal(t, pubsub.ValidationIgnore, res)

			if util.WaitTimeout(&wg, 1*time.Second) {
				t.Fatal("Did not receive by-root request for unknown parent within 1 sec")
			}
		})
	}
}

func TestValidateBeaconBlockPubSub_RejectBlocksFromBadParent(t *testing.T) {
	db := dbtest.SetupDB(t)
	p := p2ptest.NewTestP2P(t)
	ctx := t.Context()

	beaconState, privKeys := util.DeterministicGenesisState(t, 100)
	parentBlock := util.NewBeaconBlock()
	parentBlock.Block.ParentRoot = bytesutil.PadTo([]byte("foo"), 32)
	util.SaveBlock(t, ctx, db, parentBlock)
	bRoot, err := parentBlock.Block.HashTreeRoot()
	require.NoError(t, err)
	require.NoError(t, db.SaveState(ctx, beaconState, bRoot))
	require.NoError(t, db.SaveStateSummary(ctx, &ethpb.StateSummary{Root: bRoot[:]}))

	copied := beaconState.Copy()
	// The next block is at least 2 epochs ahead to induce shuffling and a new seed.
	blkSlot := params.BeaconConfig().SlotsPerEpoch * 2
	copied, err = transition.ProcessSlots(t.Context(), copied, blkSlot)
	require.NoError(t, err)
	proposerIdx, err := helpers.BeaconProposerIndex(ctx, copied)
	require.NoError(t, err)

	msg := util.NewBeaconBlock()
	msg.Block.ProposerIndex = proposerIdx
	msg.Block.Slot = blkSlot

	perSlot := params.BeaconConfig().SecondsPerSlot
	// current slot time
	slotsSinceGenesis := primitives.Slot(1000)
	msg.Block.Slot = slotsSinceGenesis

	// valid block
	msg.Block.ParentRoot = bRoot[:]
	msg.Signature, err = signing.ComputeDomainAndSign(beaconState, 0, msg.Block, params.BeaconConfig().DomainBeaconProposer, privKeys[proposerIdx])
	require.NoError(t, err)

	genesisTime := time.Now()

	stateGen := stategen.New(db, doublylinkedtree.New())
	chainService := &mock.ChainService{
		Genesis: time.Unix(genesisTime.Unix()-int64(slotsSinceGenesis.Mul(perSlot)), 0),
		FinalizedCheckPoint: &ethpb.Checkpoint{
			Epoch: 0,
		},
	}
	r := &Service{
		cfg: &config{
			beaconDB:          db,
			p2p:               p,
			initialSync:       &mockSync.Sync{IsSyncing: false},
			chain:             chainService,
			clock:             startup.NewClock(chainService.Genesis, chainService.ValidatorsRoot),
			blockNotifier:     chainService.BlockNotifier(),
			operationNotifier: chainService.OperationNotifier(),
			stateGen:          stateGen,
		},
		seenBlockCache:      lruwrpr.New(10),
		badBlockCache:       lruwrpr.New(10),
		slotToPendingBlocks: gcache.New(time.Second, 2*time.Second),
		seenPendingBlocks:   make(map[[32]byte]parentLink),
	}
	opChannel := make(chan *feed.Event, 1)
	opSub := r.cfg.operationNotifier.OperationFeed().Subscribe(opChannel)
	defer opSub.Unsubscribe()

	r.setBadBlock(ctx, bytesutil.ToBytes32(msg.Block.ParentRoot))

	buf := new(bytes.Buffer)
	_, err = p.Encoding().EncodeGossip(buf, msg)
	require.NoError(t, err)
	topic := p2p.GossipTypeMapping[reflect.TypeFor[*ethpb.SignedBeaconBlock]()]
	digest := r.currentForkDigest()
	topic = r.addDigestToTopic(topic, digest)
	m := &pubsub.Message{
		Message: &pubsubpb.Message{
			Data:  buf.Bytes(),
			Topic: &topic,
		},
	}
	res, err := r.validateBeaconBlockPubSub(ctx, "", m)
	assert.ErrorContains(t, "invalid parent", err)
	assert.Equal(t, res, pubsub.ValidationReject)

	select {
	case event := <-opChannel:
		assert.NotEqual(t, opfeed.BlockGossipReceived, event.Type, "BlockGossipReceived event should not be sent")
	default:
		// this case is needed, otherwise the test will never finish
	}
}

func TestValidateBeaconBlockPubSub_RejectBlockSlotNotAfterParent(t *testing.T) {
	tests := []struct {
		name       string
		parentSlot primitives.Slot
		blockSlot  primitives.Slot
	}{
		{name: "block slot lower than parent slot", parentSlot: 5, blockSlot: 3},
		{name: "block slot equal to parent slot", parentSlot: 5, blockSlot: 5},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := dbtest.SetupDB(t)
			p := p2ptest.NewTestP2P(t)
			ctx := t.Context()
			beaconState, privKeys := util.DeterministicGenesisState(t, 100)

			parentBlock := util.NewBeaconBlock()
			parentBlock.Block.Slot = tt.parentSlot
			util.SaveBlock(t, ctx, db, parentBlock)
			bRoot, err := parentBlock.Block.HashTreeRoot()
			require.NoError(t, err)
			require.NoError(t, db.SaveState(ctx, beaconState, bRoot))
			require.NoError(t, db.SaveStateSummary(ctx, &ethpb.StateSummary{Root: bRoot[:]}))

			copied := beaconState.Copy()
			require.NoError(t, copied.SetSlot(tt.blockSlot))
			proposerIdx, err := helpers.BeaconProposerIndex(ctx, copied)
			require.NoError(t, err)
			msg := util.NewBeaconBlock()
			msg.Block.ParentRoot = bRoot[:]
			msg.Block.Slot = tt.blockSlot
			msg.Block.ProposerIndex = proposerIdx
			msg.Signature, err = signing.ComputeDomainAndSign(beaconState, 0, msg.Block, params.BeaconConfig().DomainBeaconProposer, privKeys[proposerIdx])
			require.NoError(t, err)

			chainService := &mock.ChainService{
				Genesis:   time.Unix(time.Now().Unix()-8*int64(params.BeaconConfig().SecondsPerSlot), 0),
				State:     beaconState,
				Root:      bRoot[:],
				BlockSlot: tt.parentSlot,
				FinalizedCheckPoint: &ethpb.Checkpoint{
					Epoch: 0,
					Root:  make([]byte, 32),
				},
				DB: db,
			}
			r := &Service{
				cfg: &config{
					beaconDB:          db,
					p2p:               p,
					initialSync:       &mockSync.Sync{IsSyncing: false},
					chain:             chainService,
					clock:             startup.NewClock(chainService.Genesis, chainService.ValidatorsRoot),
					blockNotifier:     chainService.BlockNotifier(),
					operationNotifier: chainService.OperationNotifier(),
					stateGen:          stategen.New(db, doublylinkedtree.New()),
				},
				seenBlockCache:      lruwrpr.New(10),
				badBlockCache:       lruwrpr.New(10),
				slotToPendingBlocks: gcache.New(time.Second, 2*time.Second),
				seenPendingBlocks:   make(map[[32]byte]parentLink),
			}

			buf := new(bytes.Buffer)
			_, err = p.Encoding().EncodeGossip(buf, msg)
			require.NoError(t, err)
			topic := p2p.GossipTypeMapping[reflect.TypeFor[*ethpb.SignedBeaconBlock]()]
			topic = r.addDigestToTopic(topic, r.currentForkDigest())
			m := &pubsub.Message{Message: &pubsubpb.Message{Data: buf.Bytes(), Topic: &topic}}

			res, err := r.validateBeaconBlockPubSub(ctx, "", m)
			require.ErrorIs(t, err, errBlockSlotNotAfterParent)
			require.Equal(t, pubsub.ValidationReject, res)
		})
	}
}

func TestService_setBadBlock_DoesntSetWithContextErr(t *testing.T) {
	s := Service{}
	s.initCaches()

	root := [32]byte{'b', 'a', 'd'}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	s.setBadBlock(ctx, root)
	if s.hasBadBlock(root) {
		t.Error("Set bad root with cancelled context")
	}
}

func validateBellatrixGossipBlock(t *testing.T, mutate func(*enginev1.ExecutionPayload)) (pubsub.ValidationResult, chan *feed.Event, error) {
	params.SetupTestConfigCleanup(t)
	params.BeaconConfig().InitializeForkSchedule()
	db := dbtest.SetupDB(t)
	p := p2ptest.NewTestP2P(t)
	ctx := t.Context()
	beaconState, privKeys := util.DeterministicGenesisStateBellatrix(t, 100)
	parentBlock := util.NewBeaconBlockBellatrix()
	util.SaveBlock(t, ctx, db, parentBlock)
	bRoot, err := parentBlock.Block.HashTreeRoot()
	require.NoError(t, err)
	now := time.Now()
	require.NoError(t, beaconState.SetGenesisTime(now))
	require.NoError(t, db.SaveState(ctx, beaconState, bRoot))
	require.NoError(t, db.SaveStateSummary(ctx, &ethpb.StateSummary{Root: bRoot[:]}))
	copied := beaconState.Copy()
	require.NoError(t, copied.SetSlot(1))
	proposerIdx, err := helpers.BeaconProposerIndex(ctx, copied)
	require.NoError(t, err)

	msg := util.NewBeaconBlockBellatrix()
	msg.Block.ParentRoot = bRoot[:]
	msg.Block.Slot = 1
	msg.Block.ProposerIndex = proposerIdx
	msg.Block.Body.ExecutionPayload.Timestamp = uint64(now.Unix()) + params.BeaconConfig().SecondsPerSlot
	msg.Block.Body.ExecutionPayload.GasUsed = 10
	msg.Block.Body.ExecutionPayload.GasLimit = 11
	msg.Block.Body.ExecutionPayload.BlockHash = bytesutil.PadTo([]byte("blockHash"), 32)
	msg.Block.Body.ExecutionPayload.ParentHash = bytesutil.PadTo([]byte("parentHash"), 32)
	msg.Block.Body.ExecutionPayload.Transactions = append(msg.Block.Body.ExecutionPayload.Transactions, []byte("transaction 1"), []byte("transaction 2"))
	setExecutionBlockHash(t, msg.Block.Body.ExecutionPayload)
	if mutate != nil {
		mutate(msg.Block.Body.ExecutionPayload)
	}
	msg.Signature, err = signing.ComputeDomainAndSign(beaconState, 0, msg.Block, params.BeaconConfig().DomainBeaconProposer, privKeys[proposerIdx])
	require.NoError(t, err)

	stateGen := stategen.New(db, doublylinkedtree.New())
	chainService := &mock.ChainService{Genesis: now.Add(-1 * time.Duration(params.BeaconConfig().SecondsPerSlot) * time.Second),
		ValidatorsRoot: params.BeaconConfig().GenesisValidatorsRoot,
		DB:             db,
		FinalizedCheckPoint: &ethpb.Checkpoint{
			Epoch: 0,
			Root:  make([]byte, 32),
		},
		State: beaconState,
		Root:  bRoot[:],
	}
	r := &Service{
		cfg: &config{
			beaconDB:          db,
			p2p:               p,
			initialSync:       &mockSync.Sync{IsSyncing: false},
			chain:             chainService,
			blockNotifier:     chainService.BlockNotifier(),
			operationNotifier: chainService.OperationNotifier(),
			stateGen:          stateGen,
			clock:             startup.NewClock(chainService.Genesis, chainService.ValidatorsRoot),
		},
		seenBlockCache: lruwrpr.New(10),
		badBlockCache:  lruwrpr.New(10),
	}
	opChannel := make(chan *feed.Event, 1)
	opSub := r.cfg.operationNotifier.OperationFeed().Subscribe(opChannel)
	defer opSub.Unsubscribe()

	buf := new(bytes.Buffer)
	_, err = p.Encoding().EncodeGossip(buf, msg)
	require.NoError(t, err)
	topic := p2p.GossipTypeMapping[reflect.TypeFor[*ethpb.SignedBeaconBlockBellatrix]()]
	genesisValidatorsRoot := r.cfg.clock.GenesisValidatorsRoot()
	BellatrixDigest, err := signing.ComputeForkDigest(params.BeaconConfig().BellatrixForkVersion, genesisValidatorsRoot[:])
	require.NoError(t, err)
	topic = r.addDigestToTopic(topic, BellatrixDigest)
	m := &pubsub.Message{
		Message: &pubsubpb.Message{
			Data:  buf.Bytes(),
			Topic: &topic,
		},
	}

	res, err := r.validateBeaconBlockPubSub(ctx, "", m)
	return res, opChannel, err
}

func TestValidateBeaconBlockPubSub_ValidExecutionPayload(t *testing.T) {
	res, opChannel, err := validateBellatrixGossipBlock(t, nil)
	require.NoError(t, err)
	require.Equal(t, pubsub.ValidationAccept, res)

	blockGossipFound := false
	select {
	case event := <-opChannel:
		if event.Type == opfeed.BlockGossipReceived {
			blockGossipFound = true
		}
	default:
	}
	assert.Equal(t, true, blockGossipFound, "BlockGossipReceived event should be sent")
}

func TestValidateBeaconBlockPubSub_ExecutionBlockHashMismatch(t *testing.T) {
	res, _, err := validateBellatrixGossipBlock(t, func(p *enginev1.ExecutionPayload) { p.GasUsed++ })
	require.ErrorIs(t, err, blockhash.ErrMismatch)
	require.Equal(t, pubsub.ValidationReject, res)
}

func TestValidateBeaconBlockPubSub_InvalidPayloadTimestamp(t *testing.T) {
	db := dbtest.SetupDB(t)
	p := p2ptest.NewTestP2P(t)
	ctx := t.Context()
	beaconState, privKeys := util.DeterministicGenesisStateBellatrix(t, 100)
	parentBlock := util.NewBeaconBlockBellatrix()
	util.SaveBlock(t, ctx, db, parentBlock)
	bRoot, err := parentBlock.Block.HashTreeRoot()
	require.NoError(t, err)
	require.NoError(t, db.SaveState(ctx, beaconState, bRoot))
	require.NoError(t, db.SaveStateSummary(ctx, &ethpb.StateSummary{Root: bRoot[:]}))
	copied := beaconState.Copy()
	require.NoError(t, copied.SetSlot(1))
	proposerIdx, err := helpers.BeaconProposerIndex(ctx, copied)
	require.NoError(t, err)

	presentTime := time.Now().Unix()
	msg := util.NewBeaconBlockBellatrix()
	msg.Block.ParentRoot = bRoot[:]
	msg.Block.Slot = 1
	msg.Block.ProposerIndex = proposerIdx
	msg.Block.Body.ExecutionPayload.Timestamp = uint64(presentTime - 600) // add an invalid timestamp
	msg.Block.Body.ExecutionPayload.GasUsed = 10
	msg.Block.Body.ExecutionPayload.GasLimit = 11
	msg.Block.Body.ExecutionPayload.BlockHash = bytesutil.PadTo([]byte("blockHash"), 32)
	msg.Block.Body.ExecutionPayload.ParentHash = bytesutil.PadTo([]byte("parentHash"), 32)
	msg.Block.Body.ExecutionPayload.Transactions = append(msg.Block.Body.ExecutionPayload.Transactions, []byte("transaction 1"), []byte("transaction 2"))
	setExecutionBlockHash(t, msg.Block.Body.ExecutionPayload)
	msg.Signature, err = signing.ComputeDomainAndSign(beaconState, 0, msg.Block, params.BeaconConfig().DomainBeaconProposer, privKeys[proposerIdx])
	require.NoError(t, err)

	stateGen := stategen.New(db, doublylinkedtree.New())
	chainService := &mock.ChainService{Genesis: time.Unix(presentTime-int64(params.BeaconConfig().SecondsPerSlot), 0),
		DB: db,
		FinalizedCheckPoint: &ethpb.Checkpoint{
			Epoch: 0,
			Root:  make([]byte, 32),
		}}
	r := &Service{
		cfg: &config{
			beaconDB:          db,
			p2p:               p,
			initialSync:       &mockSync.Sync{IsSyncing: false},
			chain:             chainService,
			clock:             startup.NewClock(chainService.Genesis, chainService.ValidatorsRoot),
			blockNotifier:     chainService.BlockNotifier(),
			operationNotifier: chainService.OperationNotifier(),
			stateGen:          stateGen,
		},
		seenBlockCache: lruwrpr.New(10),
		badBlockCache:  lruwrpr.New(10),
	}
	opChannel := make(chan *feed.Event, 1)
	opSub := r.cfg.operationNotifier.OperationFeed().Subscribe(opChannel)
	defer opSub.Unsubscribe()

	buf := new(bytes.Buffer)
	_, err = p.Encoding().EncodeGossip(buf, msg)
	require.NoError(t, err)
	topic := p2p.GossipTypeMapping[reflect.TypeFor[*ethpb.SignedBeaconBlockBellatrix]()]
	genesisValidatorsRoot := r.cfg.clock.GenesisValidatorsRoot()
	BellatrixDigest, err := signing.ComputeForkDigest(params.BeaconConfig().BellatrixForkVersion, genesisValidatorsRoot[:])
	assert.NoError(t, err)
	topic = r.addDigestToTopic(topic, BellatrixDigest)
	m := &pubsub.Message{
		Message: &pubsubpb.Message{
			Data:  buf.Bytes(),
			Topic: &topic,
		},
	}
	res, err := r.validateBeaconBlockPubSub(ctx, "", m)
	require.NotNil(t, err)
	result := res == pubsub.ValidationReject
	assert.Equal(t, true, result)

	select {
	case event := <-opChannel:
		assert.NotEqual(t, opfeed.BlockGossipReceived, event.Type, "BlockGossipReceived event should not be sent")
	default:
		// this case is needed, otherwise the test will never finish
	}
}

func Test_validateBellatrixBeaconBlock(t *testing.T) {
	db := dbtest.SetupDB(t)
	p := p2ptest.NewTestP2P(t)
	ctx := t.Context()
	stateGen := stategen.New(db, doublylinkedtree.New())
	presentTime := time.Now().Unix()
	chainService := &mock.ChainService{Genesis: time.Unix(presentTime-int64(params.BeaconConfig().SecondsPerSlot), 0),
		FinalizedCheckPoint: &ethpb.Checkpoint{
			Epoch: 0,
			Root:  make([]byte, 32),
		}}
	r := &Service{
		cfg: &config{
			beaconDB:      db,
			p2p:           p,
			initialSync:   &mockSync.Sync{IsSyncing: false},
			chain:         chainService,
			blockNotifier: chainService.BlockNotifier(),
			stateGen:      stateGen,
		},
		seenBlockCache: lruwrpr.New(10),
		badBlockCache:  lruwrpr.New(10),
	}

	st, _ := util.DeterministicGenesisStateAltair(t, 1)
	b := util.NewBeaconBlockBellatrix()
	blk, err := blocks.NewSignedBeaconBlock(b)
	require.NoError(t, err)
	require.ErrorContains(t, "block and state are not the same version", r.validateBellatrixBeaconBlock(ctx, st, blk.Block()))
}

func Test_validateBellatrixBeaconBlockParentValidation(t *testing.T) {
	db := dbtest.SetupDB(t)
	p := p2ptest.NewTestP2P(t)
	ctx := t.Context()
	stateGen := stategen.New(db, doublylinkedtree.New())

	beaconState, privKeys := util.DeterministicGenesisStateBellatrix(t, 100)
	parentBlock := util.NewBeaconBlockBellatrix()
	util.SaveBlock(t, ctx, db, parentBlock)
	bRoot, err := parentBlock.Block.HashTreeRoot()
	require.NoError(t, err)
	require.NoError(t, db.SaveState(ctx, beaconState, bRoot))
	require.NoError(t, db.SaveStateSummary(ctx, &ethpb.StateSummary{Root: bRoot[:]}))
	copied := beaconState.Copy()
	require.NoError(t, copied.SetSlot(1))
	proposerIdx, err := helpers.BeaconProposerIndex(ctx, copied)
	require.NoError(t, err)

	msg := util.NewBeaconBlockBellatrix()
	msg.Block.ParentRoot = bRoot[:]
	msg.Block.Slot = 1
	msg.Block.ProposerIndex = proposerIdx
	msg.Block.Body.ExecutionPayload.Timestamp = uint64(beaconState.GenesisTime().Add(time.Duration(params.BeaconConfig().SecondsPerSlot) * time.Second).Unix())
	msg.Block.Body.ExecutionPayload.GasUsed = 10
	msg.Block.Body.ExecutionPayload.GasLimit = 11
	msg.Block.Body.ExecutionPayload.BlockHash = bytesutil.PadTo([]byte("blockHash"), 32)
	msg.Block.Body.ExecutionPayload.ParentHash = bytesutil.PadTo([]byte("parentHash"), 32)
	msg.Block.Body.ExecutionPayload.Transactions = append(msg.Block.Body.ExecutionPayload.Transactions, []byte("transaction 1"), []byte("transaction 2"))
	setExecutionBlockHash(t, msg.Block.Body.ExecutionPayload)
	msg.Signature, err = signing.ComputeDomainAndSign(beaconState, 0, msg.Block, params.BeaconConfig().DomainBeaconProposer, privKeys[proposerIdx])
	require.NoError(t, err)

	blk, err := blocks.NewSignedBeaconBlock(msg)
	require.NoError(t, err)

	chainService := &mock.ChainService{Genesis: beaconState.GenesisTime(),
		OptimisticRoots: make(map[[32]byte]bool),
		FinalizedCheckPoint: &ethpb.Checkpoint{
			Epoch: 0,
			Root:  make([]byte, 32),
		}}

	chainService.OptimisticRoots[blk.Block().ParentRoot()] = true
	r := &Service{
		cfg: &config{
			beaconDB:      db,
			p2p:           p,
			initialSync:   &mockSync.Sync{IsSyncing: false},
			chain:         chainService,
			blockNotifier: chainService.BlockNotifier(),
			stateGen:      stateGen,
		},
		seenBlockCache: lruwrpr.New(10),
		badBlockCache:  lruwrpr.New(10),
	}
	require.ErrorContains(t, "parent of the block is optimistic", r.validateBellatrixBeaconBlock(ctx, beaconState, blk.Block()))
}

func Test_validateBeaconBlockProcessingWhenParentIsOptimistic(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	params.BeaconConfig().InitializeForkSchedule()
	db := dbtest.SetupDB(t)
	p := p2ptest.NewTestP2P(t)
	ctx := t.Context()
	stateGen := stategen.New(db, doublylinkedtree.New())

	beaconState, privKeys := util.DeterministicGenesisStateBellatrix(t, 100)
	parentBlock := util.NewBeaconBlockBellatrix()
	util.SaveBlock(t, ctx, db, parentBlock)
	bRoot, err := parentBlock.Block.HashTreeRoot()
	require.NoError(t, err)
	require.NoError(t, db.SaveState(ctx, beaconState, bRoot))
	require.NoError(t, db.SaveStateSummary(ctx, &ethpb.StateSummary{Root: bRoot[:]}))
	copied := beaconState.Copy()
	require.NoError(t, copied.SetSlot(1))
	proposerIdx, err := helpers.BeaconProposerIndex(ctx, copied)
	require.NoError(t, err)

	msg := util.NewBeaconBlockBellatrix()
	msg.Block.ParentRoot = bRoot[:]
	msg.Block.Slot = 1
	msg.Block.ProposerIndex = proposerIdx
	msg.Block.Body.ExecutionPayload.Timestamp = uint64(beaconState.GenesisTime().Add(time.Duration(params.BeaconConfig().SecondsPerSlot) * time.Second).Unix())
	msg.Block.Body.ExecutionPayload.GasUsed = 10
	msg.Block.Body.ExecutionPayload.GasLimit = 11
	msg.Block.Body.ExecutionPayload.BlockHash = bytesutil.PadTo([]byte("blockHash"), 32)
	msg.Block.Body.ExecutionPayload.ParentHash = bytesutil.PadTo([]byte("parentHash"), 32)
	msg.Block.Body.ExecutionPayload.Transactions = append(msg.Block.Body.ExecutionPayload.Transactions, []byte("transaction 1"), []byte("transaction 2"))
	setExecutionBlockHash(t, msg.Block.Body.ExecutionPayload)
	msg.Signature, err = signing.ComputeDomainAndSign(beaconState, 0, msg.Block, params.BeaconConfig().DomainBeaconProposer, privKeys[proposerIdx])
	require.NoError(t, err)

	chainService := &mock.ChainService{Genesis: beaconState.GenesisTime(),
		ValidatorsRoot: params.BeaconConfig().GenesisValidatorsRoot,
		DB:             db,
		Optimistic:     true,
		FinalizedCheckPoint: &ethpb.Checkpoint{
			Epoch: 0,
			Root:  make([]byte, 32),
		},
		State: beaconState,
		Root:  bRoot[:],
	}
	r := &Service{
		cfg: &config{
			beaconDB:          db,
			p2p:               p,
			initialSync:       &mockSync.Sync{IsSyncing: false},
			chain:             chainService,
			blockNotifier:     chainService.BlockNotifier(),
			operationNotifier: chainService.OperationNotifier(),
			stateGen:          stateGen,
			clock:             startup.NewClock(chainService.Genesis, chainService.ValidatorsRoot),
		},
		seenBlockCache: lruwrpr.New(10),
		badBlockCache:  lruwrpr.New(10),
	}
	opChannel := make(chan *feed.Event, 1)
	opSub := r.cfg.operationNotifier.OperationFeed().Subscribe(opChannel)
	defer opSub.Unsubscribe()

	buf := new(bytes.Buffer)
	_, err = p.Encoding().EncodeGossip(buf, msg)
	require.NoError(t, err)
	topic := p2p.GossipTypeMapping[reflect.TypeFor[*ethpb.SignedBeaconBlockBellatrix]()]
	genesisValidatorsRoot := r.cfg.clock.GenesisValidatorsRoot()
	BellatrixDigest, err := signing.ComputeForkDigest(params.BeaconConfig().BellatrixForkVersion, genesisValidatorsRoot[:])
	require.NoError(t, err)
	topic = r.addDigestToTopic(topic, BellatrixDigest)
	m := &pubsub.Message{
		Message: &pubsubpb.Message{
			Data:  buf.Bytes(),
			Topic: &topic,
		},
	}

	res, err := r.validateBeaconBlockPubSub(ctx, "", m)
	require.NoError(t, err)
	result := res == pubsub.ValidationAccept
	assert.Equal(t, true, result)

	blockGossipFound := false
	select {
	case event := <-opChannel:
		if event.Type == opfeed.BlockGossipReceived {
			blockGossipFound = true
		}
	default:
		// this case is needed, otherwise the test will never finish
	}
	assert.Equal(t, true, blockGossipFound, "BlockGossipReceived event should be sent")
}

func Test_getBlockFields(t *testing.T) {
	hook := logTest.NewGlobal()

	// Nil
	log.WithFields(getBlockFields(nil)).Info("nil block")
	// Good block
	b := util.NewBeaconBlockBellatrix()
	wb, err := blocks.NewSignedBeaconBlock(b)
	require.NoError(t, err)
	log.WithFields(getBlockFields(wb)).Info("bad block")

	require.LogsContain(t, hook, "nil block")
	require.LogsContain(t, hook, "bad block")
}

func Test_validateDenebBeaconBlock(t *testing.T) {
	bb := util.NewBeaconBlockBellatrix()
	b, err := blocks.NewSignedBeaconBlock(bb)
	require.NoError(t, err)
	require.NoError(t, validateDenebBeaconBlock(b.Block()))

	bd := util.NewBeaconBlockDeneb()
	bd.Block.Body.BlobKzgCommitments = make([][]byte, 7)
	bdb, err := blocks.NewSignedBeaconBlock(bd)
	require.NoError(t, err)
	require.ErrorIs(t, validateDenebBeaconBlock(bdb.Block()), errRejectCommitmentLen)
}

func TestDetectAndBroadcastEquivocation(t *testing.T) {
	ctx := t.Context()
	p := p2ptest.NewTestP2P(t)
	beaconState, privKeys := util.DeterministicGenesisState(t, 100)

	t.Run("no equivocation", func(t *testing.T) {
		block := util.NewBeaconBlock()
		block.Block.Slot = 1
		block.Block.ProposerIndex = 0

		sig, err := signing.ComputeDomainAndSign(beaconState, 0, block.Block, params.BeaconConfig().DomainBeaconProposer, privKeys[0])
		require.NoError(t, err)
		block.Signature = sig

		// Create head block with different slot/proposer
		headBlock := util.NewBeaconBlock()
		headBlock.Block.Slot = 2          // Different slot
		headBlock.Block.ProposerIndex = 1 // Different proposer
		signedHeadBlock, err := blocks.NewSignedBeaconBlock(headBlock)
		require.NoError(t, err)

		chainService := &mock.ChainService{
			State:   beaconState,
			Genesis: time.Now(),
			Block:   signedHeadBlock,
		}

		slashingPool := &slashingsmock.PoolMock{}
		r := &Service{
			cfg: &config{
				p2p:          p,
				chain:        chainService,
				slashingPool: slashingPool,
			},
			seenBlockCache: lruwrpr.New(10),
		}

		signedBlock, err := blocks.NewSignedBeaconBlock(block)
		require.NoError(t, err)

		err = r.detectAndBroadcastEquivocation(ctx, signedBlock, time.Now())
		require.NoError(t, err)
		assert.Equal(t, 0, len(slashingPool.PendingPropSlashings), "Expected no slashings")
	})

	t.Run("equivocation detected", func(t *testing.T) {
		// Create head block
		headBlock := util.NewBeaconBlock()
		headBlock.Block.Slot = 1
		headBlock.Block.ProposerIndex = 0
		headBlock.Block.ParentRoot = bytesutil.PadTo([]byte("parent1"), 32)
		sig1, err := signing.ComputeDomainAndSign(beaconState, 0, headBlock.Block, params.BeaconConfig().DomainBeaconProposer, privKeys[0])
		require.NoError(t, err)
		headBlock.Signature = sig1

		// Create second block with same slot/proposer but different contents
		newBlock := util.NewBeaconBlock()
		newBlock.Block.Slot = 1
		newBlock.Block.ProposerIndex = 0
		newBlock.Block.ParentRoot = bytesutil.PadTo([]byte("parent2"), 32)
		sig2, err := signing.ComputeDomainAndSign(beaconState, 0, newBlock.Block, params.BeaconConfig().DomainBeaconProposer, privKeys[0])
		require.NoError(t, err)
		newBlock.Signature = sig2

		signedHeadBlock, err := blocks.NewSignedBeaconBlock(headBlock)
		require.NoError(t, err)

		slashingPool := &slashingsmock.PoolMock{}
		chainService := &mock.ChainService{
			State:   beaconState,
			Genesis: time.Now(),
			Block:   signedHeadBlock,
		}

		r := &Service{
			cfg: &config{
				p2p:          p,
				chain:        chainService,
				slashingPool: slashingPool,
			},
			seenBlockCache: lruwrpr.New(10),
		}

		signedNewBlock, err := blocks.NewSignedBeaconBlock(newBlock)
		require.NoError(t, err)

		err = r.detectAndBroadcastEquivocation(ctx, signedNewBlock, time.Now())
		require.NoError(t, err)

		// Verify slashing was inserted
		require.Equal(t, 1, len(slashingPool.PendingPropSlashings), "Expected a slashing to be inserted")
		slashing := slashingPool.PendingPropSlashings[0]
		assert.Equal(t, primitives.ValidatorIndex(0), slashing.Header_1.Header.ProposerIndex, "Wrong proposer index")
		assert.Equal(t, primitives.Slot(1), slashing.Header_1.Header.Slot, "Wrong slot")
	})

	t.Run("same signature", func(t *testing.T) {
		// Create block
		block := util.NewBeaconBlock()
		block.Block.Slot = 1
		block.Block.ProposerIndex = 0
		sig, err := signing.ComputeDomainAndSign(beaconState, 0, block.Block, params.BeaconConfig().DomainBeaconProposer, privKeys[0])
		require.NoError(t, err)
		block.Signature = sig

		signedBlock, err := blocks.NewSignedBeaconBlock(block)
		require.NoError(t, err)

		slashingPool := &slashingsmock.PoolMock{}
		chainService := &mock.ChainService{
			State:   beaconState,
			Genesis: time.Now(),
			Block:   signedBlock,
		}

		r := &Service{
			cfg: &config{
				p2p:          p,
				chain:        chainService,
				slashingPool: slashingPool,
			},
			seenBlockCache: lruwrpr.New(10),
		}

		err = r.detectAndBroadcastEquivocation(ctx, signedBlock, time.Now())
		require.NoError(t, err)
		assert.Equal(t, 0, len(slashingPool.PendingPropSlashings), "Expected no slashings for same signature")
	})

	t.Run("head state error", func(t *testing.T) {
		block := util.NewBeaconBlock()
		block.Block.Slot = 1
		block.Block.ProposerIndex = 0
		block.Block.ParentRoot = bytesutil.PadTo([]byte("parent1"), 32)
		sig1, err := signing.ComputeDomainAndSign(beaconState, 0, block.Block, params.BeaconConfig().DomainBeaconProposer, privKeys[0])
		require.NoError(t, err)
		block.Signature = sig1

		headBlock := util.NewBeaconBlock()
		headBlock.Block.Slot = 1                                            // Same slot
		headBlock.Block.ProposerIndex = 0                                   // Same proposer
		headBlock.Block.ParentRoot = bytesutil.PadTo([]byte("parent2"), 32) // Different parent root
		sig2, err := signing.ComputeDomainAndSign(beaconState, 0, headBlock.Block, params.BeaconConfig().DomainBeaconProposer, privKeys[0])
		require.NoError(t, err)
		headBlock.Signature = sig2

		signedBlock, err := blocks.NewSignedBeaconBlock(block)
		require.NoError(t, err)

		signedHeadBlock, err := blocks.NewSignedBeaconBlock(headBlock)
		require.NoError(t, err)

		chainService := &mock.ChainService{
			State:        nil,
			Block:        signedHeadBlock,
			HeadStateErr: errors.New("could not get head state"),
		}

		r := &Service{
			cfg: &config{
				p2p:          p,
				chain:        chainService,
				slashingPool: &slashingsmock.PoolMock{},
			},
			seenBlockCache: lruwrpr.New(10),
		}

		err = r.detectAndBroadcastEquivocation(ctx, signedBlock, time.Now())
		require.ErrorContains(t, "could not get head state", err)
	})
	t.Run("signature verification failure", func(t *testing.T) {
		// Create head block
		headBlock := util.NewBeaconBlock()
		headBlock.Block.Slot = 1
		headBlock.Block.ProposerIndex = 0
		sig1, err := signing.ComputeDomainAndSign(beaconState, 0, headBlock.Block, params.BeaconConfig().DomainBeaconProposer, privKeys[0])
		require.NoError(t, err)
		headBlock.Signature = sig1

		// Create test block with invalid signature
		newBlock := util.NewBeaconBlock()
		newBlock.Block.Slot = 1
		newBlock.Block.ProposerIndex = 0
		newBlock.Block.ParentRoot = bytesutil.PadTo([]byte("different"), 32)
		// generate invalid signature
		invalidSig := make([]byte, 96)
		copy(invalidSig, []byte("invalid signature"))
		newBlock.Signature = invalidSig

		signedHeadBlock, err := blocks.NewSignedBeaconBlock(headBlock)
		require.NoError(t, err)
		signedNewBlock, err := blocks.NewSignedBeaconBlock(newBlock)
		require.NoError(t, err)

		slashingPool := &slashingsmock.PoolMock{}
		chainService := &mock.ChainService{
			State:   beaconState,
			Genesis: time.Now(),
			Block:   signedHeadBlock,
		}

		r := &Service{
			cfg: &config{
				p2p:          p,
				chain:        chainService,
				slashingPool: slashingPool,
			},
			seenBlockCache: lruwrpr.New(10),
		}

		err = r.detectAndBroadcastEquivocation(ctx, signedNewBlock, time.Now())
		require.ErrorIs(t, err, ErrSlashingSignatureFailure)
	})

	t.Run("early equivocation recorded in forkchoice when flag on", func(t *testing.T) {
		resetFn := features.InitWithReset(&features.Flags{TrackEquivocations: true})
		defer resetFn()

		headBlock := util.NewBeaconBlock()
		headBlock.Block.Slot = 1
		headBlock.Block.ProposerIndex = 0
		headBlock.Block.ParentRoot = bytesutil.PadTo([]byte("parent1"), 32)
		sig1, err := signing.ComputeDomainAndSign(beaconState, 0, headBlock.Block, params.BeaconConfig().DomainBeaconProposer, privKeys[0])
		require.NoError(t, err)
		headBlock.Signature = sig1

		newBlock := util.NewBeaconBlock()
		newBlock.Block.Slot = 1
		newBlock.Block.ProposerIndex = 0
		newBlock.Block.ParentRoot = bytesutil.PadTo([]byte("parent2"), 32)
		sig2, err := signing.ComputeDomainAndSign(beaconState, 0, newBlock.Block, params.BeaconConfig().DomainBeaconProposer, privKeys[0])
		require.NoError(t, err)
		newBlock.Signature = sig2

		signedHeadBlock, err := blocks.NewSignedBeaconBlock(headBlock)
		require.NoError(t, err)
		signedNewBlock, err := blocks.NewSignedBeaconBlock(newBlock)
		require.NoError(t, err)

		genesis := time.Now()
		chainService := &mock.ChainService{
			State:   beaconState,
			Genesis: genesis,
			Block:   signedHeadBlock,
		}

		r := &Service{
			cfg: &config{
				p2p:          p,
				chain:        chainService,
				slashingPool: &slashingsmock.PoolMock{},
				clock:        startup.NewClock(genesis, chainService.ValidatorsRoot),
			},
			seenBlockCache: lruwrpr.New(10),
		}

		slotStart, err := slots.StartTime(genesis, 1)
		require.NoError(t, err)
		require.NoError(t, r.detectAndBroadcastEquivocation(ctx, signedNewBlock, slotStart))

		expectedRoot, err := signedNewBlock.Block().HashTreeRoot()
		require.NoError(t, err)
		key := mock.EquivocationKey{Slot: 1, Proposer: 0}
		recorded := chainService.RecordedEquivocations[key]
		require.Equal(t, 1, len(recorded))
		require.Equal(t, expectedRoot, recorded[0])
	})

	t.Run("late equivocation not recorded when flag on", func(t *testing.T) {
		resetFn := features.InitWithReset(&features.Flags{TrackEquivocations: true})
		defer resetFn()

		headBlock := util.NewBeaconBlock()
		headBlock.Block.Slot = 1
		headBlock.Block.ProposerIndex = 0
		headBlock.Block.ParentRoot = bytesutil.PadTo([]byte("parent1"), 32)
		sig1, err := signing.ComputeDomainAndSign(beaconState, 0, headBlock.Block, params.BeaconConfig().DomainBeaconProposer, privKeys[0])
		require.NoError(t, err)
		headBlock.Signature = sig1

		newBlock := util.NewBeaconBlock()
		newBlock.Block.Slot = 1
		newBlock.Block.ProposerIndex = 0
		newBlock.Block.ParentRoot = bytesutil.PadTo([]byte("parent2"), 32)
		sig2, err := signing.ComputeDomainAndSign(beaconState, 0, newBlock.Block, params.BeaconConfig().DomainBeaconProposer, privKeys[0])
		require.NoError(t, err)
		newBlock.Signature = sig2

		signedHeadBlock, err := blocks.NewSignedBeaconBlock(headBlock)
		require.NoError(t, err)
		signedNewBlock, err := blocks.NewSignedBeaconBlock(newBlock)
		require.NoError(t, err)

		genesis := time.Now()
		chainService := &mock.ChainService{
			State:   beaconState,
			Genesis: genesis,
			Block:   signedHeadBlock,
		}

		r := &Service{
			cfg: &config{
				p2p:          p,
				chain:        chainService,
				slashingPool: &slashingsmock.PoolMock{},
				clock:        startup.NewClock(genesis, chainService.ValidatorsRoot),
			},
			seenBlockCache: lruwrpr.New(10),
		}

		slotStart, err := slots.StartTime(genesis, 1)
		require.NoError(t, err)
		// Past the early deadline (75% of slot at default mainnet config).
		lateReceived := slotStart.Add(time.Duration(params.BeaconConfig().SecondsPerSlot) * time.Second)
		require.NoError(t, r.detectAndBroadcastEquivocation(ctx, signedNewBlock, lateReceived))

		require.Equal(t, 0, len(chainService.RecordedEquivocations))
	})

	t.Run("equivocation received before slot start not recorded when flag on", func(t *testing.T) {
		resetFn := features.InitWithReset(&features.Flags{TrackEquivocations: true})
		defer resetFn()

		headBlock := util.NewBeaconBlock()
		headBlock.Block.Slot = 1
		headBlock.Block.ProposerIndex = 0
		headBlock.Block.ParentRoot = bytesutil.PadTo([]byte("parent1"), 32)
		sig1, err := signing.ComputeDomainAndSign(beaconState, 0, headBlock.Block, params.BeaconConfig().DomainBeaconProposer, privKeys[0])
		require.NoError(t, err)
		headBlock.Signature = sig1

		newBlock := util.NewBeaconBlock()
		newBlock.Block.Slot = 1
		newBlock.Block.ProposerIndex = 0
		newBlock.Block.ParentRoot = bytesutil.PadTo([]byte("parent2"), 32)
		sig2, err := signing.ComputeDomainAndSign(beaconState, 0, newBlock.Block, params.BeaconConfig().DomainBeaconProposer, privKeys[0])
		require.NoError(t, err)
		newBlock.Signature = sig2

		signedHeadBlock, err := blocks.NewSignedBeaconBlock(headBlock)
		require.NoError(t, err)
		signedNewBlock, err := blocks.NewSignedBeaconBlock(newBlock)
		require.NoError(t, err)

		genesis := time.Now()
		chainService := &mock.ChainService{
			State:   beaconState,
			Genesis: genesis,
			Block:   signedHeadBlock,
		}

		r := &Service{
			cfg: &config{
				p2p:          p,
				chain:        chainService,
				slashingPool: &slashingsmock.PoolMock{},
				clock:        startup.NewClock(genesis, chainService.ValidatorsRoot),
			},
			seenBlockCache: lruwrpr.New(10),
		}

		slotStart, err := slots.StartTime(genesis, 1)
		require.NoError(t, err)
		earlyReceived := slotStart.Add(-time.Second)
		require.NoError(t, r.detectAndBroadcastEquivocation(ctx, signedNewBlock, earlyReceived))

		require.Equal(t, 0, len(chainService.RecordedEquivocations))
	})
}

func TestBlockVerifyingState_SameEpochAsParent(t *testing.T) {
	ctx := t.Context()
	db := dbtest.SetupDB(t)

	// Create a genesis state
	beaconState, _ := util.DeterministicGenesisState(t, 100)

	// Create parent block at slot 1
	parentBlock := util.NewBeaconBlock()
	parentBlock.Block.Slot = 1
	util.SaveBlock(t, ctx, db, parentBlock)
	parentRoot, err := parentBlock.Block.HashTreeRoot()
	require.NoError(t, err)

	// Save parent state at slot 1 (epoch 0)
	parentState := beaconState.Copy()
	require.NoError(t, parentState.SetSlot(1))
	require.NoError(t, db.SaveState(ctx, parentState, parentRoot))
	require.NoError(t, db.SaveStateSummary(ctx, &ethpb.StateSummary{Root: parentRoot[:]}))

	// Create a different head block at a later epoch
	headBlock := util.NewBeaconBlock()
	headBlock.Block.Slot = 40                  // Different epoch (epoch 1)
	headBlock.Block.ParentRoot = parentRoot[:] // Head descends from parent
	util.SaveBlock(t, ctx, db, headBlock)
	headRoot, err := headBlock.Block.HashTreeRoot()
	require.NoError(t, err)

	headState := beaconState.Copy()
	require.NoError(t, headState.SetSlot(40))
	require.NoError(t, db.SaveState(ctx, headState, headRoot))

	// Create a block at slot 2 (same epoch 0 as parent)
	block := util.NewBeaconBlock()
	block.Block.Slot = 2
	block.Block.ParentRoot = parentRoot[:]
	signedBlock, err := blocks.NewSignedBeaconBlock(block)
	require.NoError(t, err)

	forkchoiceStore := doublylinkedtree.New()
	stateGen := stategen.New(db, forkchoiceStore)

	// Insert parent block into forkchoice
	signedParentBlock, err := blocks.NewSignedBeaconBlock(parentBlock)
	require.NoError(t, err)
	roParentBlock, err := blocks.NewROBlockWithRoot(signedParentBlock, parentRoot)
	require.NoError(t, err)
	require.NoError(t, forkchoiceStore.InsertNode(ctx, parentState, roParentBlock))

	// Insert head block into forkchoice
	signedHeadBlock, err := blocks.NewSignedBeaconBlock(headBlock)
	require.NoError(t, err)
	roHeadBlock, err := blocks.NewROBlockWithRoot(signedHeadBlock, headRoot)
	require.NoError(t, err)
	require.NoError(t, forkchoiceStore.InsertNode(ctx, headState, roHeadBlock))

	headSlot := primitives.Slot(40)
	chainService := &mock.ChainService{
		DB:           db,
		Root:         headRoot[:],
		MockHeadSlot: &headSlot,
		State:        parentState, // GetBlockPreState returns this for the parent block
		FinalizedCheckPoint: &ethpb.Checkpoint{
			Epoch: 0,
			Root:  parentRoot[:],
		},
		ForkChoiceStore: forkchoiceStore,
	}

	r := &Service{
		cfg: &config{
			beaconDB: db,
			chain:    chainService,
			stateGen: stateGen,
		},
	}

	// Call blockVerifyingState - should return parent state without processing
	result, err := r.blockVerifyingState(ctx, signedBlock)
	require.NoError(t, err)
	require.NotNil(t, result)

	// Verify that the returned state is at slot 1 (parent state slot)
	// This confirms that the branch at line 361 was taken (returning parentState directly)
	assert.Equal(t, primitives.Slot(1), result.Slot())
}

func TestValidateBeaconBlockPubSub_GloasDeposits(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.FuluForkEpoch = 0
	cfg.GloasForkEpoch = 0
	params.OverrideBeaconConfig(cfg)

	proof := make([][]byte, 33)
	for i := range proof {
		proof[i] = make([]byte, 32)
	}
	deposit := &ethpb.Deposit{
		Proof: proof,
		Data: &ethpb.Deposit_Data{
			PublicKey:             make([]byte, 48),
			WithdrawalCredentials: make([]byte, 32),
			Signature:             make([]byte, 96),
		},
	}

	tests := []struct {
		name     string
		deposits []*ethpb.Deposit
		reject   bool
	}{
		{name: "no deposits", deposits: nil, reject: false},
		{name: "one deposit", deposits: []*ethpb.Deposit{deposit}, reject: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := p2ptest.NewTestP2P(t)
			chainService := &mock.ChainService{Genesis: time.Now()}
			r := &Service{
				cfg: &config{
					p2p:               p,
					beaconDB:          dbtest.SetupDB(t),
					initialSync:       &mockSync.Sync{IsSyncing: false},
					chain:             chainService,
					clock:             startup.NewClock(chainService.Genesis, chainService.ValidatorsRoot),
					blockNotifier:     chainService.BlockNotifier(),
					operationNotifier: chainService.OperationNotifier(),
				},
				chainStarted:        &atomic.Bool{},
				seenBlockCache:      lruwrpr.New(10),
				badBlockCache:       lruwrpr.New(10),
				slotToPendingBlocks: gcache.New(time.Second, 2*time.Second),
				seenPendingBlocks:   make(map[[32]byte]parentLink),
			}

			msg := util.NewBeaconBlockGloas()
			// A far-future slot makes a block that passes the deposits check stop at the slot-time IGNORE.
			msg.Block.Slot = 1000
			msg.Block.Body.Deposits = tt.deposits
			buf := new(bytes.Buffer)
			_, err := p.Encoding().EncodeGossip(buf, msg)
			require.NoError(t, err)
			topic := p2p.GossipTypeMapping[reflect.TypeFor[*ethpb.SignedBeaconBlock]()]
			topic = r.addDigestToTopic(topic, r.currentForkDigest())
			m := &pubsub.Message{
				Message: &pubsubpb.Message{
					Data:  buf.Bytes(),
					Topic: &topic,
				},
			}

			res, err := r.validateBeaconBlockPubSub(t.Context(), "", m)
			if tt.reject {
				// The Gloas deposits list has a limit of 0, so the block is already rejected when decoding.
				require.ErrorContains(t, "c.Deposits has 1 elements, ssz-max is 0", err)
				require.Equal(t, pubsub.ValidationReject, res)
				return
			}
			require.NoError(t, err)
			require.Equal(t, pubsub.ValidationIgnore, res)
		})
	}
}

func TestIsExpectedProposer(t *testing.T) {
	fuluState, _ := util.DeterministicGenesisStateFulu(t, 64)
	electraState, _ := util.DeterministicGenesisStateElectra(t, 64)

	slotsPerEpoch := params.BeaconConfig().SlotsPerEpoch
	expectedAt := func(t *testing.T, slot primitives.Slot) primitives.ValidatorIndex {
		proposer, err := helpers.BeaconProposerIndexAtSlot(t.Context(), fuluState, slot)
		require.NoError(t, err)
		return proposer
	}

	for _, tc := range []struct {
		expected bool
		useFulu  bool
		proposer func(t *testing.T, slot primitives.Slot) primitives.ValidatorIndex
		slot     primitives.Slot
		name     string
	}{
		{
			name:     "expected proposer in the head epoch",
			useFulu:  true,
			slot:     1,
			proposer: expectedAt,
			expected: true,
		},
		{
			name:     "expected proposer in the next epoch",
			useFulu:  true,
			slot:     slotsPerEpoch + 1,
			proposer: expectedAt,
			expected: true,
		},
		{
			name:    "other proposer",
			useFulu: true,
			slot:    1,
			proposer: func(t *testing.T, slot primitives.Slot) primitives.ValidatorIndex {
				return (expectedAt(t, slot) + 1) % 64
			},
			expected: false,
		},
		{
			name:     "beyond the lookahead",
			useFulu:  true,
			slot:     2*slotsPerEpoch + 1,
			proposer: func(*testing.T, primitives.Slot) primitives.ValidatorIndex { return 0 },
			expected: false,
		},
		{
			name:     "pre-Fulu head state",
			useFulu:  false,
			slot:     1,
			proposer: expectedAt,
			expected: false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			headState := electraState
			if tc.useFulu {
				headState = fuluState
			}

			s := &Service{cfg: &config{chain: &mock.ChainService{State: headState}}}

			blk := util.NewBeaconBlock()
			blk.Block.Slot = tc.slot
			blk.Block.ProposerIndex = tc.proposer(t, tc.slot)
			signed, err := blocks.NewSignedBeaconBlock(blk)
			require.NoError(t, err)

			require.Equal(t, tc.expected, s.isExpectedProposer(t.Context(), signed))
		})
	}
}

func setExecutionBlockHash(t *testing.T, p *enginev1.ExecutionPayload) {
	payload, err := blocks.WrappedExecutionPayload(p)
	require.NoError(t, err)
	h, err := blockhash.Compute(payload, nil, nil)
	require.NoError(t, err)
	p.BlockHash = h[:]
}

func TestValidateExecutionBlockHash(t *testing.T) {
	msg := util.NewBeaconBlockBellatrix()
	msg.Block.Body.ExecutionPayload.GasLimit = 11
	msg.Block.Body.ExecutionPayload.Transactions = [][]byte{[]byte("transaction 1")}
	setExecutionBlockHash(t, msg.Block.Body.ExecutionPayload)
	blk, err := blocks.NewBeaconBlock(msg.Block)
	require.NoError(t, err)
	require.NoError(t, validateExecutionBlockHash(blk))

	msg.Block.Body.ExecutionPayload.GasUsed = 1
	blk, err = blocks.NewBeaconBlock(msg.Block)
	require.NoError(t, err)
	require.ErrorIs(t, validateExecutionBlockHash(blk), blockhash.ErrMismatch)

	resetCfg := features.InitWithReset(&features.Flags{DisableGossipBlockHashCheck: true})
	defer resetCfg()
	require.NoError(t, validateExecutionBlockHash(blk))
}
