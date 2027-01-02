package blocks

import (
	"bytes"

	"github.com/OffchainLabs/methodical-ssz/ssz"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/signing"
	field_params "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	consensus_types "github.com/OffchainLabs/prysm/v7/consensus-types"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/pkg/errors"
	"google.golang.org/protobuf/proto"
)

type fullEnvelopeMessage interface {
	proto.Message
	ssz.Marshaler
	ssz.HashRoot
	GetPayload() *enginev1.ExecutionPayloadGloas
	GetBuilderIndex() primitives.BuilderIndex
	GetBeaconBlockRoot() []byte
	GetParentBeaconBlockRoot() []byte
}

type blindedEnvelopeMessage interface {
	GetBlockHash() []byte
	GetBuilderIndex() primitives.BuilderIndex
	GetBeaconBlockRoot() []byte
	GetSlot() primitives.Slot
	GetParentBlockHash() []byte
	GetParentBeaconBlockRoot() []byte
}

type signedEnvelopeProto interface {
	proto.Message
	ssz.Marshaler
	GetSignature() []byte
}

type signedExecutionPayloadEnvelope struct {
	s   signedEnvelopeProto
	msg *executionPayloadEnvelope
}

type executionPayloadEnvelope struct {
	p       fullEnvelopeMessage
	version int
}

type signedBlindedExecutionPayloadEnvelope struct {
	s   signedEnvelopeProto
	msg *blindedExecutionPayloadEnvelope
}

type blindedExecutionPayloadEnvelope struct {
	p       blindedEnvelopeMessage
	version int
}

// WrappedROSignedExecutionPayloadEnvelope wraps a signed execution payload envelope proto of any fork in a read-only interface.
func WrappedROSignedExecutionPayloadEnvelope(s any) (interfaces.ROSignedExecutionPayloadEnvelope, error) {
	var w signedExecutionPayloadEnvelope
	switch e := s.(type) {
	case nil:
		return nil, consensus_types.ErrNilObjectWrapped
	case *ethpb.SignedExecutionPayloadEnvelope:
		w = signedExecutionPayloadEnvelope{s: e, msg: &executionPayloadEnvelope{p: e.GetMessage(), version: version.Gloas}}
	case *ethpb.SignedExecutionPayloadEnvelopeHeze:
		w = signedExecutionPayloadEnvelope{s: e, msg: &executionPayloadEnvelope{p: e.GetMessage(), version: version.Heze}}
	case *ethpb.SignedExecutionPayloadEnvelopeIzar:
		w = signedExecutionPayloadEnvelope{s: e, msg: &executionPayloadEnvelope{p: e.GetMessage(), version: version.Izar}}
	default:
		return nil, errors.Wrapf(ErrUnsupportedVersion, "type %T", s)
	}
	if w.IsNil() {
		return nil, consensus_types.ErrNilObjectWrapped
	}
	return w, nil
}

// WrappedROExecutionPayloadEnvelope wraps an execution payload envelope proto of any fork in a read-only interface.
func WrappedROExecutionPayloadEnvelope(p any) (interfaces.ROExecutionPayloadEnvelope, error) {
	var w *executionPayloadEnvelope
	switch e := p.(type) {
	case nil:
		return nil, consensus_types.ErrNilObjectWrapped
	case *ethpb.ExecutionPayloadEnvelope:
		w = &executionPayloadEnvelope{p: e, version: version.Gloas}
	case *ethpb.ExecutionPayloadEnvelopeHeze:
		w = &executionPayloadEnvelope{p: e, version: version.Heze}
	case *ethpb.ExecutionPayloadEnvelopeIzar:
		w = &executionPayloadEnvelope{p: e, version: version.Izar}
	default:
		return nil, errors.Wrapf(ErrUnsupportedVersion, "type %T", p)
	}
	if w.IsNil() {
		return nil, consensus_types.ErrNilObjectWrapped
	}
	return w, nil
}

