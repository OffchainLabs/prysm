package beacon_api

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/OffchainLabs/methodical-ssz/ssz"
	"github.com/OffchainLabs/prysm/v7/api"
	"github.com/OffchainLabs/prysm/v7/api/server/structs"
	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/golang/protobuf/ptypes/empty"
	"github.com/pkg/errors"
)

// getExecutionPayloadEnvelope returns the envelope to sign for self-build: the locally cached one
// from the v4 block fetch (stateless) if present, otherwise fetched from the BN (stateful).
func (c *beaconApiValidatorClient) getExecutionPayloadEnvelope(
	ctx context.Context,
	slot primitives.Slot,
	beaconBlockRoot [32]byte,
) (interfaces.ROExecutionPayloadEnvelope, error) {
	if envelope, _, _ := c.envelopeCache.Peek(slot); envelope != nil {
		if envelope.BeaconBlockRoot() != beaconBlockRoot {
			return nil, errors.New("cached execution payload envelope beacon_block_root does not match requested block")
		}
		return envelope, nil
	}

	endpoint := fmt.Sprintf("/eth/v1/validator/execution_payload_envelopes/%d/%s", slot, hexutil.Encode(beaconBlockRoot[:]))
	body, header, err := c.handler.GetSSZ(ctx, endpoint)
	if err != nil {
		return nil, errors.Wrap(err, "could not get execution payload envelope")
	}
	if strings.Contains(header.Get("Content-Type"), api.OctetStreamMediaType) {
		v, err := envelopeVersion(header.Get(api.VersionHeader), slot)
		if err != nil {
			return nil, errors.Wrap(err, "could not read the version of the execution payload envelope")
		}
		var envelope ssz.Unmarshaler = &ethpb.ExecutionPayloadEnvelope{}
		if v >= version.Heze {
			envelope = &ethpb.ExecutionPayloadEnvelopeHeze{}
		}
		if err := envelope.UnmarshalSSZ(body); err != nil {
			return nil, errors.Wrap(err, "could not unmarshal envelope SSZ")
		}
		return blocks.WrappedROExecutionPayloadEnvelope(envelope)
	}
	var resp structs.GetValidatorExecutionPayloadEnvelopeResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, errors.Wrap(err, "could not decode envelope JSON")
	}
	if len(resp.Data) == 0 {
		return nil, errors.New("execution payload envelope data is nil")
	}
	v, err := envelopeVersion(resp.Version, slot)
	if err != nil {
		return nil, errors.Wrap(err, "could not read the version of the execution payload envelope")
	}
	envelope, err := structs.ExecutionPayloadEnvelopeFromJSON(v, resp.Data)
	if err != nil {
		return nil, errors.Wrap(err, "could not convert envelope")
	}
	return blocks.WrappedROExecutionPayloadEnvelope(envelope)
}

func envelopeVersion(label string, slot primitives.Slot) (int, error) {
	if label == "" {
		return slots.ToForkVersion(slot), nil
	}
	return version.FromString(label)
}

// publishExecutionPayloadEnvelope posts contents (stateless) when blobs/proofs are cached locally,
// otherwise the bare signed envelope (stateful; the BN attaches its cached blobs and proofs).
func (c *beaconApiValidatorClient) publishExecutionPayloadEnvelope(
	ctx context.Context,
	signed interfaces.ROSignedExecutionPayloadEnvelope,
) (*empty.Empty, error) {
	const endpoint = "/eth/v1/beacon/execution_payload_envelopes"
	if signed == nil || signed.IsNil() {
		return nil, errors.New("nil signed envelope or payload")
	}
	envelope, err := signed.Envelope()
	if err != nil {
		return nil, err
	}

	cachedEnv, blobs, kzgProofs := c.envelopeCache.Take(envelope.Slot())
	if cachedEnv == nil {
		jsonFn := func() ([]byte, error) {
			return structs.SignedExecutionPayloadEnvelopeJSON(signed.Proto())
		}
		if err := c.handler.PostSSZWithFallback(ctx, endpoint, envelopeHeaders(envelope.Version(), false), signed.MarshalSSZ, jsonFn); err != nil {
			return nil, errors.Wrap(err, "could not publish execution payload envelope")
		}
		return &empty.Empty{}, nil
	}

	var (
		sszFn  func() ([]byte, error)
		jsonFn func() ([]byte, error)
	)
	switch e := signed.Proto().(type) {
	case *ethpb.SignedExecutionPayloadEnvelope:
		sszFn = (&ethpb.SignedExecutionPayloadEnvelopeContents{SignedExecutionPayloadEnvelope: e, KzgProofs: kzgProofs, Blobs: blobs}).MarshalSSZ
		jsonFn = func() ([]byte, error) {
			j, err := structs.SignedExecutionPayloadEnvelopeContentsFromConsensus(e, kzgProofs, blobs)
			if err != nil {
				return nil, err
			}
			return json.Marshal(j)
		}
	case *ethpb.SignedExecutionPayloadEnvelopeHeze:
		sszFn = (&ethpb.SignedExecutionPayloadEnvelopeContentsHeze{SignedExecutionPayloadEnvelope: e, KzgProofs: kzgProofs, Blobs: blobs}).MarshalSSZ
		jsonFn = func() ([]byte, error) {
			j, err := structs.SignedExecutionPayloadEnvelopeContentsHezeFromConsensus(e, kzgProofs, blobs)
			if err != nil {
				return nil, err
			}
			return json.Marshal(j)
		}
	default:
		return nil, errors.Errorf("unsupported signed execution payload envelope type %T", e)
	}
	if err := c.handler.PostSSZWithFallback(ctx, endpoint, envelopeHeaders(envelope.Version(), true), sszFn, jsonFn); err != nil {
		return nil, errors.Wrap(err, "could not publish execution payload envelope contents")
	}
	return &empty.Empty{}, nil
}

func envelopeHeaders(v int, blobDataIncluded bool) map[string]string {
	return map[string]string{
		api.VersionHeader:          version.String(v),
		api.BlobDataIncludedHeader: strconv.FormatBool(blobDataIncluded),
	}
}
