package beacon_api

import (
	"context"
	"fmt"

	"github.com/OffchainLabs/prysm/v7/api/rest"
	"github.com/OffchainLabs/prysm/v7/api/server/structs"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"github.com/OffchainLabs/prysm/v7/validator/izarkeys"
	"github.com/ethereum/go-ethereum/common/hexutil"
)

// At Izar the beacon node names validators by XMSS key, the validator client by the 48 byte form.
type izarStateValidatorsProvider struct {
	inner           StateValidatorsProvider
	genesisProvider GenesisProvider
	handler         rest.Handler
	keys            *izarkeys.Registry
}

var _ StateValidatorsProvider = izarStateValidatorsProvider{}

func (p izarStateValidatorsProvider) StateValidators(
	ctx context.Context,
	pubkeys []string,
	indices []primitives.ValidatorIndex,
	statuses []string,
) (*structs.GetValidatorsResponse, error) {
	isIzar, err := isIzarForkActive(ctx, p.genesisProvider)
	if err != nil {
		return nil, fmt.Errorf("is Izar fork active: %w", err)
	}

	if !isIzar {
		return p.inner.StateValidators(ctx, pubkeys, indices, statuses)
	}

	return p.stateValidators(ctx, "/eth/v1/beacon/states/head/validators", pubkeys, indices, statuses)
}

func (p izarStateValidatorsProvider) StateValidatorsForSlot(
	ctx context.Context,
	slot primitives.Slot,
	pubkeys []string,
	indices []primitives.ValidatorIndex,
	statuses []string,
) (*structs.GetValidatorsResponse, error) {
	if !isIzarEpoch(slots.ToEpoch(slot)) {
		return p.inner.StateValidatorsForSlot(ctx, slot, pubkeys, indices, statuses)
	}

	return p.stateValidators(ctx, fmt.Sprintf("/eth/v1/beacon/states/%d/validators", slot), pubkeys, indices, statuses)
}

func (p izarStateValidatorsProvider) StateValidatorsForHead(
	ctx context.Context,
	pubkeys []string,
	indices []primitives.ValidatorIndex,
	statuses []string,
) (*structs.GetValidatorsResponse, error) {
	isIzar, err := isIzarForkActive(ctx, p.genesisProvider)
	if err != nil {
		return nil, fmt.Errorf("is Izar fork active: %w", err)
	}

	if !isIzar {
		return p.inner.StateValidatorsForHead(ctx, pubkeys, indices, statuses)
	}

	return p.stateValidators(ctx, "/eth/v1/beacon/states/head/validators", pubkeys, indices, statuses)
}

func (p izarStateValidatorsProvider) stateValidators(
	ctx context.Context,
	endpoint string,
	pubkeys []string,
	indices []primitives.ValidatorIndex,
	statuses []string,
) (*structs.GetValidatorsResponse, error) {
	ids := convertValidatorIndicesToStrings(indices)
	for _, pubkey := range pubkeys {
		clientKey, err := bytesutil.DecodeHexWithLength(pubkey, fieldparams.BLSPubkeyLength)
		if err != nil {
			return nil, fmt.Errorf("decode client public key %s: %w", pubkey, err)
		}

		xmssKey, ok := p.keys.XMSSPubkey([fieldparams.BLSPubkeyLength]byte(clientKey))
		if !ok {
			// The beacon node knows validators by XMSS key only.
			log.WithField("pubkey", pubkey).Debug("No XMSS keys for this validator")
			continue
		}

		ids = append(ids, hexutil.Encode(xmssKey[:]))
	}

	// Without an identifier the beacon node returns every validator.
	if len(ids) == 0 && len(pubkeys)+len(indices) > 0 {
		return &structs.GetValidatorsResponse{Data: []*structs.ValidatorContainer{}}, nil
	}

	resp, err := fetchStateValidators(ctx, p.handler, endpoint, ids, statuses, func(resp *structs.GetValidatorsResponseIzar) bool {
		return resp.Data != nil
	})
	if err != nil {
		return nil, err
	}

	validators := make([]*structs.ValidatorContainer, 0, len(resp.Data))
	for _, container := range resp.Data {
		validator, err := p.fromIzar(container)
		if err != nil {
			return nil, err
		}

		validators = append(validators, validator)
	}

	return &structs.GetValidatorsResponse{
		ExecutionOptimistic: resp.ExecutionOptimistic,
		Finalized:           resp.Finalized,
		Data:                validators,
	}, nil
}

// A head state still before the fork returns BLS keys, passed through as they are.
func (p izarStateValidatorsProvider) fromIzar(container *structs.ValidatorContainerIzar) (*structs.ValidatorContainer, error) {
	if container == nil || container.Validator == nil {
		return nil, fmt.Errorf("nil validator in response")
	}

	validator := container.Validator

	key, err := hexutil.Decode(validator.Pubkey)
	if err != nil {
		return nil, fmt.Errorf("decode public key %s: %w", validator.Pubkey, err)
	}

	switch len(key) {
	case fieldparams.BLSPubkeyLength:
		return toValidatorContainer(container, validator.Pubkey), nil
	case fieldparams.XMSSPubkeyLength:
	default:
		return nil, fmt.Errorf("decode XMSS public key %s: %d bytes long, want %d", validator.Pubkey, len(key), fieldparams.XMSSPubkeyLength)
	}

	pubkey := validator.Pubkey
	if clientKey, ok := p.keys.Pubkey([fieldparams.XMSSPubkeyLength]byte(key)); ok {
		vrfRoot, err := bytesutil.DecodeHexWithLength(validator.VrfRoot, fieldparams.VRFNodeLength)
		if err != nil {
			return nil, fmt.Errorf("decode VRF root %s: %w", validator.VrfRoot, err)
		}

		p.keys.CheckVRFRoot(clientKey, [fieldparams.VRFNodeLength]byte(vrfRoot))
		pubkey = hexutil.Encode(clientKey[:])
	}

	return toValidatorContainer(container, pubkey), nil
}

func toValidatorContainer(container *structs.ValidatorContainerIzar, pubkey string) *structs.ValidatorContainer {
	validator := container.Validator

	return &structs.ValidatorContainer{
		Index:   container.Index,
		Balance: container.Balance,
		Status:  container.Status,
		Validator: &structs.Validator{
			Pubkey:                     pubkey,
			EffectiveBalance:           validator.EffectiveBalance,
			Slashed:                    validator.Slashed,
			ActivationEligibilityEpoch: validator.ActivationEligibilityEpoch,
			ActivationEpoch:            validator.ActivationEpoch,
			ExitEpoch:                  validator.ExitEpoch,
			WithdrawableEpoch:          validator.WithdrawableEpoch,
		},
	}
}
