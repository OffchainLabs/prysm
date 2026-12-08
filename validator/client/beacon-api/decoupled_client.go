package beacon_api

import (
	"bytes"
	"context"
	"fmt"
	"net/url"

	"github.com/OffchainLabs/prysm/v7/api"
	"github.com/OffchainLabs/prysm/v7/api/server/structs"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/validator/client/iface"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/golang/protobuf/ptypes/empty"
)

const (
	availableAttestationDataEndpoint = "/prysm/v1/validator/decoupled/available_attestation_data/%d"
	finalityAttestationDataEndpoint  = "/prysm/v1/validator/decoupled/finality_attestation_data/%d"
	availableAttestationsEndpoint    = "/prysm/v1/validator/decoupled/available_attestations"
	finalityAttestationsEndpoint     = "/prysm/v1/validator/decoupled/finality_attestations"
)

var _ iface.DecoupledValidatorClient = (*beaconApiValidatorClient)(nil)

type decoupledProduceBlockResponse struct {
	Version string                          `json:"version"`
	Data    *structs.BlockContentsDecoupled `json:"data"`
}

func (c *beaconApiValidatorClient) ProduceBlockDecoupled(ctx context.Context, slot primitives.Slot, randaoReveal []byte, graffiti []byte) (*iface.DecoupledBlockContents, error) {
	params := url.Values{}
	params.Add("randao_reveal", hexutil.Encode(randaoReveal))
	params.Add("include_payload", "true")
	if len(graffiti) > 0 {
		params.Add("graffiti", hexutil.Encode(graffiti))
	}
	endpoint := fmt.Sprintf(pqProduceBlockEndpoint, slot) + "?" + params.Encode()
	headers := map[string]string{api.VersionHeader: version.String(version.Decoupled), "Accept": api.JsonMediaType}
	resp := &decoupledProduceBlockResponse{}
	if err := c.handler.Post(ctx, endpoint, headers, bytes.NewBufferString(pqEmptyBuilderConfig), resp); err != nil {
		return nil, fmt.Errorf("produce block: %w", err)
	}
	if resp.Version != version.String(version.Decoupled) {
		return nil, fmt.Errorf("block of version %q instead of %q", resp.Version, version.String(version.Decoupled))
	}
	block, envelope, kzgProofs, blobs, err := resp.Data.ToConsensus()
	if err != nil {
		return nil, fmt.Errorf("decode block contents: %w", err)
	}
	return &iface.DecoupledBlockContents{Block: block, Envelope: envelope, KzgProofs: kzgProofs, Blobs: blobs}, nil
}

func (c *beaconApiValidatorClient) PublishBlockDecoupled(ctx context.Context, block *ethpb.SignedBeaconBlockDecoupled) error {
	body, err := block.MarshalSSZ()
	if err != nil {
		return fmt.Errorf("marshal block: %w", err)
	}
	headers := map[string]string{api.VersionHeader: version.String(version.Decoupled)}
	if err := c.handler.PostSSZ(ctx, pqPublishBlockEndpoint, headers, bytes.NewBuffer(body)); err != nil {
		return fmt.Errorf("post block: %w", err)
	}
	return nil
}

func (c *beaconApiValidatorClient) AvailableAttestationData(ctx context.Context, slot primitives.Slot) (*ethpb.AvailableAttestationData, error) {
	body, _, err := c.handler.GetSSZ(ctx, fmt.Sprintf(availableAttestationDataEndpoint, slot))
	if err != nil {
		return nil, err
	}
	data := &ethpb.AvailableAttestationData{}
	if err := data.UnmarshalSSZ(body); err != nil {
		return nil, err
	}
	return data, nil
}

func (c *beaconApiValidatorClient) FinalityAttestationData(ctx context.Context, slot primitives.Slot) (*ethpb.FinalityAttestationData, error) {
	body, _, err := c.handler.GetSSZ(ctx, fmt.Sprintf(finalityAttestationDataEndpoint, slot))
	if err != nil {
		return nil, err
	}
	data := &ethpb.FinalityAttestationData{}
	if err := data.UnmarshalSSZ(body); err != nil {
		return nil, err
	}
	return data, nil
}

func (c *beaconApiValidatorClient) SubmitAvailableAttestation(ctx context.Context, msg *ethpb.AvailableAttestationMessage) (*empty.Empty, error) {
	body, err := msg.MarshalSSZ()
	if err != nil {
		return nil, err
	}
	return &empty.Empty{}, c.handler.PostSSZ(ctx, availableAttestationsEndpoint, nil, bytes.NewBuffer(body))
}

func (c *beaconApiValidatorClient) SubmitFinalityAttestation(ctx context.Context, msg *ethpb.FinalityAttestationMessage) (*empty.Empty, error) {
	body, err := msg.MarshalSSZ()
	if err != nil {
		return nil, err
	}
	return &empty.Empty{}, c.handler.PostSSZ(ctx, finalityAttestationsEndpoint, nil, bytes.NewBuffer(body))
}
