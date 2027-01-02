package filesystem

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"sync"
	"time"

	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/io/file"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/validator/db/common"
	"github.com/OffchainLabs/prysm/v7/validator/db/iface"
	"github.com/prometheus/client_golang/prometheus"
	"gopkg.in/yaml.v3"
)

// ErrNoBLSSlashingProtection is returned by the BLS slashing protection methods that would record a signature,
// or let one be made, in a ConfigurationStore.
var ErrNoBLSSlashingProtection = errors.New("no BLS slashing protection after the Izar fork")

type (
	// ConfigurationStore is the validator client database from the Izar fork on: a configuration file directly in the data directory.
	// It has no BLS slashing protection: nothing is signed with BLS after the Izar fork, and the XMSS signing protection is a
	// store of its own (validator/db/signingprotection). Its BLS slashing protection methods that only read report that
	// nothing was signed, and those that would record a signature, or let one be made, return ErrNoBLSSlashingProtection.
	ConfigurationStore struct {
		*Store
	}
)

// Ensure the configuration store implements the interface.
var _ = iface.ValidatorDB(&ConfigurationStore{})

// NewConfigurationStore returns the configuration store of `dataDir`. The configuration file is created on first write.
func NewConfigurationStore(dataDir string) *ConfigurationStore {
	return &ConfigurationStore{
		Store: &Store{
			databaseParentPath: dataDir,
			databasePath:       dataDir,
			pkToSlashingMu:     make(map[[fieldparams.BLSPubkeyLength]byte]*sync.RWMutex),
		},
	}
}

// ConfigurationFilePath returns the path of the configuration file.
func (s *ConfigurationStore) ConfigurationFilePath() string {
	return s.configurationFilePath()
}

// HasConfiguration returns true if the configuration file exists.
func (s *ConfigurationStore) HasConfiguration() (bool, error) {
	exists, err := file.Exists(s.configurationFilePath(), file.Regular)
	if err != nil {
		return false, fmt.Errorf("check if %s exists: %w", s.configurationFilePath(), err)
	}

	return exists, nil
}

// InitializeConfiguration durably writes `configuration` as the whole configuration file, in one step:
// a crash leaves either no configuration file or the complete one.
func (s *ConfigurationStore) InitializeConfiguration(configuration *Configuration) error {
	if configuration == nil {
		return errors.New("nil configuration")
	}

	data, err := yaml.Marshal(configuration)
	if err != nil {
		return fmt.Errorf("marshal configuration: %w", err)
	}

	if err := file.MkdirAll(s.databasePath); err != nil {
		return fmt.Errorf("create directory %s: %w", s.databasePath, err)
	}

	s.configurationMu.Lock()
	defer s.configurationMu.Unlock()

	if err := file.WriteFileAtomic(s.configurationFilePath(), data); err != nil {
		return fmt.Errorf("write configuration: %w", err)
	}

	return nil
}

// ClearDB removes the configuration file, and nothing else of the data directory.
func (s *ConfigurationStore) ClearDB() error {
	configurationFilePath := s.configurationFilePath()

	if err := os.Remove(configurationFilePath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove %s: %w", configurationFilePath, err)
	}

	return nil
}

// Backup copies the configuration file into a new backup directory of `outputDir`.
func (s *ConfigurationStore) Backup(_ context.Context, outputDir string, permissionOverride bool) error {
	rawBackupsDir := path.Join(outputDir, backupsDirectoryName)
	backupsDir, err := file.ExpandPath(rawBackupsDir)
	if err != nil {
		return fmt.Errorf("expand path %s: %w", rawBackupsDir, err)
	}

	if err := file.HandleBackupDir(backupsDir, permissionOverride); err != nil {
		return fmt.Errorf("handle backup directory %s: %w", backupsDir, err)
	}

	backupPath := path.Join(backupsDir, fmt.Sprintf("prysm_validatordb_%d.backup", time.Now().Unix()))
	log.WithField("backup", backupPath).Info("Writing backup database")

	if err := file.MkdirAll(backupPath); err != nil {
		return fmt.Errorf("create directory %s: %w", backupPath, err)
	}

	exists, err := s.HasConfiguration()
	if err != nil {
		return fmt.Errorf("has configuration: %w", err)
	}

	if !exists {
		return nil
	}

	if err := file.CopyFile(s.configurationFilePath(), path.Join(backupPath, configurationFileName)); err != nil {
		return fmt.Errorf("copy configuration file: %w", err)
	}

	return nil
}

// UpdatePublicKeysBuckets does nothing: there is no BLS slashing protection file to create.
func (*ConfigurationStore) UpdatePublicKeysBuckets(_ [][fieldparams.BLSPubkeyLength]byte) error {
	return nil
}

// HighestSignedProposal reports that no proposal was signed.
func (*ConfigurationStore) HighestSignedProposal(_ context.Context, _ [fieldparams.BLSPubkeyLength]byte) (primitives.Slot, bool, error) {
	return 0, false, nil
}

// LowestSignedProposal reports that no proposal was signed.
func (*ConfigurationStore) LowestSignedProposal(_ context.Context, _ [fieldparams.BLSPubkeyLength]byte) (primitives.Slot, bool, error) {
	return 0, false, nil
}

