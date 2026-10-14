package blocks

import (
	"fmt"

	consensus_types "github.com/OffchainLabs/prysm/v7/consensus-types"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	eth "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/pkg/errors"
	"google.golang.org/protobuf/proto"
)

// Proto converts the signed beacon block to a protobuf object.
func (b *SignedBeaconBlock) Proto() (proto.Message, error) { // nolint:gocognit
	if b == nil {
		return nil, errNilBlock
	}

	blockMessage, err := b.block.Proto()
	if err != nil {
		return nil, err
	}

	switch b.version {
	case version.Phase0:
		var block *eth.BeaconBlock
		if blockMessage != nil {
			var ok bool
			block, ok = blockMessage.(*eth.BeaconBlock)
			if !ok {
				return nil, errIncorrectBlockVersion
			}
		}
		return &eth.SignedBeaconBlock{
			Block:     block,
			Signature: b.signature[:],
		}, nil
	case version.Altair:
		var block *eth.BeaconBlockAltair
		if blockMessage != nil {
			var ok bool
			block, ok = blockMessage.(*eth.BeaconBlockAltair)
			if !ok {
				return nil, errIncorrectBlockVersion
			}
		}
		return &eth.SignedBeaconBlockAltair{
			Block:     block,
			Signature: b.signature[:],
		}, nil
	case version.Bellatrix:
		if b.IsBlinded() {
			var block *eth.BlindedBeaconBlockBellatrix
			if blockMessage != nil {
				var ok bool
				block, ok = blockMessage.(*eth.BlindedBeaconBlockBellatrix)
				if !ok {
					return nil, errIncorrectBlockVersion
				}
			}
			return &eth.SignedBlindedBeaconBlockBellatrix{
				Block:     block,
				Signature: b.signature[:],
			}, nil
		}
		var block *eth.BeaconBlockBellatrix
		if blockMessage != nil {
			var ok bool
			block, ok = blockMessage.(*eth.BeaconBlockBellatrix)
			if !ok {
				return nil, errIncorrectBlockVersion
			}
		}
		return &eth.SignedBeaconBlockBellatrix{
			Block:     block,
			Signature: b.signature[:],
		}, nil
	case version.Capella:
		if b.IsBlinded() {
			var block *eth.BlindedBeaconBlockCapella
			if blockMessage != nil {
				var ok bool
				block, ok = blockMessage.(*eth.BlindedBeaconBlockCapella)
				if !ok {
					return nil, errIncorrectBlockVersion
				}
			}
			return &eth.SignedBlindedBeaconBlockCapella{
				Block:     block,
				Signature: b.signature[:],
			}, nil
		}
		var block *eth.BeaconBlockCapella
		if blockMessage != nil {
			var ok bool
			block, ok = blockMessage.(*eth.BeaconBlockCapella)
			if !ok {
				return nil, errIncorrectBlockVersion
			}
		}
		return &eth.SignedBeaconBlockCapella{
			Block:     block,
			Signature: b.signature[:],
		}, nil
	case version.Deneb:
		if b.IsBlinded() {
			var block *eth.BlindedBeaconBlockDeneb
			if blockMessage != nil {
				var ok bool
				block, ok = blockMessage.(*eth.BlindedBeaconBlockDeneb)
				if !ok {
					return nil, errIncorrectBlockVersion
				}
			}
			return &eth.SignedBlindedBeaconBlockDeneb{
				Message:   block,
				Signature: b.signature[:],
			}, nil
		}
		var block *eth.BeaconBlockDeneb
		if blockMessage != nil {
			var ok bool
			block, ok = blockMessage.(*eth.BeaconBlockDeneb)
			if !ok {
				return nil, errIncorrectBlockVersion
			}
		}
		return &eth.SignedBeaconBlockDeneb{
			Block:     block,
			Signature: b.signature[:],
		}, nil
	case version.Electra:
		if b.IsBlinded() {
			var block *eth.BlindedBeaconBlockElectra
			if blockMessage != nil {
				var ok bool
				block, ok = blockMessage.(*eth.BlindedBeaconBlockElectra)
				if !ok {
					return nil, errIncorrectBlockVersion
				}
			}
			return &eth.SignedBlindedBeaconBlockElectra{
				Message:   block,
				Signature: b.signature[:],
			}, nil
		}
		var block *eth.BeaconBlockElectra
		if blockMessage != nil {
			var ok bool
			block, ok = blockMessage.(*eth.BeaconBlockElectra)
			if !ok {
				return nil, errIncorrectBlockVersion
			}
		}
		return &eth.SignedBeaconBlockElectra{
			Block:     block,
			Signature: b.signature[:],
		}, nil
	case version.Fulu:
		if b.IsBlinded() {
			var block *eth.BlindedBeaconBlockFulu
			if blockMessage != nil {
				var ok bool
				block, ok = blockMessage.(*eth.BlindedBeaconBlockFulu)
				if !ok {
					return nil, errIncorrectBlockVersion
				}
			}
			return &eth.SignedBlindedBeaconBlockFulu{
				Message:   block,
				Signature: b.signature[:],
			}, nil
		}
		var block *eth.BeaconBlockElectra
		if blockMessage != nil {
			var ok bool
			block, ok = blockMessage.(*eth.BeaconBlockElectra)
			if !ok {
				return nil, errIncorrectBlockVersion
			}
		}
		return &eth.SignedBeaconBlockFulu{
			Block:     block,
			Signature: b.signature[:],
		}, nil
	case version.PQ:
		var block *eth.BeaconBlockPQ
		if blockMessage != nil {
			var ok bool
			block, ok = blockMessage.(*eth.BeaconBlockPQ)
			if !ok {
				return nil, errIncorrectBlockVersion
			}
		}
		return &eth.SignedBeaconBlockPQ{
			Block:     block,
			Signature: b.xmssSignature,
		}, nil
	case version.Gloas:
		var block *eth.BeaconBlockGloas
		if blockMessage != nil {
			var ok bool
			block, ok = blockMessage.(*eth.BeaconBlockGloas)
			if !ok {
				return nil, errIncorrectBlockVersion
			}
		}
		return &eth.SignedBeaconBlockGloas{
			Block:     block,
			Signature: b.signature[:],
		}, nil
	case version.Heze:
		var block *eth.BeaconBlockHeze
		if blockMessage != nil {
			var ok bool
			block, ok = blockMessage.(*eth.BeaconBlockHeze)
			if !ok {
				return nil, errIncorrectBlockVersion
			}
		}
		return &eth.SignedBeaconBlockHeze{
			Block:     block,
			Signature: b.signature[:],
		}, nil
	case version.Decoupled:
		var block *eth.BeaconBlockDecoupled
		if blockMessage != nil {
			var ok bool
			block, ok = blockMessage.(*eth.BeaconBlockDecoupled)
			if !ok {
				return nil, errIncorrectBlockVersion
			}
		}
		return &eth.SignedBeaconBlockDecoupled{
			Block:     block,
			Signature: b.signature[:],
		}, nil
	default:
		return nil, errors.New("unsupported signed beacon block version")
	}
}

