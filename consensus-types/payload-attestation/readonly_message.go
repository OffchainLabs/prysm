package payloadattestation

import (
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/signing"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/pkg/errors"
	"google.golang.org/protobuf/proto"
)

var (
	errNilPayloadAttMessage   = errors.New("received nil payload attestation message")
	errNilPayloadAttData      = errors.New("received nil payload attestation data")
	errNilPayloadAttSignature = errors.New("received nil payload attestation signature")
)

type Message interface {
	proto.Message
	GetValidatorIndex() primitives.ValidatorIndex
	GetData() *ethpb.PayloadAttestationData
	GetSignature() []byte
}

// ROMessage represents a read-only payload attestation message.
type ROMessage struct {
	m Message
}

// validatePayloadAtt checks if the given payload attestation message is valid.
func validatePayloadAtt(m Message) error {
	if m.GetData() == nil {
		return errNilPayloadAttData
	}
	if len(m.GetSignature()) == 0 {
		return errNilPayloadAttSignature
	}
	return nil
}

// NewReadOnly creates a new ReadOnly instance after validating the message.
func NewReadOnly(m *ethpb.PayloadAttestationMessage) (ROMessage, error) {
	if m == nil {
		return ROMessage{}, errNilPayloadAttMessage
	}
	if err := validatePayloadAtt(m); err != nil {
		return ROMessage{}, err
	}
	return ROMessage{m}, nil
}

func NewReadOnlyIzar(m *ethpb.PayloadAttestationMessageIzar) (ROMessage, error) {
	if m == nil {
		return ROMessage{}, errNilPayloadAttMessage
	}
	if err := validatePayloadAtt(m); err != nil {
		return ROMessage{}, err
	}
	return ROMessage{m}, nil
}

func (r *ROMessage) Message() Message {
	return r.m
}

// ValidatorIndex returns the validator index from the payload attestation message.
func (r *ROMessage) ValidatorIndex() primitives.ValidatorIndex {
	return r.m.GetValidatorIndex()
}

// Signature returns the signature from the payload attestation message.
func (r *ROMessage) Signature() [96]byte {
	return bytesutil.ToBytes96(r.m.GetSignature())
}

func (r *ROMessage) XMSSSignature() []byte {
	if _, ok := r.m.(*ethpb.PayloadAttestationMessageIzar); !ok {
		return nil
	}
	return r.m.GetSignature()
}

// BeaconBlockRoot returns the beacon block root from the payload attestation message.
func (r *ROMessage) BeaconBlockRoot() [32]byte {
	return bytesutil.ToBytes32(r.m.GetData().BeaconBlockRoot)
}

// Slot returns the slot from the payload attestation message.
func (r *ROMessage) Slot() primitives.Slot {
	return r.m.GetData().Slot
}

// PayloadPresent returns whether the payload was present.
func (r *ROMessage) PayloadPresent() bool {
	return r.m.GetData().PayloadPresent
}

// BlobDataAvailable returns whether blob data was available.
func (r *ROMessage) BlobDataAvailable() bool {
	return r.m.GetData().BlobDataAvailable
}

// SigningRoot returns the signing root from the payload attestation message.
func (r *ROMessage) SigningRoot(domain []byte) ([32]byte, error) {
	return signing.ComputeSigningRoot(r.m.GetData(), domain)
}

// VerifiedROMessage represents a verified read-only payload attestation message.
type VerifiedROMessage struct {
	ROMessage
}

// NewVerifiedROMessage creates a new VerifiedROMessage instance after validating the message.
func NewVerifiedROMessage(r ROMessage) VerifiedROMessage {
	return VerifiedROMessage{r}
}