// ProposalHistoryForPubKey returns an empty proposal history.
func (*ConfigurationStore) ProposalHistoryForPubKey(_ context.Context, _ [fieldparams.BLSPubkeyLength]byte) ([]*common.Proposal, error) {
	return []*common.Proposal{}, nil
}

// ProposalHistoryForSlot reports that no proposal was signed.
func (*ConfigurationStore) ProposalHistoryForSlot(_ context.Context, _ [fieldparams.BLSPubkeyLength]byte, _ primitives.Slot) ([fieldparams.RootLength]byte, bool, bool, error) {
	return [fieldparams.RootLength]byte{}, false, false, nil
}

// SaveProposalHistoryForSlot returns ErrNoBLSSlashingProtection.
func (*ConfigurationStore) SaveProposalHistoryForSlot(_ context.Context, _ [fieldparams.BLSPubkeyLength]byte, _ primitives.Slot, _ []byte) error {
	return ErrNoBLSSlashingProtection
}

// ProposedPublicKeys returns no public key.
func (*ConfigurationStore) ProposedPublicKeys(_ context.Context) ([][fieldparams.BLSPubkeyLength]byte, error) {
	return [][fieldparams.BLSPubkeyLength]byte{}, nil
}

// SlashableProposalCheck returns ErrNoBLSSlashingProtection.
func (*ConfigurationStore) SlashableProposalCheck(
	_ context.Context,
	_ [fieldparams.BLSPubkeyLength]byte,
	_ interfaces.ReadOnlySignedBeaconBlock,
	_ [fieldparams.RootLength]byte,
	_ bool,
	_ *prometheus.CounterVec,
) error {
	return ErrNoBLSSlashingProtection
}

// EIPImportBlacklistedPublicKeys returns no public key.
func (*ConfigurationStore) EIPImportBlacklistedPublicKeys(_ context.Context) ([][fieldparams.BLSPubkeyLength]byte, error) {
	return [][fieldparams.BLSPubkeyLength]byte{}, nil
}

// SaveEIPImportBlacklistedPublicKeys returns ErrNoBLSSlashingProtection.
func (*ConfigurationStore) SaveEIPImportBlacklistedPublicKeys(_ context.Context, _ [][fieldparams.BLSPubkeyLength]byte) error {
	return ErrNoBLSSlashingProtection
}

// SigningRootAtTargetEpoch reports that no attestation was signed.
func (*ConfigurationStore) SigningRootAtTargetEpoch(_ context.Context, _ [fieldparams.BLSPubkeyLength]byte, _ primitives.Epoch) ([]byte, error) {
	return nil, nil
}

// LowestSignedTargetEpoch reports that no attestation was signed.
func (*ConfigurationStore) LowestSignedTargetEpoch(_ context.Context, _ [fieldparams.BLSPubkeyLength]byte) (primitives.Epoch, bool, error) {
	return 0, false, nil
}

// LowestSignedSourceEpoch reports that no attestation was signed.
func (*ConfigurationStore) LowestSignedSourceEpoch(_ context.Context, _ [fieldparams.BLSPubkeyLength]byte) (primitives.Epoch, bool, error) {
	return 0, false, nil
}

// AttestedPublicKeys returns no public key.
func (*ConfigurationStore) AttestedPublicKeys(_ context.Context) ([][fieldparams.BLSPubkeyLength]byte, error) {
	return [][fieldparams.BLSPubkeyLength]byte{}, nil
}

// SlashableAttestationCheck returns ErrNoBLSSlashingProtection.
func (*ConfigurationStore) SlashableAttestationCheck(
	_ context.Context,
	_ ethpb.IndexedAtt,
	_ [fieldparams.BLSPubkeyLength]byte,
	_ [32]byte,
	_ bool,
	_ *prometheus.CounterVec,
) error {
	return ErrNoBLSSlashingProtection
}

// SaveAttestationForPubKey returns ErrNoBLSSlashingProtection.
func (*ConfigurationStore) SaveAttestationForPubKey(_ context.Context, _ [fieldparams.BLSPubkeyLength]byte, _ []byte, _ ethpb.IndexedAtt) error {
	return ErrNoBLSSlashingProtection
}

// SaveAttestationsForPubKey returns ErrNoBLSSlashingProtection.
func (*ConfigurationStore) SaveAttestationsForPubKey(
	_ context.Context,
	_ [fieldparams.BLSPubkeyLength]byte,
	_ [][]byte,
	_ []*ethpb.IndexedAttestation,
) error {
	return ErrNoBLSSlashingProtection
}

// AttestationHistoryForPubKey returns an empty attestation history.
func (*ConfigurationStore) AttestationHistoryForPubKey(_ context.Context, _ [fieldparams.BLSPubkeyLength]byte) ([]*common.AttestationRecord, error) {
	return []*common.AttestationRecord{}, nil
}

// ImportStandardProtectionJSON returns ErrNoBLSSlashingProtection.
func (*ConfigurationStore) ImportStandardProtectionJSON(_ context.Context, _ io.Reader) error {
	return ErrNoBLSSlashingProtection
}