// Proto converts the beacon block to a protobuf object.
func (b *BeaconBlock) Proto() (proto.Message, error) { // nolint:gocognit
	if b == nil {
		return nil, nil
	}

	bodyMessage, err := b.body.Proto()
	if err != nil {
		return nil, err
	}

	switch b.version {
	case version.Phase0:
		var body *eth.BeaconBlockBody
		if bodyMessage != nil {
			var ok bool
			body, ok = bodyMessage.(*eth.BeaconBlockBody)
			if !ok {
				return nil, errIncorrectBodyVersion
			}
		}
		return &eth.BeaconBlock{
			Slot:          b.slot,
			ProposerIndex: b.proposerIndex,
			ParentRoot:    b.parentRoot[:],
			StateRoot:     b.stateRoot[:],
			Body:          body,
		}, nil
	case version.Altair:
		var body *eth.BeaconBlockBodyAltair
		if bodyMessage != nil {
			var ok bool
			body, ok = bodyMessage.(*eth.BeaconBlockBodyAltair)
			if !ok {
				return nil, errIncorrectBodyVersion
			}
		}
		return &eth.BeaconBlockAltair{
			Slot:          b.slot,
			ProposerIndex: b.proposerIndex,
			ParentRoot:    b.parentRoot[:],
			StateRoot:     b.stateRoot[:],
			Body:          body,
		}, nil
	case version.Bellatrix:
		if b.IsBlinded() {
			var body *eth.BlindedBeaconBlockBodyBellatrix
			if bodyMessage != nil {
				var ok bool
				body, ok = bodyMessage.(*eth.BlindedBeaconBlockBodyBellatrix)
				if !ok {
					return nil, errIncorrectBodyVersion
				}
			}
			return &eth.BlindedBeaconBlockBellatrix{
				Slot:          b.slot,
				ProposerIndex: b.proposerIndex,
				ParentRoot:    b.parentRoot[:],
				StateRoot:     b.stateRoot[:],
				Body:          body,
			}, nil
		}
		var body *eth.BeaconBlockBodyBellatrix
		if bodyMessage != nil {
			var ok bool
			body, ok = bodyMessage.(*eth.BeaconBlockBodyBellatrix)
			if !ok {
				return nil, errIncorrectBodyVersion
			}
		}
		return &eth.BeaconBlockBellatrix{
			Slot:          b.slot,
			ProposerIndex: b.proposerIndex,
			ParentRoot:    b.parentRoot[:],
			StateRoot:     b.stateRoot[:],
			Body:          body,
		}, nil
	case version.Capella:
		if b.IsBlinded() {
			var body *eth.BlindedBeaconBlockBodyCapella
			if bodyMessage != nil {
				var ok bool
				body, ok = bodyMessage.(*eth.BlindedBeaconBlockBodyCapella)
				if !ok {
					return nil, errIncorrectBodyVersion
				}
			}
			return &eth.BlindedBeaconBlockCapella{
				Slot:          b.slot,
				ProposerIndex: b.proposerIndex,
				ParentRoot:    b.parentRoot[:],
				StateRoot:     b.stateRoot[:],
				Body:          body,
			}, nil
		}
		var body *eth.BeaconBlockBodyCapella
		if bodyMessage != nil {
			var ok bool
			body, ok = bodyMessage.(*eth.BeaconBlockBodyCapella)
			if !ok {
				return nil, errIncorrectBodyVersion
			}
		}
		return &eth.BeaconBlockCapella{
			Slot:          b.slot,
			ProposerIndex: b.proposerIndex,
			ParentRoot:    b.parentRoot[:],
			StateRoot:     b.stateRoot[:],
			Body:          body,
		}, nil
	case version.Deneb:
		if b.IsBlinded() {
			var body *eth.BlindedBeaconBlockBodyDeneb
			if bodyMessage != nil {
				var ok bool
				body, ok = bodyMessage.(*eth.BlindedBeaconBlockBodyDeneb)
				if !ok {
					return nil, errIncorrectBodyVersion
				}
			}
			return &eth.BlindedBeaconBlockDeneb{
				Slot:          b.slot,
				ProposerIndex: b.proposerIndex,
				ParentRoot:    b.parentRoot[:],
				StateRoot:     b.stateRoot[:],
				Body:          body,
			}, nil
		}
		var body *eth.BeaconBlockBodyDeneb
		if bodyMessage != nil {
			var ok bool
			body, ok = bodyMessage.(*eth.BeaconBlockBodyDeneb)
			if !ok {
				return nil, errIncorrectBodyVersion
			}
		}
		return &eth.BeaconBlockDeneb{
			Slot:          b.slot,
			ProposerIndex: b.proposerIndex,
			ParentRoot:    b.parentRoot[:],
			StateRoot:     b.stateRoot[:],
			Body:          body,
		}, nil
	case version.Electra:
		if b.IsBlinded() {
			var body *eth.BlindedBeaconBlockBodyElectra
			if bodyMessage != nil {
				var ok bool
				body, ok = bodyMessage.(*eth.BlindedBeaconBlockBodyElectra)
				if !ok {
					return nil, errIncorrectBodyVersion
				}
			}
			return &eth.BlindedBeaconBlockElectra{
				Slot:          b.slot,
				ProposerIndex: b.proposerIndex,
				ParentRoot:    b.parentRoot[:],
				StateRoot:     b.stateRoot[:],
				Body:          body,
			}, nil
		}
		var body *eth.BeaconBlockBodyElectra
		if bodyMessage != nil {
			var ok bool
			body, ok = bodyMessage.(*eth.BeaconBlockBodyElectra)
			if !ok {
				return nil, errIncorrectBodyVersion
			}
		}
		return &eth.BeaconBlockElectra{
			Slot:          b.slot,
			ProposerIndex: b.proposerIndex,
			ParentRoot:    b.parentRoot[:],
			StateRoot:     b.stateRoot[:],
			Body:          body,
		}, nil
	case version.Fulu:
		if b.IsBlinded() {
			var body *eth.BlindedBeaconBlockBodyElectra
			if bodyMessage != nil {
				var ok bool
				body, ok = bodyMessage.(*eth.BlindedBeaconBlockBodyElectra)
				if !ok {
					return nil, errIncorrectBodyVersion
				}
			}
			return &eth.BlindedBeaconBlockFulu{
				Slot:          b.slot,
				ProposerIndex: b.proposerIndex,
				ParentRoot:    b.parentRoot[:],
				StateRoot:     b.stateRoot[:],
				Body:          body,
			}, nil
		}
		var body *eth.BeaconBlockBodyElectra
		if bodyMessage != nil {
			var ok bool
			body, ok = bodyMessage.(*eth.BeaconBlockBodyElectra)
			if !ok {
				return nil, errIncorrectBodyVersion
			}
		}
		return &eth.BeaconBlockElectra{
			Slot:          b.slot,
			ProposerIndex: b.proposerIndex,
			ParentRoot:    b.parentRoot[:],
			StateRoot:     b.stateRoot[:],
			Body:          body,
		}, nil
	case version.PQ:
		var body *eth.BeaconBlockBodyPQ
		if bodyMessage != nil {
			var ok bool
			body, ok = bodyMessage.(*eth.BeaconBlockBodyPQ)
			if !ok {
				return nil, errIncorrectBodyVersion
			}
		}
		return &eth.BeaconBlockPQ{
			Slot:          b.slot,
			ProposerIndex: b.proposerIndex,
			ParentRoot:    b.parentRoot[:],
			StateRoot:     b.stateRoot[:],
			Body:          body,
		}, nil
	case version.Gloas:
		var body *eth.BeaconBlockBodyGloas
		if bodyMessage != nil {
			var ok bool
			body, ok = bodyMessage.(*eth.BeaconBlockBodyGloas)
			if !ok {
				return nil, errIncorrectBodyVersion
			}
		}
		return &eth.BeaconBlockGloas{
			Slot:          b.slot,
			ProposerIndex: b.proposerIndex,
			ParentRoot:    b.parentRoot[:],
			StateRoot:     b.stateRoot[:],
			Body:          body,
		}, nil
	case version.Heze:
		var body *eth.BeaconBlockBodyHeze
		if bodyMessage != nil {
			var ok bool
			body, ok = bodyMessage.(*eth.BeaconBlockBodyHeze)
			if !ok {
				return nil, errIncorrectBodyVersion
			}
		}
		return &eth.BeaconBlockHeze{
			Slot:          b.slot,
			ProposerIndex: b.proposerIndex,
			ParentRoot:    b.parentRoot[:],
			StateRoot:     b.stateRoot[:],
			Body:          body,
		}, nil
	case version.Decoupled:
		var body *eth.BeaconBlockBodyDecoupled
		if bodyMessage != nil {
			var ok bool
			body, ok = bodyMessage.(*eth.BeaconBlockBodyDecoupled)
			if !ok {
				return nil, errIncorrectBodyVersion
			}
		}
		return &eth.BeaconBlockDecoupled{
			Slot:          b.slot,
			ProposerIndex: b.proposerIndex,
			ParentRoot:    b.parentRoot[:],
			StateRoot:     b.stateRoot[:],
			Body:          body,
		}, nil
	default:
		return nil, fmt.Errorf("unsupported beacon block version: %s", version.String(b.version))
	}
}

