package interfaces

import (
	"github.com/OffchainLabs/methodical-ssz/ssz"
	field_params "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	"google.golang.org/protobuf/proto"
)

type ROSignedExecutionPayloadEnvelope interface {
	Envelope() (ROExecutionPayloadEnvelope, error)
	Signature() [field_params.BLSSignatureLength]byte
	XMSSSignature() []byte
	SigningRoot([]byte) ([32]byte, error)
	Blind() (ROSignedBlindedExecutionPayloadEnvelope, error)
	IsNil() bool
	Proto() proto.Message
	ssz.Marshaler
}

// ROSignedBlindedExecutionPayloadEnvelope is the storage form of a signed
// envelope: the payload is replaced by its block hash.
type ROSignedBlindedExecutionPayloadEnvelope interface {
	Envelope() ROBlindedExecutionPayloadEnvelope
	Unblind(*enginev1.ExecutionPayloadGloas) (ROSignedExecutionPayloadEnvelope, error)
	Proto() proto.Message
	ssz.Marshaler
}

// ROBlindedExecutionPayloadEnvelope contains the fields common to both
// full and blinded execution payload envelopes.
type ROBlindedExecutionPayloadEnvelope interface {
	ExecutionRequests() ExecutionRequests
	ExecutionRequestsRoot() ([field_params.RootLength]byte, error)
	BuilderExits() []*enginev1.BuilderExitRequest
	Version() int
	BuilderIndex() primitives.BuilderIndex
	BeaconBlockRoot() [field_params.RootLength]byte
	ParentBeaconBlockRoot() [field_params.RootLength]byte
	Slot() primitives.Slot
	BlockHash() [field_params.RootLength]byte
	ParentBlockHash() [field_params.RootLength]byte
	IsBlinded() bool
	IsNil() bool
}

type ROExecutionPayloadEnvelope interface {
	ROBlindedExecutionPayloadEnvelope
	Execution() (ExecutionData, error)
	HashTreeRoot() ([32]byte, error)
	Proto() proto.Message
	ssz.Marshaler
}

// ExecutionRequests is the execution requests container of an envelope. Its
// concrete type follows the fork of the envelope.
type ExecutionRequests interface {
	enginev1.ExecutionRequester
	HashTreeRoot() ([32]byte, error)
	GetBuilderExits() []*enginev1.BuilderExitRequest
}
