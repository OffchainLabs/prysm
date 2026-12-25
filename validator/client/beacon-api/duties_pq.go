package beacon_api

import (
	"context"
	"fmt"

	"github.com/OffchainLabs/prysm/v7/api/server/structs"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	"github.com/OffchainLabs/prysm/v7/validator/pqkeys"
	"github.com/ethereum/go-ethereum/common/hexutil"
)

var _ dutiesProvider = pqDutiesProvider{}

type (
	// pqDutiesProvider is the duties provider of a chain with a PQ fork.
	//
	// It wraps `inner`. Before the PQ fork, it returns the duties of `inner` as they are. In the PQ fork, the beacon
	// node identifies the validators of its duties by XMSS public key: this provider translates the XMSS public keys of
	// the validators of the validator client to their client public keys, the 48 byte names the validator client gives
	// them (pqkeys.ClientPubkey). It keeps the XMSS public key of the other validators.
	pqDutiesProvider struct {
		inner dutiesProvider
		keys  *pqkeys.Registry
	}
)

// AttesterDuties returns the attester duties of the validators of indices `validatorIndices` at `epoch`, identified
// by client public key for the validators of the validator client.
func (p pqDutiesProvider) AttesterDuties(
	ctx context.Context,
	epoch primitives.Epoch,
	validatorIndices []primitives.ValidatorIndex,
) (*structs.GetAttesterDutiesResponse, error) {
	resp, err := p.inner.AttesterDuties(ctx, epoch, validatorIndices)
	if err != nil {
		return nil, fmt.Errorf("attester duties: %w", err)
	}

	if !isPQEpoch(epoch) {
		return resp, nil
	}

	for _, duty := range resp.Data {
		if duty.Pubkey, err = p.clientPubkey(duty.Pubkey); err != nil {
			return nil, fmt.Errorf("attester duty client public key: %w", err)
		}
	}

	return resp, nil
}

// ProposerDuties returns the proposer duties of `epoch`, identified by client public key for the validators of the
// validator client.
func (p pqDutiesProvider) ProposerDuties(ctx context.Context, epoch primitives.Epoch) (*structs.GetProposerDutiesResponse, error) {
	resp, err := p.inner.ProposerDuties(ctx, epoch)
	if err != nil {
		return nil, fmt.Errorf("proposer duties: %w", err)
	}

	if !isPQEpoch(epoch) {
		return resp, nil
	}

	for _, duty := range resp.Data {
		if duty.Pubkey, err = p.clientPubkey(duty.Pubkey); err != nil {
			return nil, fmt.Errorf("proposer duty client public key: %w", err)
		}
	}

	return resp, nil
}

// SyncDuties returns the sync committee duties of the validators of indices `validatorIndices` at `epoch`.
// It returns no duty in the PQ fork, which has no sync committee.
func (p pqDutiesProvider) SyncDuties(
	ctx context.Context,
	epoch primitives.Epoch,
	validatorIndices []primitives.ValidatorIndex,
) ([]*structs.SyncCommitteeDuty, error) {
	if isPQEpoch(epoch) {
		return []*structs.SyncCommitteeDuty{}, nil
	}

	duties, err := p.inner.SyncDuties(ctx, epoch, validatorIndices)
	if err != nil {
		return nil, fmt.Errorf("sync duties: %w", err)
	}

	return duties, nil
}

// PTCDuties returns the PTC duties of the validators of indices `validatorIndices` at `epoch`, identified by
// client public key for the validators of the validator client.
func (p pqDutiesProvider) PTCDuties(
	ctx context.Context,
	epoch primitives.Epoch,
	validatorIndices []primitives.ValidatorIndex,
) (*structs.GetPTCDutiesResponse, error) {
	resp, err := p.inner.PTCDuties(ctx, epoch, validatorIndices)
	if err != nil {
		return nil, fmt.Errorf("PTC duties: %w", err)
	}

	if !isPQEpoch(epoch) {
		return resp, nil
	}

	for _, duty := range resp.Data {
		if duty.Pubkey, err = p.clientPubkey(duty.Pubkey); err != nil {
			return nil, fmt.Errorf("PTC duty client public key: %w", err)
		}
	}

	return resp, nil
}

// Committees returns the beacon committees of `epoch`. They identify the validators by index only.
func (p pqDutiesProvider) Committees(ctx context.Context, epoch primitives.Epoch) ([]*structs.Committee, error) {
	committees, err := p.inner.Committees(ctx, epoch)
	if err != nil {
		return nil, fmt.Errorf("committees: %w", err)
	}

	return committees, nil
}

// clientPubkey returns the hex encoded client public key of the validator whose hex encoded XMSS public key is
// `xmssPubkey`, if the validator client knows it, and `xmssPubkey` otherwise.
func (p pqDutiesProvider) clientPubkey(xmssPubkey string) (string, error) {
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
