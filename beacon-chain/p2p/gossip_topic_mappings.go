package p2p

import (
	"maps"
	"reflect"
	"slices"

	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"google.golang.org/protobuf/proto"
)

// gossipTopicMappings represent the protocol ID to protobuf message type map for easy
// lookup.
var gossipTopicMappings = map[string]func() proto.Message{
	BlockSubnetTopicFormat:                    func() proto.Message { return &ethpb.SignedBeaconBlock{} },
	AttestationSubnetTopicFormat:              func() proto.Message { return &ethpb.Attestation{} },
	ExitSubnetTopicFormat:                     func() proto.Message { return &ethpb.SignedVoluntaryExit{} },
	ProposerSlashingSubnetTopicFormat:         func() proto.Message { return &ethpb.ProposerSlashing{} },
	AttesterSlashingSubnetTopicFormat:         func() proto.Message { return &ethpb.AttesterSlashing{} },
	AggregateAndProofSubnetTopicFormat:        func() proto.Message { return &ethpb.SignedAggregateAttestationAndProof{} },
	SyncContributionAndProofSubnetTopicFormat: func() proto.Message { return &ethpb.SignedContributionAndProof{} },
	SyncCommitteeSubnetTopicFormat:            func() proto.Message { return &ethpb.SyncCommitteeMessage{} },
	BlsToExecutionChangeSubnetTopicFormat:     func() proto.Message { return &ethpb.SignedBLSToExecutionChange{} },
	BlobSubnetTopicFormat:                     func() proto.Message { return &ethpb.BlobSidecar{} },
	LightClientOptimisticUpdateTopicFormat:    func() proto.Message { return &ethpb.LightClientOptimisticUpdateAltair{} },
	LightClientFinalityUpdateTopicFormat:      func() proto.Message { return &ethpb.LightClientFinalityUpdateAltair{} },
	DataColumnSubnetTopicFormat:               func() proto.Message { return &ethpb.DataColumnSidecar{} },
	PayloadAttestationMessageTopicFormat:      func() proto.Message { return &ethpb.PayloadAttestationMessage{} },
	ExecutionPayloadEnvelopeTopicFormat:       func() proto.Message { return &ethpb.SignedExecutionPayloadEnvelope{} },
	ExecutionPayloadBidTopicFormat:            func() proto.Message { return &ethpb.SignedExecutionPayloadBid{} },
	SignedProposerPreferencesTopicFormat:      func() proto.Message { return &ethpb.SignedProposerPreferences{} },
	ExecutionPayloadSegmentTopicFormat:        func() proto.Message { return &ethpb.ExecutionPayloadSegment{} },
	// The aggregate segment topic's messages are no SSZ object: each is a claim and an attached frame
	// (ReadAggregateSegment). It maps to the segment's type, which the subscription needs, and which
	// the validator hands the subscriber with the chunk's group and index.
	AggregateAndProofSegmentTopicFormat: func() proto.Message { return &ethpb.ExecutionPayloadSegment{} },
}

