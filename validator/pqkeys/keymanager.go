package pqkeys

import (
	"context"
	"errors"
	"fmt"

	"github.com/OffchainLabs/prysm/v7/async/event"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/crypto/bls"
	validatorpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1/validator-client"
	"github.com/OffchainLabs/prysm/v7/validator/keymanager"
)

var errNoBLSKeys = errors.New("the XMSS keymanager holds no BLS key") // Returned by the BLS operations: XMSS validators have no BLS key.

// Keymanager is the keymanager of the XMSS validators loaded from their keystores. It gives the validator client the
// public keys of its validators, 16 zero bytes then the XMSS public key, and the accounts to load in the registry.
// It cannot sign with BLS: the registry holds the keys the validators sign with.
type Keymanager struct {
	accounts []Account
	feed     event.Feed // Never sends: the accounts do not change while the validator client runs.
}

var _ keymanager.IKeymanager = (*Keymanager)(nil)

// NewKeymanager returns the keymanager of `accounts`.
func NewKeymanager(accounts []Account) *Keymanager {
	return &Keymanager{accounts: accounts}
}

// Accounts returns the accounts of the keymanager.
func (km *Keymanager) Accounts() []Account {
	return km.accounts
}

// FetchValidatingPublicKeys returns the public keys of the validators: 16 zero bytes, then the XMSS public key.
func (km *Keymanager) FetchValidatingPublicKeys(context.Context) ([][fieldparams.BLSPubkeyLength]byte, error) {
	pubkeys := make([][fieldparams.BLSPubkeyLength]byte, 0, len(km.accounts))
	for _, account := range km.accounts {
		pubkeys = append(pubkeys, account.ValidatorPubkey())
	}

	return pubkeys, nil
}

// Sign refuses to sign: XMSS validators have no BLS key.
func (*Keymanager) Sign(context.Context, *validatorpb.SignRequest) (bls.Signature, error) {
	return nil, errNoBLSKeys
}

// SubscribeAccountChanges subscribes `pubKeysChan` to the changes of the accounts. There are none.
func (km *Keymanager) SubscribeAccountChanges(pubKeysChan chan [][fieldparams.BLSPubkeyLength]byte) event.Subscription {
	return km.feed.Subscribe(pubKeysChan)
}

// ExtractKeystores refuses to extract keystores: XMSS validators have no BLS keystore.
func (*Keymanager) ExtractKeystores(context.Context, []bls.PublicKey, string) ([]*keymanager.Keystore, error) {
	return nil, errNoBLSKeys
}

// ListKeymanagerAccounts prints the public keys of the validators.
func (km *Keymanager) ListKeymanagerAccounts(context.Context, keymanager.ListKeymanagerAccountConfig) error {
	fmt.Printf("(keymanager kind) xmss\n")
	fmt.Printf("Showing %d XMSS validator accounts\n", len(km.accounts))
	for _, account := range km.accounts {
		fmt.Printf("%#x\n", account.Pubkey)
	}

	return nil
}

// DeleteKeystores refuses to delete keystores: remove the keystore from the keys directory instead.
func (*Keymanager) DeleteKeystores(context.Context, [][]byte) ([]*keymanager.KeyStatus, error) {
	return nil, errors.New("the XMSS keymanager cannot delete keystores: remove them from the keys directory")
}
