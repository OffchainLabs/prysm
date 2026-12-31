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
	"github.com/OffchainLabs/prysm/v7/validator/keymanager"
	"github.com/OffchainLabs/prysm/v7/validator/pqkeys"
	"github.com/OffchainLabs/prysm/v7/validator/xmsssigner"
	"github.com/sirupsen/logrus"
	"github.com/tyler-smith/go-bip39"
)

var errPQNoBLS = errors.New("the PQ fork has no BLS keys")

type pqKeysConfig struct {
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

// newPQKeys returns the post-quantum keys of the validators of `cfg`, or nil when the PQ fork is not scheduled.
//
// With the PQ fork after genesis, it also returns nil when no post-quantum key is configured: the validators then sign
// with their BLS keys until the PQ fork, and get no duty after it. With the PQ fork at genesis, the validators have no
// BLS keys: post-quantum keys are required.
func newPQKeys(cfg pqKeysConfig) (*pqkeys.Registry, error) {
	config := params.BeaconConfig()

	if config.PQForkEpoch == config.FarFutureEpoch {
		return nil, nil
	}

	hasPQKeys := cfg.keysDir != "" || cfg.secretsDir != "" || cfg.mnemonicFile != "" || cfg.accounts != ""
	if !hasPQKeys && config.PQForkEpoch > 0 {
		return nil, nil
	}

	xmssLeaves, err := pqkeys.ParseRange(cfg.xmssLeaves)
	if err != nil {
		return nil, fmt.Errorf("--%s: %w", flags.XMSSLeavesFlag.Name, err)
	}
	vrfSlots, err := pqkeys.ParseRange(cfg.vrfSlots)
	if err != nil {
		return nil, fmt.Errorf("--%s: %w", flags.VRFSlotsFlag.Name, err)
	}

	keys := pqkeys.Config{ChainID: config.DepositChainID, XMSSLeaves: xmssLeaves, VRFSlots: vrfSlots, AllowPruned: cfg.allowPruned}
	if cfg.dataDir != "" {
		keys.CacheDir = filepath.Join(cfg.dataDir, pqkeys.CacheDirName)
	}
	if cfg.xmssCacheURL != "" {
		if keys.XMSSCache, err = pqkeys.NewPublishedCache(cfg.xmssCacheURL); err != nil {
			return nil, fmt.Errorf("--%s: %w", flags.XMSSCacheURLFlag.Name, err)
		}
	}

	if cfg.keysDir != "" || cfg.secretsDir != "" {
		if cfg.keysDir == "" || cfg.secretsDir == "" {
			return nil, fmt.Errorf("--%s and --%s must be set together", flags.XMSSKeysDirFlag.Name, flags.XMSSSecretsDirFlag.Name)
		}
		if cfg.mnemonicFile != "" || cfg.accounts != "" {
			return nil, fmt.Errorf("--%s cannot be used with --%s", flags.XMSSKeysDirFlag.Name, flags.PQMnemonicFileFlag.Name)
		}
		keys.KeysDir, keys.SecretsDir = cfg.keysDir, cfg.secretsDir
		return pqkeys.NewRegistry(keys), nil
	}

	if cfg.mnemonicFile == "" || cfg.accounts == "" {
		return nil, fmt.Errorf("the PQ fork requires --%s and --%s, or --%s and --%s", flags.PQMnemonicFileFlag.Name, flags.PQAccountsFlag.Name, flags.XMSSKeysDirFlag.Name, flags.XMSSSecretsDirFlag.Name)
	}

	content, err := os.ReadFile(cfg.mnemonicFile) // #nosec G304 -- Path from the operator.
	if err != nil {
		return nil, fmt.Errorf("read the mnemonic file: %w", err)
	}
	mnemonic := strings.TrimSpace(string(content))
	if !bip39.IsMnemonicValid(mnemonic) {
		return nil, fmt.Errorf("the mnemonic of --%s is not valid", flags.PQMnemonicFileFlag.Name)
	}

	if keys.Accounts, err = pqkeys.ParseRange(cfg.accounts); err != nil {
		return nil, fmt.Errorf("--%s: %w", flags.PQAccountsFlag.Name, err)
	}
	keys.Seed = bip39.NewSeed(mnemonic, "")

	return pqkeys.NewRegistry(keys), nil
}

// usesPQKeymanager reports whether the validators are named by the 48 byte form of their XMSS public keys, in place
// of their BLS public keys: from the PQ fork on, with post-quantum keys.
func (v *validator) usesPQKeymanager() bool {
	return v.pqKeys != nil && v.isPQForkActive()
}

// switchToPQKeymanager names the validators by the 48 byte form of their XMSS public keys from the PQ fork on: it
// replaces the BLS keymanager by the post-quantum one, then reloads the keys. The validators keep their indices: keys
// cleared by the doppelganger check under their BLS names stay cleared.
// It does nothing before the PQ fork, without post-quantum keys, or once the post-quantum keymanager is in use.
// It is not safe for concurrent use: it replaces v.accountChangedSub without a lock.
func (v *validator) switchToPQKeymanager(ctx context.Context, slot primitives.Slot) error {
	if v.pqKeys == nil || !isPQSlot(slot) {
		return nil
	}

	if _, ok := v.currentKeymanager().(pqKeymanager); ok {
		return nil
	}

	km := pqKeymanager{keys: v.pqKeys}
	keys, err := km.FetchValidatingPublicKeys(ctx)
	if err != nil {
		return fmt.Errorf("fetch the post-quantum keys: %w", err)
	}

	if v.accountChangedSub != nil {
		v.accountChangedSub.Unsubscribe()
	}

	v.setKeymanager(km)
	recheckKeys(ctx, v.db, km)
	v.accountChangedSub = km.SubscribeAccountChanges(v.accountsChangedChannel)

	v.renameKeysForDoppelGanger(keys)
	if _, err := v.HandleKeyReload(ctx, keys); err != nil {
		v.pqReloadPending = true
		return fmt.Errorf("reload the keys: %w", err)
	}

	log.WithFields(logrus.Fields{
		"count":       len(keys),
		"pqForkEpoch": params.BeaconConfig().PQForkEpoch,
	}).Info("Named the validators by their XMSS keys at the PQ fork")

	return nil
}

// The node cannot resolve XMSS names until its state crosses the fork, so a reload that failed at the switch is retried each slot.
func (v *validator) retryPQKeyReload(ctx context.Context) bool {
	if !v.pqReloadPending {
		return false
	}
	keys, err := v.currentKeymanager().FetchValidatingPublicKeys(ctx)
	if err != nil {
		log.WithError(err).Debug("Could not fetch the post-quantum keys")
		return false
	}
	if _, err := v.HandleKeyReload(ctx, keys); err != nil {
		log.WithError(err).Debug("Could not reload the keys under their XMSS names")
		return false
	}
	v.pqReloadPending = false
	log.WithField("count", len(keys)).Info("Named the validators by their XMSS keys at the PQ fork")
	return true
}

// logMissingPQKeys logs that the PQ fork is scheduled while no post-quantum key is configured: as a warning when
// `slot` is before the PQ fork, as an error after it.
func (v *validator) logMissingPQKeys(slot primitives.Slot) {
	config := params.BeaconConfig()
	if v.pqKeys != nil || config.PQForkEpoch == config.FarFutureEpoch {
		return
	}

	logger := log.WithFields(logrus.Fields{
		"pqForkEpoch": config.PQForkEpoch,
		"flags":       fmt.Sprintf("--%s and --%s, or --%s and --%s", flags.PQMnemonicFileFlag.Name, flags.PQAccountsFlag.Name, flags.XMSSKeysDirFlag.Name, flags.XMSSSecretsDirFlag.Name),
	})

	if isPQSlot(slot) {
		logger.Error("No post-quantum key is configured: the validators get no duty since the PQ fork")
		return
	}

	logger.Warning("No post-quantum key is configured: the validators will get no duty from the PQ fork on")
}

// pqKeymanager names the validators of the PQ fork by the 48 byte form of their XMSS public keys. It has no BLS key:
// the keymanager API cannot list, import or delete keys through it.
type pqKeymanager struct {
	keys *pqkeys.Registry
}

var _ keymanager.IKeymanager = pqKeymanager{}

func (k pqKeymanager) FetchValidatingPublicKeys(context.Context) ([][fieldparams.BLSPubkeyLength]byte, error) {
	return k.keys.Pubkeys(), nil
}

func (pqKeymanager) Sign(context.Context, *validatorpb.SignRequest) (bls.Signature, error) {
	return nil, errPQNoBLS
}

func (pqKeymanager) SubscribeAccountChanges(chan [][fieldparams.BLSPubkeyLength]byte) event.Subscription {
	return event.NewSubscription(func(quit <-chan struct{}) error {
		<-quit
		return nil
	})
}

func (pqKeymanager) ExtractKeystores(context.Context, []bls.PublicKey, string) ([]*keymanager.Keystore, error) {
	return nil, errPQNoBLS
}

func (pqKeymanager) ListKeymanagerAccounts(context.Context, keymanager.ListKeymanagerAccountConfig) error {
	return errPQNoBLS
}

func (pqKeymanager) DeleteKeystores(context.Context, [][]byte) ([]*keymanager.KeyStatus, error) {
	return nil, errPQNoBLS
}

// loadPQKeys does nothing when the PQ fork is not scheduled.
func (v *validator) loadPQKeys(ctx context.Context) error {
	if v.pqKeys == nil {
		return nil
	}

	if err := v.pqKeys.Load(ctx); err != nil {
		return fmt.Errorf("load the post-quantum keys: %w", err)
	}

	if err := v.syncPQSigner(ctx); err != nil {
		return fmt.Errorf("sync the XMSS signer: %w", err)
	}

	return nil
}

func (v *validator) syncPQSigner(ctx context.Context) error {
	v.pqSignerLock.Lock()
	defer v.pqSignerLock.Unlock()

	if v.pqSigner == nil {
		genesisValidatorsRoot, err := v.db.GenesisValidatorsRoot(ctx)
		if err != nil {
			return fmt.Errorf("genesis validators root: %w", err)
		}

		if len(genesisValidatorsRoot) != fieldparams.RootLength {
			return fmt.Errorf("genesis validators root %#x is not %d bytes long", genesisValidatorsRoot, fieldparams.RootLength)
		}

		store, err := signingprotection.NewStore(v.pqDataDir, [fieldparams.RootLength]byte(genesisValidatorsRoot))
		if err != nil {
			return fmt.Errorf("signing protection store: %w", err)
		}

		if v.pqSigner, err = xmsssigner.New(store, nil); err != nil {
			return fmt.Errorf("new signer: %w", err)
		}
	}

	known := make(map[[signingprotection.PubkeyLength]byte]bool)
	for _, pubkey := range v.pqSigner.PublicKeys() {
		known[pubkey] = true
	}

	var added []*pqkeys.Keys
	var missing [][signingprotection.PubkeyLength]byte
	store := v.pqSigner.Protection()
	for _, pubkey := range v.pqKeys.Pubkeys() {
		keys, ok := v.pqKeys.Keys(pubkey)
		if !ok {
			continue
		}

		xmssKey, ok := v.pqKeys.XMSSPubkey(pubkey)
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

	// Before the PQ fork, no key signed with XMSS, but at leaf 0: a missing record is created.
	// After it, a key that signed before and lost its record would sign again at used leaves.
	active := v.isPQForkActive()
	if len(missing) > 0 && active && !v.pqInitSigningProtection {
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
			logger.Info("Created empty signing protection records for validators without one, before the PQ fork")
		}
	}

	for _, keys := range added {
		if err := v.pqSigner.AddKey(keys.XMSS); err != nil {
			return fmt.Errorf("add the XMSS key of %s: %w", keys.Name, err)
		}
	}

	return nil
}

// isPQForkActive reports whether the PQ fork is active, from the genesis time of the chain.
func (v *validator) isPQForkActive() bool {
	return isPQSlot(slots.CurrentSlot(v.GenesisTime()))
}

// isPQSlot reports whether `slot` is in the PQ fork.
func isPQSlot(slot primitives.Slot) bool {
	return slots.ToEpoch(slot) >= params.BeaconConfig().PQForkEpoch
}

// pqClient returns false when the PQ fork is not scheduled.
func (v *validator) pqClient() (iface.PQValidatorClient, bool) {
	if v.pqKeys == nil {
		return nil, false
	}

	client, ok := v.validatorClient.(iface.PQValidatorClient)
	return client, ok
}
