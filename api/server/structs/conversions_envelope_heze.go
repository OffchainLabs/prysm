package structs

import (
	"encoding/json"
	"fmt"

	"github.com/OffchainLabs/prysm/v7/api/server"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	eth "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"google.golang.org/protobuf/proto"
)

func ExecutionPayloadEnvelopeHezeFromConsensus(e *eth.ExecutionPayloadEnvelopeHeze) (*ExecutionPayloadEnvelopeHeze, error) {
	payload, err := ExecutionPayloadGloasFromConsensus(e.Payload)
	if err != nil {
		return nil, err
	}
	var requests *ExecutionRequestsHeze
	if e.ExecutionRequests != nil {
		requests = ExecutionRequestsHezeFromConsensus(e.ExecutionRequests)
	}
	return &ExecutionPayloadEnvelopeHeze{
		Payload:               payload,
		ExecutionRequests:     requests,
		BuilderIndex:          fmt.Sprintf("%d", e.BuilderIndex),
		BeaconBlockRoot:       hexutil.Encode(e.BeaconBlockRoot),
		ParentBeaconBlockRoot: hexutil.Encode(e.ParentBeaconBlockRoot),
	}, nil
}

func SignedExecutionPayloadEnvelopeHezeFromConsensus(e *eth.SignedExecutionPayloadEnvelopeHeze) (*SignedExecutionPayloadEnvelopeHeze, error) {
	envelope, err := ExecutionPayloadEnvelopeHezeFromConsensus(e.Message)
	if err != nil {
		return nil, err
	}
	return &SignedExecutionPayloadEnvelopeHeze{
		Message:   envelope,
		Signature: hexutil.Encode(e.Signature),
	}, nil
}

func SignedExecutionPayloadEnvelopeContentsHezeFromConsensus(signed *eth.SignedExecutionPayloadEnvelopeHeze, kzgProofs [][]byte, blobs [][]byte) (*SignedExecutionPayloadEnvelopeContentsHeze, error) {
	signedJSON, err := SignedExecutionPayloadEnvelopeHezeFromConsensus(signed)
	if err != nil {
		return nil, err
	}
	return &SignedExecutionPayloadEnvelopeContentsHeze{
		SignedExecutionPayloadEnvelope: signedJSON,
		KzgProofs:                      encodeHexSlice(kzgProofs),
		Blobs:                          encodeHexSlice(blobs),
	}, nil
}

func (e *ExecutionPayloadEnvelopeHeze) ToConsensus() (*eth.ExecutionPayloadEnvelopeHeze, error) {
	if e == nil {
		return nil, server.NewDecodeError(errNilValue, "ExecutionPayloadEnvelope")
	}
	common := &ExecutionPayloadEnvelope{
		Payload:               e.Payload,
		BuilderIndex:          e.BuilderIndex,
		BeaconBlockRoot:       e.BeaconBlockRoot,
		ParentBeaconBlockRoot: e.ParentBeaconBlockRoot,
	}
	gloas, err := common.ToConsensus()
	if err != nil {
		return nil, err
	}
	var requests *enginev1.ExecutionRequestsHeze
	if e.ExecutionRequests != nil {
		if requests, err = e.ExecutionRequests.ToConsensus(); err != nil {
			return nil, err
		}
	}
	return &eth.ExecutionPayloadEnvelopeHeze{
		Payload:               gloas.Payload,
		ExecutionRequests:     requests,
		BuilderIndex:          gloas.BuilderIndex,
		BeaconBlockRoot:       gloas.BeaconBlockRoot,
		ParentBeaconBlockRoot: gloas.ParentBeaconBlockRoot,
	}, nil
}

func (e *SignedExecutionPayloadEnvelopeHeze) ToConsensus() (*eth.SignedExecutionPayloadEnvelopeHeze, error) {
	if e == nil {
		return nil, server.NewDecodeError(errNilValue, "SignedExecutionPayloadEnvelope")
	}
	msg, err := e.Message.ToConsensus()
	if err != nil {
		return nil, server.NewDecodeError(err, "Message")
	}
	sig, err := bytesutil.DecodeHexWithLength(e.Signature, fieldparams.BLSSignatureLength)
	if err != nil {
		return nil, server.NewDecodeError(err, "Signature")
	}
	return &eth.SignedExecutionPayloadEnvelopeHeze{
		Message:   msg,
		Signature: sig,
	}, nil
}

