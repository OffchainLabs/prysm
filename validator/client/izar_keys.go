package client

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/OffchainLabs/prysm/v7/async/event"
	"github.com/OffchainLabs/prysm/v7/cmd/validator/flags"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/crypto/bls"
	validatorpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1/validator-client"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"github.com/OffchainLabs/prysm/v7/validator/client/iface"
	"github.com/OffchainLabs/prysm/v7/validator/db/signingprotection"
	"github.com/OffchainLabs/prysm/v7/validator/izarkeys"
	"github.com/OffchainLabs/prysm/v7/validator/keymanager"
	"github.com/OffchainLabs/prysm/v7/validator/xmsssigner"
	"github.com/sirupsen/logrus"
	"github.com/tyler-smith/go-bip39"
)

var errIzarNoBLS = errors.New("the Izar fork has no BLS keys")

type izarKeysConfig struct {
	mnemonicFile string
	accounts     string
	keysDir      string
	secretsDir   string

	initSigningProtection bool
	allowPruned           bool
	dataDir               string
	xmssLeaves            string
	xmssCacheURL          string
	vrfSlots              string
}

func newIzarKeys(cfg izarKeysConfig) (*izarkeys.Registry, error) {
	config := params.BeaconConfig()

	if config.IzarForkEpoch == config.FarFutureEpoch {
		return nil, nil
	}

	hasIzarKeys := cfg.keysDir != "" || cfg.secretsDir != "" || cfg.mnemonicFile != "" || cfg.accounts != ""
	if !hasIzarKeys && config.IzarForkEpoch > 0 {
		return nil, nil
	}

	xmssLeaves, err := izarkeys.ParseRange(cfg.xmssLeaves)
	if err != nil {
		return nil, fmt.Errorf("--%s: %w", flags.XMSSLeavesFlag.Name, err)
	}
	vrfSlots, err := izarkeys.ParseRange(cfg.vrfSlots)
	if err != nil {
		return nil, fmt.Errorf("--%s: %w", flags.VRFSlotsFlag.Name, err)
	}

	keys := izarkeys.Config{ChainID: config.DepositChainID, XMSSLeaves: xmssLeaves, VRFSlots: vrfSlots, AllowPruned: cfg.allowPruned}
	if cfg.dataDir != "" {
		keys.CacheDir = filepath.Join(cfg.dataDir, izarkeys.CacheDirName)
	}
	if cfg.xmssCacheURL != "" {
		if keys.XMSSCache, err = izarkeys.NewPublishedCache(cfg.xmssCacheURL); err != nil {
			return nil, fmt.Errorf("--%s: %w", flags.XMSSCacheURLFlag.Name, err)
		}
	}

	if cfg.keysDir != "" || cfg.secretsDir != "" {
		if cfg.keysDir == "" || cfg.secretsDir == "" {
			return nil, fmt.Errorf("--%s and --%s must be set together", flags.XMSSKeysDirFlag.Name, flags.XMSSSecretsDirFlag.Name)
		}
		if cfg.mnemonicFile != "" || cfg.accounts != "" {
			return nil, fmt.Errorf("--%s cannot be used with --%s", flags.XMSSKeysDirFlag.Name, flags.XMSSMnemonicFileFlag.Name)
		}
		keys.KeysDir, keys.SecretsDir = cfg.keysDir, cfg.secretsDir
		return izarkeys.NewRegistry(keys), nil
	}

	if cfg.mnemonicFile == "" || cfg.accounts == "" {
		return nil, fmt.Errorf("the Izar fork requires --%s and --%s, or --%s and --%s", flags.XMSSMnemonicFileFlag.Name, flags.XMSSAccountsFlag.Name, flags.XMSSKeysDirFlag.Name, flags.XMSSSecretsDirFlag.Name)
	}

	content, err := os.ReadFile(cfg.mnemonicFile) // #nosec G304 -- Path from the operator.
	if err != nil {
		return nil, fmt.Errorf("read the mnemonic file: %w", err)
	}
	mnemonic := strings.TrimSpace(string(content))
	if !bip39.IsMnemonicValid(mnemonic) {
		return nil, fmt.Errorf("the mnemonic of --%s is not valid", flags.XMSSMnemonicFileFlag.Name)
	}

	if keys.Accounts, err = izarkeys.ParseRange(cfg.accounts); err != nil {
		return nil, fmt.Errorf("--%s: %w", flags.XMSSAccountsFlag.Name, err)
	}
	keys.Seed = bip39.NewSeed(mnemonic, "")

	return izarkeys.NewRegistry(keys), nil
}

