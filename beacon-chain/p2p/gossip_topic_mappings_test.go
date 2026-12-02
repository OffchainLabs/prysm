package p2p

import (
	"reflect"
	"testing"

	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/assert"
	"google.golang.org/protobuf/proto"
)

func TestMappingHasNoDuplicates(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	m := make(map[reflect.Type]bool)
	for _, v := range gossipTopicMappings {
		if _, ok := m[reflect.TypeOf(v())]; ok {
			t.Errorf("%T is duplicated in the topic mapping", v)
		}
		m[reflect.TypeFor[func() proto.Message]()] = true
	}
}

func TestGossipTopicMappings_LightClientGloas(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.AltairForkEpoch, cfg.BellatrixForkEpoch, cfg.CapellaForkEpoch = 1, 2, 3
	cfg.DenebForkEpoch, cfg.ElectraForkEpoch, cfg.FuluForkEpoch = 4, 5, 6
	cfg.GloasForkEpoch, cfg.HezeForkEpoch = 7, 8
	params.OverrideBeaconConfig(cfg)
	for _, tt := range []struct {
		epoch                primitives.Epoch
		optimistic, finality proto.Message
	}{
		{6, &ethpb.LightClientOptimisticUpdateDeneb{}, &ethpb.LightClientFinalityUpdateElectra{}},
		{7, &ethpb.LightClientOptimisticUpdateGloas{}, &ethpb.LightClientFinalityUpdateGloas{}},
		{8, &ethpb.LightClientOptimisticUpdateGloas{}, &ethpb.LightClientFinalityUpdateGloas{}},
	} {
		for _, msg := range []struct {
			topic string
			want  proto.Message
		}{
			{LightClientOptimisticUpdateTopicFormat, tt.optimistic},
			{LightClientFinalityUpdateTopicFormat, tt.finality},
		} {
			assert.Equal(t, reflect.TypeOf(msg.want), reflect.TypeOf(GossipTopicMappings(msg.topic, tt.epoch)))
			assert.Equal(t, msg.topic, GossipTypeMapping[reflect.TypeOf(msg.want)])
		}
	}
}

