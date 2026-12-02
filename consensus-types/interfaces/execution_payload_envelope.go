package interfaces

import (
	field_params "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	"google.golang.org/protobuf/proto"
)

type ROSignedExecutionPayloadEnvelope interface {
	Version() int
	Envelope() (ROExecutionPayloadEnvelope, error)
	Signature() [field_params.BLSSignatureLength]byte
	SigningRoot([]byte) ([32]byte, error)
	IsNil() bool
	Proto() proto.Message
}

type ROSignedBlindedExecutionPayloadEnvelope interface {
	Version() int
	Envelope() (ROBlindedExecutionPayloadEnvelope, error)
	Signature() [field_params.BLSSignatureLength]byte
	IsNil() bool
	Proto() proto.Message
}

// ROBlindedExecutionPayloadEnvelope contains the fields common to both
// full and blinded execution payload envelopes.
type ROBlindedExecutionPayloadEnvelope interface {
	Version() int
	ExecutionRequests() *enginev1.ExecutionRequestsGloas
	BuilderIndex() primitives.BuilderIndex
	BeaconBlockRoot() [field_params.RootLength]byte
	ParentBeaconBlockRoot() [field_params.RootLength]byte
	Slot() primitives.Slot
	BlockHash() [field_params.RootLength]byte
	ParentBlockHash() [field_params.RootLength]byte
	IsBlinded() bool
	OmissionClaims() []*enginev1.OmissionClaim
	IsNil() bool
}

type ROExecutionPayloadEnvelope interface {
	ROBlindedExecutionPayloadEnvelope
	Execution() (ExecutionData, error)
}