// Proto converts the beacon block body to a protobuf object.
// nolint:gocognit
func (b *BeaconBlockBody) Proto() (proto.Message, error) {
	if b == nil {
		return nil, nil
	}

	switch b.version {
	case version.Phase0:
		return &eth.BeaconBlockBody{
			RandaoReveal:      b.randaoReveal[:],
			Eth1Data:          b.eth1Data,
			Graffiti:          b.graffiti[:],
			ProposerSlashings: b.proposerSlashings,
			AttesterSlashings: b.attesterSlashings,
			Attestations:      b.attestations,
			Deposits:          b.deposits,
			VoluntaryExits:    b.voluntaryExits,
		}, nil
	case version.Altair:
		return &eth.BeaconBlockBodyAltair{
			RandaoReveal:      b.randaoReveal[:],
			Eth1Data:          b.eth1Data,
			Graffiti:          b.graffiti[:],
			ProposerSlashings: b.proposerSlashings,
			AttesterSlashings: b.attesterSlashings,
			Attestations:      b.attestations,
			Deposits:          b.deposits,
			VoluntaryExits:    b.voluntaryExits,
			SyncAggregate:     b.syncAggregate,
		}, nil
	case version.Bellatrix:
		if b.IsBlinded() {
			var ph *enginev1.ExecutionPayloadHeader
			var ok bool
			if b.executionPayloadHeader != nil {
				ph, ok = b.executionPayloadHeader.Proto().(*enginev1.ExecutionPayloadHeader)
				if !ok {
					return nil, errPayloadHeaderWrongType
				}
			}
			return &eth.BlindedBeaconBlockBodyBellatrix{
				RandaoReveal:           b.randaoReveal[:],
				Eth1Data:               b.eth1Data,
				Graffiti:               b.graffiti[:],
				ProposerSlashings:      b.proposerSlashings,
				AttesterSlashings:      b.attesterSlashings,
				Attestations:           b.attestations,
				Deposits:               b.deposits,
				VoluntaryExits:         b.voluntaryExits,
				SyncAggregate:          b.syncAggregate,
				ExecutionPayloadHeader: ph,
			}, nil
		}
		var p *enginev1.ExecutionPayload
		var ok bool
		if b.executionPayload != nil {
			p, ok = b.executionPayload.Proto().(*enginev1.ExecutionPayload)
			if !ok {
				return nil, errPayloadWrongType
			}
		}
		return &eth.BeaconBlockBodyBellatrix{
			RandaoReveal:      b.randaoReveal[:],
			Eth1Data:          b.eth1Data,
			Graffiti:          b.graffiti[:],
			ProposerSlashings: b.proposerSlashings,
			AttesterSlashings: b.attesterSlashings,
			Attestations:      b.attestations,
			Deposits:          b.deposits,
			VoluntaryExits:    b.voluntaryExits,
			SyncAggregate:     b.syncAggregate,
			ExecutionPayload:  p,
		}, nil
	case version.Capella:
		if b.IsBlinded() {
			var ph *enginev1.ExecutionPayloadHeaderCapella
			var ok bool
			if b.executionPayloadHeader != nil {
				ph, ok = b.executionPayloadHeader.Proto().(*enginev1.ExecutionPayloadHeaderCapella)
				if !ok {
					return nil, errPayloadHeaderWrongType
				}
			}
			return &eth.BlindedBeaconBlockBodyCapella{
				RandaoReveal:           b.randaoReveal[:],
				Eth1Data:               b.eth1Data,
				Graffiti:               b.graffiti[:],
				ProposerSlashings:      b.proposerSlashings,
				AttesterSlashings:      b.attesterSlashings,
				Attestations:           b.attestations,
				Deposits:               b.deposits,
				VoluntaryExits:         b.voluntaryExits,
				SyncAggregate:          b.syncAggregate,
				ExecutionPayloadHeader: ph,
				BlsToExecutionChanges:  b.blsToExecutionChanges,
			}, nil
		}
		var p *enginev1.ExecutionPayloadCapella
		var ok bool
		if b.executionPayload != nil {
			p, ok = b.executionPayload.Proto().(*enginev1.ExecutionPayloadCapella)
			if !ok {
				return nil, errPayloadWrongType
			}
		}
		return &eth.BeaconBlockBodyCapella{
			RandaoReveal:          b.randaoReveal[:],
			Eth1Data:              b.eth1Data,
			Graffiti:              b.graffiti[:],
			ProposerSlashings:     b.proposerSlashings,
			AttesterSlashings:     b.attesterSlashings,
			Attestations:          b.attestations,
			Deposits:              b.deposits,
			VoluntaryExits:        b.voluntaryExits,
			SyncAggregate:         b.syncAggregate,
			ExecutionPayload:      p,
			BlsToExecutionChanges: b.blsToExecutionChanges,
		}, nil
	case version.Deneb:
		if b.IsBlinded() {
			var ph *enginev1.ExecutionPayloadHeaderDeneb
			var ok bool
			if b.executionPayloadHeader != nil {
				ph, ok = b.executionPayloadHeader.Proto().(*enginev1.ExecutionPayloadHeaderDeneb)
				if !ok {
					return nil, errPayloadHeaderWrongType
				}
			}
			return &eth.BlindedBeaconBlockBodyDeneb{
				RandaoReveal:           b.randaoReveal[:],
				Eth1Data:               b.eth1Data,
				Graffiti:               b.graffiti[:],
				ProposerSlashings:      b.proposerSlashings,
				AttesterSlashings:      b.attesterSlashings,
				Attestations:           b.attestations,
				Deposits:               b.deposits,
				VoluntaryExits:         b.voluntaryExits,
				SyncAggregate:          b.syncAggregate,
				ExecutionPayloadHeader: ph,
				BlsToExecutionChanges:  b.blsToExecutionChanges,
				BlobKzgCommitments:     b.blobKzgCommitments,
			}, nil
		}
		var p *enginev1.ExecutionPayloadDeneb
		var ok bool
		if b.executionPayload != nil {
			p, ok = b.executionPayload.Proto().(*enginev1.ExecutionPayloadDeneb)
			if !ok {
				return nil, errPayloadWrongType
			}
		}
		return &eth.BeaconBlockBodyDeneb{
			RandaoReveal:          b.randaoReveal[:],
			Eth1Data:              b.eth1Data,
			Graffiti:              b.graffiti[:],
			ProposerSlashings:     b.proposerSlashings,
			AttesterSlashings:     b.attesterSlashings,
			Attestations:          b.attestations,
			Deposits:              b.deposits,
			VoluntaryExits:        b.voluntaryExits,
			SyncAggregate:         b.syncAggregate,
			ExecutionPayload:      p,
			BlsToExecutionChanges: b.blsToExecutionChanges,
			BlobKzgCommitments:    b.blobKzgCommitments,
		}, nil
	case version.Electra:
		if b.IsBlinded() {
			var ph *enginev1.ExecutionPayloadHeaderDeneb
			var ok bool
			if b.executionPayloadHeader != nil {
				ph, ok = b.executionPayloadHeader.Proto().(*enginev1.ExecutionPayloadHeaderDeneb)
				if !ok {
					return nil, errPayloadHeaderWrongType
				}
			}
			return &eth.BlindedBeaconBlockBodyElectra{
				RandaoReveal:           b.randaoReveal[:],
				Eth1Data:               b.eth1Data,
				Graffiti:               b.graffiti[:],
				ProposerSlashings:      b.proposerSlashings,
				AttesterSlashings:      b.attesterSlashingsElectra,
				Attestations:           b.attestationsElectra,
				Deposits:               b.deposits,
				VoluntaryExits:         b.voluntaryExits,
				SyncAggregate:          b.syncAggregate,
				ExecutionPayloadHeader: ph,
				BlsToExecutionChanges:  b.blsToExecutionChanges,
				BlobKzgCommitments:     b.blobKzgCommitments,
				ExecutionRequests:      b.executionRequests,
			}, nil
		}
		var p *enginev1.ExecutionPayloadDeneb
		var ok bool
		if b.executionPayload != nil {
			p, ok = b.executionPayload.Proto().(*enginev1.ExecutionPayloadDeneb)
			if !ok {
				return nil, errPayloadWrongType
			}
		}
		return &eth.BeaconBlockBodyElectra{
			RandaoReveal:          b.randaoReveal[:],
			Eth1Data:              b.eth1Data,
			Graffiti:              b.graffiti[:],
			ProposerSlashings:     b.proposerSlashings,
			AttesterSlashings:     b.attesterSlashingsElectra,
			Attestations:          b.attestationsElectra,
			Deposits:              b.deposits,
			VoluntaryExits:        b.voluntaryExits,
			SyncAggregate:         b.syncAggregate,
			ExecutionPayload:      p,
			BlsToExecutionChanges: b.blsToExecutionChanges,
			BlobKzgCommitments:    b.blobKzgCommitments,
			ExecutionRequests:     b.executionRequests,
		}, nil
	case version.Fulu:
		if b.IsBlinded() {
			var ph *enginev1.ExecutionPayloadHeaderDeneb
			var ok bool
			if b.executionPayloadHeader != nil {
				ph, ok = b.executionPayloadHeader.Proto().(*enginev1.ExecutionPayloadHeaderDeneb)
				if !ok {
					return nil, errPayloadHeaderWrongType
				}
			}
			return &eth.BlindedBeaconBlockBodyElectra{
				RandaoReveal:           b.randaoReveal[:],
				Eth1Data:               b.eth1Data,
				Graffiti:               b.graffiti[:],
				ProposerSlashings:      b.proposerSlashings,
				AttesterSlashings:      b.attesterSlashingsElectra,
				Attestations:           b.attestationsElectra,
				Deposits:               b.deposits,
				VoluntaryExits:         b.voluntaryExits,
				SyncAggregate:          b.syncAggregate,
				ExecutionPayloadHeader: ph,
				BlsToExecutionChanges:  b.blsToExecutionChanges,
				BlobKzgCommitments:     b.blobKzgCommitments,
				ExecutionRequests:      b.executionRequests,
			}, nil
		}
		var p *enginev1.ExecutionPayloadDeneb
		var ok bool
		if b.executionPayload != nil {
			p, ok = b.executionPayload.Proto().(*enginev1.ExecutionPayloadDeneb)
			if !ok {
				return nil, errPayloadWrongType
			}
		}
		return &eth.BeaconBlockBodyElectra{
			RandaoReveal:          b.randaoReveal[:],
			Eth1Data:              b.eth1Data,
			Graffiti:              b.graffiti[:],
			ProposerSlashings:     b.proposerSlashings,
			AttesterSlashings:     b.attesterSlashingsElectra,
			Attestations:          b.attestationsElectra,
			Deposits:              b.deposits,
			VoluntaryExits:        b.voluntaryExits,
			SyncAggregate:         b.syncAggregate,
			ExecutionPayload:      p,
			BlsToExecutionChanges: b.blsToExecutionChanges,
			BlobKzgCommitments:    b.blobKzgCommitments,
			ExecutionRequests:     b.executionRequests,
		}, nil
	case version.PQ:
		return &eth.BeaconBlockBodyPQ{
			RandaoReveal:              b.vrfProof,
			Eth1Data:                  b.eth1Data,
			Graffiti:                  b.graffiti[:],
			ProposerSlashings:         b.proposerSlashingsPQ,
			AttesterSlashings:         b.attesterSlashingsPQ,
			Attestations:              b.attestationsPQ,
			Deposits:                  b.deposits,
			SignedExecutionPayloadBid: b.signedExecutionPayloadBidPQ,
			ParentExecutionRequests:   b.parentExecutionRequestsPQ,
			Proof:                     b.attestationProof,
		}, nil
	case version.Gloas:
		return &eth.BeaconBlockBodyGloas{
			RandaoReveal:              b.randaoReveal[:],
			Eth1Data:                  b.eth1Data,
			Graffiti:                  b.graffiti[:],
			ProposerSlashings:         b.proposerSlashings,
			AttesterSlashings:         b.attesterSlashingsGloas,
			Attestations:              b.attestationsGloas,
			Deposits:                  b.deposits,
			VoluntaryExits:            b.voluntaryExits,
			SyncAggregate:             b.syncAggregate,
			BlsToExecutionChanges:     b.blsToExecutionChanges,
			SignedExecutionPayloadBid: b.signedExecutionPayloadBid,
			PayloadAttestations:       b.payloadAttestations,
			ParentExecutionRequests:   b.parentExecutionRequests,
		}, nil
	case version.Heze:
		return &eth.BeaconBlockBodyHeze{
			RandaoReveal:              b.randaoReveal[:],
			Eth1Data:                  b.eth1Data,
			Graffiti:                  b.graffiti[:],
			ProposerSlashings:         b.proposerSlashings,
			AttesterSlashings:         b.attesterSlashingsGloas,
			Attestations:              b.attestationsGloas,
			Deposits:                  b.deposits,
			VoluntaryExits:            b.voluntaryExits,
			SyncAggregate:             b.syncAggregate,
			BlsToExecutionChanges:     b.blsToExecutionChanges,
			SignedExecutionPayloadBid: b.signedExecutionPayloadBidHeze,
			PayloadAttestations:       b.payloadAttestations,
			ParentExecutionRequests:   b.parentExecutionRequests,
		}, nil
	case version.Decoupled:
		return &eth.BeaconBlockBodyDecoupled{
			RandaoReveal:              b.randaoReveal[:],
			Eth1Data:                  b.eth1Data,
			Graffiti:                  b.graffiti[:],
			ProposerSlashings:         b.proposerSlashings,
			AttesterSlashings:         b.attesterSlashingsGloas,
			Attestations:              b.attestationsDecoupled,
			Deposits:                  b.deposits,
			VoluntaryExits:            b.voluntaryExits,
			SyncAggregate:             b.syncAggregate,
			BlsToExecutionChanges:     b.blsToExecutionChanges,
			SignedExecutionPayloadBid: b.signedExecutionPayloadBid,
			PayloadAttestations:       b.payloadAttestations,
			ParentExecutionRequests:   b.parentExecutionRequests,
			AvailableAttestations:     b.availableAttestations,
			SupportVotes:              b.supportVotes,
		}, nil
	default:
		return nil, errors.New("unsupported beacon block body version")
	}
}