func (c *SignedExecutionPayloadEnvelopeContentsHeze) ToConsensus() (*eth.SignedExecutionPayloadEnvelopeHeze, [][]byte, [][]byte, error) {
	if c == nil {
		return nil, nil, nil, server.NewDecodeError(errNilValue, "SignedExecutionPayloadEnvelopeContents")
	}
	signed, err := c.SignedExecutionPayloadEnvelope.ToConsensus()
	if err != nil {
		return nil, nil, nil, server.NewDecodeError(err, "SignedExecutionPayloadEnvelope")
	}
	proofs, err := decodeHexSlice(c.KzgProofs, 48, "KzgProofs")
	if err != nil {
		return nil, nil, nil, err
	}
	blobs, err := decodeHexSlice(c.Blobs, fieldparams.BlobSize, "Blobs")
	if err != nil {
		return nil, nil, nil, err
	}
	return signed, proofs, blobs, nil
}

func encodeHexSlice(items [][]byte) []string {
	encoded := make([]string, len(items))
	for i, item := range items {
		encoded[i] = hexutil.Encode(item)
	}
	return encoded
}

func decodeHexSlice(items []string, length int, field string) ([][]byte, error) {
	decoded := make([][]byte, len(items))
	for i, item := range items {
		b, err := bytesutil.DecodeHexWithLength(item, length)
		if err != nil {
			return nil, server.NewDecodeError(err, fmt.Sprintf("%s[%d]", field, i))
		}
		decoded[i] = b
	}
	return decoded, nil
}

// ExecutionPayloadEnvelopeJSON converts an execution payload envelope of any fork to its API JSON.
func ExecutionPayloadEnvelopeJSON(m proto.Message) (json.RawMessage, error) {
	var (
		v   any
		err error
	)
	switch e := m.(type) {
	case *eth.ExecutionPayloadEnvelope:
		v, err = ExecutionPayloadEnvelopeFromConsensus(e)
	case *eth.ExecutionPayloadEnvelopeHeze:
		v, err = ExecutionPayloadEnvelopeHezeFromConsensus(e)
	case *eth.ExecutionPayloadEnvelopeIzar:
		v, err = ExecutionPayloadEnvelopeIzarFromConsensus(e)
	default:
		return nil, fmt.Errorf("unsupported execution payload envelope type %T", m)
	}
	if err != nil {
		return nil, err
	}
	return json.Marshal(v)
}

// SignedExecutionPayloadEnvelopeJSON converts a signed execution payload envelope of any fork to its API JSON.
func SignedExecutionPayloadEnvelopeJSON(m proto.Message) (json.RawMessage, error) {
	var (
		v   any
		err error
	)
	switch e := m.(type) {
	case *eth.SignedExecutionPayloadEnvelope:
		v, err = SignedExecutionPayloadEnvelopeFromConsensus(e)
	case *eth.SignedExecutionPayloadEnvelopeHeze:
		v, err = SignedExecutionPayloadEnvelopeHezeFromConsensus(e)
	case *eth.SignedExecutionPayloadEnvelopeIzar:
		v, err = SignedExecutionPayloadEnvelopeIzarFromConsensus(e)
	default:
		return nil, fmt.Errorf("unsupported signed execution payload envelope type %T", m)
	}
	if err != nil {
		return nil, err
	}
	return json.Marshal(v)
}

// ExecutionPayloadEnvelopeFromJSON decodes the API JSON of an execution payload envelope of the given fork.
func ExecutionPayloadEnvelopeFromJSON(v int, data []byte) (proto.Message, error) {
	if v >= version.Izar {
		var e ExecutionPayloadEnvelopeIzar
		if err := json.Unmarshal(data, &e); err != nil {
			return nil, err
		}
		return e.ToConsensus()
	}
	if v >= version.Heze {
		var e ExecutionPayloadEnvelopeHeze
		if err := json.Unmarshal(data, &e); err != nil {
			return nil, err
		}
		return e.ToConsensus()
	}
	var e ExecutionPayloadEnvelope
	if err := json.Unmarshal(data, &e); err != nil {
		return nil, err
	}
	return e.ToConsensus()
}

