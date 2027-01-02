package p2p

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"math/big"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/OffchainLabs/go-bitfield"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/cache"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/peerdas"
	testDB "github.com/OffchainLabs/prysm/v7/beacon-chain/db/testing"
	testp2p "github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/testing"
	"github.com/OffchainLabs/prysm/v7/cmd/beacon-chain/flags"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/consensus-types/wrapper"
	ecdsaprysm "github.com/OffchainLabs/prysm/v7/crypto/ecdsa"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/ethereum/go-ethereum/p2p/discover"
	"github.com/ethereum/go-ethereum/p2p/enode"
	"github.com/ethereum/go-ethereum/p2p/enr"
	"github.com/libp2p/go-libp2p/core/crypto"
	"github.com/libp2p/go-libp2p/core/peer"
	"google.golang.org/protobuf/proto"
)

func izarTestConfig(t *testing.T) *params.BeaconChainConfig {
	params.SetupTestConfigCleanup(t)
	cfg := params.MainnetConfig()
	cfg.FuluForkEpoch = cfg.ElectraForkEpoch + 4096*2
	cfg.GloasForkEpoch = cfg.FuluForkEpoch + 8
	cfg.HezeForkEpoch = cfg.GloasForkEpoch + 8
	cfg.IzarForkEpoch = cfg.HezeForkEpoch + 8
	params.OverrideBeaconConfig(cfg)
	return params.BeaconConfig()
}

func izarTestNodeID(t *testing.T) enode.ID {
	db, err := enode.OpenDB("")
	require.NoError(t, err)
	t.Cleanup(db.Close)
	priv, _, err := crypto.GenerateSecp256k1Key(rand.Reader)
	require.NoError(t, err)
	key, err := ecdsaprysm.ConvertFromInterfacePrivKey(priv)
	require.NoError(t, err)
	return enode.NewLocalNode(db, key).ID()
}

func TestGossipTopicMappings_Izar(t *testing.T) {
	cfg := izarTestConfig(t)
	for _, tt := range []struct {
		topic  string
		before proto.Message
		izar   proto.Message
	}{
		{BlockSubnetTopicFormat, &ethpb.SignedBeaconBlockHeze{}, &ethpb.SignedBeaconBlockIzar{}},
		{AttestationSubnetTopicFormat, &ethpb.SingleAttestation{}, &ethpb.SingleAttestationIzar{}},
		{AttesterSlashingSubnetTopicFormat, &ethpb.AttesterSlashingElectra{}, &ethpb.AttesterSlashingIzar{}},
		{ProposerSlashingSubnetTopicFormat, &ethpb.ProposerSlashing{}, &ethpb.ProposerSlashingIzar{}},
		{ExecutionPayloadEnvelopeTopicFormat, &ethpb.SignedExecutionPayloadEnvelopeHeze{}, &ethpb.SignedExecutionPayloadEnvelopeIzar{}},
		{ExecutionPayloadBidTopicFormat, &ethpb.SignedExecutionPayloadBid{}, &ethpb.SignedExecutionPayloadBidIzar{}},
		{PayloadAttestationMessageTopicFormat, &ethpb.PayloadAttestationMessage{}, &ethpb.PayloadAttestationMessageIzar{}},
		{SignedProposerPreferencesTopicFormat, &ethpb.SignedProposerPreferences{}, &ethpb.SignedProposerPreferencesIzar{}},
	} {
		t.Run(tt.topic, func(t *testing.T) {
			require.Equal(t, reflect.TypeOf(tt.before), reflect.TypeOf(GossipTopicMappings(tt.topic, cfg.IzarForkEpoch-1)))
			require.Equal(t, reflect.TypeOf(tt.izar), reflect.TypeOf(GossipTopicMappings(tt.topic, cfg.IzarForkEpoch)))
			require.Equal(t, tt.topic, GossipTypeMapping[reflect.TypeOf(tt.izar)])
		})
	}
}

