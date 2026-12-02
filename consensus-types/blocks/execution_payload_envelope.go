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
	"github.com/OffchainLabs/prysm/v7/runtime/version"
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
	if s.s.Message.ExecutionRequests == nil {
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

// Version returns the Gloas version.
func (s signedExecutionPayloadEnvelope) Version() int {
	return version.Gloas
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

// Version returns the Gloas version.
func (p *executionPayloadEnvelope) Version() int {
	return version.Gloas
}

// OmissionClaims returns nil because a Gloas envelope has no omission claims.
func (p *executionPayloadEnvelope) OmissionClaims() []*enginev1.OmissionClaim {
	return nil
}

// Execution returns the execution payload as a read-only interface.
func (p *executionPayloadEnvelope) Execution() (interfaces.ExecutionData, error) {
	return WrappedExecutionPayloadGloas(p.p.Payload)
}

// ExecutionRequests returns the execution requests attached to the envelope.
func (p *executionPayloadEnvelope) ExecutionRequests() *enginev1.ExecutionRequestsGloas {
	return ethpb.CopyExecutionRequestsGloas(p.p.ExecutionRequests)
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

func (p *executionPayloadEnvelope) ParentBlockHash() [field_params.RootLength]byte {
	return [field_params.RootLength]byte(p.p.Payload.ParentHash)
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

// Version returns the Gloas version.
func (p *blindedExecutionPayloadEnvelope) Version() int {
	return version.Gloas
}

// OmissionClaims returns nil because a Gloas envelope has no omission claims.
func (p *blindedExecutionPayloadEnvelope) OmissionClaims() []*enginev1.OmissionClaim {
	return nil
}

func (p *blindedExecutionPayloadEnvelope) ExecutionRequests() *enginev1.ExecutionRequestsGloas {
	return ethpb.CopyExecutionRequestsGloas(p.p.ExecutionRequests)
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

type signedExecutionPayloadEnvelopeHeze struct {
	s *ethpb.SignedExecutionPayloadEnvelopeHeze
}

// executionPayloadEnvelopeHeze reuses the Gloas getters through a Gloas view that shares the Heze fields.
type executionPayloadEnvelopeHeze struct {
	executionPayloadEnvelope
	claims []*enginev1.OmissionClaim
}

// WrappedROSignedExecutionPayloadEnvelopeHeze wraps a signed Heze execution payload envelope proto in a read-only interface.
func WrappedROSignedExecutionPayloadEnvelopeHeze(s *ethpb.SignedExecutionPayloadEnvelopeHeze) (interfaces.ROSignedExecutionPayloadEnvelope, error) {
	w := signedExecutionPayloadEnvelopeHeze{s: s}
	if w.IsNil() {
		return nil, consensus_types.ErrNilObjectWrapped
	}
	return w, nil
}

// WrappedROExecutionPayloadEnvelopeHeze wraps a Heze execution payload envelope proto in a read-only interface.
func WrappedROExecutionPayloadEnvelopeHeze(p *ethpb.ExecutionPayloadEnvelopeHeze) (interfaces.ROExecutionPayloadEnvelope, error) {
	if p == nil {
		return nil, consensus_types.ErrNilObjectWrapped
	}
	w := &executionPayloadEnvelopeHeze{
		executionPayloadEnvelope: executionPayloadEnvelope{p: &ethpb.ExecutionPayloadEnvelope{
			Payload:               p.Payload,
			ExecutionRequests:     p.ExecutionRequests,
			BuilderIndex:          p.BuilderIndex,
			BeaconBlockRoot:       p.BeaconBlockRoot,
			ParentBeaconBlockRoot: p.ParentBeaconBlockRoot,
		}},
		claims: p.OmissionClaims,
	}
	if w.IsNil() {
		return nil, consensus_types.ErrNilObjectWrapped
	}
	return w, nil
}

// WrappedROSignedExecutionPayloadEnvelopeForVersion wraps a signed envelope proto of either fork.
func WrappedROSignedExecutionPayloadEnvelopeForVersion(m any) (interfaces.ROSignedExecutionPayloadEnvelope, error) {
	switch e := m.(type) {
	case *ethpb.SignedExecutionPayloadEnvelope:
		return WrappedROSignedExecutionPayloadEnvelope(e)
	case *ethpb.SignedExecutionPayloadEnvelopeHeze:
		return WrappedROSignedExecutionPayloadEnvelopeHeze(e)
	default:
		return nil, consensus_types.ErrNilObjectWrapped
	}
}

// Envelope returns the Heze execution payload envelope as a read-only interface.
func (s signedExecutionPayloadEnvelopeHeze) Envelope() (interfaces.ROExecutionPayloadEnvelope, error) {
	return WrappedROExecutionPayloadEnvelopeHeze(s.s.Message)
}

// Signature returns the BLS signature as a 96-byte array.
func (s signedExecutionPayloadEnvelopeHeze) Signature() [field_params.BLSSignatureLength]byte {
	return [field_params.BLSSignatureLength]byte(s.s.Signature)
}

// IsNil reports whether the signed envelope or its contents are invalid.
func (s signedExecutionPayloadEnvelopeHeze) IsNil() bool {
	if s.s == nil || len(s.s.Signature) != field_params.BLSSignatureLength || s.s.Message == nil || s.s.Message.ExecutionRequests == nil {
		return true
	}
	_, err := WrappedROExecutionPayloadEnvelopeHeze(s.s.Message)
	return err != nil
}

// SigningRoot computes the signing root of the Heze envelope with the provided domain.
func (s signedExecutionPayloadEnvelopeHeze) SigningRoot(domain []byte) (root [32]byte, err error) {
	return signing.ComputeSigningRoot(s.s.Message, domain)
}

// Proto returns the underlying protobuf message.
func (s signedExecutionPayloadEnvelopeHeze) Proto() proto.Message {
	return s.s
}

// Version returns the Heze version.
func (s signedExecutionPayloadEnvelopeHeze) Version() int {
	return version.Heze
}

// Version returns the Heze version.
func (p *executionPayloadEnvelopeHeze) Version() int {
	return version.Heze
}

// OmissionClaims returns a copy of the omission claims of the envelope.
func (p *executionPayloadEnvelopeHeze) OmissionClaims() []*enginev1.OmissionClaim {
	return copyOmissionClaims(p.claims)
}

func copyOmissionClaims(claims []*enginev1.OmissionClaim) []*enginev1.OmissionClaim {
	if claims == nil {
		return nil
	}
	out := make([]*enginev1.OmissionClaim, len(claims))
	for i, c := range claims {
		out[i] = proto.Clone(c).(*enginev1.OmissionClaim)
	}
	return out
}

// UnblindExecutionPayloadEnvelope rebuilds the signed envelope of the blinded envelope's fork with the given payload.
// From Heze, the envelope carries the stored omission claims.
func UnblindExecutionPayloadEnvelope(blinded interfaces.ROSignedBlindedExecutionPayloadEnvelope, payload *enginev1.ExecutionPayloadGloas) (interfaces.ROSignedExecutionPayloadEnvelope, error) {
	if blinded == nil || blinded.IsNil() {
		return nil, consensus_types.ErrNilObjectWrapped
	}
	env, err := blinded.Envelope()
	if err != nil {
		return nil, err
	}
	blockRoot := env.BeaconBlockRoot()
	parentRoot := env.ParentBeaconBlockRoot()
	sig := blinded.Signature()
	if blinded.Version() >= version.Heze {
		claims := env.OmissionClaims()
		if claims == nil {
			claims = []*enginev1.OmissionClaim{}
		}
		return WrappedROSignedExecutionPayloadEnvelopeHeze(&ethpb.SignedExecutionPayloadEnvelopeHeze{
			Message: &ethpb.ExecutionPayloadEnvelopeHeze{
				Payload:               payload,
				ExecutionRequests:     env.ExecutionRequests(),
				BuilderIndex:          env.BuilderIndex(),
				BeaconBlockRoot:       blockRoot[:],
				ParentBeaconBlockRoot: parentRoot[:],
				OmissionClaims:        claims,
			},
			Signature: sig[:],
		})
	}
	return WrappedROSignedExecutionPayloadEnvelope(&ethpb.SignedExecutionPayloadEnvelope{
		Message: &ethpb.ExecutionPayloadEnvelope{
			Payload:               payload,
			ExecutionRequests:     env.ExecutionRequests(),
			BuilderIndex:          env.BuilderIndex(),
			BeaconBlockRoot:       blockRoot[:],
			ParentBeaconBlockRoot: parentRoot[:],
		},
		Signature: sig[:],
	})
}

// ExecutionPayloadEnvelopeHezeFromGloas returns the Heze envelope with the fields of the Gloas envelope and the omission claims.
// The result shares the fields of e.
func ExecutionPayloadEnvelopeHezeFromGloas(e *ethpb.ExecutionPayloadEnvelope, claims []*enginev1.OmissionClaim) *ethpb.ExecutionPayloadEnvelopeHeze {
	if e == nil {
		return nil
	}
	if claims == nil {
		claims = []*enginev1.OmissionClaim{}
	}
	return &ethpb.ExecutionPayloadEnvelopeHeze{
		Payload:               e.Payload,
		ExecutionRequests:     e.ExecutionRequests,
		BuilderIndex:          e.BuilderIndex,
		BeaconBlockRoot:       e.BeaconBlockRoot,
		ParentBeaconBlockRoot: e.ParentBeaconBlockRoot,
		OmissionClaims:        claims,
	}
}