func (v *validator) usesIzarKeymanager() bool {
	return v.izarKeys != nil && v.isIzarForkActive()
}

// Not safe for concurrent use, it replaces v.accountChangedSub without a lock.
func (v *validator) switchToIzarKeymanager(ctx context.Context, slot primitives.Slot) error {
	if v.izarKeys == nil || !isIzarSlot(slot) {
		return nil
	}

	if _, ok := v.currentKeymanager().(izarKeymanager); ok {
		return nil
	}

	km := izarKeymanager{keys: v.izarKeys}
	keys, err := km.FetchValidatingPublicKeys(ctx)
	if err != nil {
		return fmt.Errorf("fetch the XMSS keys: %w", err)
	}

	if v.accountChangedSub != nil {
		v.accountChangedSub.Unsubscribe()
	}

	v.setKeymanager(km)
	recheckKeys(ctx, v.db, km)
	v.accountChangedSub = km.SubscribeAccountChanges(v.accountsChangedChannel)

	v.renameKeysForDoppelGanger(keys)
	if _, err := v.HandleKeyReload(ctx, keys); err != nil {
		v.izarReloadPending = true
		return fmt.Errorf("reload the keys: %w", err)
	}

	log.WithFields(logrus.Fields{
		"count":         len(keys),
		"izarForkEpoch": params.BeaconConfig().IzarForkEpoch,
	}).Info("Named the validators by their XMSS keys at the Izar fork")

	return nil
}

// The node cannot resolve XMSS names until its state crosses the fork, so a reload that failed at the switch is retried each slot.
func (v *validator) retryIzarKeyReload(ctx context.Context) bool {
	if !v.izarReloadPending {
		return false
	}
	keys, err := v.currentKeymanager().FetchValidatingPublicKeys(ctx)
	if err != nil {
		log.WithError(err).Debug("Could not fetch the XMSS keys")
		return false
	}
	if _, err := v.HandleKeyReload(ctx, keys); err != nil {
		log.WithError(err).Debug("Could not reload the keys under their XMSS names")
		return false
	}
	v.izarReloadPending = false
	log.WithField("count", len(keys)).Info("Named the validators by their XMSS keys at the Izar fork")
	return true
}

func (v *validator) logMissingIzarKeys(slot primitives.Slot) {
	config := params.BeaconConfig()
	if v.izarKeys != nil || config.IzarForkEpoch == config.FarFutureEpoch {
		return
	}

	logger := log.WithFields(logrus.Fields{
		"izarForkEpoch": config.IzarForkEpoch,
		"flags":         fmt.Sprintf("--%s and --%s, or --%s and --%s", flags.XMSSMnemonicFileFlag.Name, flags.XMSSAccountsFlag.Name, flags.XMSSKeysDirFlag.Name, flags.XMSSSecretsDirFlag.Name),
	})

	if isIzarSlot(slot) {
		logger.Error("No XMSS key is configured: the validators get no duty since the Izar fork")
		return
	}

	logger.Warning("No XMSS key is configured: the validators will get no duty from the Izar fork on")
}

// Holds no BLS key, so the keymanager API cannot list, import or delete keys through it.
type izarKeymanager struct {
	keys *izarkeys.Registry
}

var _ keymanager.IKeymanager = izarKeymanager{}

func (k izarKeymanager) FetchValidatingPublicKeys(context.Context) ([][fieldparams.BLSPubkeyLength]byte, error) {
	return k.keys.Pubkeys(), nil
}

func (izarKeymanager) Sign(context.Context, *validatorpb.SignRequest) (bls.Signature, error) {
	return nil, errIzarNoBLS
}

func (izarKeymanager) SubscribeAccountChanges(chan [][fieldparams.BLSPubkeyLength]byte) event.Subscription {
	return event.NewSubscription(func(quit <-chan struct{}) error {
		<-quit
		return nil
	})
}

func (izarKeymanager) ExtractKeystores(context.Context, []bls.PublicKey, string) ([]*keymanager.Keystore, error) {
	return nil, errIzarNoBLS
}

