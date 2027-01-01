package blocks

import (
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/signing"
	field_params "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	consensus_types "github.com/OffchainLabs/prysm/v7/consensus-types"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
)

type signedExecutionPayloadBidIzar struct {
	bid *ethpb.SignedExecutionPayloadBidIzar
}

func WrappedROSignedExecutionPayloadBidIzar(pb *ethpb.SignedExecutionPayloadBidIzar) (interfaces.ROSignedExecutionPayloadBid, error) {
	wrapper := signedExecutionPayloadBidIzar{bid: pb}
	if wrapper.IsNil() {
		return nil, consensus_types.ErrNilObjectWrapped
	}
	return wrapper, nil
}

func (s signedExecutionPayloadBidIzar) IsNil() bool {
	if s.bid == nil {
		return true
	}
	if _, err := WrappedROExecutionPayloadBid(s.bid.Message); err != nil {
		return true
	}
	return len(s.bid.Signature) != field_params.XMSSSignatureLength
}

func (s signedExecutionPayloadBidIzar) Bid() interfaces.ROExecutionPayloadBid {
	return executionPayloadBidGloas{payload: s.bid.Message}
}

func (s signedExecutionPayloadBidIzar) SigningRoot(domain []byte) ([32]byte, error) {
	return signing.ComputeSigningRoot(s.bid.Message, domain)
}

func (signedExecutionPayloadBidIzar) Signature() [field_params.BLSSignatureLength]byte {
	return [field_params.BLSSignatureLength]byte{}
}

func (s signedExecutionPayloadBidIzar) XMSSSignature() []byte {
	return s.bid.Signature
}

func (s signedExecutionPayloadBidIzar) HashTreeRoot() ([32]byte, error) {
	return s.bid.HashTreeRoot()
}
