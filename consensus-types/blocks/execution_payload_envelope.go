package blocks

import (
	"bytes"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/signing"
	field_params "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	consensus_types "github.com/OffchainLabs/prysm/v7/consensus-types"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"google.golang.org/protobuf/proto"
)

type signedExecutionPayloadEnvelope struct {
	s *ethpb.SignedExecutionPayloadEnvelope
}

type executionPayloadEnvelope struct {
	p *ethpb.ExecutionPayloadEnvelope
}

// WrappedROSignedExecutionPayloadEnvelope wraps a signed execution payload envelope proto in a read-only interface.
func WrappedROSignedExecutionPayloadEnvelope(s *ethpb.SignedExecutionPayloadEnvelope) (interfaces.ROSignedExecutionPayloadEnvelope, error) {
	w := signedExecutionPayloadEnvelope{s: s}
	if w.IsNil() {
		return nil, consensus_types.ErrNilObjectWrapped
	}
	return w, nil
}

// WrappedROExecutionPayloadEnvelope wraps an execution payload envelope proto in a read-only interface.
func WrappedROExecutionPayloadEnvelope(p *ethpb.ExecutionPayloadEnvelope) (interfaces.ROExecutionPayloadEnvelope, error) {
	w := &executionPayloadEnvelope{p: p}
	if w.IsNil() {
		return nil, consensus_types.ErrNilObjectWrapped
	}
	return w, nil
}

// Envelope returns the execution payload envelope as a read-only interface.
func (s signedExecutionPayloadEnvelope) Envelope() (interfaces.ROExecutionPayloadEnvelope, error) {
	return WrappedROExecutionPayloadEnvelope(s.s.Message)
}

// Signature returns the BLS signature as a 96-byte array.
func (s signedExecutionPayloadEnvelope) Signature() [field_params.BLSSignatureLength]byte {
	return [field_params.BLSSignatureLength]byte(s.s.Signature)
}

// IsNil reports whether the signed envelope or its contents are invalid.
func (s signedExecutionPayloadEnvelope) IsNil() bool {
	if s.s == nil {
		return true
	}
	if len(s.s.Signature) != field_params.BLSSignatureLength {
		return true
	}
	if s.s.Message == nil {
		return true
	}
	if len(s.s.Message.BeaconBlockRoot) != field_params.RootLength {
		return true
	}
	if len(s.s.Message.ParentBeaconBlockRoot) != field_params.RootLength {
		return true
	}
	if s.s.Message.ExecutionRequests == nil && s.s.Message.ExecutionRequestsHeze == nil {
		return true
	}
	if s.s.Message.Payload == nil {
		return true
	}
	w := executionPayloadEnvelope{p: s.s.Message}
	return w.IsNil()
}

// SigningRoot computes the signing root for the signed envelope with the provided domain.
func (s signedExecutionPayloadEnvelope) SigningRoot(domain []byte) (root [32]byte, err error) {
	return signing.ComputeSigningRoot(s.s.Message, domain)
}

// Proto returns the underlying protobuf message.
func (s signedExecutionPayloadEnvelope) Proto() proto.Message {
	return s.s
}

// IsNil reports whether the envelope or its required fields are invalid.
func (p *executionPayloadEnvelope) IsNil() bool {
	if p.p == nil {
		return true
	}
	if p.p.Payload == nil {
		return true
	}
	if len(p.p.BeaconBlockRoot) != field_params.RootLength {
		return true
	}
	if len(p.p.ParentBeaconBlockRoot) != field_params.RootLength {
		return true
	}
	return false
}

// IsBlinded reports whether the envelope contains a blinded payload.
func (p *executionPayloadEnvelope) IsBlinded() bool {
	return false
}

// Execution returns the execution payload as a read-only interface.
func (p *executionPayloadEnvelope) Execution() (interfaces.ExecutionData, error) {
	return WrappedExecutionPayloadGloas(p.p.Payload)
}