// ----------------------------------------------------------------------------
// Phase 0
// ----------------------------------------------------------------------------

func initSignedBlockFromProtoPhase0(pb *eth.SignedBeaconBlock) (*SignedBeaconBlock, error) {
	if pb == nil {
		return nil, errNilBlock
	}

	block, err := initBlockFromProtoPhase0(pb.Block)
	if err != nil {
		return nil, fmt.Errorf("initialize Phase0 block: %w", err)
	}
	b := &SignedBeaconBlock{
		version:   version.Phase0,
		block:     block,
		signature: bytesutil.ToBytes96(pb.Signature),
	}
	return b, nil
}

func initBlockFromProtoPhase0(pb *eth.BeaconBlock) (*BeaconBlock, error) {
	if pb == nil {
		return nil, errNilBlock
	}

	body, err := initBlockBodyFromProtoPhase0(pb.Body)
	if err != nil {
		return nil, fmt.Errorf("initialize Phase0 block body: %w", err)
	}
	b := &BeaconBlock{
		version:       version.Phase0,
		slot:          pb.Slot,
		proposerIndex: pb.ProposerIndex,
		parentRoot:    bytesutil.ToBytes32(pb.ParentRoot),
		stateRoot:     bytesutil.ToBytes32(pb.StateRoot),
		body:          body,
	}
	return b, nil
}

func initBlockBodyFromProtoPhase0(pb *eth.BeaconBlockBody) (*BeaconBlockBody, error) {
	if pb == nil {
		return nil, errNilBlockBody
	}

	b := &BeaconBlockBody{
		version:           version.Phase0,
		randaoReveal:      bytesutil.ToBytes96(pb.RandaoReveal),
		eth1Data:          pb.Eth1Data,
		graffiti:          bytesutil.ToBytes32(pb.Graffiti),
		proposerSlashings: pb.ProposerSlashings,
		attesterSlashings: pb.AttesterSlashings,
		attestations:      pb.Attestations,
		deposits:          pb.Deposits,
		voluntaryExits:    pb.VoluntaryExits,
	}
	return b, nil
}

// ----------------------------------------------------------------------------
// Altair
// ----------------------------------------------------------------------------

func initSignedBlockFromProtoAltair(pb *eth.SignedBeaconBlockAltair) (*SignedBeaconBlock, error) {
	if pb == nil {
		return nil, errNilBlock
	}

	block, err := initBlockFromProtoAltair(pb.Block)
	if err != nil {
		return nil, fmt.Errorf("initialize Altair block: %w", err)
	}
	b := &SignedBeaconBlock{
		version:   version.Altair,
		block:     block,
		signature: bytesutil.ToBytes96(pb.Signature),
	}
	return b, nil
}

func initBlockFromProtoAltair(pb *eth.BeaconBlockAltair) (*BeaconBlock, error) {
	if pb == nil {
		return nil, errNilBlock
	}

	body, err := initBlockBodyFromProtoAltair(pb.Body)
	if err != nil {
		return nil, fmt.Errorf("initialize Altair block body: %w", err)
	}
	b := &BeaconBlock{
		version:       version.Altair,
		slot:          pb.Slot,
		proposerIndex: pb.ProposerIndex,
		parentRoot:    bytesutil.ToBytes32(pb.ParentRoot),
		stateRoot:     bytesutil.ToBytes32(pb.StateRoot),
		body:          body,
	}
	return b, nil
}