// WrappedROSignedBlindedExecutionPayloadEnvelope wraps a signed blinded execution payload envelope proto of any fork in a read-only interface.
func WrappedROSignedBlindedExecutionPayloadEnvelope(s any) (interfaces.ROSignedBlindedExecutionPayloadEnvelope, error) {
	var w signedBlindedExecutionPayloadEnvelope
	switch e := s.(type) {
	case nil:
		return nil, consensus_types.ErrNilObjectWrapped
	case *ethpb.SignedBlindedExecutionPayloadEnvelope:
		w = signedBlindedExecutionPayloadEnvelope{s: e, msg: &blindedExecutionPayloadEnvelope{p: e.GetMessage(), version: version.Gloas}}
	case *ethpb.SignedBlindedExecutionPayloadEnvelopeHeze:
		w = signedBlindedExecutionPayloadEnvelope{s: e, msg: &blindedExecutionPayloadEnvelope{p: e.GetMessage(), version: version.Heze}}
	case *ethpb.SignedBlindedExecutionPayloadEnvelopeIzar:
		w = signedBlindedExecutionPayloadEnvelope{s: e, msg: &blindedExecutionPayloadEnvelope{p: e.GetMessage(), version: version.Izar}}
	default:
		return nil, errors.Wrapf(ErrUnsupportedVersion, "type %T", s)
	}
	if len(w.s.GetSignature()) != envelopeSignatureLength(w.msg.version) || w.msg.IsNil() {
		return nil, consensus_types.ErrNilObjectWrapped
	}
	return w, nil
}

func hasExecutionRequests(m any) bool {
	switch e := m.(type) {
	case *ethpb.ExecutionPayloadEnvelope:
		return e.GetExecutionRequests() != nil
	case *ethpb.ExecutionPayloadEnvelopeHeze:
		return e.GetExecutionRequests() != nil
	case *ethpb.BlindedExecutionPayloadEnvelope:
		return e.GetExecutionRequests() != nil
	case *ethpb.BlindedExecutionPayloadEnvelopeHeze:
		return e.GetExecutionRequests() != nil
	case *ethpb.ExecutionPayloadEnvelopeIzar:
		return e.GetExecutionRequests() != nil
	case *ethpb.BlindedExecutionPayloadEnvelopeIzar:
		return e.GetExecutionRequests() != nil
	}
	return false
}

func executionRequestsOf(m any) interfaces.ExecutionRequests {
	switch e := m.(type) {
	case *ethpb.ExecutionPayloadEnvelope:
		return e.GetExecutionRequests()
	case *ethpb.ExecutionPayloadEnvelopeHeze:
		return e.GetExecutionRequests()
	case *ethpb.BlindedExecutionPayloadEnvelope:
		return e.GetExecutionRequests()
	case *ethpb.BlindedExecutionPayloadEnvelopeHeze:
		return e.GetExecutionRequests()
	case *ethpb.ExecutionPayloadEnvelopeIzar:
		return e.GetExecutionRequests()
	case *ethpb.BlindedExecutionPayloadEnvelopeIzar:
		return e.GetExecutionRequests()
	}
	return nil
}

func executionRequestsRoot(m any) ([field_params.RootLength]byte, error) {
	requests := executionRequestsOf(m)
	if requests == nil {
		return [field_params.RootLength]byte{}, errors.Wrapf(ErrUnsupportedVersion, "type %T", m)
	}
	return requests.HashTreeRoot()
}

func copyBuilderExits(m any) []*enginev1.BuilderExitRequest {
	requests := executionRequestsOf(m)
	if requests == nil {
		return nil
	}
	exits := make([]*enginev1.BuilderExitRequest, len(requests.GetBuilderExits()))
	for i, exit := range requests.GetBuilderExits() {
		exits[i] = exit.Copy()
	}
	return exits
}

func copyExecutionRequests(m any) interfaces.ExecutionRequests {
	switch e := m.(type) {
	case *ethpb.ExecutionPayloadEnvelope:
		return ethpb.CopyExecutionRequestsGloas(e.GetExecutionRequests())
	case *ethpb.ExecutionPayloadEnvelopeHeze:
		return ethpb.CopyExecutionRequestsHeze(e.GetExecutionRequests())
	case *ethpb.BlindedExecutionPayloadEnvelope:
		return ethpb.CopyExecutionRequestsGloas(e.GetExecutionRequests())
	case *ethpb.BlindedExecutionPayloadEnvelopeHeze:
		return ethpb.CopyExecutionRequestsHeze(e.GetExecutionRequests())
	case *ethpb.ExecutionPayloadEnvelopeIzar:
		return ethpb.CopyExecutionRequestsIzar(e.GetExecutionRequests())
	case *ethpb.BlindedExecutionPayloadEnvelopeIzar:
		return ethpb.CopyExecutionRequestsIzar(e.GetExecutionRequests())
	}
	return nil
}