// GossipTopicMappings is a function to return the assigned data type
// versioned by epoch.
func GossipTopicMappings(topic string, epoch primitives.Epoch) proto.Message {
	switch topic {
	case ProposerSlashingSubnetTopicFormat:
		if epoch >= params.BeaconConfig().PQForkEpoch {
			return &ethpb.ProposerSlashingPQ{}
		}
		return &ethpb.ProposerSlashing{}
	case ExecutionPayloadBidTopicFormat:
		if epoch >= params.BeaconConfig().PQForkEpoch {
			return &ethpb.SignedExecutionPayloadBidPQ{}
		}
		return &ethpb.SignedExecutionPayloadBid{}
	case PayloadAttestationMessageTopicFormat:
		if epoch >= params.BeaconConfig().PQForkEpoch {
			return &ethpb.PayloadAttestationMessagePQ{}
		}
		return &ethpb.PayloadAttestationMessage{}
	case SignedProposerPreferencesTopicFormat:
		if epoch >= params.BeaconConfig().PQForkEpoch {
			return &ethpb.SignedProposerPreferencesPQ{}
		}
		return &ethpb.SignedProposerPreferences{}
	case ExecutionPayloadEnvelopeTopicFormat:
		if epoch >= params.BeaconConfig().PQForkEpoch && epoch < params.BeaconConfig().HezeForkEpoch {
			return &ethpb.SignedExecutionPayloadEnvelopePQ{}
		}
		return &ethpb.SignedExecutionPayloadEnvelope{}
	case BlockSubnetTopicFormat:
		if epoch >= params.BeaconConfig().HezeForkEpoch {
			return &ethpb.SignedBeaconBlockHeze{}
		}
		if epoch >= params.BeaconConfig().PQForkEpoch {
			return &ethpb.SignedBeaconBlockPQ{}
		}
		if epoch >= params.BeaconConfig().GloasForkEpoch {
			return &ethpb.SignedBeaconBlockGloas{}
		}
		if epoch >= params.BeaconConfig().FuluForkEpoch {
			return &ethpb.SignedBeaconBlockFulu{}
		}
		if epoch >= params.BeaconConfig().ElectraForkEpoch {
			return &ethpb.SignedBeaconBlockElectra{}
		}
		if epoch >= params.BeaconConfig().DenebForkEpoch {
			return &ethpb.SignedBeaconBlockDeneb{}
		}
		if epoch >= params.BeaconConfig().CapellaForkEpoch {
			return &ethpb.SignedBeaconBlockCapella{}
		}
		if epoch >= params.BeaconConfig().BellatrixForkEpoch {
			return &ethpb.SignedBeaconBlockBellatrix{}
		}
		if epoch >= params.BeaconConfig().AltairForkEpoch {
			return &ethpb.SignedBeaconBlockAltair{}
		}
		return gossipMessage(topic)
	case AttestationSubnetTopicFormat:
		if epoch >= params.BeaconConfig().PQForkEpoch {
			return &ethpb.SingleAttestationPQ{}
		}
		if epoch >= params.BeaconConfig().ElectraForkEpoch {
			return &ethpb.SingleAttestation{}
		}
		return gossipMessage(topic)
	case AttesterSlashingSubnetTopicFormat:
		if epoch >= params.BeaconConfig().PQForkEpoch {
			return &ethpb.AttesterSlashingPQ{}
		}
		if epoch >= params.BeaconConfig().ElectraForkEpoch {
			return &ethpb.AttesterSlashingElectra{}
		}
		return gossipMessage(topic)
	case AggregateAndProofSubnetTopicFormat:
		if epoch >= params.BeaconConfig().PQForkEpoch {
			return &ethpb.SignedAggregateAttestationAndProofPQ{}
		}
		if epoch >= params.BeaconConfig().GloasForkEpoch {
			return &ethpb.SignedAggregateAttestationAndProofGloas{}
		}
		if epoch >= params.BeaconConfig().ElectraForkEpoch {
			return &ethpb.SignedAggregateAttestationAndProofElectra{}
		}
		return gossipMessage(topic)
	case LightClientOptimisticUpdateTopicFormat:
		if epoch >= params.BeaconConfig().GloasForkEpoch {
			return &ethpb.LightClientOptimisticUpdateGloas{}
		}
		if epoch >= params.BeaconConfig().DenebForkEpoch {
			return &ethpb.LightClientOptimisticUpdateDeneb{}
		}
		if epoch >= params.BeaconConfig().CapellaForkEpoch {
			return &ethpb.LightClientOptimisticUpdateCapella{}
		}
		return gossipMessage(topic)
	case LightClientFinalityUpdateTopicFormat:
		if epoch >= params.BeaconConfig().GloasForkEpoch {
			return &ethpb.LightClientFinalityUpdateGloas{}
		}
		if epoch >= params.BeaconConfig().ElectraForkEpoch {
			return &ethpb.LightClientFinalityUpdateElectra{}
		}
		if epoch >= params.BeaconConfig().DenebForkEpoch {
			return &ethpb.LightClientFinalityUpdateDeneb{}
		}
		if epoch >= params.BeaconConfig().CapellaForkEpoch {
			return &ethpb.LightClientFinalityUpdateCapella{}
		}
		return gossipMessage(topic)
	case DataColumnSubnetTopicFormat:
		if epoch >= params.BeaconConfig().GloasForkEpoch {
			return &ethpb.DataColumnSidecarGloas{}
		}
		return gossipMessage(topic)
	default:
		return gossipMessage(topic)
	}
}

func gossipMessage(topic string) proto.Message {
	msgGen, ok := gossipTopicMappings[topic]
	if !ok {
		return nil
	}
	return msgGen()
}

// AllTopics returns all topics stored in our
// gossip mapping.
func AllTopics() []string {
	return slices.Collect(maps.Keys(gossipTopicMappings))
}

// GossipTypeMapping is the inverse of GossipTopicMappings so that an arbitrary protobuf message
// can be mapped to a protocol ID string.
var GossipTypeMapping = make(map[reflect.Type]string, len(gossipTopicMappings))

