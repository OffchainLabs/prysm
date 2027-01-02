package beacon_api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/url"

	"github.com/OffchainLabs/prysm/v7/api"
	"github.com/OffchainLabs/prysm/v7/api/server/structs"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/validator/client/iface"
	"github.com/ethereum/go-ethereum/common/hexutil"
)

const (
	izarAttestationsEndpoint        = "/eth/v2/beacon/pool/attestations"
	izarProduceBlockEndpoint        = "/eth/v4/validator/blocks/%d"
	izarPublishBlockEndpoint        = "/eth/v2/beacon/blocks"
	izarPublishEnvelopeEndpoint     = "/eth/v1/beacon/execution_payload_envelopes?broadcast_validation=consensus"
	izarPayloadAttestationsEndpoint = "/eth/v1/beacon/pool/payload_attestations"

	// The beacon node ignores the builder config at Izar, the body only has to decode.
	izarEmptyBuilderConfig = `{"min_bid":"0","builder_boost_factor":"100","builders":[]}`
)

var _ iface.IzarValidatorClient = (*beaconApiValidatorClient)(nil)

type (
	izarProduceBlockResponse struct {
		Version string                     `json:"version"`
		Data    *structs.BlockContentsIzar `json:"data"`
	}
)

func izarHeaders() map[string]string {
	return map[string]string{api.VersionHeader: version.String(version.Izar)}
}

func (c *beaconApiValidatorClient) SubmitAttestationsIzar(ctx context.Context, attestations []*ethpb.SingleAttestationIzar) error {
	jsonAttestations := make([]*structs.SingleAttestation, 0, len(attestations))
	for _, attestation := range attestations {
		jsonAttestations = append(jsonAttestations, structs.SingleAttIzarFromConsensus(attestation))
	}

	body, err := json.Marshal(jsonAttestations)
	if err != nil {
		return fmt.Errorf("marshal attestations: %w", err)
	}

	if err := c.handler.Post(ctx, izarAttestationsEndpoint, izarHeaders(), bytes.NewBuffer(body), nil); err != nil {
		return fmt.Errorf("post attestations: %w", err)
	}

	return nil
}

func (c *beaconApiValidatorClient) ProduceBlockIzar(
	ctx context.Context,
	slot primitives.Slot,
	randaoReveal []byte,
	graffiti []byte,
) (*iface.IzarBlockContents, error) {
	params := url.Values{}
	params.Add("randao_reveal", hexutil.Encode(randaoReveal))
	params.Add("include_payload", "true")
	if len(graffiti) > 0 {
		params.Add("graffiti", hexutil.Encode(graffiti))
	}

	endpoint := fmt.Sprintf(izarProduceBlockEndpoint, slot) + "?" + params.Encode()

	headers := izarHeaders()
	headers["Accept"] = api.JsonMediaType

	resp := &izarProduceBlockResponse{}
	if err := c.handler.Post(ctx, endpoint, headers, bytes.NewBufferString(izarEmptyBuilderConfig), resp); err != nil {
		return nil, fmt.Errorf("produce block: %w", err)
	}

	if resp.Version != version.String(version.Izar) {
		return nil, fmt.Errorf("block of version %q instead of %q", resp.Version, version.String(version.Izar))
	}

	block, envelope, kzgProofs, blobs, err := resp.Data.ToConsensus()
	if err != nil {
		return nil, fmt.Errorf("decode block contents: %w", err)
	}

	return &iface.IzarBlockContents{Block: block, Envelope: envelope, KzgProofs: kzgProofs, Blobs: blobs}, nil
}

func (c *beaconApiValidatorClient) PublishBlockIzar(ctx context.Context, block *ethpb.SignedBeaconBlockIzar) error {
	body, err := block.MarshalSSZ()
	if err != nil {
		return fmt.Errorf("marshal block: %w", err)
	}

	if err := c.handler.PostSSZ(ctx, izarPublishBlockEndpoint, izarHeaders(), bytes.NewBuffer(body)); err != nil {
		return fmt.Errorf("post block: %w", err)
	}

	return nil
}

func (c *beaconApiValidatorClient) PublishEnvelopeIzar(
	ctx context.Context,
	envelope *ethpb.SignedExecutionPayloadEnvelopeIzar,
	kzgProofs, blobs [][]byte,
) error {
	contents, err := structs.SignedExecutionPayloadEnvelopeContentsIzarFromConsensus(envelope, kzgProofs, blobs)
	if err != nil {
		return fmt.Errorf("encode envelope: %w", err)
	}

	body, err := json.Marshal(contents)
	if err != nil {
		return fmt.Errorf("marshal envelope: %w", err)
	}

	headers := izarHeaders()
	// The blobs are always included, even if there are none.
	headers[api.BlobDataIncludedHeader] = "true"

	if err := c.handler.Post(ctx, izarPublishEnvelopeEndpoint, headers, bytes.NewBuffer(body), nil); err != nil {
		return fmt.Errorf("post envelope: %w", err)
	}

	return nil
}

func (c *beaconApiValidatorClient) SubmitPayloadAttestationsIzar(ctx context.Context, messages []*ethpb.PayloadAttestationMessageIzar) error {
	jsonMessages := make([]*structs.PayloadAttestationMessage, 0, len(messages))
	for _, message := range messages {
		jsonMessages = append(jsonMessages, structs.PayloadAttestationMessageIzarFromConsensus(message))
	}

	body, err := json.Marshal(jsonMessages)
	if err != nil {
		return fmt.Errorf("marshal payload attestations: %w", err)
	}

	if err := c.handler.Post(ctx, izarPayloadAttestationsEndpoint, izarHeaders(), bytes.NewBuffer(body), nil); err != nil {
		return fmt.Errorf("post payload attestations: %w", err)
	}

	return nil
}

func (c *beaconApiValidatorClient) SubmitProposerPreferencesIzar(ctx context.Context, preferences []*ethpb.SignedProposerPreferencesIzar) error {
	jsonPreferences := make([]*structs.SignedProposerPreferences, 0, len(preferences))
	for _, preference := range preferences {
		jsonPreferences = append(jsonPreferences, structs.SignedProposerPreferencesIzarFromConsensus(preference))
	}

	body, err := json.Marshal(jsonPreferences)
	if err != nil {
		return fmt.Errorf("marshal proposer preferences: %w", err)
	}

	if err := c.handler.Post(ctx, proposerPreferencesEndpoint, izarHeaders(), bytes.NewBuffer(body), nil); err != nil {
		return fmt.Errorf("post proposer preferences: %w", err)
	}

	return nil
}