// Envelope returns the execution payload envelope as a read-only interface.
func (s signedExecutionPayloadEnvelope) Envelope() (interfaces.ROExecutionPayloadEnvelope, error) {
	if s.msg.IsNil() {
		return nil, consensus_types.ErrNilObjectWrapped
	}
	return s.msg, nil
}

// Signature returns the BLS signature as a 96-byte array.
func (s signedExecutionPayloadEnvelope) Signature() [field_params.BLSSignatureLength]byte {
	if s.msg.version >= version.Izar {
		return [field_params.BLSSignatureLength]byte{}
	}
	return [field_params.BLSSignatureLength]byte(s.s.GetSignature())
}

func (s signedExecutionPayloadEnvelope) XMSSSignature() []byte {
	if s.msg.version < version.Izar {
		return nil
	}
	return s.s.GetSignature()
}

func envelopeSignatureLength(v int) int {
	if v >= version.Izar {
		return field_params.XMSSSignatureLength
	}
	return field_params.BLSSignatureLength
}

// IsNil reports whether the signed envelope or its contents are invalid.
func (s signedExecutionPayloadEnvelope) IsNil() bool {
	if s.s == nil || s.msg == nil {
		return true
	}
	if len(s.s.GetSignature()) != envelopeSignatureLength(s.msg.version) {
		return true
	}
	return s.msg.IsNil()
}

// SigningRoot computes the signing root for the signed envelope with the provided domain.
func (s signedExecutionPayloadEnvelope) SigningRoot(domain []byte) (root [32]byte, err error) {
	return signing.ComputeSigningRoot(s.msg.p, domain)
}

// Blind returns the storage form of the envelope, which shares its fields.
func (s signedExecutionPayloadEnvelope) Blind() (interfaces.ROSignedBlindedExecutionPayloadEnvelope, error) {
	payload := s.msg.p.GetPayload()
	switch m := s.msg.p.(type) {
	case *ethpb.ExecutionPayloadEnvelope:
		return WrappedROSignedBlindedExecutionPayloadEnvelope(&ethpb.SignedBlindedExecutionPayloadEnvelope{
			Message: &ethpb.BlindedExecutionPayloadEnvelope{
				BlockHash:             payload.BlockHash,
				ExecutionRequests:     m.ExecutionRequests,
				BuilderIndex:          m.BuilderIndex,
				BeaconBlockRoot:       m.BeaconBlockRoot,
				Slot:                  payload.SlotNumber,
				ParentBlockHash:       payload.ParentHash,
				ParentBeaconBlockRoot: m.ParentBeaconBlockRoot,
			},
			Signature: s.s.GetSignature(),
		})
	case *ethpb.ExecutionPayloadEnvelopeHeze:
		return WrappedROSignedBlindedExecutionPayloadEnvelope(&ethpb.SignedBlindedExecutionPayloadEnvelopeHeze{
			Message: &ethpb.BlindedExecutionPayloadEnvelopeHeze{
				BlockHash:             payload.BlockHash,
				ExecutionRequests:     m.ExecutionRequests,
				BuilderIndex:          m.BuilderIndex,
				BeaconBlockRoot:       m.BeaconBlockRoot,
				Slot:                  payload.SlotNumber,
				ParentBlockHash:       payload.ParentHash,
				ParentBeaconBlockRoot: m.ParentBeaconBlockRoot,
			},
			Signature: s.s.GetSignature(),
		})
	case *ethpb.ExecutionPayloadEnvelopeIzar:
		return WrappedROSignedBlindedExecutionPayloadEnvelope(&ethpb.SignedBlindedExecutionPayloadEnvelopeIzar{
			Message: &ethpb.BlindedExecutionPayloadEnvelopeIzar{
				BlockHash:             payload.BlockHash,
				ExecutionRequests:     m.ExecutionRequests,
				BuilderIndex:          m.BuilderIndex,
				BeaconBlockRoot:       m.BeaconBlockRoot,
				Slot:                  payload.SlotNumber,
				ParentBlockHash:       payload.ParentHash,
				ParentBeaconBlockRoot: m.ParentBeaconBlockRoot,
			},
			Signature: s.s.GetSignature(),
		})
	}
	return nil, errors.Wrapf(ErrUnsupportedVersion, "type %T", s.msg.p)
}