func init() {
	for k, v := range gossipTopicMappings {
		GossipTypeMapping[reflect.TypeOf(v())] = k
	}
	// Two topics map to the segment's type, and the loop above takes them in the map's random order:
	// the type is the payload's segment topic's.
	GossipTypeMapping[reflect.TypeFor[*ethpb.ExecutionPayloadSegment]()] = ExecutionPayloadSegmentTopicFormat

	// Specially handle Altair objects.
	GossipTypeMapping[reflect.TypeFor[*ethpb.SignedBeaconBlockAltair]()] = BlockSubnetTopicFormat
	GossipTypeMapping[reflect.TypeFor[*ethpb.LightClientFinalityUpdateAltair]()] = LightClientFinalityUpdateTopicFormat
	GossipTypeMapping[reflect.TypeFor[*ethpb.LightClientOptimisticUpdateAltair]()] = LightClientOptimisticUpdateTopicFormat

	// Specially handle Bellatrix objects.
	GossipTypeMapping[reflect.TypeFor[*ethpb.SignedBeaconBlockBellatrix]()] = BlockSubnetTopicFormat

	// Specially handle Capella objects.
	GossipTypeMapping[reflect.TypeFor[*ethpb.SignedBeaconBlockCapella]()] = BlockSubnetTopicFormat
	GossipTypeMapping[reflect.TypeFor[*ethpb.LightClientOptimisticUpdateCapella]()] = LightClientOptimisticUpdateTopicFormat
	GossipTypeMapping[reflect.TypeFor[*ethpb.LightClientFinalityUpdateCapella]()] = LightClientFinalityUpdateTopicFormat

	// Specially handle Deneb objects.
	GossipTypeMapping[reflect.TypeFor[*ethpb.SignedBeaconBlockDeneb]()] = BlockSubnetTopicFormat
	GossipTypeMapping[reflect.TypeFor[*ethpb.LightClientOptimisticUpdateDeneb]()] = LightClientOptimisticUpdateTopicFormat
	GossipTypeMapping[reflect.TypeFor[*ethpb.LightClientFinalityUpdateDeneb]()] = LightClientFinalityUpdateTopicFormat

	// Specially handle Electra objects.
	GossipTypeMapping[reflect.TypeFor[*ethpb.SignedBeaconBlockElectra]()] = BlockSubnetTopicFormat
	GossipTypeMapping[reflect.TypeFor[*ethpb.SingleAttestation]()] = AttestationSubnetTopicFormat
	GossipTypeMapping[reflect.TypeFor[*ethpb.AttesterSlashingElectra]()] = AttesterSlashingSubnetTopicFormat
	GossipTypeMapping[reflect.TypeFor[*ethpb.SignedAggregateAttestationAndProofElectra]()] = AggregateAndProofSubnetTopicFormat
	GossipTypeMapping[reflect.TypeFor[*ethpb.LightClientFinalityUpdateElectra]()] = LightClientFinalityUpdateTopicFormat

	// Specially handle Fulu objects.
	GossipTypeMapping[reflect.TypeFor[*ethpb.SignedBeaconBlockFulu]()] = BlockSubnetTopicFormat
	// Specially handle Gloas objects.
	GossipTypeMapping[reflect.TypeFor[*ethpb.SignedBeaconBlockGloas]()] = BlockSubnetTopicFormat
	GossipTypeMapping[reflect.TypeFor[*ethpb.DataColumnSidecarGloas]()] = DataColumnSubnetTopicFormat
	GossipTypeMapping[reflect.TypeFor[*ethpb.SignedAggregateAttestationAndProofGloas]()] = AggregateAndProofSubnetTopicFormat
	GossipTypeMapping[reflect.TypeFor[*ethpb.LightClientOptimisticUpdateGloas]()] = LightClientOptimisticUpdateTopicFormat
	GossipTypeMapping[reflect.TypeFor[*ethpb.LightClientFinalityUpdateGloas]()] = LightClientFinalityUpdateTopicFormat

	GossipTypeMapping[reflect.TypeFor[*ethpb.SignedBeaconBlockPQ]()] = BlockSubnetTopicFormat
	GossipTypeMapping[reflect.TypeFor[*ethpb.SingleAttestationPQ]()] = AttestationSubnetTopicFormat
	GossipTypeMapping[reflect.TypeFor[*ethpb.AttesterSlashingPQ]()] = AttesterSlashingSubnetTopicFormat
	GossipTypeMapping[reflect.TypeFor[*ethpb.SignedAggregateAttestationAndProofPQ]()] = AggregateAndProofSubnetTopicFormat
	GossipTypeMapping[reflect.TypeFor[*ethpb.SignedExecutionPayloadEnvelopePQ]()] = ExecutionPayloadEnvelopeTopicFormat
	GossipTypeMapping[reflect.TypeFor[*ethpb.PayloadAttestationMessagePQ]()] = PayloadAttestationMessageTopicFormat
	GossipTypeMapping[reflect.TypeFor[*ethpb.ProposerSlashingPQ]()] = ProposerSlashingSubnetTopicFormat
	GossipTypeMapping[reflect.TypeFor[*ethpb.SignedExecutionPayloadBidPQ]()] = ExecutionPayloadBidTopicFormat
	GossipTypeMapping[reflect.TypeFor[*ethpb.SignedProposerPreferencesPQ]()] = SignedProposerPreferencesTopicFormat

	// Specially handle Heze objects.
	GossipTypeMapping[reflect.TypeFor[*ethpb.SignedBeaconBlockHeze]()] = BlockSubnetTopicFormat

	// Payload attestation messages.
	GossipTypeMapping[reflect.TypeFor[*ethpb.PayloadAttestationMessage]()] = PayloadAttestationMessageTopicFormat
	GossipTypeMapping[reflect.TypeFor[*ethpb.SignedExecutionPayloadBid]()] = ExecutionPayloadBidTopicFormat
	GossipTypeMapping[reflect.TypeFor[*ethpb.SignedProposerPreferences]()] = SignedProposerPreferencesTopicFormat
}