func TestTopicFromMessage_Izar(t *testing.T) {
	cfg := izarTestConfig(t)

	topic, err := TopicFromMessage(MetadataMessageName, cfg.IzarForkEpoch-1)
	require.NoError(t, err)
	require.Equal(t, RPCMetaDataTopicV3, topic)

	topic, err = TopicFromMessage(MetadataMessageName, cfg.IzarForkEpoch)
	require.NoError(t, err)
	require.Equal(t, RPCMetaDataTopicV4, topic)
	require.Equal(t, "/eth2/beacon_chain/req/metadata/4", topic)

	topic, err = TopicFromMessage(StatusMessageName, cfg.IzarForkEpoch)
	require.NoError(t, err)
	require.Equal(t, RPCStatusTopicV2, topic)

	_, message, version, err := TopicDeconstructor(RPCMetaDataTopicV4)
	require.NoError(t, err)
	require.Equal(t, MetadataMessageName, message)
	require.Equal(t, SchemaVersionV4, version)
	require.NoError(t, VerifyTopicMapping(RPCMetaDataTopicV4, new(any)))
}

func TestAllTopics_Izar(t *testing.T) {
	cfg := izarTestConfig(t)
	s := &Service{}
	tops := map[string]struct{}{}
	for _, top := range s.allTopicStrings() {
		tops[top] = struct{}{}
	}
	heze, izar := params.ForkDigest(cfg.HezeForkEpoch), params.ForkDigest(cfg.IzarForkEpoch)
	require.NotEqual(t, heze, izar)
	plain := func(digest [4]byte, message string) string {
		return newTopic(0, cfg.FarFutureEpoch, digest, message).String()
	}
	subnet := func(digest [4]byte, message string, id uint64) string {
		return newSubnetTopic(0, cfg.FarFutureEpoch, digest, message, id).String()
	}

	removed := []string{
		GossipAggregateAndProofMessage,
		GossipExitMessage,
		GossipContributionAndProofMessage,
		GossipBlsToExecutionChangeMessage,
		GossipLightClientOptimisticUpdateMessage,
		GossipLightClientFinalityUpdateMessage,
	}
	for _, message := range removed {
		_, ok := tops[plain(heze, message)]
		require.Equal(t, true, ok, "missing before Izar: %s", message)
		_, ok = tops[plain(izar, message)]
		require.Equal(t, false, ok, "still present at Izar: %s", message)
	}

	kept := []string{
		GossipBlockMessage,
		GossipProposerSlashingMessage,
		GossipAttesterSlashingMessage,
		GossipPayloadAttestationMessageMessage,
		GossipExecutionPayloadEnvelopeMessage,
		GossipExecutionPayloadBidMessage,
		GossipSignedProposerPreferencesMessage,
	}
	for _, message := range kept {
		_, ok := tops[plain(izar, message)]
		require.Equal(t, true, ok, "missing at Izar: %s", message)
	}

	_, ok := tops[subnet(heze, GossipAttestationMessage, cfg.AttestationSubnetCount-1)]
	require.Equal(t, true, ok)
	_, ok = tops[subnet(izar, GossipAttestationMessage, 0)]
	require.Equal(t, true, ok)
	_, ok = tops[subnet(izar, GossipAttestationMessage, 1)]
	require.Equal(t, false, ok)

	_, ok = tops[subnet(heze, GossipSyncCommitteeMessage, cfg.SyncCommitteeSubnetCount-1)]
	require.Equal(t, true, ok)
	_, ok = tops[subnet(izar, GossipSyncCommitteeMessage, 0)]
	require.Equal(t, false, ok)

	_, ok = tops[subnet(izar, GossipDataColumnSidecarMessage, cfg.DataColumnSidecarSubnetCount-1)]
	require.Equal(t, true, ok)
}

func TestComputeSubscribedSubnets_Izar(t *testing.T) {
	cfg := izarTestConfig(t)
	id := izarTestNodeID(t)

	before, err := computeSubscribedSubnets(id, cfg.IzarForkEpoch-1)
	require.NoError(t, err)
	require.Equal(t, cfg.SubnetsPerNode, uint64(len(before)))
	require.Equal(t, (before[0]+1)%cfg.AttestationSubnetCount, before[1])

	after, err := computeSubscribedSubnets(id, cfg.IzarForkEpoch)
	require.NoError(t, err)
	require.DeepEqual(t, []uint64{0}, after)

	gFlags := new(flags.GlobalFlags)
	gFlags.SubscribeToAllSubnets = true
	flags.Init(gFlags)
	defer flags.Init(new(flags.GlobalFlags))

	all, err := computeSubscribedSubnets(id, cfg.IzarForkEpoch-1)
	require.NoError(t, err)
	require.Equal(t, cfg.AttestationSubnetCount, uint64(len(all)))
	all, err = computeSubscribedSubnets(id, cfg.IzarForkEpoch)
	require.NoError(t, err)
	require.DeepEqual(t, []uint64{0}, all)
}