func initBlockBodyFromProtoAltair(pb *eth.BeaconBlockBodyAltair) (*BeaconBlockBody, error) {
	if pb == nil {
		return nil, errNilBlockBody
	}

	b := &BeaconBlockBody{
		version:           version.Altair,
		randaoReveal:      bytesutil.ToBytes96(pb.RandaoReveal),
		eth1Data:          pb.Eth1Data,
		graffiti:          bytesutil.ToBytes32(pb.Graffiti),
		proposerSlashings: pb.ProposerSlashings,
		attesterSlashings: pb.AttesterSlashings,
		attestations:      pb.Attestations,
		deposits:          pb.Deposits,
		voluntaryExits:    pb.VoluntaryExits,
		syncAggregate:     pb.SyncAggregate,
	}
	return b, nil
}

// ----------------------------------------------------------------------------
// Bellatrix
// ----------------------------------------------------------------------------

func initSignedBlockFromProtoBellatrix(pb *eth.SignedBeaconBlockBellatrix) (*SignedBeaconBlock, error) {
	if pb == nil {
		return nil, errNilBlock
	}

	block, err := initBlockFromProtoBellatrix(pb.Block)
	if err != nil {
		return nil, fmt.Errorf("initialize Bellatrix block: %w", err)
	}
	b := &SignedBeaconBlock{
		version:   version.Bellatrix,
		block:     block,
		signature: bytesutil.ToBytes96(pb.Signature),
	}
	return b, nil
}

func initBlindedSignedBlockFromProtoBellatrix(pb *eth.SignedBlindedBeaconBlockBellatrix) (*SignedBeaconBlock, error) {
	if pb == nil {
		return nil, errNilBlock
	}

	block, err := initBlindedBlockFromProtoBellatrix(pb.Block)
	if err != nil {
		return nil, err
	}
	b := &SignedBeaconBlock{
		version:   version.Bellatrix,
		block:     block,
		signature: bytesutil.ToBytes96(pb.Signature),
	}
	return b, nil
}

func initBlockFromProtoBellatrix(pb *eth.BeaconBlockBellatrix) (*BeaconBlock, error) {
	if pb == nil {
		return nil, errNilBlock
	}

	body, err := initBlockBodyFromProtoBellatrix(pb.Body)
	if err != nil {
		return nil, fmt.Errorf("initialize Bellatrix block body: %w", err)
	}
	b := &BeaconBlock{
		version:       version.Bellatrix,
		slot:          pb.Slot,
		proposerIndex: pb.ProposerIndex,
		parentRoot:    bytesutil.ToBytes32(pb.ParentRoot),
		stateRoot:     bytesutil.ToBytes32(pb.StateRoot),
		body:          body,
	}
	return b, nil
}

func initBlindedBlockFromProtoBellatrix(pb *eth.BlindedBeaconBlockBellatrix) (*BeaconBlock, error) {
	if pb == nil {
		return nil, errNilBlock
	}

	body, err := initBlindedBlockBodyFromProtoBellatrix(pb.Body)
	if err != nil {
		return nil, err
	}
	b := &BeaconBlock{
		version:       version.Bellatrix,
		slot:          pb.Slot,
		proposerIndex: pb.ProposerIndex,
		parentRoot:    bytesutil.ToBytes32(pb.ParentRoot),
		stateRoot:     bytesutil.ToBytes32(pb.StateRoot),
		body:          body,
	}
	return b, nil
}

func initBlockBodyFromProtoBellatrix(pb *eth.BeaconBlockBodyBellatrix) (*BeaconBlockBody, error) {
	if pb == nil {
		return nil, errNilBlockBody
	}

	p, err := WrappedExecutionPayload(pb.ExecutionPayload)
	// We allow the payload to be nil
	if err != nil && !errors.Is(err, consensus_types.ErrNilObjectWrapped) {
		return nil, err
	}
	b := &BeaconBlockBody{
		version:           version.Bellatrix,
		randaoReveal:      bytesutil.ToBytes96(pb.RandaoReveal),
		eth1Data:          pb.Eth1Data,
		graffiti:          bytesutil.ToBytes32(pb.Graffiti),
		proposerSlashings: pb.ProposerSlashings,
		attesterSlashings: pb.AttesterSlashings,
		attestations:      pb.Attestations,
		deposits:          pb.Deposits,
		voluntaryExits:    pb.VoluntaryExits,
		syncAggregate:     pb.SyncAggregate,
		executionPayload:  p,
	}
	return b, nil
}

func initBlindedBlockBodyFromProtoBellatrix(pb *eth.BlindedBeaconBlockBodyBellatrix) (*BeaconBlockBody, error) {
	if pb == nil {
		return nil, errNilBlockBody
	}

	ph, err := WrappedExecutionPayloadHeader(pb.ExecutionPayloadHeader)
	// We allow the payload to be nil
	if err != nil && !errors.Is(err, consensus_types.ErrNilObjectWrapped) {
		return nil, err
	}
	b := &BeaconBlockBody{
		version:                version.Bellatrix,
		randaoReveal:           bytesutil.ToBytes96(pb.RandaoReveal),
		eth1Data:               pb.Eth1Data,
		graffiti:               bytesutil.ToBytes32(pb.Graffiti),
		proposerSlashings:      pb.ProposerSlashings,
		attesterSlashings:      pb.AttesterSlashings,
		attestations:           pb.Attestations,
		deposits:               pb.Deposits,
		voluntaryExits:         pb.VoluntaryExits,
		syncAggregate:          pb.SyncAggregate,
		executionPayloadHeader: ph,
	}
	return b, nil
}

// ----------------------------------------------------------------------------
// Capella
// ----------------------------------------------------------------------------

func initSignedBlockFromProtoCapella(pb *eth.SignedBeaconBlockCapella) (*SignedBeaconBlock, error) {
	if pb == nil {
		return nil, errNilBlock
	}

	block, err := initBlockFromProtoCapella(pb.Block)
	if err != nil {
		return nil, fmt.Errorf("initialize Capella block: %w", err)
	}
	b := &SignedBeaconBlock{
		version:   version.Capella,
		block:     block,
		signature: bytesutil.ToBytes96(pb.Signature),
	}
	return b, nil
}

func initBlindedSignedBlockFromProtoCapella(pb *eth.SignedBlindedBeaconBlockCapella) (*SignedBeaconBlock, error) {
	if pb == nil {
		return nil, errNilBlock
	}

	block, err := initBlindedBlockFromProtoCapella(pb.Block)
	if err != nil {
		return nil, err
	}
	b := &SignedBeaconBlock{
		version:   version.Capella,
		block:     block,
		signature: bytesutil.ToBytes96(pb.Signature),
	}
	return b, nil
}

func initBlockFromProtoCapella(pb *eth.BeaconBlockCapella) (*BeaconBlock, error) {
	if pb == nil {
		return nil, errNilBlock
	}

	body, err := initBlockBodyFromProtoCapella(pb.Body)
	if err != nil {
		return nil, fmt.Errorf("initialize Capella block body: %w", err)
	}
	b := &BeaconBlock{
		version:       version.Capella,
		slot:          pb.Slot,
		proposerIndex: pb.ProposerIndex,
		parentRoot:    bytesutil.ToBytes32(pb.ParentRoot),
		stateRoot:     bytesutil.ToBytes32(pb.StateRoot),
		body:          body,
	}
	return b, nil
}

func initBlindedBlockFromProtoCapella(pb *eth.BlindedBeaconBlockCapella) (*BeaconBlock, error) {
	if pb == nil {
		return nil, errNilBlock
	}

	body, err := initBlindedBlockBodyFromProtoCapella(pb.Body)
	if err != nil {
		return nil, err
	}
	b := &BeaconBlock{
		version:       version.Capella,
		slot:          pb.Slot,
		proposerIndex: pb.ProposerIndex,
		parentRoot:    bytesutil.ToBytes32(pb.ParentRoot),
		stateRoot:     bytesutil.ToBytes32(pb.StateRoot),
		body:          body,
	}
	return b, nil
}