// ExecutionRequests returns the execution requests attached to the envelope.
func (p *executionPayloadEnvelope) ExecutionRequests() *enginev1.ExecutionRequestsGloas {
	return envelopeRequestsGloas(p.p.ExecutionRequests, p.p.ExecutionRequestsHeze)
}

func (p *executionPayloadEnvelope) ExecutionRequestsHeze() *enginev1.ExecutionRequestsHeze {
	return envelopeRequestsHeze(p.p.ExecutionRequests, p.p.ExecutionRequestsHeze)
}

func (p *executionPayloadEnvelope) ExecutionRequestsRoot() ([32]byte, error) {
	return envelopeRequestsRoot(p.p.ExecutionRequests, p.p.ExecutionRequestsHeze)
}

func (p *executionPayloadEnvelope) ExecutionRequester() enginev1.ExecutionRequester {
	return envelopeRequester(p.p.ExecutionRequests, p.p.ExecutionRequestsHeze)
}

func (p *executionPayloadEnvelope) Version() int {
	return p.p.Version()
}

// BuilderIndex returns the proposer/builder index for the envelope.
func (p *executionPayloadEnvelope) BuilderIndex() primitives.BuilderIndex {
	return p.p.BuilderIndex
}

// BeaconBlockRoot returns the beacon block root referenced by the envelope.
func (p *executionPayloadEnvelope) BeaconBlockRoot() [field_params.RootLength]byte {
	return [field_params.RootLength]byte(p.p.BeaconBlockRoot)
}

// ParentBeaconBlockRoot returns the parent beacon block root referenced by the envelope.
func (p *executionPayloadEnvelope) ParentBeaconBlockRoot() [field_params.RootLength]byte {
	return [field_params.RootLength]byte(p.p.ParentBeaconBlockRoot)
}

// Slot returns the slot derived from the payload's slot_number field.
func (p *executionPayloadEnvelope) Slot() primitives.Slot {
	return primitives.Slot(p.p.Payload.SlotNumber)
}

// BlockHash returns the block hash from the execution payload.
func (p *executionPayloadEnvelope) BlockHash() [field_params.RootLength]byte {
	return [field_params.RootLength]byte(p.p.Payload.BlockHash)
}

type blindedExecutionPayloadEnvelope struct {
	p *ethpb.BlindedExecutionPayloadEnvelope
}

// WrappedROBlindedExecutionPayloadEnvelope wraps a blinded execution payload envelope proto in a read-only interface.
func WrappedROBlindedExecutionPayloadEnvelope(p *ethpb.BlindedExecutionPayloadEnvelope) (interfaces.ROBlindedExecutionPayloadEnvelope, error) {
	w := &blindedExecutionPayloadEnvelope{p: p}
	if w.IsNil() {
		return nil, consensus_types.ErrNilObjectWrapped
	}
	return w, nil
}

func (p *blindedExecutionPayloadEnvelope) IsNil() bool {
	if p.p == nil {
		return true
	}
	if len(p.p.BeaconBlockRoot) != field_params.RootLength {
		return true
	}
	if len(p.p.ParentBeaconBlockRoot) != field_params.RootLength {
		return true
	}
	if len(p.p.BlockHash) != field_params.RootLength {
		return true
	}
	return false
}

func (p *blindedExecutionPayloadEnvelope) IsBlinded() bool {
	return true
}

func (p *blindedExecutionPayloadEnvelope) ExecutionRequests() *enginev1.ExecutionRequestsGloas {
	return envelopeRequestsGloas(p.p.ExecutionRequests, p.p.ExecutionRequestsHeze)
}

func (p *blindedExecutionPayloadEnvelope) ExecutionRequestsHeze() *enginev1.ExecutionRequestsHeze {
	return envelopeRequestsHeze(p.p.ExecutionRequests, p.p.ExecutionRequestsHeze)
}