// GenericSignedExecutionPayloadEnvelopeFromJSON decodes the API JSON of a publish request of the
// given fork: the signed envelope alone, or with its blobs and KZG proofs.
func GenericSignedExecutionPayloadEnvelopeFromJSON(v int, withBlobs bool, data []byte) (*eth.GenericSignedExecutionPayloadEnvelope, error) {
	generic := &eth.GenericSignedExecutionPayloadEnvelope{}
	switch {
	case v >= version.Izar && withBlobs:
		var c SignedExecutionPayloadEnvelopeContentsIzar
		if err := json.Unmarshal(data, &c); err != nil {
			return nil, err
		}
		signed, proofs, blobs, err := c.ToConsensus()
		if err != nil {
			return nil, err
		}
		generic.Envelope = &eth.GenericSignedExecutionPayloadEnvelope_ContentsIzar{ContentsIzar: &eth.SignedExecutionPayloadEnvelopeContentsIzar{
			SignedExecutionPayloadEnvelope: signed, KzgProofs: proofs, Blobs: blobs,
		}}
	case v >= version.Izar:
		var e SignedExecutionPayloadEnvelopeIzar
		if err := json.Unmarshal(data, &e); err != nil {
			return nil, err
		}
		signed, err := e.ToConsensus()
		if err != nil {
			return nil, err
		}
		generic.Envelope = &eth.GenericSignedExecutionPayloadEnvelope_SignedEnvelopeIzar{SignedEnvelopeIzar: signed}
	case v >= version.Heze && withBlobs:
		var c SignedExecutionPayloadEnvelopeContentsHeze
		if err := json.Unmarshal(data, &c); err != nil {
			return nil, err
		}
		signed, proofs, blobs, err := c.ToConsensus()
		if err != nil {
			return nil, err
		}
		generic.Envelope = &eth.GenericSignedExecutionPayloadEnvelope_ContentsHeze{ContentsHeze: &eth.SignedExecutionPayloadEnvelopeContentsHeze{
			SignedExecutionPayloadEnvelope: signed, KzgProofs: proofs, Blobs: blobs,
		}}
	case v >= version.Heze:
		var e SignedExecutionPayloadEnvelopeHeze
		if err := json.Unmarshal(data, &e); err != nil {
			return nil, err
		}
		signed, err := e.ToConsensus()
		if err != nil {
			return nil, err
		}
		generic.Envelope = &eth.GenericSignedExecutionPayloadEnvelope_SignedEnvelopeHeze{SignedEnvelopeHeze: signed}
	case withBlobs:
		var c SignedExecutionPayloadEnvelopeContents
		if err := json.Unmarshal(data, &c); err != nil {
			return nil, err
		}
		signed, proofs, blobs, err := c.ToConsensus()
		if err != nil {
			return nil, err
		}
		generic.Envelope = &eth.GenericSignedExecutionPayloadEnvelope_Contents{Contents: &eth.SignedExecutionPayloadEnvelopeContents{
			SignedExecutionPayloadEnvelope: signed, KzgProofs: proofs, Blobs: blobs,
		}}
	default:
		var e SignedExecutionPayloadEnvelope
		if err := json.Unmarshal(data, &e); err != nil {
			return nil, err
		}
		signed, err := e.ToConsensus()
		if err != nil {
			return nil, err
		}
		generic.Envelope = &eth.GenericSignedExecutionPayloadEnvelope_SignedEnvelope{SignedEnvelope: signed}
	}
	return generic, nil
}

// GenericSignedExecutionPayloadEnvelopeFromSSZ decodes the SSZ of a publish request of the given
// fork: the signed envelope alone, or with its blobs and KZG proofs.
func GenericSignedExecutionPayloadEnvelopeFromSSZ(v int, withBlobs bool, data []byte) (*eth.GenericSignedExecutionPayloadEnvelope, error) {
	generic := &eth.GenericSignedExecutionPayloadEnvelope{}
	switch {
	case v >= version.Izar && withBlobs:
		c := &eth.SignedExecutionPayloadEnvelopeContentsIzar{}
		if err := c.UnmarshalSSZ(data); err != nil {
			return nil, err
		}
		generic.Envelope = &eth.GenericSignedExecutionPayloadEnvelope_ContentsIzar{ContentsIzar: c}
	case v >= version.Izar:
		e := &eth.SignedExecutionPayloadEnvelopeIzar{}
		if err := e.UnmarshalSSZ(data); err != nil {
			return nil, err
		}
		generic.Envelope = &eth.GenericSignedExecutionPayloadEnvelope_SignedEnvelopeIzar{SignedEnvelopeIzar: e}
	case v >= version.Heze && withBlobs:
		c := &eth.SignedExecutionPayloadEnvelopeContentsHeze{}
		if err := c.UnmarshalSSZ(data); err != nil {
			return nil, err
		}
		generic.Envelope = &eth.GenericSignedExecutionPayloadEnvelope_ContentsHeze{ContentsHeze: c}
	case v >= version.Heze:
		e := &eth.SignedExecutionPayloadEnvelopeHeze{}
		if err := e.UnmarshalSSZ(data); err != nil {
			return nil, err
		}
		generic.Envelope = &eth.GenericSignedExecutionPayloadEnvelope_SignedEnvelopeHeze{SignedEnvelopeHeze: e}
	case withBlobs:
		c := &eth.SignedExecutionPayloadEnvelopeContents{}
		if err := c.UnmarshalSSZ(data); err != nil {
			return nil, err
		}
		generic.Envelope = &eth.GenericSignedExecutionPayloadEnvelope_Contents{Contents: c}
	default:
		e := &eth.SignedExecutionPayloadEnvelope{}
		if err := e.UnmarshalSSZ(data); err != nil {
			return nil, err
		}
		generic.Envelope = &eth.GenericSignedExecutionPayloadEnvelope_SignedEnvelope{SignedEnvelope: e}
	}
	return generic, nil
}