func initBlockBodyFromProtoCapella(pb *eth.BeaconBlockBodyCapella) (*BeaconBlockBody, error) {
	if pb == nil {
		return nil, errNilBlockBody
	}

	p, err := WrappedExecutionPayloadCapella(pb.ExecutionPayload)
	// We allow the payload to be nil
	if err != nil && !errors.Is(err, consensus_types.ErrNilObjectWrapped) {
		return nil, err
	}
	b := &BeaconBlockBody{
		version:               version.Capella,
		randaoReveal:          bytesutil.ToBytes96(pb.RandaoReveal),
		eth1Data:              pb.Eth1Data,
		graffiti:              bytesutil.ToBytes32(pb.Graffiti),
		proposerSlashings:     pb.ProposerSlashings,
		attesterSlashings:     pb.AttesterSlashings,
		attestations:          pb.Attestations,
		deposits:              pb.Deposits,
		voluntaryExits:        pb.VoluntaryExits,
		syncAggregate:         pb.SyncAggregate,
		executionPayload:      p,
		blsToExecutionChanges: pb.BlsToExecutionChanges,
	}
	return b, nil
}

func initBlindedBlockBodyFromProtoCapella(pb *eth.BlindedBeaconBlockBodyCapella) (*BeaconBlockBody, error) {
	if pb == nil {
		return nil, errNilBlockBody
	}

	ph, err := WrappedExecutionPayloadHeaderCapella(pb.ExecutionPayloadHeader)
	// We allow the payload to be nil
	if err != nil && !errors.Is(err, consensus_types.ErrNilObjectWrapped) {
		return nil, err
	}
	b := &BeaconBlockBody{
		version:                version.Capella,
		randaoReveal:           bytesutil.ToBytes96(pb.RandaoReveal),
		eth1Data:               pb.Eth1Data,
		graffiti:               bytesutil.ToBytes32(pb.Graffiti),
		proposerSlashings:      pb.ProposerSlashings,
		attesterSlashings:      pb.AttesterSlashings,
		attestations:           pb.Attestations,
		deposits:               pb.Deposits,
		voluntaryExits:         pb.VoluntaryExits,
		syncAggregate:          pb.SyncAggregate,
		executionPayloadHeader: ph,
		blsToExecutionChanges:  pb.BlsToExecutionChanges,
	}
	return b, nil
}

// ----------------------------------------------------------------------------
// Deneb
// ----------------------------------------------------------------------------

func initSignedBlockFromProtoDeneb(pb *eth.SignedBeaconBlockDeneb) (*SignedBeaconBlock, error) {
	if pb == nil {
		return nil, errNilBlock
	}

	block, err := initBlockFromProtoDeneb(pb.Block)
	if err != nil {
		return nil, fmt.Errorf("initialize Deneb block: %w", err)
	}
	b := &SignedBeaconBlock{
		version:   version.Deneb,
		block:     block,
		signature: bytesutil.ToBytes96(pb.Signature),
	}
	return b, nil
}

func initBlindedSignedBlockFromProtoDeneb(pb *eth.SignedBlindedBeaconBlockDeneb) (*SignedBeaconBlock, error) {
	if pb == nil {
		return nil, errNilBlock
	}

	block, err := initBlindedBlockFromProtoDeneb(pb.Message)
	if err != nil {
		return nil, err
	}
	b := &SignedBeaconBlock{
		version:   version.Deneb,
		block:     block,
		signature: bytesutil.ToBytes96(pb.Signature),
	}
	return b, nil
}

func initBlockFromProtoDeneb(pb *eth.BeaconBlockDeneb) (*BeaconBlock, error) {
	if pb == nil {
		return nil, errNilBlock
	}

	body, err := initBlockBodyFromProtoDeneb(pb.Body)
	if err != nil {
		return nil, fmt.Errorf("initialize Deneb block body: %w", err)
	}
	b := &BeaconBlock{
		version:       version.Deneb,
		slot:          pb.Slot,
		proposerIndex: pb.ProposerIndex,
		parentRoot:    bytesutil.ToBytes32(pb.ParentRoot),
		stateRoot:     bytesutil.ToBytes32(pb.StateRoot),
		body:          body,
	}
	return b, nil
}

func initBlindedBlockFromProtoDeneb(pb *eth.BlindedBeaconBlockDeneb) (*BeaconBlock, error) {
	if pb == nil {
		return nil, errNilBlock
	}

	body, err := initBlindedBlockBodyFromProtoDeneb(pb.Body)
	if err != nil {
		return nil, err
	}
	b := &BeaconBlock{
		version:       version.Deneb,
		slot:          pb.Slot,
		proposerIndex: pb.ProposerIndex,
		parentRoot:    bytesutil.ToBytes32(pb.ParentRoot),
		stateRoot:     bytesutil.ToBytes32(pb.StateRoot),
		body:          body,
	}
	return b, nil
}

func initBlockBodyFromProtoDeneb(pb *eth.BeaconBlockBodyDeneb) (*BeaconBlockBody, error) {
	if pb == nil {
		return nil, errNilBlockBody
	}

	p, err := WrappedExecutionPayloadDeneb(pb.ExecutionPayload)
	// We allow the payload to be nil
	if err != nil && !errors.Is(err, consensus_types.ErrNilObjectWrapped) {
		return nil, err
	}
	b := &BeaconBlockBody{
		version:               version.Deneb,
		randaoReveal:          bytesutil.ToBytes96(pb.RandaoReveal),
		eth1Data:              pb.Eth1Data,
		graffiti:              bytesutil.ToBytes32(pb.Graffiti),
		proposerSlashings:     pb.ProposerSlashings,
		attesterSlashings:     pb.AttesterSlashings,
		attestations:          pb.Attestations,
		deposits:              pb.Deposits,
		voluntaryExits:        pb.VoluntaryExits,
		syncAggregate:         pb.SyncAggregate,
		executionPayload:      p,
		blsToExecutionChanges: pb.BlsToExecutionChanges,
		blobKzgCommitments:    pb.BlobKzgCommitments,
	}
	return b, nil
}

func initBlindedBlockBodyFromProtoDeneb(pb *eth.BlindedBeaconBlockBodyDeneb) (*BeaconBlockBody, error) {
	if pb == nil {
		return nil, errNilBlockBody
	}

	ph, err := WrappedExecutionPayloadHeaderDeneb(pb.ExecutionPayloadHeader)
	// We allow the payload to be nil
	if err != nil && !errors.Is(err, consensus_types.ErrNilObjectWrapped) {
		return nil, err
	}
	b := &BeaconBlockBody{
		version:                version.Deneb,
		randaoReveal:           bytesutil.ToBytes96(pb.RandaoReveal),
		eth1Data:               pb.Eth1Data,
		graffiti:               bytesutil.ToBytes32(pb.Graffiti),
		proposerSlashings:      pb.ProposerSlashings,
		attesterSlashings:      pb.AttesterSlashings,
		attestations:           pb.Attestations,
		deposits:               pb.Deposits,
		voluntaryExits:         pb.VoluntaryExits,
		syncAggregate:          pb.SyncAggregate,
		executionPayloadHeader: ph,
		blsToExecutionChanges:  pb.BlsToExecutionChanges,
		blobKzgCommitments:     pb.BlobKzgCommitments,
	}
	return b, nil
}

// ----------------------------------------------------------------------------
// Electra
// ----------------------------------------------------------------------------

func initSignedBlockFromProtoElectra(pb *eth.SignedBeaconBlockElectra) (*SignedBeaconBlock, error) {
	if pb == nil {
		return nil, errNilBlock
	}

	block, err := initBlockFromProtoElectra(pb.Block)
	if err != nil {
		return nil, fmt.Errorf("initialize Electra block: %w", err)
	}
	b := &SignedBeaconBlock{
		version:   version.Electra,
		block:     block,
		signature: bytesutil.ToBytes96(pb.Signature),
	}
	return b, nil
}

func initBlindedSignedBlockFromProtoElectra(pb *eth.SignedBlindedBeaconBlockElectra) (*SignedBeaconBlock, error) {
	if pb == nil {
		return nil, errNilBlock
	}

	block, err := initBlindedBlockFromProtoElectra(pb.Message)
	if err != nil {
		return nil, err
	}
	b := &SignedBeaconBlock{
		version:   version.Electra,
		block:     block,
		signature: bytesutil.ToBytes96(pb.Signature),
	}
	return b, nil
}