func (p *blindedExecutionPayloadEnvelope) ExecutionRequestsRoot() ([32]byte, error) {
	return envelopeRequestsRoot(p.p.ExecutionRequests, p.p.ExecutionRequestsHeze)
}

func (p *blindedExecutionPayloadEnvelope) ExecutionRequester() enginev1.ExecutionRequester {
	return envelopeRequester(p.p.ExecutionRequests, p.p.ExecutionRequestsHeze)
}

func (p *blindedExecutionPayloadEnvelope) Version() int {
	return p.p.Version()
}

func envelopeRequestsGloas(gloas *enginev1.ExecutionRequestsGloas, heze *enginev1.ExecutionRequestsHeze) *enginev1.ExecutionRequestsGloas {
	if heze != nil {
		return ethpb.CopyExecutionRequestsHeze(heze).Gloas()
	}
	return ethpb.CopyExecutionRequestsGloas(gloas)
}

func envelopeRequestsHeze(gloas *enginev1.ExecutionRequestsGloas, heze *enginev1.ExecutionRequestsHeze) *enginev1.ExecutionRequestsHeze {
	if heze != nil {
		return ethpb.CopyExecutionRequestsHeze(heze)
	}
	return ethpb.CopyExecutionRequestsGloas(gloas).Heze()
}

func envelopeRequestsRoot(gloas *enginev1.ExecutionRequestsGloas, heze *enginev1.ExecutionRequestsHeze) ([32]byte, error) {
	if heze != nil {
		return heze.HashTreeRoot()
	}
	return gloas.HashTreeRoot()
}

func envelopeRequester(gloas *enginev1.ExecutionRequestsGloas, heze *enginev1.ExecutionRequestsHeze) enginev1.ExecutionRequester {
	if heze != nil {
		return heze
	}
	return gloas
}

func (p *blindedExecutionPayloadEnvelope) BuilderIndex() primitives.BuilderIndex {
	return p.p.BuilderIndex
}

func (p *blindedExecutionPayloadEnvelope) BeaconBlockRoot() [field_params.RootLength]byte {
	return [field_params.RootLength]byte(p.p.BeaconBlockRoot)
}

func (p *blindedExecutionPayloadEnvelope) ParentBeaconBlockRoot() [field_params.RootLength]byte {
	return [field_params.RootLength]byte(p.p.ParentBeaconBlockRoot)
}

func (p *blindedExecutionPayloadEnvelope) Slot() primitives.Slot {
	return p.p.Slot
}

func (p *blindedExecutionPayloadEnvelope) BlockHash() [field_params.RootLength]byte {
	return [field_params.RootLength]byte(p.p.BlockHash)
}

// Parent slot fullness is committed by the child bid, not recorded in the parent itself.
func BlockBuiltOnParentPayload(parent, child interfaces.ReadOnlyBeaconBlock) (bool, error) {
	parentBid, err := parent.Body().ExecutionPayloadBid()
	if err != nil {
		return false, err
	}
	childBid, err := child.Body().ExecutionPayloadBid()
	if err != nil {
		return false, err
	}
	return childBid.ParentBlockHash() == parentBid.BlockHash(), nil
}

// BlockBuiltOnParentEnvelope reports whether env is the payload of blk's parent block and blk builds on it.
// The root check matters when the parent was empty: an ancestor's payload then matches blk's parent hash.
func BlockBuiltOnParentEnvelope(env interfaces.ROSignedExecutionPayloadEnvelope, blk ROBlock) (bool, error) {
	msg, err := env.Envelope()
	if err != nil {
		return false, err
	}
	if msg.BeaconBlockRoot() != blk.Block().ParentRoot() {
		return false, nil
	}
	ex, err := msg.Execution()
	if err != nil {
		return false, err
	}
	ph, err := blk.ParentHash()
	if err != nil {
		return false, err
	}
	return bytes.Equal(ex.BlockHash(), ph[:]), nil
}
