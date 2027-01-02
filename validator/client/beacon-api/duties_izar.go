package beacon_api

import (
	"context"
	"fmt"

	"github.com/OffchainLabs/prysm/v7/api/server/structs"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	"github.com/OffchainLabs/prysm/v7/validator/izarkeys"
	"github.com/ethereum/go-ethereum/common/hexutil"
)

var _ dutiesProvider = izarDutiesProvider{}

type (
	// At Izar the beacon node names validators by XMSS key, the validator client by the 48 byte form.
	izarDutiesProvider struct {
		inner dutiesProvider
		keys  *izarkeys.Registry
	}
)

func (p izarDutiesProvider) AttesterDuties(
	ctx context.Context,
	epoch primitives.Epoch,
	validatorIndices []primitives.ValidatorIndex,
) (*structs.GetAttesterDutiesResponse, error) {
	resp, err := p.inner.AttesterDuties(ctx, epoch, validatorIndices)
	if err != nil {
		return nil, fmt.Errorf("attester duties: %w", err)
	}

	if !isIzarEpoch(epoch) {
		return resp, nil
	}

	for _, duty := range resp.Data {
		if duty.Pubkey, err = p.clientPubkey(duty.Pubkey); err != nil {
			return nil, fmt.Errorf("attester duty client public key: %w", err)
		}
	}

	return resp, nil
}

func (p izarDutiesProvider) ProposerDuties(ctx context.Context, epoch primitives.Epoch) (*structs.GetProposerDutiesResponse, error) {
	resp, err := p.inner.ProposerDuties(ctx, epoch)
	if err != nil {
		return nil, fmt.Errorf("proposer duties: %w", err)
	}

	if !isIzarEpoch(epoch) {
		return resp, nil
	}

	for _, duty := range resp.Data {
		if duty.Pubkey, err = p.clientPubkey(duty.Pubkey); err != nil {
			return nil, fmt.Errorf("proposer duty client public key: %w", err)
		}
	}

	return resp, nil
}

func (p izarDutiesProvider) SyncDuties(
	ctx context.Context,
	epoch primitives.Epoch,
	validatorIndices []primitives.ValidatorIndex,
) ([]*structs.SyncCommitteeDuty, error) {
	// Izar has no sync committee.
	if isIzarEpoch(epoch) {
		return []*structs.SyncCommitteeDuty{}, nil
	}

	duties, err := p.inner.SyncDuties(ctx, epoch, validatorIndices)
	if err != nil {
		return nil, fmt.Errorf("sync duties: %w", err)
	}

	return duties, nil
}

func (p izarDutiesProvider) PTCDuties(
	ctx context.Context,
	epoch primitives.Epoch,
	validatorIndices []primitives.ValidatorIndex,
) (*structs.GetPTCDutiesResponse, error) {
	resp, err := p.inner.PTCDuties(ctx, epoch, validatorIndices)
	if err != nil {
		return nil, fmt.Errorf("PTC duties: %w", err)
	}

	if !isIzarEpoch(epoch) {
		return resp, nil
	}

	for _, duty := range resp.Data {
		if duty.Pubkey, err = p.clientPubkey(duty.Pubkey); err != nil {
			return nil, fmt.Errorf("PTC duty client public key: %w", err)
		}
	}

	return resp, nil
}

func (p izarDutiesProvider) Committees(ctx context.Context, epoch primitives.Epoch) ([]*structs.Committee, error) {
	committees, err := p.inner.Committees(ctx, epoch)
	if err != nil {
		return nil, fmt.Errorf("committees: %w", err)
	}

	return committees, nil
}

func (p izarDutiesProvider) clientPubkey(xmssPubkey string) (string, error) {
	xmssKey, err := bytesutil.DecodeHexWithLength(xmssPubkey, fieldparams.XMSSPubkeyLength)
	if err != nil {
		return "", fmt.Errorf("decode XMSS public key %s: %w", xmssPubkey, err)
	}

	clientKey, ok := p.keys.Pubkey([fieldparams.XMSSPubkeyLength]byte(xmssKey))
	if !ok {
		return xmssPubkey, nil
	}

	return hexutil.Encode(clientKey[:]), nil
}