func TestComputeSubscriptionExpirationTime_Izar(t *testing.T) {
	cfg := izarTestConfig(t)
	id := izarTestNodeID(t)
	for _, epoch := range []primitives.Epoch{cfg.IzarForkEpoch, cfg.IzarForkEpoch + 1} {
		remaining := computeSubscriptionExpirationTime(id, epoch)
		require.Equal(t, true, remaining > 0)
		require.Equal(t, true, remaining <= params.EpochsDuration(primitives.Epoch(cfg.EpochsPerSubnetSubscription), cfg))
	}
	require.Equal(t, computeSubscriptionExpirationTime(id, cfg.IzarForkEpoch-1), computeSubscriptionExpirationTime(id, cfg.IzarForkEpoch)+params.EpochsDuration(1, cfg))
}

func TestInitializePersistentSubnets_RedrawnAtIzar(t *testing.T) {
	cfg := izarTestConfig(t)
	cache.SubnetIDs.EmptyAllCaches()
	defer cache.SubnetIDs.EmptyAllCaches()
	id := izarTestNodeID(t)

	require.NoError(t, initializePersistentSubnets(id, cfg.IzarForkEpoch-1))
	before, ok, expiry := cache.SubnetIDs.GetPersistentSubnets()
	require.Equal(t, true, ok)
	require.Equal(t, 2, len(before))
	require.Equal(t, true, expiry.After(time.Now()))

	require.NoError(t, initializePersistentSubnets(id, cfg.IzarForkEpoch-1))
	unchanged, _, sameExpiry := cache.SubnetIDs.GetPersistentSubnets()
	require.DeepEqual(t, before, unchanged)
	require.Equal(t, expiry, sameExpiry)

	require.NoError(t, initializePersistentSubnets(id, cfg.IzarForkEpoch))
	after, ok, _ := cache.SubnetIDs.GetPersistentSubnets()
	require.Equal(t, true, ok)
	require.DeepEqual(t, []uint64{0}, after)

	cache.SubnetIDs.EmptyAllCaches()
	cache.SubnetIDs.AddPersistentCommittee([]uint64{cfg.AttestationSubnetCountIzar}, time.Hour)
	require.NoError(t, initializePersistentSubnets(id, cfg.IzarForkEpoch))
	redrawn, _, _ := cache.SubnetIDs.GetPersistentSubnets()
	require.DeepEqual(t, []uint64{0}, redrawn)
}

func TestAttestationSubnetScoring_Izar(t *testing.T) {
	cfg := izarTestConfig(t)
	slotsPerEpoch := uint64(cfg.SlotsPerEpoch)
	require.Equal(t, cfg.AttestationSubnetCount*slotsPerEpoch*gossipSubD/2, minActiveValidatorsForAttSubnetScoring(cfg.AttestationSubnetCount))
	require.Equal(t, slotsPerEpoch*gossipSubD/2, minActiveValidatorsForAttSubnetScoring(cfg.AttestationSubnetCountIzar))

	const attesters = 6144
	require.Equal(t, true, defaultAggregateSubnetTopicParams(attesters, cfg.AttestationSubnetCount) == nil)
	one := defaultAggregateSubnetTopicParams(attesters, cfg.AttestationSubnetCountIzar)
	require.NotNil(t, one)
	require.Equal(t, float64(attestationTotalWeight), one.TopicWeight)
	many := defaultAggregateSubnetTopicParams(1_000_000, cfg.AttestationSubnetCount)
	require.NotNil(t, many)
	require.Equal(t, float64(attestationTotalWeight)/float64(cfg.AttestationSubnetCount), many.TopicWeight)
}

