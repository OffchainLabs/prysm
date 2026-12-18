package beacon_api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strconv"

	"github.com/OffchainLabs/prysm/v7/api/server/structs"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	"github.com/OffchainLabs/prysm/v7/validator/client/iface"
)

// pqRegistrationsEndpoint returns the EIP-8483 registrations of the head state.
// The request is a POST, as for the validators of a state: thousands of indices do not fit in a URL.
//
// This endpoint is made up: it is not part of the beacon API specification, and no beacon API proposal defines it.
// No beacon node serves it yet, Prysm included.
const pqRegistrationsEndpoint = "/eth/v1/beacon/states/head/validator_pq_registrations"

// ValidatorPQRegistrations returns the EIP-8483 registrations, in the head state, of the validators of indices
// `indices`. A validator without one has no entry. No index asks nothing to the beacon node.
// Registrations only exist between the Hegota and the PQ forks: the caller asks for them in that window only.
func (c *beaconApiValidatorClient) ValidatorPQRegistrations(
	ctx context.Context,
	indices []primitives.ValidatorIndex,
) ([]*iface.ValidatorPQRegistration, error) {
	if len(indices) == 0 {
		return []*iface.ValidatorPQRegistration{}, nil
	}

	request := structs.GetValidatorPQRegistrationsRequest{Ids: convertValidatorIndicesToStrings(indices)}
	body, err := json.Marshal(request)
	if err != nil {
		return nil, fmt.Errorf("marshal request: %w", err)
	}

	response := &structs.GetValidatorPQRegistrationsResponse{}
	if err := c.handler.Post(ctx, pqRegistrationsEndpoint, nil, bytes.NewBuffer(body), response); err != nil {
		return nil, fmt.Errorf("post validator PQ registrations request: %w", err)
	}

	if response.Data == nil {
		return nil, fmt.Errorf("no data in the validator PQ registrations response")
	}

	registrations := make([]*iface.ValidatorPQRegistration, 0, len(response.Data))
	for _, registration := range response.Data {
		decoded, err := validatorPQRegistrationFromJSON(registration)
		if err != nil {
			return nil, fmt.Errorf("validator PQ registration from JSON: %w", err)
		}

		registrations = append(registrations, decoded)
	}

	return registrations, nil
}

// validatorPQRegistrationFromJSON decodes `registration`. Its `pq_data` is the leanXMSS public key, then the VRF root.
func validatorPQRegistrationFromJSON(registration *structs.ValidatorPQRegistrationInfo) (*iface.ValidatorPQRegistration, error) {
	if registration == nil {
		return nil, fmt.Errorf("nil registration")
	}

	index, err := strconv.ParseUint(registration.ValidatorIndex, 10, 64)
	if err != nil {
		return nil, fmt.Errorf("parse validator index %s: %w", registration.ValidatorIndex, err)
	}

	blsPubkey, err := bytesutil.DecodeHexWithLength(registration.ValidatorPubkey, fieldparams.BLSPubkeyLength)
	if err != nil {
		return nil, fmt.Errorf("decode validator public key %s: %w", registration.ValidatorPubkey, err)
	}

	sourceAddress, err := bytesutil.DecodeHexWithLength(registration.SourceAddress, fieldparams.FeeRecipientLength)
	if err != nil {
		return nil, fmt.Errorf("decode source address %s: %w", registration.SourceAddress, err)
	}

	pqData, err := bytesutil.DecodeHexWithLength(registration.PqData, fieldparams.XMSSPubkeyLength+fieldparams.VRFNodeLength)
	if err != nil {
		return nil, fmt.Errorf("decode PQ data %s: %w", registration.PqData, err)
	}

	return &iface.ValidatorPQRegistration{
		Index:         primitives.ValidatorIndex(index),
		BLSPubkey:     [fieldparams.BLSPubkeyLength]byte(blsPubkey),
		XMSSPubkey:    [fieldparams.XMSSPubkeyLength]byte(pqData[:fieldparams.XMSSPubkeyLength]),
		VRFRoot:       [fieldparams.VRFNodeLength]byte(pqData[fieldparams.XMSSPubkeyLength:]),
		SourceAddress: [fieldparams.FeeRecipientLength]byte(sourceAddress),
	}, nil
}
