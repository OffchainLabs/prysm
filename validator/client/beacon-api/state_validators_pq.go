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
	"github.com/OffchainLabs/prysm/v7/validator/pqkeys"
	"github.com/ethereum/go-ethereum/common/hexutil"
)

// pqStateValidatorsProvider is the state validators provider of a chain with a PQ fork.
//
// Before the PQ fork, it uses `inner`. After it, the validator client names its validators by 48 byte public keys and
// the beacon node by XMSS public keys: this provider translates.
type pqStateValidatorsProvider struct {
	inner           StateValidatorsProvider
	genesisProvider GenesisProvider
	handler         rest.Handler
	keys            *pqkeys.Registry
}

var _ StateValidatorsProvider = pqStateValidatorsProvider{}

// StateValidators returns the validators of the head state. The PQ fork is active for it when it is active now.
func (p pqStateValidatorsProvider) StateValidators(
	ctx context.Context,
	pubkeys []string,
	indices []primitives.ValidatorIndex,
	statuses []string,
) (*structs.GetValidatorsResponse, error) {
	isPQ, err := isPQForkActive(ctx, p.genesisProvider)
	if err != nil {
		return nil, fmt.Errorf("is PQ fork active: %w", err)
	}

	if !isPQ {
		return p.inner.StateValidators(ctx, pubkeys, indices, statuses)
	}

	return p.stateValidators(ctx, "/eth/v1/beacon/states/head/validators", pubkeys, indices, statuses)
}

// StateValidatorsForSlot returns the validators of the state at `slot`.
func (p pqStateValidatorsProvider) StateValidatorsForSlot(
	ctx context.Context,
	slot primitives.Slot,
	pubkeys []string,
	indices []primitives.ValidatorIndex,
	statuses []string,
) (*structs.GetValidatorsResponse, error) {
	if !isPQEpoch(slots.ToEpoch(slot)) {
		return p.inner.StateValidatorsForSlot(ctx, slot, pubkeys, indices, statuses)
	}

	return p.stateValidators(ctx, fmt.Sprintf("/eth/v1/beacon/states/%d/validators", slot), pubkeys, indices, statuses)
}

// StateValidatorsForHead returns the validators of the head state. The PQ fork is active for it when it is active now.
func (p pqStateValidatorsProvider) StateValidatorsForHead(
	ctx context.Context,
	pubkeys []string,
	indices []primitives.ValidatorIndex,
	statuses []string,
) (*structs.GetValidatorsResponse, error) {
	isPQ, err := isPQForkActive(ctx, p.genesisProvider)
	if err != nil {
		return nil, fmt.Errorf("is PQ fork active: %w", err)
	}

	if !isPQ {
		return p.inner.StateValidatorsForHead(ctx, pubkeys, indices, statuses)
	}

	return p.stateValidators(ctx, "/eth/v1/beacon/states/head/validators", pubkeys, indices, statuses)
}

// stateValidators fetches from `endpoint` the validators whose hex encoded client public key is in `pubkeys` or whose
// index is in `indices`, with a status in `statuses`.
func (p pqStateValidatorsProvider) stateValidators(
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
			// The beacon node knows validators by XMSS public key only. Without its keys, this one cannot be found.
			log.WithField("pubkey", pubkey).Debug("No post-quantum keys for this validator")
			continue
		}

		ids = append(ids, hexutil.Encode(xmssKey[:]))
	}

	// Without any identifier, the beacon node returns every validator. Return none if none of the asked ones is known.
	if len(ids) == 0 && len(pubkeys)+len(indices) > 0 {
		return &structs.GetValidatorsResponse{Data: []*structs.ValidatorContainer{}}, nil
	}

	resp, err := fetchStateValidators(ctx, p.handler, endpoint, ids, statuses, func(resp *structs.GetValidatorsResponsePQ) bool {
		return resp.Data != nil
	})
	if err != nil {
		return nil, err
	}

	validators := make([]*structs.ValidatorContainer, 0, len(resp.Data))
	for _, container := range resp.Data {
		validator, err := p.fromPQ(container)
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

// fromPQ returns the validator of `container`, named by its client public key if it is a validator of the validator
// client.
// Right after the PQ fork, the head state can still be before it: a validator with a BLS public key is returned as it is.
func (p pqStateValidatorsProvider) fromPQ(container *structs.ValidatorContainerPQ) (*structs.ValidatorContainer, error) {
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

// toValidatorContainer returns the validator of `container`, named by `pubkey`.
func toValidatorContainer(container *structs.ValidatorContainerPQ, pubkey string) *structs.ValidatorContainer {
	validator := container.Validator

	return &structs.ValidatorContainer{
		Index:   container.Index,
		Balance: container.Balance,
		Status:  container.Status,
		Validator: &structs.Validator{
			Pubkey:                     pubkey,
			WithdrawalCredentials:      validator.WithdrawalCredentials,
			EffectiveBalance:           validator.EffectiveBalance,
			Slashed:                    validator.Slashed,
			ActivationEligibilityEpoch: validator.ActivationEligibilityEpoch,
			ActivationEpoch:            validator.ActivationEpoch,
			ExitEpoch:                  validator.ExitEpoch,
			WithdrawableEpoch:          validator.WithdrawableEpoch,
		},
	}
}