// Proto returns the underlying protobuf message.
func (s signedExecutionPayloadEnvelope) Proto() proto.Message {
	return s.s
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

// IsNil reports whether the envelope or its required fields are invalid.
func (p *executionPayloadEnvelope) IsNil() bool {
	if p == nil || p.p == nil {
		return true
	}
	if p.p.GetPayload() == nil {
		return true
	}
	if !hasExecutionRequests(p.p) {
		return true
	}
	if len(p.p.GetPayload().GetBlockHash()) != field_params.RootLength {
		return true
	}
	if len(p.p.GetPayload().GetParentHash()) != field_params.RootLength {
		return true
	}
	if len(p.p.GetBeaconBlockRoot()) != field_params.RootLength {
		return true
	}
	if len(p.p.GetParentBeaconBlockRoot()) != field_params.RootLength {
		return true
	}
	return false
}

// IsBlinded reports whether the envelope contains a blinded payload.
func (p *executionPayloadEnvelope) IsBlinded() bool {
	return false
}

// Version returns the fork version of the envelope.
func (p *executionPayloadEnvelope) Version() int {
	return p.version
}

// Execution returns the execution payload as a read-only interface.
func (p *executionPayloadEnvelope) Execution() (interfaces.ExecutionData, error) {
	return WrappedExecutionPayloadGloas(p.p.GetPayload())
}

// HashTreeRoot returns the hash tree root of the envelope.
func (p *executionPayloadEnvelope) HashTreeRoot() ([32]byte, error) {
	return p.p.HashTreeRoot()
}

// Proto returns the underlying protobuf message.
func (p *executionPayloadEnvelope) Proto() proto.Message {
	return p.p
}

func (p *executionPayloadEnvelope) MarshalSSZ() ([]byte, error) {
	return p.p.MarshalSSZ()
}

func (p *executionPayloadEnvelope) MarshalSSZTo(dst []byte) ([]byte, error) {
	return p.p.MarshalSSZTo(dst)
}

func (p *executionPayloadEnvelope) SizeSSZ() int {
	return p.p.SizeSSZ()
}

// UnpackGenericSignedExecutionPayloadEnvelope returns the signed envelope of a publish request.
// withBlobs reports whether the request carries its own blobs and KZG proofs.
func UnpackGenericSignedExecutionPayloadEnvelope(req *ethpb.GenericSignedExecutionPayloadEnvelope) (signed interfaces.ROSignedExecutionPayloadEnvelope, blobs, kzgProofs [][]byte, withBlobs bool, err error) {
	var signedProto any
	switch e := req.GetEnvelope().(type) {
	case *ethpb.GenericSignedExecutionPayloadEnvelope_Contents:
		signedProto, blobs, kzgProofs, withBlobs = e.Contents.GetSignedExecutionPayloadEnvelope(), e.Contents.GetBlobs(), e.Contents.GetKzgProofs(), true
	case *ethpb.GenericSignedExecutionPayloadEnvelope_ContentsHeze:
		signedProto, blobs, kzgProofs, withBlobs = e.ContentsHeze.GetSignedExecutionPayloadEnvelope(), e.ContentsHeze.GetBlobs(), e.ContentsHeze.GetKzgProofs(), true
	case *ethpb.GenericSignedExecutionPayloadEnvelope_ContentsIzar:
		signedProto, blobs, kzgProofs, withBlobs = e.ContentsIzar.GetSignedExecutionPayloadEnvelope(), e.ContentsIzar.GetBlobs(), e.ContentsIzar.GetKzgProofs(), true
	case *ethpb.GenericSignedExecutionPayloadEnvelope_SignedEnvelope:
		signedProto = e.SignedEnvelope
	case *ethpb.GenericSignedExecutionPayloadEnvelope_SignedEnvelopeHeze:
		signedProto = e.SignedEnvelopeHeze
	case *ethpb.GenericSignedExecutionPayloadEnvelope_SignedEnvelopeIzar:
		signedProto = e.SignedEnvelopeIzar
	default:
		return nil, nil, nil, false, errors.Wrapf(ErrUnsupportedVersion, "type %T", req.GetEnvelope())
	}
	signed, err = WrappedROSignedExecutionPayloadEnvelope(signedProto)
	if err != nil {
		return nil, nil, nil, false, err
	}
	return signed, blobs, kzgProofs, withBlobs, nil
}

// NewSignedExecutionPayloadEnvelope attaches a signature to an envelope.
func NewSignedExecutionPayloadEnvelope(envelope interfaces.ROExecutionPayloadEnvelope, signature []byte) (interfaces.ROSignedExecutionPayloadEnvelope, error) {
	if envelope == nil || envelope.IsNil() {
		return nil, consensus_types.ErrNilObjectWrapped
	}
	switch m := envelope.Proto().(type) {
	case *ethpb.ExecutionPayloadEnvelope:
		return WrappedROSignedExecutionPayloadEnvelope(&ethpb.SignedExecutionPayloadEnvelope{Message: m, Signature: signature})
	case *ethpb.ExecutionPayloadEnvelopeHeze:
		return WrappedROSignedExecutionPayloadEnvelope(&ethpb.SignedExecutionPayloadEnvelopeHeze{Message: m, Signature: signature})
	case *ethpb.ExecutionPayloadEnvelopeIzar:
		return WrappedROSignedExecutionPayloadEnvelope(&ethpb.SignedExecutionPayloadEnvelopeIzar{Message: m, Signature: signature})
	default:
		return nil, errors.Wrapf(ErrUnsupportedVersion, "type %T", m)
	}
}

// ExecutionRequests returns a copy of the execution requests attached to the envelope.
func (p *executionPayloadEnvelope) ExecutionRequests() interfaces.ExecutionRequests {
	return copyExecutionRequests(p.p)
}

// ExecutionRequestsRoot returns the hash tree root of the execution requests, without copying them.
func (p *executionPayloadEnvelope) ExecutionRequestsRoot() ([field_params.RootLength]byte, error) {
	return executionRequestsRoot(p.p)
}

// BuilderExits returns a copy of the builder exit requests of the envelope.
func (p *executionPayloadEnvelope) BuilderExits() []*enginev1.BuilderExitRequest {
	return copyBuilderExits(p.p)
}

// BuilderIndex returns the proposer/builder index for the envelope.
func (p *executionPayloadEnvelope) BuilderIndex() primitives.BuilderIndex {
	return p.p.GetBuilderIndex()
}

// BeaconBlockRoot returns the beacon block root referenced by the envelope.
func (p *executionPayloadEnvelope) BeaconBlockRoot() [field_params.RootLength]byte {
	return [field_params.RootLength]byte(p.p.GetBeaconBlockRoot())
}

// ParentBeaconBlockRoot returns the parent beacon block root referenced by the envelope.
func (p *executionPayloadEnvelope) ParentBeaconBlockRoot() [field_params.RootLength]byte {
	return [field_params.RootLength]byte(p.p.GetParentBeaconBlockRoot())
}

// Slot returns the slot derived from the payload's slot_number field.
func (p *executionPayloadEnvelope) Slot() primitives.Slot {
	return p.p.GetPayload().SlotNumber
}

// BlockHash returns the block hash from the execution payload.
func (p *executionPayloadEnvelope) BlockHash() [field_params.RootLength]byte {
	return [field_params.RootLength]byte(p.p.GetPayload().BlockHash)
}

// ParentBlockHash returns the parent hash from the execution payload.
func (p *executionPayloadEnvelope) ParentBlockHash() [field_params.RootLength]byte {
	return [field_params.RootLength]byte(p.p.GetPayload().ParentHash)
}

func (s signedBlindedExecutionPayloadEnvelope) Envelope() interfaces.ROBlindedExecutionPayloadEnvelope {
	return s.msg
}

// Unblind returns the full envelope for the payload the blinded one commits to.
func (s signedBlindedExecutionPayloadEnvelope) Unblind(payload *enginev1.ExecutionPayloadGloas) (interfaces.ROSignedExecutionPayloadEnvelope, error) {
	if payload == nil {
		return nil, consensus_types.ErrNilObjectWrapped
	}
	if !bytes.Equal(payload.BlockHash, s.msg.p.GetBlockHash()) {
		return nil, errors.Errorf("payload block hash %#x does not match the envelope block hash %#x", payload.BlockHash, s.msg.p.GetBlockHash())
	}
	switch m := s.msg.p.(type) {
	case *ethpb.BlindedExecutionPayloadEnvelope:
		return WrappedROSignedExecutionPayloadEnvelope(&ethpb.SignedExecutionPayloadEnvelope{
			Message: &ethpb.ExecutionPayloadEnvelope{
				Payload:               payload,
				ExecutionRequests:     m.ExecutionRequests,
				BuilderIndex:          m.BuilderIndex,
				BeaconBlockRoot:       m.BeaconBlockRoot,
				ParentBeaconBlockRoot: m.ParentBeaconBlockRoot,
			},
			Signature: s.s.GetSignature(),
		})
	case *ethpb.BlindedExecutionPayloadEnvelopeHeze:
		return WrappedROSignedExecutionPayloadEnvelope(&ethpb.SignedExecutionPayloadEnvelopeHeze{
			Message: &ethpb.ExecutionPayloadEnvelopeHeze{
				Payload:               payload,
				ExecutionRequests:     m.ExecutionRequests,
				BuilderIndex:          m.BuilderIndex,
				BeaconBlockRoot:       m.BeaconBlockRoot,
				ParentBeaconBlockRoot: m.ParentBeaconBlockRoot,
			},
			Signature: s.s.GetSignature(),
		})
	case *ethpb.BlindedExecutionPayloadEnvelopeIzar:
		return WrappedROSignedExecutionPayloadEnvelope(&ethpb.SignedExecutionPayloadEnvelopeIzar{
			Message: &ethpb.ExecutionPayloadEnvelopeIzar{
				Payload:               payload,
				ExecutionRequests:     m.ExecutionRequests,
				BuilderIndex:          m.BuilderIndex,
				BeaconBlockRoot:       m.BeaconBlockRoot,
				ParentBeaconBlockRoot: m.ParentBeaconBlockRoot,
			},
			Signature: s.s.GetSignature(),
		})
	}
	return nil, errors.Wrapf(ErrUnsupportedVersion, "type %T", s.msg.p)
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

func (p *blindedExecutionPayloadEnvelope) IsNil() bool {
	if p == nil || p.p == nil {
		return true
	}
	if !hasExecutionRequests(p.p) {
		return true
	}
	if len(p.p.GetBeaconBlockRoot()) != field_params.RootLength {
		return true
	}
	if len(p.p.GetParentBeaconBlockRoot()) != field_params.RootLength {
		return true
	}
	if len(p.p.GetBlockHash()) != field_params.RootLength {
		return true
	}
	if len(p.p.GetParentBlockHash()) != field_params.RootLength {
		return true
	}
	return false
}

func (p *blindedExecutionPayloadEnvelope) IsBlinded() bool {
	return true
}

func (p *blindedExecutionPayloadEnvelope) Version() int {
	return p.version
}

func (p *blindedExecutionPayloadEnvelope) ExecutionRequests() interfaces.ExecutionRequests {
	return copyExecutionRequests(p.p)
}

func (p *blindedExecutionPayloadEnvelope) ExecutionRequestsRoot() ([field_params.RootLength]byte, error) {
	return executionRequestsRoot(p.p)
}

func (p *blindedExecutionPayloadEnvelope) BuilderExits() []*enginev1.BuilderExitRequest {
	return copyBuilderExits(p.p)
}

func (p *blindedExecutionPayloadEnvelope) BuilderIndex() primitives.BuilderIndex {
	return p.p.GetBuilderIndex()
}

func (p *blindedExecutionPayloadEnvelope) BeaconBlockRoot() [field_params.RootLength]byte {
	return [field_params.RootLength]byte(p.p.GetBeaconBlockRoot())
}

func (p *blindedExecutionPayloadEnvelope) ParentBeaconBlockRoot() [field_params.RootLength]byte {
	return [field_params.RootLength]byte(p.p.GetParentBeaconBlockRoot())
}

func (p *blindedExecutionPayloadEnvelope) Slot() primitives.Slot {
	return p.p.GetSlot()
}

func (p *blindedExecutionPayloadEnvelope) BlockHash() [field_params.RootLength]byte {
	return [field_params.RootLength]byte(p.p.GetBlockHash())
}

func (p *blindedExecutionPayloadEnvelope) ParentBlockHash() [field_params.RootLength]byte {
	return [field_params.RootLength]byte(p.p.GetParentBlockHash())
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
