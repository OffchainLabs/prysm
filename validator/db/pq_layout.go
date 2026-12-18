package db

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/OffchainLabs/prysm/v7/io/file"
	"github.com/OffchainLabs/prysm/v7/validator/db/filesystem"
	"github.com/OffchainLabs/prysm/v7/validator/db/iface"
	"github.com/OffchainLabs/prysm/v7/validator/db/kv"
	"github.com/OffchainLabs/prysm/v7/validator/db/signingprotection"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/sirupsen/logrus"
)

// PrePQSuffix is appended to the name of a legacy database once its configuration is moved into the configuration store of the PQ fork.
const PrePQSuffix = ".pre-pq"

// OpenPQConfigurationStore returns the configuration store of the PQ fork in `dataDir`,
// after moving into it the configuration of the legacy database, if any.
//
// The legacy database is the complete one (`<kvDataDir>/validator.db`) or the minimal one (`<dataDir>/validator-client-data`).
// Only its configuration is moved. Its BLS slashing protection is not converted: nothing is signed with BLS after the PQ fork.
//
// The move has two steps, and is resumed by the next call if it is interrupted:
//  1. The whole configuration is written to `<dataDir>/configuration.yaml` in one atomic write. Once this file exists, the move is done.
//  2. The legacy database is renamed with PrePQSuffix: no validator client opens it again.
//
// XMSS signing protection records of the minimal database directory, where earlier versions kept them, are first moved
// to their own directory. Renaming the minimal database would otherwise take them away.
func OpenPQConfigurationStore(ctx context.Context, dataDir, kvDataDir string) (*filesystem.ConfigurationStore, error) {
	if err := relocateSigningProtection(dataDir); err != nil {
		return nil, fmt.Errorf("relocate the signing protection: %w", err)
	}

	store := filesystem.NewConfigurationStore(dataDir)

	completePath := filepath.Join(kvDataDir, kv.ProtectionDbFileName)
	minimalPath := filepath.Join(dataDir, filesystem.DatabaseDirName)

	completeExists, err := file.Exists(completePath, file.Regular)
	if err != nil {
		return nil, fmt.Errorf("check if %s exists: %w", completePath, err)
	}

	minimalExists, err := file.Exists(minimalPath, file.Directory)
	if err != nil {
		return nil, fmt.Errorf("check if %s exists: %w", minimalPath, err)
	}

	moved, err := store.HasConfiguration()
	if err != nil {
		return nil, fmt.Errorf("has configuration: %w", err)
	}

	if !moved {
		var legacy iface.ValidatorDB

		switch {
		case completeExists && minimalExists:
			return nil, fmt.Errorf("both a complete (%s) and a minimal (%s) database exist: remove one of them", completePath, minimalPath)
		case completeExists:
			if legacy, err = kv.NewKVStore(ctx, kvDataDir, nil); err != nil {
				return nil, fmt.Errorf("open the complete database %s: %w", completePath, err)
			}
		case minimalExists:
			if legacy, err = filesystem.NewStore(dataDir, nil); err != nil {
				return nil, fmt.Errorf("open the minimal database %s: %w", minimalPath, err)
			}
		default:
			return store, nil
		}

		if err := moveConfiguration(ctx, legacy, store); err != nil {
			return nil, fmt.Errorf("move the configuration: %w", err)
		}
	}

	if completeExists {
		if err := retireLegacyDatabase(completePath); err != nil {
			return nil, fmt.Errorf("retire the complete database: %w", err)
		}
	}

	if minimalExists {
		if err := retireLegacyDatabase(minimalPath); err != nil {
			return nil, fmt.Errorf("retire the minimal database: %w", err)
		}
	}

	return store, nil
}

// moveConfiguration writes the configuration of `legacy` as the configuration of `store`, and closes `legacy`.
func moveConfiguration(ctx context.Context, legacy iface.ValidatorDB, store *filesystem.ConfigurationStore) (err error) {
	defer func() {
		if closeErr := legacy.Close(); closeErr != nil && err == nil {
			err = fmt.Errorf("close the legacy database: %w", closeErr)
		}
	}()

	configuration, err := legacyConfiguration(ctx, legacy)
	if err != nil {
		return fmt.Errorf("legacy configuration: %w", err)
	}

	if err := store.InitializeConfiguration(configuration); err != nil {
		return fmt.Errorf("initialize configuration: %w", err)
	}

	log.WithField("path", store.ConfigurationFilePath()).Info("Moved the configuration of the legacy validator database")
	return nil
}

