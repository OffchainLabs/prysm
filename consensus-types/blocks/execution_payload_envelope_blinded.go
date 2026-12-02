package blocks

import (
	field_params "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	consensus_types "github.com/OffchainLabs/prysm/v7/consensus-types"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"google.golang.org/protobuf/proto"
)

// blindedExecutionPayloadEnvelopeHeze reuses the Gloas blinded getters through a Gloas view that shares the Heze fields.
type blindedExecutionPayloadEnvelopeHeze struct {
	blindedExecutionPayloadEnvelope
	claims []*enginev1.OmissionClaim
}

// WrappedROBlindedExecutionPayloadEnvelopeHeze wraps a blinded Heze execution payload envelope proto in a read-only interface.
func WrappedROBlindedExecutionPayloadEnvelopeHeze(p *ethpb.BlindedExecutionPayloadEnvelopeHeze) (interfaces.ROBlindedExecutionPayloadEnvelope, error) {
	if p == nil {
		return nil, consensus_types.ErrNilObjectWrapped
	}
	w := &blindedExecutionPayloadEnvelopeHeze{
		blindedExecutionPayloadEnvelope: blindedExecutionPayloadEnvelope{p: &ethpb.BlindedExecutionPayloadEnvelope{
			BlockHash:             p.BlockHash,
			ExecutionRequests:     p.ExecutionRequests,
			BuilderIndex:          p.BuilderIndex,
			BeaconBlockRoot:       p.BeaconBlockRoot,
			Slot:                  p.Slot,
			ParentBlockHash:       p.ParentBlockHash,
			ParentBeaconBlockRoot: p.ParentBeaconBlockRoot,
		}},
		claims: p.OmissionClaims,
	}
	if w.IsNil() {
		return nil, consensus_types.ErrNilObjectWrapped
	}
	return w, nil
}

// Version returns the Heze version.
func (p *blindedExecutionPayloadEnvelopeHeze) Version() int {
	return version.Heze
}

// OmissionClaims returns a copy of the stored omission claims.
func (p *blindedExecutionPayloadEnvelopeHeze) OmissionClaims() []*enginev1.OmissionClaim {
	return copyOmissionClaims(p.claims)
}

type signedBlindedExecutionPayloadEnvelope struct {
	s *ethpb.SignedBlindedExecutionPayloadEnvelope
}

type signedBlindedExecutionPayloadEnvelopeHeze struct {
	s *ethpb.SignedBlindedExecutionPayloadEnvelopeHeze
}

// WrappedROSignedBlindedExecutionPayloadEnvelope wraps a signed blinded envelope proto of either fork in a read-only interface.
func WrappedROSignedBlindedExecutionPayloadEnvelope(m proto.Message) (interfaces.ROSignedBlindedExecutionPayloadEnvelope, error) {
	var w interfaces.ROSignedBlindedExecutionPayloadEnvelope
	switch e := m.(type) {
	case *ethpb.SignedBlindedExecutionPayloadEnvelope:
		w = signedBlindedExecutionPayloadEnvelope{s: e}
	case *ethpb.SignedBlindedExecutionPayloadEnvelopeHeze:
		w = signedBlindedExecutionPayloadEnvelopeHeze{s: e}
	default:
		return nil, consensus_types.ErrNilObjectWrapped
	}
	if w.IsNil() {
		return nil, consensus_types.ErrNilObjectWrapped
	}
	return w, nil
}

// Envelope returns the blinded Gloas envelope as a read-only interface.
func (s signedBlindedExecutionPayloadEnvelope) Envelope() (interfaces.ROBlindedExecutionPayloadEnvelope, error) {
	return WrappedROBlindedExecutionPayloadEnvelope(s.s.Message)
}

// Signature returns the BLS signature as a 96-byte array.
func (s signedBlindedExecutionPayloadEnvelope) Signature() [field_params.BLSSignatureLength]byte {
	return [field_params.BLSSignatureLength]byte(s.s.Signature)
}

// IsNil reports whether the signed blinded envelope or its contents are invalid.
func (s signedBlindedExecutionPayloadEnvelope) IsNil() bool {
	if s.s == nil || len(s.s.Signature) != field_params.BLSSignatureLength {
		return true
	}
	_, err := WrappedROBlindedExecutionPayloadEnvelope(s.s.Message)
	return err != nil
}

// Proto returns the underlying protobuf message.
func (s signedBlindedExecutionPayloadEnvelope) Proto() proto.Message {
	return s.s
}

// Version returns the Gloas version.
func (s signedBlindedExecutionPayloadEnvelope) Version() int {
	return version.Gloas
}

// Envelope returns the blinded Heze envelope as a read-only interface.
func (s signedBlindedExecutionPayloadEnvelopeHeze) Envelope() (interfaces.ROBlindedExecutionPayloadEnvelope, error) {
	return WrappedROBlindedExecutionPayloadEnvelopeHeze(s.s.Message)
}

// Signature returns the BLS signature as a 96-byte array.
func (s signedBlindedExecutionPayloadEnvelopeHeze) Signature() [field_params.BLSSignatureLength]byte {
	return [field_params.BLSSignatureLength]byte(s.s.Signature)
}

// IsNil reports whether the signed blinded envelope or its contents are invalid.
func (s signedBlindedExecutionPayloadEnvelopeHeze) IsNil() bool {
	if s.s == nil || len(s.s.Signature) != field_params.BLSSignatureLength {
		return true
	}
	_, err := WrappedROBlindedExecutionPayloadEnvelopeHeze(s.s.Message)
	return err != nil
}

// Proto returns the underlying protobuf message.
func (s signedBlindedExecutionPayloadEnvelopeHeze) Proto() proto.Message {
	return s.s
}

// Version returns the Heze version.
func (s signedBlindedExecutionPayloadEnvelopeHeze) Version() int {
	return version.Heze
}