func TestGossipTopicMappings_CorrectType(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	bCfg := params.BeaconConfig().Copy()
	altairForkEpoch := primitives.Epoch(100)
	bellatrixForkEpoch := primitives.Epoch(200)
	capellaForkEpoch := primitives.Epoch(300)
	denebForkEpoch := primitives.Epoch(400)
	electraForkEpoch := primitives.Epoch(500)
	fuluForkEpoch := primitives.Epoch(550)
	gloasForkEpoch := primitives.Epoch(600)
	hezeForkEpoch := primitives.Epoch(700)

	bCfg.AltairForkEpoch = altairForkEpoch
	bCfg.BellatrixForkEpoch = bellatrixForkEpoch
	bCfg.CapellaForkEpoch = capellaForkEpoch
	bCfg.DenebForkEpoch = denebForkEpoch
	bCfg.ElectraForkEpoch = electraForkEpoch
	bCfg.GloasForkEpoch = gloasForkEpoch
	bCfg.HezeForkEpoch = hezeForkEpoch
	bCfg.FuluForkEpoch = fuluForkEpoch
	bCfg.ForkVersionSchedule[bytesutil.ToBytes4(bCfg.AltairForkVersion)] = primitives.Epoch(100)
	bCfg.ForkVersionSchedule[bytesutil.ToBytes4(bCfg.BellatrixForkVersion)] = primitives.Epoch(200)
	bCfg.ForkVersionSchedule[bytesutil.ToBytes4(bCfg.CapellaForkVersion)] = primitives.Epoch(300)
	bCfg.ForkVersionSchedule[bytesutil.ToBytes4(bCfg.DenebForkVersion)] = primitives.Epoch(400)
	bCfg.ForkVersionSchedule[bytesutil.ToBytes4(bCfg.ElectraForkVersion)] = primitives.Epoch(500)
	bCfg.ForkVersionSchedule[bytesutil.ToBytes4(bCfg.FuluForkVersion)] = primitives.Epoch(550)
	bCfg.ForkVersionSchedule[bytesutil.ToBytes4(bCfg.GloasForkVersion)] = primitives.Epoch(600)
	bCfg.ForkVersionSchedule[bytesutil.ToBytes4(bCfg.HezeForkVersion)] = primitives.Epoch(700)
	params.OverrideBeaconConfig(bCfg)

	// Phase 0
	pMessage := GossipTopicMappings(BlockSubnetTopicFormat, 0)
	_, ok := pMessage.(*ethpb.SignedBeaconBlock)
	assert.Equal(t, true, ok)
	pMessage = GossipTopicMappings(AttestationSubnetTopicFormat, 0)
	_, ok = pMessage.(*ethpb.Attestation)
	assert.Equal(t, true, ok)
	pMessage = GossipTopicMappings(AttesterSlashingSubnetTopicFormat, 0)
	_, ok = pMessage.(*ethpb.AttesterSlashing)
	assert.Equal(t, true, ok)
	pMessage = GossipTopicMappings(AggregateAndProofSubnetTopicFormat, 0)
	_, ok = pMessage.(*ethpb.SignedAggregateAttestationAndProof)
	assert.Equal(t, true, ok)

	// Altair Fork
	pMessage = GossipTopicMappings(BlockSubnetTopicFormat, altairForkEpoch)
	_, ok = pMessage.(*ethpb.SignedBeaconBlockAltair)
	assert.Equal(t, true, ok)
	pMessage = GossipTopicMappings(AttestationSubnetTopicFormat, altairForkEpoch)
	_, ok = pMessage.(*ethpb.Attestation)
	assert.Equal(t, true, ok)
	pMessage = GossipTopicMappings(AttesterSlashingSubnetTopicFormat, altairForkEpoch)
	_, ok = pMessage.(*ethpb.AttesterSlashing)
	assert.Equal(t, true, ok)
	pMessage = GossipTopicMappings(AggregateAndProofSubnetTopicFormat, altairForkEpoch)
	_, ok = pMessage.(*ethpb.SignedAggregateAttestationAndProof)
	assert.Equal(t, true, ok)
	pMessage = GossipTopicMappings(LightClientOptimisticUpdateTopicFormat, altairForkEpoch)
	_, ok = pMessage.(*ethpb.LightClientOptimisticUpdateAltair)
	assert.Equal(t, true, ok)
	pMessage = GossipTopicMappings(LightClientFinalityUpdateTopicFormat, altairForkEpoch)
	_, ok = pMessage.(*ethpb.LightClientFinalityUpdateAltair)
	assert.Equal(t, true, ok)

	// Bellatrix Fork
	pMessage = GossipTopicMappings(BlockSubnetTopicFormat, bellatrixForkEpoch)
	_, ok = pMessage.(*ethpb.SignedBeaconBlockBellatrix)
	assert.Equal(t, true, ok)
	pMessage = GossipTopicMappings(AttestationSubnetTopicFormat, bellatrixForkEpoch)
	_, ok = pMessage.(*ethpb.Attestation)
	assert.Equal(t, true, ok)
	pMessage = GossipTopicMappings(AttesterSlashingSubnetTopicFormat, bellatrixForkEpoch)
	_, ok = pMessage.(*ethpb.AttesterSlashing)
	assert.Equal(t, true, ok)
	pMessage = GossipTopicMappings(AggregateAndProofSubnetTopicFormat, bellatrixForkEpoch)
	_, ok = pMessage.(*ethpb.SignedAggregateAttestationAndProof)
	assert.Equal(t, true, ok)
	pMessage = GossipTopicMappings(LightClientOptimisticUpdateTopicFormat, bellatrixForkEpoch)
	_, ok = pMessage.(*ethpb.LightClientOptimisticUpdateAltair)
	assert.Equal(t, true, ok)
	pMessage = GossipTopicMappings(LightClientFinalityUpdateTopicFormat, bellatrixForkEpoch)
	_, ok = pMessage.(*ethpb.LightClientFinalityUpdateAltair)
	assert.Equal(t, true, ok)

	// Capella Fork
	pMessage = GossipTopicMappings(BlockSubnetTopicFormat, capellaForkEpoch)
	_, ok = pMessage.(*ethpb.SignedBeaconBlockCapella)
	assert.Equal(t, true, ok)
	pMessage = GossipTopicMappings(AttestationSubnetTopicFormat, capellaForkEpoch)
	_, ok = pMessage.(*ethpb.Attestation)
	assert.Equal(t, true, ok)
	pMessage = GossipTopicMappings(AttesterSlashingSubnetTopicFormat, capellaForkEpoch)
	_, ok = pMessage.(*ethpb.AttesterSlashing)
	assert.Equal(t, true, ok)
	pMessage = GossipTopicMappings(AggregateAndProofSubnetTopicFormat, capellaForkEpoch)
	_, ok = pMessage.(*ethpb.SignedAggregateAttestationAndProof)
	assert.Equal(t, true, ok)
	pMessage = GossipTopicMappings(LightClientOptimisticUpdateTopicFormat, capellaForkEpoch)
	_, ok = pMessage.(*ethpb.LightClientOptimisticUpdateCapella)
	assert.Equal(t, true, ok)
	pMessage = GossipTopicMappings(LightClientFinalityUpdateTopicFormat, capellaForkEpoch)
	_, ok = pMessage.(*ethpb.LightClientFinalityUpdateCapella)
	assert.Equal(t, true, ok)

	// Deneb Fork
	pMessage = GossipTopicMappings(BlockSubnetTopicFormat, denebForkEpoch)
	_, ok = pMessage.(*ethpb.SignedBeaconBlockDeneb)
	assert.Equal(t, true, ok)
	pMessage = GossipTopicMappings(AttestationSubnetTopicFormat, denebForkEpoch)
	_, ok = pMessage.(*ethpb.Attestation)
	assert.Equal(t, true, ok)
	pMessage = GossipTopicMappings(AttesterSlashingSubnetTopicFormat, denebForkEpoch)
	_, ok = pMessage.(*ethpb.AttesterSlashing)
	assert.Equal(t, true, ok)
	pMessage = GossipTopicMappings(AggregateAndProofSubnetTopicFormat, denebForkEpoch)
	_, ok = pMessage.(*ethpb.SignedAggregateAttestationAndProof)
	assert.Equal(t, true, ok)
	pMessage = GossipTopicMappings(LightClientOptimisticUpdateTopicFormat, denebForkEpoch)
	_, ok = pMessage.(*ethpb.LightClientOptimisticUpdateDeneb)
	assert.Equal(t, true, ok)
	pMessage = GossipTopicMappings(LightClientFinalityUpdateTopicFormat, denebForkEpoch)
	_, ok = pMessage.(*ethpb.LightClientFinalityUpdateDeneb)
	assert.Equal(t, true, ok)

	// Electra Fork
	pMessage = GossipTopicMappings(BlockSubnetTopicFormat, electraForkEpoch)
	_, ok = pMessage.(*ethpb.SignedBeaconBlockElectra)
	assert.Equal(t, true, ok)
	pMessage = GossipTopicMappings(AttestationSubnetTopicFormat, electraForkEpoch)
	_, ok = pMessage.(*ethpb.SingleAttestation)
	assert.Equal(t, true, ok)
	pMessage = GossipTopicMappings(AttesterSlashingSubnetTopicFormat, electraForkEpoch)
	_, ok = pMessage.(*ethpb.AttesterSlashingElectra)
	assert.Equal(t, true, ok)
	pMessage = GossipTopicMappings(AggregateAndProofSubnetTopicFormat, electraForkEpoch)
	_, ok = pMessage.(*ethpb.SignedAggregateAttestationAndProofElectra)
	assert.Equal(t, true, ok)
	pMessage = GossipTopicMappings(LightClientOptimisticUpdateTopicFormat, electraForkEpoch)
	_, ok = pMessage.(*ethpb.LightClientOptimisticUpdateDeneb)
	assert.Equal(t, true, ok)
	pMessage = GossipTopicMappings(LightClientFinalityUpdateTopicFormat, electraForkEpoch)
	_, ok = pMessage.(*ethpb.LightClientFinalityUpdateElectra)
	assert.Equal(t, true, ok)

	// Fulu Fork
	pMessage = GossipTopicMappings(BlockSubnetTopicFormat, fuluForkEpoch)
	_, ok = pMessage.(*ethpb.SignedBeaconBlockFulu)
	assert.Equal(t, true, ok)

	// Gloas Fork
	pMessage = GossipTopicMappings(BlockSubnetTopicFormat, gloasForkEpoch)
	_, ok = pMessage.(*ethpb.SignedBeaconBlockGloas)
	assert.Equal(t, true, ok)
	pMessage = GossipTopicMappings(AggregateAndProofSubnetTopicFormat, gloasForkEpoch)
	_, ok = pMessage.(*ethpb.SignedAggregateAttestationAndProofGloas)
	assert.Equal(t, true, ok)
	assert.Equal(t, AggregateAndProofSubnetTopicFormat, GossipTypeMapping[reflect.TypeFor[*ethpb.SignedAggregateAttestationAndProofGloas]()])
	pMessage = GossipTopicMappings(ExecutionPayloadBidTopicFormat, gloasForkEpoch)
	_, ok = pMessage.(*ethpb.SignedExecutionPayloadBid)
	assert.Equal(t, true, ok)
	assert.Equal(t, ExecutionPayloadBidTopicFormat, GossipTypeMapping[reflect.TypeFor[*ethpb.SignedExecutionPayloadBid]()])
	pMessage = GossipTopicMappings(SignedProposerPreferencesTopicFormat, gloasForkEpoch)
	_, ok = pMessage.(*ethpb.SignedProposerPreferences)
	assert.Equal(t, true, ok)
	assert.Equal(t, SignedProposerPreferencesTopicFormat, GossipTypeMapping[reflect.TypeFor[*ethpb.SignedProposerPreferences]()])

	// Heze Fork
	pMessage = GossipTopicMappings(ExecutionPayloadBidTopicFormat, hezeForkEpoch)
	_, ok = pMessage.(*ethpb.SignedExecutionPayloadBidHeze)
	assert.Equal(t, true, ok)
	assert.Equal(t, ExecutionPayloadBidTopicFormat, GossipTypeMapping[reflect.TypeFor[*ethpb.SignedExecutionPayloadBidHeze]()])
	pMessage = GossipTopicMappings(ExecutionPayloadEnvelopeTopicFormat, hezeForkEpoch)
	_, ok = pMessage.(*ethpb.SignedExecutionPayloadEnvelopeHeze)
	assert.Equal(t, true, ok)
	assert.Equal(t, ExecutionPayloadEnvelopeTopicFormat, GossipTypeMapping[reflect.TypeFor[*ethpb.SignedExecutionPayloadEnvelopeHeze]()])
	pMessage = GossipTopicMappings(ExecutionPayloadEnvelopeTopicFormat, gloasForkEpoch)
	_, ok = pMessage.(*ethpb.SignedExecutionPayloadEnvelope)
	assert.Equal(t, true, ok)
	pMessage = GossipTopicMappings(InclusionListTopicFormat, hezeForkEpoch)
	_, ok = pMessage.(*ethpb.SignedInclusionList)
	assert.Equal(t, true, ok)
	assert.Equal(t, InclusionListTopicFormat, GossipTypeMapping[reflect.TypeFor[*ethpb.SignedInclusionList]()])
}