func TestComputeSubscribedSubnet_IzarMatchesSpec(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.IzarForkEpoch = 100
	cfg.AttestationSubnetCountIzar = 8
	cfg.SubnetsPerNodeIzar = 3
	cfg.AttestationSubnetExtraBits = 1
	params.OverrideBeaconConfig(cfg)
	cfg = params.BeaconConfig()

	const prefixBits = 4
	require.Equal(t, uint64(prefixBits), cfg.AttestationSubnetPrefixBitsAtEpoch(cfg.IzarForkEpoch))
	for i := range 16 {
		id := enode.ID(sha256.Sum256([]byte{byte(i)}))
		for _, epoch := range []primitives.Epoch{cfg.IzarForkEpoch, cfg.IzarForkEpoch + 300} {
			num := new(big.Int).SetBytes(id[:])
			prefix := new(big.Int).Rsh(num, uint(cfg.NodeIdBits-prefixBits)).Uint64()
			offset := new(big.Int).Mod(num, new(big.Int).SetUint64(cfg.EpochsPerSubnetSubscription)).Uint64()
			var seedInput [8]byte
			binary.LittleEndian.PutUint64(seedInput[:], (uint64(epoch)+offset)/cfg.EpochsPerSubnetSubscription)
			permutated, err := helpers.ComputeShuffledIndex(primitives.ValidatorIndex(prefix), 1<<prefixBits, sha256.Sum256(seedInput[:]), true)
			require.NoError(t, err)

			got, err := computeSubscribedSubnets(id, epoch)
			require.NoError(t, err)
			require.Equal(t, 3, len(got))
			for index, subnet := range got {
				require.Equal(t, (uint64(permutated)+uint64(index))%8, subnet)
			}
		}
	}
}

func TestTopicScoreParams_AttestationSubnetCountOfDigest(t *testing.T) {
	cfg := izarTestConfig(t)
	epochDuration := params.EpochsDuration(1, cfg)
	beforeFork := time.Now().Add(-time.Duration(cfg.IzarForkEpoch-1) * epochDuration)
	afterFork := time.Now().Add(-time.Duration(cfg.IzarForkEpoch+1) * epochDuration)
	hezeTopic := newSubnetTopic(0, cfg.FarFutureEpoch, params.ForkDigest(cfg.HezeForkEpoch), GossipAttestationMessage, 3).String()
	unknownDigestTopic := newSubnetTopic(0, cfg.FarFutureEpoch, [4]byte{0xde, 0xad, 0xbe, 0xef}, GossipAttestationMessage, 0).String()
	izarTopic := newSubnetTopic(0, cfg.FarFutureEpoch, params.ForkDigest(cfg.IzarForkEpoch), GossipAttestationMessage, 0).String()

	require.Equal(t, cfg.AttestationSubnetCount, (&Service{genesisTime: beforeFork}).attestationSubnetCount())
	require.Equal(t, cfg.AttestationSubnetCountIzar, (&Service{genesisTime: afterFork}).attestationSubnetCount())

	// Enough attesters to score one subnet, too few to score sixty four.
	const attesters = 6144
	for _, genesis := range []time.Time{beforeFork, afterFork} {
		s := &Service{genesisTime: genesis, activeValidatorCount: attesters}
		scored, err := s.topicScoreParams(izarTopic)
		require.NoError(t, err)
		require.NotNil(t, scored)
		require.Equal(t, float64(attestationTotalWeight), scored.TopicWeight)

		unscored, err := s.topicScoreParams(hezeTopic)
		require.NoError(t, err)
		require.Equal(t, true, unscored == nil)

		byWallClock, err := s.topicScoreParams(unknownDigestTopic)
		require.NoError(t, err)
		require.Equal(t, genesis.Equal(afterFork), byWallClock != nil)
	}
}