// legacyConfiguration returns the genesis validators root, graffiti and proposer settings of `legacy`.
func legacyConfiguration(ctx context.Context, legacy iface.ValidatorDB) (*filesystem.Configuration, error) {
	configuration := &filesystem.Configuration{}

	genesisValidatorsRoot, err := legacy.GenesisValidatorsRoot(ctx)
	if err != nil {
		return nil, fmt.Errorf("genesis validators root: %w", err)
	}

	if len(genesisValidatorsRoot) > 0 {
		encoded := hexutil.Encode(genesisValidatorsRoot)
		configuration.GenesisValidatorsRoot = &encoded
	}

	// An ordered index only means something for the graffiti file it was counted on.
	graffitiFileHash, exists, err := legacy.GraffitiFileHash()
	if err != nil {
		return nil, fmt.Errorf("graffiti file hash: %w", err)
	}

	if exists {
		orderedIndex, err := legacy.GraffitiOrderedIndex(ctx, graffitiFileHash)
		if err != nil {
			return nil, fmt.Errorf("graffiti ordered index: %w", err)
		}

		encoded := hexutil.Encode(graffitiFileHash[:])
		configuration.Graffiti = &filesystem.Graffiti{OrderedIndex: orderedIndex, FileHash: &encoded}
	}

	proposerSettings, err := legacy.ProposerSettings(ctx)
	switch {
	case err == nil:
		if proposerSettings.ShouldBeSaved() {
			configuration.ProposerSettings = proposerSettings.ToConsensus()
		}
	case errors.Is(err, kv.ErrNoProposerSettingsFound), errors.Is(err, filesystem.ErrNoProposerSettingsFound):
	default:
		return nil, fmt.Errorf("proposer settings: %w", err)
	}

	return configuration, nil
}

// relocateSigningProtection moves the XMSS signing protection directory from `<dataDir>/validator-client-data`,
// where earlier versions kept it, to `<dataDir>`.
func relocateSigningProtection(dataDir string) error {
	legacyPath := filepath.Join(dataDir, filesystem.DatabaseDirName, signingprotection.DirName)
	path := filepath.Join(dataDir, signingprotection.DirName)

	legacyExists, err := file.Exists(legacyPath, file.Directory)
	if err != nil {
		return fmt.Errorf("check if %s exists: %w", legacyPath, err)
	}

	if !legacyExists {
		return nil
	}

	_, err = os.Lstat(path)
	if err == nil {
		return fmt.Errorf("both %s and %s exist: keep the one with the latest records, remove the other", legacyPath, path)
	}
	if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("stat %s: %w", path, err)
	}

	if err := os.Rename(legacyPath, path); err != nil {
		return fmt.Errorf("rename %s to %s: %w", legacyPath, path, err)
	}

	if err := file.SyncDir(dataDir); err != nil {
		return fmt.Errorf("sync directory: %w", err)
	}

	log.WithFields(logrus.Fields{"from": legacyPath, "to": path}).Info("Moved the signing protection to its own directory")
	return nil
}

// retireLegacyDatabase renames the legacy database at `path` with PrePQSuffix.
func retireLegacyDatabase(path string) error {
	target := path + PrePQSuffix

	_, err := os.Lstat(target)
	if err == nil {
		return fmt.Errorf("both %s and %s exist: remove one of them", path, target)
	}
	if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("stat %s: %w", target, err)
	}

	if err := os.Rename(path, target); err != nil {
		return fmt.Errorf("rename %s to %s: %w", path, target, err)
	}

	if err := file.SyncDir(filepath.Dir(path)); err != nil {
		return fmt.Errorf("sync directory: %w", err)
	}

	log.WithFields(logrus.Fields{"from": path, "to": target}).Info("Renamed the legacy validator database: it is not used after the PQ fork")
	return nil
}
