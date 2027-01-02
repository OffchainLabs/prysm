package blocks

import (
	"bytes"
	"fmt"

	consensus_types "github.com/OffchainLabs/prysm/v7/consensus-types"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	eth "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
)

func initSignedBlockFromProtoIzar(pb *eth.SignedBeaconBlockIzar) (*SignedBeaconBlock, error) {
	if pb == nil {
		return nil, errNilBlock
	}
	block, err := initBlockFromProtoIzar(pb.Block)
	if err != nil {
		return nil, fmt.Errorf("initialize Izar block: %w", err)
	}
	return &SignedBeaconBlock{
		version:       version.Izar,
		block:         block,
		xmssSignature: bytes.Clone(pb.Signature),
	}, nil
}

func initBlockFromProtoIzar(pb *eth.BeaconBlockIzar) (*BeaconBlock, error) {
	if pb == nil {
		return nil, errNilBlock
	}
	body, err := initBlockBodyFromProtoIzar(pb.Body)
	if err != nil {
		return nil, fmt.Errorf("initialize Izar block body: %w", err)
	}
	return &BeaconBlock{
		version:       version.Izar,
		slot:          pb.Slot,
		proposerIndex: pb.ProposerIndex,
		parentRoot:    bytesutil.ToBytes32(pb.ParentRoot),
		stateRoot:     bytesutil.ToBytes32(pb.StateRoot),
		body:          body,
	}, nil
}

func initBlockBodyFromProtoIzar(pb *eth.BeaconBlockBodyIzar) (*BeaconBlockBody, error) {
	if pb == nil {
		return nil, errNilBlockBody
	}
	per := pb.ParentExecutionRequests
	if per == nil {
		per = &enginev1.ExecutionRequestsIzar{}
	}
	return &BeaconBlockBody{
		version:                       version.Izar,
		vrfProof:                      bytes.Join(pb.RandaoReveal, nil),
		graffiti:                      bytesutil.ToBytes32(pb.Graffiti),
		proposerSlashingsIzar:         pb.ProposerSlashings,
		attesterSlashingsIzar:         pb.AttesterSlashings,
		attestationsIzar:              pb.Attestations,
		signedExecutionPayloadBidIzar: pb.SignedExecutionPayloadBid,
		parentExecutionRequestsIzar:   per,
	}, nil
}

func (b *SignedBeaconBlock) XMSSSignature() []byte {
	return b.xmssSignature
}

func (b *BeaconBlockBody) VRFProof() ([]byte, error) {
	if b.version < version.Izar {
		return nil, consensus_types.ErrNotSupported("VRFProof", b.version)
	}
	return b.vrfProof, nil
}

func (b *BeaconBlockBody) ProposerSlashingsIzar() ([]*eth.ProposerSlashingIzar, error) {
	if b.version < version.Izar {
		return nil, consensus_types.ErrNotSupported("ProposerSlashingsIzar", b.version)
	}
	return b.proposerSlashingsIzar, nil
}

func (b *BeaconBlockBody) ParentExecutionRequestsIzar() (*enginev1.ExecutionRequestsIzar, error) {
	if b.version < version.Izar {
		return nil, consensus_types.ErrNotSupported("ParentExecutionRequestsIzar", b.version)
	}
	return b.parentExecutionRequestsIzar, nil
}

func (b *SignedBeaconBlock) SetProposerSlashingsIzar(p []*eth.ProposerSlashingIzar) error {
	if b.version < version.Izar {
		return consensus_types.ErrNotSupported("SetProposerSlashingsIzar", b.version)
	}
	b.block.body.proposerSlashingsIzar = p
	return nil
}

func (b *SignedBeaconBlock) SetParentExecutionRequestsIzar(r *enginev1.ExecutionRequestsIzar) error {
	if b.version < version.Izar {
		return consensus_types.ErrNotSupported("SetParentExecutionRequestsIzar", b.version)
	}
	b.block.body.parentExecutionRequestsIzar = r
	return nil
}
