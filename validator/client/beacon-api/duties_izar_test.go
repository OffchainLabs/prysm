package beacon_api

import (
	"context"
	"errors"
	"testing"

	"github.com/OffchainLabs/prysm/v7/api/server/structs"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/ethereum/go-ethereum/common/hexutil"
)

// testDutiesProvider is a duties provider returning fixed duties, or failing with `err`.
type testDutiesProvider struct {
	attester *structs.GetAttesterDutiesResponse
	proposer *structs.GetProposerDutiesResponse
	ptc      *structs.GetPTCDutiesResponse
	sync     []*structs.SyncCommitteeDuty
	err      error
}

func (p testDutiesProvider) AttesterDuties(context.Context, primitives.Epoch, []primitives.ValidatorIndex) (*structs.GetAttesterDutiesResponse, error) {
	return p.attester, p.err
}

func (p testDutiesProvider) ProposerDuties(context.Context, primitives.Epoch) (*structs.GetProposerDutiesResponse, error) {
	return p.proposer, p.err
}

func (p testDutiesProvider) SyncDuties(context.Context, primitives.Epoch, []primitives.ValidatorIndex) ([]*structs.SyncCommitteeDuty, error) {
	return p.sync, p.err
}

func (p testDutiesProvider) PTCDuties(context.Context, primitives.Epoch, []primitives.ValidatorIndex) (*structs.GetPTCDutiesResponse, error) {
	return p.ptc, p.err
}

func (p testDutiesProvider) Committees(context.Context, primitives.Epoch) ([]*structs.Committee, error) {
	return []*structs.Committee{{Index: "1"}}, p.err
}

func TestIzarDutiesProvider(t *testing.T) {
	setIzarForkEpoch(t, 0)
	registry, blsKey := testIzarRegistry(t)
	xmssKey, ok := registry.XMSSPubkey(blsKey)
	require.Equal(t, true, ok)

	blsHex, xmssHex := hexutil.Encode(blsKey[:]), hexutil.Encode(xmssKey[:])
	otherHex := hexutil.Encode(make([]byte, fieldparams.XMSSPubkeyLength))

	newProvider := func(inner testDutiesProvider) izarDutiesProvider {
		return izarDutiesProvider{inner: inner, keys: registry}
	}

	t.Run("attester duties", func(t *testing.T) {
		provider := newProvider(testDutiesProvider{attester: &structs.GetAttesterDutiesResponse{Data: []*structs.AttesterDuty{
			{Pubkey: xmssHex, ValidatorIndex: "3", Slot: "10"},
			{Pubkey: otherHex, ValidatorIndex: "4", Slot: "10"},
		}}})

		resp, err := provider.AttesterDuties(t.Context(), 1, []primitives.ValidatorIndex{3, 4})
		require.NoError(t, err)

		// The XMSS public key of a validator of the validator client becomes its client public key.
		require.Equal(t, blsHex, resp.Data[0].Pubkey)
		require.Equal(t, otherHex, resp.Data[1].Pubkey)
	})

	t.Run("proposer duties", func(t *testing.T) {
		provider := newProvider(testDutiesProvider{proposer: &structs.GetProposerDutiesResponse{Data: []*structs.ProposerDuty{
			{Pubkey: xmssHex, ValidatorIndex: "3", Slot: "10"},
		}}})

		resp, err := provider.ProposerDuties(t.Context(), 1)
		require.NoError(t, err)
		require.Equal(t, blsHex, resp.Data[0].Pubkey)
	})

	t.Run("PTC duties", func(t *testing.T) {
		provider := newProvider(testDutiesProvider{ptc: &structs.GetPTCDutiesResponse{Data: []*structs.PTCDuty{
			{Pubkey: xmssHex, ValidatorIndex: "3", Slot: "10"},
		}}})

		resp, err := provider.PTCDuties(t.Context(), 1, []primitives.ValidatorIndex{3})
		require.NoError(t, err)
		require.Equal(t, blsHex, resp.Data[0].Pubkey)
	})

	t.Run("no sync committee", func(t *testing.T) {
		provider := newProvider(testDutiesProvider{sync: []*structs.SyncCommitteeDuty{{ValidatorIndex: "3"}}})

		duties, err := provider.SyncDuties(t.Context(), 1, []primitives.ValidatorIndex{3})
		require.NoError(t, err)
		require.Equal(t, 0, len(duties))
	})

	t.Run("committees", func(t *testing.T) {
		committees, err := newProvider(testDutiesProvider{}).Committees(t.Context(), 1)
		require.NoError(t, err)
		require.Equal(t, 1, len(committees))
	})

	t.Run("invalid XMSS public key", func(t *testing.T) {
		provider := newProvider(testDutiesProvider{proposer: &structs.GetProposerDutiesResponse{Data: []*structs.ProposerDuty{
			{Pubkey: blsHex, ValidatorIndex: "3", Slot: "10"},
		}}})

		_, err := provider.ProposerDuties(t.Context(), 1)
		require.ErrorContains(t, "decode XMSS public key", err)
	})

	t.Run("inner error", func(t *testing.T) {
		_, err := newProvider(testDutiesProvider{err: errors.New("boom")}).AttesterDuties(t.Context(), 1, nil)
		require.ErrorContains(t, "boom", err)
	})
}