func (izarKeymanager) ListKeymanagerAccounts(context.Context, keymanager.ListKeymanagerAccountConfig) error {
	return errIzarNoBLS
}

func (izarKeymanager) DeleteKeystores(context.Context, [][]byte) ([]*keymanager.KeyStatus, error) {
	return nil, errIzarNoBLS
}

func (v *validator) loadIzarKeys(ctx context.Context) error {
	if v.izarKeys == nil {
		return nil
	}

	if err := v.izarKeys.Load(ctx); err != nil {
		return fmt.Errorf("load the XMSS keys: %w", err)
	}

	if err := v.syncIzarSigner(ctx); err != nil {
		return fmt.Errorf("sync the XMSS signer: %w", err)
	}

	return nil
}

func (v *validator) syncIzarSigner(ctx context.Context) error {
	v.izarSignerLock.Lock()
	defer v.izarSignerLock.Unlock()

	if v.izarSigner == nil {
		genesisValidatorsRoot, err := v.db.GenesisValidatorsRoot(ctx)
		if err != nil {
			return fmt.Errorf("genesis validators root: %w", err)
		}

		if len(genesisValidatorsRoot) != fieldparams.RootLength {
			return fmt.Errorf("genesis validators root %#x is not %d bytes long", genesisValidatorsRoot, fieldparams.RootLength)
		}

		store, err := signingprotection.NewStore(v.izarDataDir, [fieldparams.RootLength]byte(genesisValidatorsRoot))
		if err != nil {
			return fmt.Errorf("signing protection store: %w", err)
		}

		if v.izarSigner, err = xmsssigner.New(store, nil); err != nil {
			return fmt.Errorf("new signer: %w", err)
		}
	}

	known := make(map[[signingprotection.PubkeyLength]byte]bool)
	for _, pubkey := range v.izarSigner.PublicKeys() {
		known[pubkey] = true
	}

	var added []*izarkeys.Keys
	var missing [][signingprotection.PubkeyLength]byte
	store := v.izarSigner.Protection()
	for _, pubkey := range v.izarKeys.Pubkeys() {
		keys, ok := v.izarKeys.Keys(pubkey)
		if !ok {
			continue
		}

		xmssKey, ok := v.izarKeys.XMSSPubkey(pubkey)
		if !ok || known[xmssKey] {
			continue
		}

		exists, err := store.HasRecord(xmssKey)
		if err != nil {
			return fmt.Errorf("signing protection record of %#x: %w", xmssKey, err)
		}
		if !exists {
			missing = append(missing, xmssKey)
		}
		added = append(added, keys)
	}

	// Before the fork no key signed with XMSS except at leaf 0, after it a key that lost its record would reuse leaves.
	active := v.isIzarForkActive()
	if len(missing) > 0 && active && !v.izarInitSigningProtection {
		return fmt.Errorf(
			"%d validators have no signing protection record in %s, the first is %#x: restore the records, or set --%s for keys that never signed",
			len(missing), store.DirPath(), missing[0], flags.InitSigningProtectionFlag.Name,
		)
	}
	for _, xmssKey := range missing {
		if err := store.Initialize(xmssKey); err != nil {
			return fmt.Errorf("initialize the signing protection record of %#x: %w", xmssKey, err)
		}
	}
	if len(missing) > 0 {
		logger := log.WithFields(logrus.Fields{"count": len(missing), "path": store.DirPath()})
		if active {
			logger.Warning("Created empty signing protection records for validators without one")
		} else {
			logger.Info("Created empty signing protection records for validators without one, before the Izar fork")
		}
	}

	for _, keys := range added {
		if err := v.izarSigner.AddKey(keys.XMSS); err != nil {
			return fmt.Errorf("add the XMSS key of %s: %w", keys.Name, err)
		}
	}

	return nil
}

func (v *validator) isIzarForkActive() bool {
	return isIzarSlot(slots.CurrentSlot(v.GenesisTime()))
}

func isIzarSlot(slot primitives.Slot) bool {
	return slots.ToEpoch(slot) >= params.BeaconConfig().IzarForkEpoch
}

func (v *validator) izarClient() (iface.IzarValidatorClient, bool) {
	if v.izarKeys == nil {
		return nil, false
	}

	client, ok := v.validatorClient.(iface.IzarValidatorClient)
	return client, ok
}