func initBlockFromProtoElectra(pb *eth.BeaconBlockElectra) (*BeaconBlock, error) {
	if pb == nil {
		return nil, errNilBlock
	}

	body, err := initBlockBodyFromProtoElectra(pb.Body)
	if err != nil {
		return nil, fmt.Errorf("initialize Electra block body: %w", err)
	}
	b := &BeaconBlock{
		version:       version.Electra,
		slot:          pb.Slot,
		proposerIndex: pb.ProposerIndex,
		parentRoot:    bytesutil.ToBytes32(pb.ParentRoot),
		stateRoot:     bytesutil.ToBytes32(pb.StateRoot),
		body:          body,
	}
	return b, nil
}

func initBlindedBlockFromProtoElectra(pb *eth.BlindedBeaconBlockElectra) (*BeaconBlock, error) {
	if pb == nil {
		return nil, errNilBlock
	}

	body, err := initBlindedBlockBodyFromProtoElectra(pb.Body)
	if err != nil {
		return nil, err
	}
	b := &BeaconBlock{
		version:       version.Electra,
		slot:          pb.Slot,
		proposerIndex: pb.ProposerIndex,
		parentRoot:    bytesutil.ToBytes32(pb.ParentRoot),
		stateRoot:     bytesutil.ToBytes32(pb.StateRoot),
		body:          body,
	}
	return b, nil
}

func initBlockBodyFromProtoElectra(pb *eth.BeaconBlockBodyElectra) (*BeaconBlockBody, error) {
	if pb == nil {
		return nil, errNilBlockBody
	}

	p, err := WrappedExecutionPayloadDeneb(pb.ExecutionPayload)
	// We allow the payload to be nil
	if err != nil && !errors.Is(err, consensus_types.ErrNilObjectWrapped) {
		return nil, err
	}
	er := pb.ExecutionRequests
	if er == nil {
		er = &enginev1.ExecutionRequests{}
	}
	b := &BeaconBlockBody{
		version:                  version.Electra,
		randaoReveal:             bytesutil.ToBytes96(pb.RandaoReveal),
		eth1Data:                 pb.Eth1Data,
		graffiti:                 bytesutil.ToBytes32(pb.Graffiti),
		proposerSlashings:        pb.ProposerSlashings,
		attesterSlashingsElectra: pb.AttesterSlashings,
		attestationsElectra:      pb.Attestations,
		deposits:                 pb.Deposits,
		voluntaryExits:           pb.VoluntaryExits,
		syncAggregate:            pb.SyncAggregate,
		executionPayload:         p,
		blsToExecutionChanges:    pb.BlsToExecutionChanges,
		blobKzgCommitments:       pb.BlobKzgCommitments,
		executionRequests:        er,
	}
	return b, nil
}

func initBlindedBlockBodyFromProtoElectra(pb *eth.BlindedBeaconBlockBodyElectra) (*BeaconBlockBody, error) {
	if pb == nil {
		return nil, errNilBlockBody
	}

	ph, err := WrappedExecutionPayloadHeaderDeneb(pb.ExecutionPayloadHeader)
	// We allow the payload to be nil
	if err != nil && !errors.Is(err, consensus_types.ErrNilObjectWrapped) {
		return nil, err
	}
	er := pb.ExecutionRequests
	if er == nil {
		er = &enginev1.ExecutionRequests{}
	}
	b := &BeaconBlockBody{
		version:                  version.Electra,
		randaoReveal:             bytesutil.ToBytes96(pb.RandaoReveal),
		eth1Data:                 pb.Eth1Data,
		graffiti:                 bytesutil.ToBytes32(pb.Graffiti),
		proposerSlashings:        pb.ProposerSlashings,
		attesterSlashingsElectra: pb.AttesterSlashings,
		attestationsElectra:      pb.Attestations,
		deposits:                 pb.Deposits,
		voluntaryExits:           pb.VoluntaryExits,
		syncAggregate:            pb.SyncAggregate,
		executionPayloadHeader:   ph,
		blsToExecutionChanges:    pb.BlsToExecutionChanges,
		blobKzgCommitments:       pb.BlobKzgCommitments,
		executionRequests:        er,
	}
	return b, nil
}

// ----------------------------------------------------------------------------
// Fulu
// ----------------------------------------------------------------------------

func initSignedBlockFromProtoFulu(pb *eth.SignedBeaconBlockFulu) (*SignedBeaconBlock, error) {
	if pb == nil {
		return nil, errNilBlock
	}

	block, err := initBlockFromProtoFulu(pb.Block)
	if err != nil {
		return nil, fmt.Errorf("initialize Fulu block: %w", err)
	}
	b := &SignedBeaconBlock{
		version:   version.Fulu,
		block:     block,
		signature: bytesutil.ToBytes96(pb.Signature),
	}
	return b, nil
}

func initBlindedSignedBlockFromProtoFulu(pb *eth.SignedBlindedBeaconBlockFulu) (*SignedBeaconBlock, error) {
	if pb == nil {
		return nil, errNilBlock
	}

	block, err := initBlindedBlockFromProtoFulu(pb.Message)
	if err != nil {
		return nil, err
	}
	b := &SignedBeaconBlock{
		version:   version.Fulu,
		block:     block,
		signature: bytesutil.ToBytes96(pb.Signature),
	}
	return b, nil
}

func initBlockFromProtoFulu(pb *eth.BeaconBlockElectra) (*BeaconBlock, error) {
	if pb == nil {
		return nil, errNilBlock
	}

	body, err := initBlockBodyFromProtoFulu(pb.Body)
	if err != nil {
		return nil, fmt.Errorf("initialize Fulu block body: %w", err)
	}
	b := &BeaconBlock{
		version:       version.Fulu,
		slot:          pb.Slot,
		proposerIndex: pb.ProposerIndex,
		parentRoot:    bytesutil.ToBytes32(pb.ParentRoot),
		stateRoot:     bytesutil.ToBytes32(pb.StateRoot),
		body:          body,
	}
	return b, nil
}

func initBlindedBlockFromProtoFulu(pb *eth.BlindedBeaconBlockFulu) (*BeaconBlock, error) {
	if pb == nil {
		return nil, errNilBlock
	}

	body, err := initBlindedBlockBodyFromProtoFulu(pb.Body)
	if err != nil {
		return nil, err
	}
	b := &BeaconBlock{
		version:       version.Fulu,
		slot:          pb.Slot,
		proposerIndex: pb.ProposerIndex,
		parentRoot:    bytesutil.ToBytes32(pb.ParentRoot),
		stateRoot:     bytesutil.ToBytes32(pb.StateRoot),
		body:          body,
	}
	return b, nil
}

func initBlockBodyFromProtoFulu(pb *eth.BeaconBlockBodyElectra) (*BeaconBlockBody, error) {
	if pb == nil {
		return nil, errNilBlockBody
	}

	p, err := WrappedExecutionPayloadDeneb(pb.ExecutionPayload)
	// We allow the payload to be nil
	if err != nil && !errors.Is(err, consensus_types.ErrNilObjectWrapped) {
		return nil, err
	}
	er := pb.ExecutionRequests
	if er == nil {
		er = &enginev1.ExecutionRequests{}
	}
	b := &BeaconBlockBody{
		version:                  version.Fulu,
		randaoReveal:             bytesutil.ToBytes96(pb.RandaoReveal),
		eth1Data:                 pb.Eth1Data,
		graffiti:                 bytesutil.ToBytes32(pb.Graffiti),
		proposerSlashings:        pb.ProposerSlashings,
		attesterSlashingsElectra: pb.AttesterSlashings,
		attestationsElectra:      pb.Attestations,
		deposits:                 pb.Deposits,
		voluntaryExits:           pb.VoluntaryExits,
		syncAggregate:            pb.SyncAggregate,
		executionPayload:         p,
		blsToExecutionChanges:    pb.BlsToExecutionChanges,
		blobKzgCommitments:       pb.BlobKzgCommitments,
		executionRequests:        er,
	}
	return b, nil
}