func TestIzarDutiesProvider_BeforeTheFork(t *testing.T) {
	setIzarForkEpoch(t, 2)
	registry, blsKey := testIzarRegistry(t)
	blsHex := hexutil.Encode(blsKey[:])

	// Before the Izar fork, the beacon node identifies the validators by BLS public key: the duties are kept as they are.
	inner := testDutiesProvider{
		attester: &structs.GetAttesterDutiesResponse{Data: []*structs.AttesterDuty{{Pubkey: blsHex, ValidatorIndex: "3", Slot: "40"}}},
		proposer: &structs.GetProposerDutiesResponse{Data: []*structs.ProposerDuty{{Pubkey: blsHex, ValidatorIndex: "3", Slot: "40"}}},
		ptc:      &structs.GetPTCDutiesResponse{Data: []*structs.PTCDuty{{Pubkey: blsHex, ValidatorIndex: "3", Slot: "40"}}},
		sync:     []*structs.SyncCommitteeDuty{{Pubkey: blsHex, ValidatorIndex: "3"}},
	}
	provider := izarDutiesProvider{inner: inner, keys: registry}

	t.Run("attester duties", func(t *testing.T) {
		resp, err := provider.AttesterDuties(t.Context(), 1, []primitives.ValidatorIndex{3})
		require.NoError(t, err)
		require.Equal(t, blsHex, resp.Data[0].Pubkey)
	})

	t.Run("proposer duties", func(t *testing.T) {
		resp, err := provider.ProposerDuties(t.Context(), 1)
		require.NoError(t, err)
		require.Equal(t, blsHex, resp.Data[0].Pubkey)
	})

	t.Run("PTC duties", func(t *testing.T) {
		resp, err := provider.PTCDuties(t.Context(), 1, []primitives.ValidatorIndex{3})
		require.NoError(t, err)
		require.Equal(t, blsHex, resp.Data[0].Pubkey)
	})

	t.Run("sync committee", func(t *testing.T) {
		duties, err := provider.SyncDuties(t.Context(), 1, []primitives.ValidatorIndex{3})
		require.NoError(t, err)
		require.Equal(t, 1, len(duties))
		require.Equal(t, blsHex, duties[0].Pubkey)
	})

	t.Run("sync committee at the fork", func(t *testing.T) {
		duties, err := provider.SyncDuties(t.Context(), 2, []primitives.ValidatorIndex{3})
		require.NoError(t, err)
		require.Equal(t, 0, len(duties))
	})
}