func TestRefreshSubnetRecordIzar(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cache.SubnetIDs.EmptyAllCaches()
	defer cache.SubnetIDs.EmptyAllCaches()
	cfg := params.BeaconConfig().Copy()
	cfg.AltairForkEpoch, cfg.FuluForkEpoch, cfg.IzarForkEpoch = 0, 0, 100
	params.OverrideBeaconConfig(cfg)
	custodyGroupCount := params.BeaconConfig().CustodyRequirement

	keyBytes := make([]byte, 32)
	for i := range keyBytes {
		keyBytes[i] = byte(i)
	}
	unmarshalled, err := crypto.UnmarshalSecp256k1PrivateKey(keyBytes)
	require.NoError(t, err)
	privateKey, err := ecdsaprysm.ConvertFromInterfacePrivKey(unmarshalled)
	require.NoError(t, err)

	var pings atomic.Int32
	p2p := testp2p.NewTestP2P(t)
	createAndConnectPeer(t, p2p, 1)
	service := &Service{
		pingMethod: func(context.Context, peer.ID) error {
			pings.Add(1)
			return nil
		},
		cfg:                   &Config{UDPPort: 0, DB: testDB.SetupDB(t)},
		peers:                 p2p.Peers(),
		genesisTime:           time.Now(),
		genesisValidatorsRoot: bytesutil.PadTo([]byte{'A'}, 32),
		ctx:                   t.Context(),
		custodyInfoSet:        make(chan struct{}),
		custodyInfo:           &custodyInfo{groupCount: custodyGroupCount},
	}
	close(service.custodyInfoSet)
	listener, err := newListener(func(localNode *enode.LocalNode) (*discover.UDPv5, error) {
		return service.createListener(nil, privateKey, localNode)
	})
	require.NoError(t, err)
	defer listener.Close()
	service.dv5Listener = listener

	// A record and a metadata from before the fork that already hold the Izar values.
	attnets := bitfield.NewBitvector64()
	attnets.SetBitAt(0, true)
	syncnets := bitfield.NewBitvector4()
	syncnets.SetBitAt(1, true)
	service.metaData = wrapper.WrappedMetadataV0(&ethpb.MetaDataV0{SeqNumber: 4})
	require.NoError(t, service.updateSubnetRecordWithMetadataV3(attnets, syncnets, custodyGroupCount))
	require.Equal(t, version.Fulu, service.metaData.Version())
	record := func() *enr.Record { return service.dv5Listener.Self().Record() }
	hasSyncnets := func() bool {
		var inRecord bitfield.Bitvector4
		return record().Load(enr.WithEntry(syncCommsSubnetEnrKey, &inRecord)) == nil
	}
	require.Equal(t, true, hasSyncnets())

	service.refreshSubnetRecordIzar(record(), attnets, true)
	time.Sleep(10 * time.Millisecond)
	require.Equal(t, version.Izar, service.metaData.Version())
	require.Equal(t, uint64(6), service.metaData.SequenceNumber())
	require.DeepEqual(t, attnets, service.metaData.AttnetsBitfield())
	require.Equal(t, custodyGroupCount, service.metaData.CustodyGroupCount())
	require.Equal(t, false, hasSyncnets())
	inRecord, err := attBitvector(record())
	require.NoError(t, err)
	require.DeepEqual(t, attnets, inRecord)
	require.Equal(t, int32(1), pings.Load())

	service.refreshSubnetRecordIzar(record(), attnets, true)
	time.Sleep(10 * time.Millisecond)
	require.Equal(t, uint64(6), service.metaData.SequenceNumber())
	require.Equal(t, int32(1), pings.Load())

	service.refreshSubnetRecordIzar(record(), attnets, false)
	time.Sleep(10 * time.Millisecond)
	require.Equal(t, uint64(7), service.metaData.SequenceNumber())
	require.Equal(t, int32(2), pings.Load())

	service.custodyInfo.groupCount = custodyGroupCount + 1
	service.refreshSubnetRecordIzar(record(), attnets, true)
	time.Sleep(10 * time.Millisecond)
	require.Equal(t, uint64(8), service.metaData.SequenceNumber())
	require.Equal(t, custodyGroupCount+1, service.metaData.CustodyGroupCount())
	inRecordCount, err := peerdas.CustodyGroupCountFromRecord(record())
	require.NoError(t, err)
	require.Equal(t, custodyGroupCount+1, inRecordCount)
	require.Equal(t, int32(3), pings.Load())

	service.metaData = wrapper.WrappedMetadataV3(&ethpb.MetaDataV3{SeqNumber: 8, Attnets: attnets, CustodyGroupCount: custodyGroupCount})
	service.refreshSubnetRecordIzar(record(), attnets, true)
	time.Sleep(10 * time.Millisecond)
	require.Equal(t, uint64(9), service.metaData.SequenceNumber())
	require.Equal(t, custodyGroupCount+1, service.metaData.CustodyGroupCount())

	service.dv5Listener.LocalNode().Set(enr.WithEntry(custodyGroupCountEnrKey, custodyGroupCount))
	service.refreshSubnetRecordIzar(record(), attnets, true)
	time.Sleep(10 * time.Millisecond)
	require.Equal(t, uint64(10), service.metaData.SequenceNumber())
	inRecordCount, err = peerdas.CustodyGroupCountFromRecord(record())
	require.NoError(t, err)
	require.Equal(t, custodyGroupCount+1, inRecordCount)
}
