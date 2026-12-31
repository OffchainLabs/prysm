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
	"github.com/pkg/errors"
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
	w := executionPayloadEnvelope{p: s.s.Message}
	return w.IsNil()
}

// SigningRoot computes the signing root for the signed envelope with the provided domain.
func (s signedExecutionPayloadEnvelope) SigningRoot(domain []byte) (root [32]byte, err error) {
	return signing.ComputeSigningRoot(s.s.Message, domain)
}

// Blind returns the storage form of the envelope, which shares its fields.
func (s signedExecutionPayloadEnvelope) Blind() (interfaces.ROSignedBlindedExecutionPayloadEnvelope, error) {
	return WrappedROSignedBlindedExecutionPayloadEnvelope(&ethpb.SignedBlindedExecutionPayloadEnvelope{
		Message: &ethpb.BlindedExecutionPayloadEnvelope{
			BlockHash:             s.s.Message.Payload.BlockHash,
			ExecutionRequests:     s.s.Message.ExecutionRequests,
			BuilderIndex:          s.s.Message.BuilderIndex,
			BeaconBlockRoot:       s.s.Message.BeaconBlockRoot,
			Slot:                  primitives.Slot(s.s.Message.Payload.SlotNumber),
			ParentBlockHash:       s.s.Message.Payload.ParentHash,
			ParentBeaconBlockRoot: s.s.Message.ParentBeaconBlockRoot,
		},
		Signature: s.s.Signature,
	})
}

func (s signedExecutionPayloadEnvelope) MarshalSSZ() ([]byte, error) {
	return s.s.MarshalSSZ()
}

func (s signedExecutionPayloadEnvelope) MarshalSSZTo(dst []byte) ([]byte, error) {
	return s.s.MarshalSSZTo(dst)
}

func (s signedExecutionPayloadEnvelope) SizeSSZ() int {
	return s.s.SizeSSZ()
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
	if p.p.ExecutionRequests == nil {
		return true
	}
	if len(p.p.Payload.BlockHash) != field_params.RootLength {
		return true
	}
	if len(p.p.Payload.ParentHash) != field_params.RootLength {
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
	return ethpb.CopyExecutionRequestsGloas(p.p.ExecutionRequests)
}

// ExecutionRequestsRoot returns the hash tree root of the execution requests, without copying them.
func (p *executionPayloadEnvelope) ExecutionRequestsRoot() ([field_params.RootLength]byte, error) {
	return p.p.ExecutionRequests.HashTreeRoot()
}

// BuilderExits returns a copy of the builder exit requests of the envelope.
func (p *executionPayloadEnvelope) BuilderExits() []*enginev1.BuilderExitRequest {
	return copyBuilderExits(p.p.ExecutionRequests)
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

// ParentBlockHash returns the parent hash from the execution payload.
func (p *executionPayloadEnvelope) ParentBlockHash() [field_params.RootLength]byte {
	return [field_params.RootLength]byte(p.p.Payload.ParentHash)
}

type signedBlindedExecutionPayloadEnvelope struct {
	s *ethpb.SignedBlindedExecutionPayloadEnvelope
}

// WrappedROSignedBlindedExecutionPayloadEnvelope wraps a signed blinded execution payload envelope proto in a read-only interface.
func WrappedROSignedBlindedExecutionPayloadEnvelope(s *ethpb.SignedBlindedExecutionPayloadEnvelope) (interfaces.ROSignedBlindedExecutionPayloadEnvelope, error) {
	if s == nil || len(s.Signature) != field_params.BLSSignatureLength || s.Message == nil || s.Message.ExecutionRequests == nil {
		return nil, consensus_types.ErrNilObjectWrapped
	}
	if _, err := WrappedROBlindedExecutionPayloadEnvelope(s.Message); err != nil {
		return nil, err
	}
	return signedBlindedExecutionPayloadEnvelope{s: s}, nil
}

func (s signedBlindedExecutionPayloadEnvelope) Envelope() interfaces.ROBlindedExecutionPayloadEnvelope {
	return &blindedExecutionPayloadEnvelope{p: s.s.Message}
}

// Unblind returns the full envelope for the payload the blinded one commits to.
func (s signedBlindedExecutionPayloadEnvelope) Unblind(payload *enginev1.ExecutionPayloadGloas) (interfaces.ROSignedExecutionPayloadEnvelope, error) {
	if payload == nil {
		return nil, consensus_types.ErrNilObjectWrapped
	}
	if !bytes.Equal(payload.BlockHash, s.s.Message.BlockHash) {
		return nil, errors.Errorf("payload block hash %#x does not match the envelope block hash %#x", payload.BlockHash, s.s.Message.BlockHash)
	}
	return WrappedROSignedExecutionPayloadEnvelope(&ethpb.SignedExecutionPayloadEnvelope{
		Message: &ethpb.ExecutionPayloadEnvelope{
			Payload:               payload,
			ExecutionRequests:     s.s.Message.ExecutionRequests,
			BuilderIndex:          s.s.Message.BuilderIndex,
			BeaconBlockRoot:       s.s.Message.BeaconBlockRoot,
			ParentBeaconBlockRoot: s.s.Message.ParentBeaconBlockRoot,
		},
		Signature: s.s.Signature,
	})
}

func (s signedBlindedExecutionPayloadEnvelope) Proto() proto.Message {
	return s.s
}

func (s signedBlindedExecutionPayloadEnvelope) MarshalSSZ() ([]byte, error) {
	return s.s.MarshalSSZ()
}

func (s signedBlindedExecutionPayloadEnvelope) MarshalSSZTo(dst []byte) ([]byte, error) {
	return s.s.MarshalSSZTo(dst)
}

func (s signedBlindedExecutionPayloadEnvelope) SizeSSZ() int {
	return s.s.SizeSSZ()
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
	if len(p.p.ParentBlockHash) != field_params.RootLength {
		return true
	}
	return false
}

func (p *blindedExecutionPayloadEnvelope) IsBlinded() bool {
	return true
}

func (p *blindedExecutionPayloadEnvelope) ExecutionRequests() *enginev1.ExecutionRequestsGloas {
	return ethpb.CopyExecutionRequestsGloas(p.p.ExecutionRequests)
}

func (p *blindedExecutionPayloadEnvelope) ExecutionRequestsRoot() ([field_params.RootLength]byte, error) {
	return p.p.ExecutionRequests.HashTreeRoot()
}

func (p *blindedExecutionPayloadEnvelope) BuilderExits() []*enginev1.BuilderExitRequest {
	return copyBuilderExits(p.p.ExecutionRequests)
}

func copyBuilderExits(requests *enginev1.ExecutionRequestsGloas) []*enginev1.BuilderExitRequest {
	exits := make([]*enginev1.BuilderExitRequest, len(requests.GetBuilderExits()))
	for i, exit := range requests.GetBuilderExits() {
		exits[i] = exit.Copy()
	}
	return exits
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

func (p *blindedExecutionPayloadEnvelope) ParentBlockHash() [field_params.RootLength]byte {
	return [field_params.RootLength]byte(p.p.ParentBlockHash)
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
