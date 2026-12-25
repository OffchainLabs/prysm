package interfaces

import (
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
	IsNil() bool
	Proto() proto.Message
}

// ROBlindedExecutionPayloadEnvelope contains the fields common to both
// full and blinded execution payload envelopes.
type ROBlindedExecutionPayloadEnvelope interface {
	ExecutionRequests() *enginev1.ExecutionRequestsGloas
	ExecutionRequestsPQ() *enginev1.ExecutionRequestsPQ
	// Heze view of the requests, with empty PQ lists for a Gloas envelope.
	ExecutionRequestsHeze() *enginev1.ExecutionRequestsHeze
	// Root and requester follow the requests type the envelope carries.
	ExecutionRequestsRoot() ([32]byte, error)
	ExecutionRequester() enginev1.ExecutionRequester
	Version() int
	BuilderIndex() primitives.BuilderIndex
	BeaconBlockRoot() [field_params.RootLength]byte
	ParentBeaconBlockRoot() [field_params.RootLength]byte
	Slot() primitives.Slot
	BlockHash() [field_params.RootLength]byte
	IsBlinded() bool
	IsNil() bool
}

type ROExecutionPayloadEnvelope interface {
	ROBlindedExecutionPayloadEnvelope
	Execution() (ExecutionData, error)
}