func initBlindedBlockBodyFromProtoFulu(pb *eth.BlindedBeaconBlockBodyElectra) (*BeaconBlockBody, error) {
	if pb == nil {
		return nil, errNilBlockBody
	}

	ph, err := WrappedExecutionPayloadHeaderDeneb(pb.ExecutionPayloadHeader)
	// We allow the payload to be nil
	if err != nil && !errors.Is(err, consensus_types.ErrNilObjectWrapped) {
		return nil, err
	}
	er := pb.ExecutionRequests
	if er == nil {
		er = &enginev1.ExecutionRequests{}
	}
	b := &BeaconBlockBody{
		version:                  version.Fulu,
		randaoReveal:             bytesutil.ToBytes96(pb.RandaoReveal),
		eth1Data:                 pb.Eth1Data,
		graffiti:                 bytesutil.ToBytes32(pb.Graffiti),
		proposerSlashings:        pb.ProposerSlashings,
		attesterSlashingsElectra: pb.AttesterSlashings,
		attestationsElectra:      pb.Attestations,
		deposits:                 pb.Deposits,
		voluntaryExits:           pb.VoluntaryExits,
		syncAggregate:            pb.SyncAggregate,
		executionPayloadHeader:   ph,
		blsToExecutionChanges:    pb.BlsToExecutionChanges,
		blobKzgCommitments:       pb.BlobKzgCommitments,
		executionRequests:        er,
	}
	return b, nil
}

// ----------------------------------------------------------------------------
// Gloas
// ----------------------------------------------------------------------------

func initSignedBlockFromProtoGloas(pb *eth.SignedBeaconBlockGloas) (*SignedBeaconBlock, error) {
	if pb == nil {
		return nil, errNilBlock
	}

	block, err := initBlockFromProtoGloas(pb.Block)
	if err != nil {
		return nil, fmt.Errorf("initialize Gloas block: %w", err)
	}
	b := &SignedBeaconBlock{
		version:   version.Gloas,
		block:     block,
		signature: bytesutil.ToBytes96(pb.Signature),
	}
	return b, nil
}

func initBlockFromProtoGloas(pb *eth.BeaconBlockGloas) (*BeaconBlock, error) {
	if pb == nil {
		return nil, errNilBlock
	}

	body, err := initBlockBodyFromProtoGloas(pb.Body)
	if err != nil {
		return nil, fmt.Errorf("initialize Gloas block body: %w", err)
	}
	b := &BeaconBlock{
		version:       version.Gloas,
		slot:          pb.Slot,
		proposerIndex: pb.ProposerIndex,
		parentRoot:    bytesutil.ToBytes32(pb.ParentRoot),
		stateRoot:     bytesutil.ToBytes32(pb.StateRoot),
		body:          body,
	}
	return b, nil
}

func initBlockBodyFromProtoGloas(pb *eth.BeaconBlockBodyGloas) (*BeaconBlockBody, error) {
	if pb == nil {
		return nil, errNilBlockBody
	}

	per := pb.ParentExecutionRequests
	if per == nil {
		per = &enginev1.ExecutionRequestsGloas{}
	}
	b := &BeaconBlockBody{
		version:                   version.Gloas,
		randaoReveal:              bytesutil.ToBytes96(pb.RandaoReveal),
		eth1Data:                  pb.Eth1Data,
		graffiti:                  bytesutil.ToBytes32(pb.Graffiti),
		proposerSlashings:         pb.ProposerSlashings,
		attesterSlashingsGloas:    pb.AttesterSlashings,
		attestationsGloas:         pb.Attestations,
		deposits:                  pb.Deposits,
		voluntaryExits:            pb.VoluntaryExits,
		syncAggregate:             pb.SyncAggregate,
		blsToExecutionChanges:     pb.BlsToExecutionChanges,
		signedExecutionPayloadBid: pb.SignedExecutionPayloadBid,
		payloadAttestations:       pb.PayloadAttestations,
		parentExecutionRequests:   per,
	}
	return b, nil
}

// ----------------------------------------------------------------------------
// Heze
// ----------------------------------------------------------------------------

func initSignedBlockFromProtoHeze(pb *eth.SignedBeaconBlockHeze) (*SignedBeaconBlock, error) {
	if pb == nil {
		return nil, errNilBlock
	}

	block, err := initBlockFromProtoHeze(pb.Block)
	if err != nil {
		return nil, fmt.Errorf("initialize Heze block: %w", err)
	}
	b := &SignedBeaconBlock{
		version:   version.Heze,
		block:     block,
		signature: bytesutil.ToBytes96(pb.Signature),
	}
	return b, nil
}

func initBlockFromProtoHeze(pb *eth.BeaconBlockHeze) (*BeaconBlock, error) {
	if pb == nil {
		return nil, errNilBlock
	}

	body, err := initBlockBodyFromProtoHeze(pb.Body)
	if err != nil {
		return nil, fmt.Errorf("initialize Heze block body: %w", err)
	}
	b := &BeaconBlock{
		version:       version.Heze,
		slot:          pb.Slot,
		proposerIndex: pb.ProposerIndex,
		parentRoot:    bytesutil.ToBytes32(pb.ParentRoot),
		stateRoot:     bytesutil.ToBytes32(pb.StateRoot),
		body:          body,
	}
	return b, nil
}

func initBlockBodyFromProtoHeze(pb *eth.BeaconBlockBodyHeze) (*BeaconBlockBody, error) {
	if pb == nil {
		return nil, errNilBlockBody
	}

	per := pb.ParentExecutionRequests
	if per == nil {
		per = &enginev1.ExecutionRequestsGloas{}
	}
	b := &BeaconBlockBody{
		version:                       version.Heze,
		randaoReveal:                  bytesutil.ToBytes96(pb.RandaoReveal),
		eth1Data:                      pb.Eth1Data,
		graffiti:                      bytesutil.ToBytes32(pb.Graffiti),
		proposerSlashings:             pb.ProposerSlashings,
		attesterSlashingsGloas:        pb.AttesterSlashings,
		attestationsGloas:             pb.Attestations,
		deposits:                      pb.Deposits,
		voluntaryExits:                pb.VoluntaryExits,
		syncAggregate:                 pb.SyncAggregate,
		blsToExecutionChanges:         pb.BlsToExecutionChanges,
		signedExecutionPayloadBidHeze: pb.SignedExecutionPayloadBid,
		payloadAttestations:           pb.PayloadAttestations,
		parentExecutionRequests:       per,
	}
	return b, nil
}

// ----------------------------------------------------------------------------
// Decoupled
// ----------------------------------------------------------------------------

func initSignedBlockFromProtoDecoupled(pb *eth.SignedBeaconBlockDecoupled) (*SignedBeaconBlock, error) {
	if pb == nil {
		return nil, errNilBlock
	}

	block, err := initBlockFromProtoDecoupled(pb.Block)
	if err != nil {
		return nil, err
	}
	b := &SignedBeaconBlock{
		version:   version.Decoupled,
		block:     block,
		signature: bytesutil.ToBytes96(pb.Signature),
	}
	return b, nil
}

func initBlockFromProtoDecoupled(pb *eth.BeaconBlockDecoupled) (*BeaconBlock, error) {
	if pb == nil {
		return nil, errNilBlock
	}

	body, err := initBlockBodyFromProtoDecoupled(pb.Body)
	if err != nil {
		return nil, err
	}
	b := &BeaconBlock{
		version:       version.Decoupled,
		slot:          pb.Slot,
		proposerIndex: pb.ProposerIndex,
		parentRoot:    bytesutil.ToBytes32(pb.ParentRoot),
		stateRoot:     bytesutil.ToBytes32(pb.StateRoot),
		body:          body,
	}
	return b, nil
}

func initBlockBodyFromProtoDecoupled(pb *eth.BeaconBlockBodyDecoupled) (*BeaconBlockBody, error) {
	if pb == nil {
		return nil, errNilBlockBody
	}

	per := pb.ParentExecutionRequests
	if per == nil {
		per = &enginev1.ExecutionRequestsGloas{}
	}
	b := &BeaconBlockBody{
		version:                   version.Decoupled,
		randaoReveal:              bytesutil.ToBytes96(pb.RandaoReveal),
		eth1Data:                  pb.Eth1Data,
		graffiti:                  bytesutil.ToBytes32(pb.Graffiti),
		proposerSlashings:         pb.ProposerSlashings,
		attesterSlashingsGloas:    pb.AttesterSlashings,
		attestationsDecoupled:     pb.Attestations,
		availableAttestations:     pb.AvailableAttestations,
		supportVotes:              pb.SupportVotes,
		deposits:                  pb.Deposits,
		voluntaryExits:            pb.VoluntaryExits,
		syncAggregate:             pb.SyncAggregate,
		blsToExecutionChanges:     pb.BlsToExecutionChanges,
		signedExecutionPayloadBid: pb.SignedExecutionPayloadBid,
		payloadAttestations:       pb.PayloadAttestations,
		parentExecutionRequests:   per,
	}
	return b, nil
}
