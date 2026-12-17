package client

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	validatormock "github.com/OffchainLabs/prysm/v7/testing/validator-mock"
	dbTest "github.com/OffchainLabs/prysm/v7/validator/db/testing"
	"github.com/OffchainLabs/prysm/v7/validator/pqkeys"
	logTest "github.com/sirupsen/logrus/hooks/test"
	"go.uber.org/mock/gomock"
	"google.golang.org/protobuf/types/known/emptypb"
)

// setPQForkEpoch schedules the PQ fork at `epoch` for the duration of the test.
func setPQForkEpoch(t *testing.T, epoch primitives.Epoch) {
	params.SetupTestConfigCleanup(t)
	config := params.BeaconConfig().Copy()
	config.PQForkEpoch = epoch
	params.OverrideBeaconConfig(config)
}

func TestIsPQSlot(t *testing.T) {
	t.Run("not scheduled", func(t *testing.T) {
		setPQForkEpoch(t, params.BeaconConfig().FarFutureEpoch)

		require.Equal(t, false, isPQSlot(0))
		require.Equal(t, false, isPQSlot(1_000_000))
	})

	t.Run("at genesis", func(t *testing.T) {
		setPQForkEpoch(t, 0)

		require.Equal(t, true, isPQSlot(0))
	})

	t.Run("after genesis", func(t *testing.T) {
		setPQForkEpoch(t, 2)
		forkSlot := 2 * params.BeaconConfig().SlotsPerEpoch

		require.Equal(t, false, isPQSlot(0))
		require.Equal(t, false, isPQSlot(forkSlot-1))
		require.Equal(t, true, isPQSlot(forkSlot))
		require.Equal(t, true, isPQSlot(forkSlot+1))
	})
}

func TestSubmitProposerPreferences(t *testing.T) {
	// signed returns signed proposer preferences of the proposal slot `slot`.
	signed := func(slot primitives.Slot) *ethpb.SignedProposerPreferences {
		return &ethpb.SignedProposerPreferences{Message: &ethpb.ProposerPreferences{ProposalSlot: slot}}
	}

	// slotsOf returns the proposal slots of `prefs`.
	slotsOf := func(prefs []*ethpb.SignedProposerPreferences) []primitives.Slot {
		slots := make([]primitives.Slot, 0, len(prefs))
		for _, pref := range prefs {
			slots = append(slots, pref.Message.ProposalSlot)
		}

		return slots
	}

	t.Run("before the fork only", func(t *testing.T) {
		setPQForkEpoch(t, 2)
		forkSlot := 2 * params.BeaconConfig().SlotsPerEpoch

		client := validatormock.NewMockValidatorClient(gomock.NewController(t))
		v := &validator{validatorClient: client}

		var submitted []primitives.Slot
		client.EXPECT().SubmitSignedProposerPreferences(gomock.Any(), gomock.Any()).DoAndReturn(
			func(_ context.Context, request *ethpb.SubmitSignedProposerPreferencesRequest) (*emptypb.Empty, error) {
				submitted = slotsOf(request.SignedProposerPreferences)
				return &emptypb.Empty{}, nil
			},
		)

		require.NoError(t, v.submitProposerPreferences(t.Context(), []*ethpb.SignedProposerPreferences{signed(1), signed(forkSlot - 1)}))
		require.DeepEqual(t, []primitives.Slot{1, forkSlot - 1}, submitted)
	})

	t.Run("across the fork", func(t *testing.T) {
		setPQForkEpoch(t, 2)
		forkSlot := 2 * params.BeaconConfig().SlotsPerEpoch

		client := validatormock.NewMockValidatorClient(gomock.NewController(t))
		v := &validator{validatorClient: client}

		var submitted []primitives.Slot
		client.EXPECT().SubmitSignedProposerPreferences(gomock.Any(), gomock.Any()).DoAndReturn(
			func(_ context.Context, request *ethpb.SubmitSignedProposerPreferencesRequest) (*emptypb.Empty, error) {
				submitted = slotsOf(request.SignedProposerPreferences)
				return &emptypb.Empty{}, nil
			},
		)

		// The validator has no PQ beacon API client: submitting the preferences of the PQ fork fails.
		err := v.submitProposerPreferences(t.Context(), []*ethpb.SignedProposerPreferences{signed(forkSlot - 1), signed(forkSlot)})
		require.ErrorContains(t, "submit PQ proposer preferences", err)
		require.DeepEqual(t, []primitives.Slot{forkSlot - 1}, submitted)
	})

	t.Run("after the fork only", func(t *testing.T) {
		setPQForkEpoch(t, 0)

		// No call is expected on the BLS endpoint.
		client := validatormock.NewMockValidatorClient(gomock.NewController(t))
		v := &validator{validatorClient: client}

		err := v.submitProposerPreferences(t.Context(), []*ethpb.SignedProposerPreferences{signed(1)})
		require.ErrorContains(t, "submit PQ proposer preferences", err)
	})
}

func TestNewPQKeys(t *testing.T) {
	// mnemonicFile returns the path of a file holding a valid BIP-39 test mnemonic.
	mnemonicFile := func(t *testing.T) string {
		path := filepath.Join(t.TempDir(), "mnemonic.txt")
		mnemonic := strings.Repeat("abandon ", 23) + "art"
		require.NoError(t, os.WriteFile(path, []byte(mnemonic), 0o600))

		return path
	}

	t.Run("PQ fork not scheduled", func(t *testing.T) {
		setPQForkEpoch(t, params.BeaconConfig().FarFutureEpoch)

		keys, err := newPQKeys(pqKeysConfig{mnemonicFile: mnemonicFile(t), accounts: "0:1", xmssLeaves: "full", vrfSlots: "full"})
		require.NoError(t, err)
		require.Equal(t, true, keys == nil)
	})

	t.Run("PQ fork at genesis without post-quantum keys", func(t *testing.T) {
		setPQForkEpoch(t, 0)

		_, err := newPQKeys(pqKeysConfig{xmssLeaves: "full", vrfSlots: "full"})
		require.ErrorContains(t, "the PQ fork requires", err)
	})

	t.Run("PQ fork after genesis without post-quantum keys", func(t *testing.T) {
		setPQForkEpoch(t, 2)

		keys, err := newPQKeys(pqKeysConfig{xmssLeaves: "full", vrfSlots: "full"})
		require.NoError(t, err)
		require.Equal(t, true, keys == nil)
	})

	t.Run("PQ fork after genesis with post-quantum keys", func(t *testing.T) {
		setPQForkEpoch(t, 2)

		keys, err := newPQKeys(pqKeysConfig{mnemonicFile: mnemonicFile(t), accounts: "0:1", xmssLeaves: "full", vrfSlots: "full"})
		require.NoError(t, err)
		require.Equal(t, false, keys == nil)
	})

	t.Run("PQ fork after genesis with incomplete post-quantum keys", func(t *testing.T) {
		setPQForkEpoch(t, 2)

		_, err := newPQKeys(pqKeysConfig{accounts: "0:1", xmssLeaves: "full", vrfSlots: "full"})
		require.ErrorContains(t, "the PQ fork requires", err)
	})
}

func TestUsesPQKeymanager(t *testing.T) {
	registry := pqkeys.NewRegistry(pqkeys.Config{})
	slotDuration := params.BeaconConfig().SlotDuration()
	slotsPerEpoch := params.BeaconConfig().SlotsPerEpoch

	// genesisEpochsAgo returns the genesis time of a chain that started `epochs` epochs ago.
	genesisEpochsAgo := func(epochs uint64) time.Time {
		return time.Now().Add(-time.Duration(epochs*uint64(slotsPerEpoch)) * slotDuration)
	}

	t.Run("PQ fork at genesis", func(t *testing.T) {
		setPQForkEpoch(t, 0)
		require.Equal(t, true, (&validator{pqKeys: registry, genesisTime: genesisEpochsAgo(0)}).usesPQKeymanager())
	})

	t.Run("before the PQ fork", func(t *testing.T) {
		setPQForkEpoch(t, 2)
		require.Equal(t, false, (&validator{pqKeys: registry, genesisTime: genesisEpochsAgo(1)}).usesPQKeymanager())
	})

	t.Run("after the PQ fork", func(t *testing.T) {
		setPQForkEpoch(t, 2)
		require.Equal(t, true, (&validator{pqKeys: registry, genesisTime: genesisEpochsAgo(3)}).usesPQKeymanager())
	})

	t.Run("no post-quantum key", func(t *testing.T) {
		setPQForkEpoch(t, 0)
		require.Equal(t, false, (&validator{genesisTime: genesisEpochsAgo(0)}).usesPQKeymanager())
	})
}

func TestSwitchToPQKeymanager(t *testing.T) {
	const pqForkEpoch = 2

	forkSlot := pqForkEpoch * params.BeaconConfig().SlotsPerEpoch
	blsKey := randKeypair(t)

	// newValidator returns a validator with the BLS key `blsKey`, the post-quantum keys of two accounts, and a client
	// expecting `statusRequests` status requests for the post-quantum keys.
	newValidator := func(t *testing.T, statusRequests int) (*validator, *validatormock.MockValidatorClient) {
		registry := loadedTestPQRegistry(t)

		pubkeys := registry.Pubkeys()
		client := validatormock.NewMockValidatorClient(gomock.NewController(t))
		client.EXPECT().MultipleValidatorStatus(
			gomock.Any(),
			&ethpb.MultipleValidatorStatusRequest{PublicKeys: [][]byte{pubkeys[0][:], pubkeys[1][:]}},
		).Return(generateMultipleValidatorStatusResponse([][]byte{pubkeys[0][:], pubkeys[1][:]}), nil).Times(statusRequests)

		v := &validator{
			pqKeys:          registry,
			km:              newMockKeymanager(t, blsKey),
			db:              dbTest.SetupDB(t, t.TempDir(), [][fieldparams.BLSPubkeyLength]byte{blsKey.pub}, false),
			validatorClient: client,
			pubkeyToStatus:  map[[fieldparams.BLSPubkeyLength]byte]*validatorStatus{blsKey.pub: {}},
		}

		return v, client
	}

	t.Run("switches at the PQ fork", func(t *testing.T) {
		setPQForkEpoch(t, pqForkEpoch)
		hook := logTest.NewGlobal()
		v, _ := newValidator(t, 1)

		require.NoError(t, v.switchToPQKeymanager(t.Context(), forkSlot))

		_, ok := v.currentKeymanager().(pqKeymanager)
		require.Equal(t, true, ok)

		statuses := v.statusCache()
		require.Equal(t, 2, len(statuses))
		for _, pubkey := range v.pqKeys.Pubkeys() {
			_, ok := statuses[pubkey]
			require.Equal(t, true, ok)
		}

		require.LogsContain(t, hook, "Named the validators by their XMSS keys at the PQ fork")

		// Once switched, nothing changes.
		require.NoError(t, v.switchToPQKeymanager(t.Context(), forkSlot+1))
	})

	t.Run("the duties are asked for the XMSS names", func(t *testing.T) {
		params.SetupTestConfigCleanup(t)
		config := params.BeaconConfig().Copy()
		config.PQForkEpoch = pqForkEpoch
		config.GloasForkEpoch = config.FarFutureEpoch // The combined duties request names the validators.
		params.OverrideBeaconConfig(config)

		v, client := newValidator(t, 1)
		v.duties = &dutyStore{}
		v.genesisTime = time.Now().Add(-time.Duration(forkSlot) * config.SlotDuration())
		pubkeys := v.pqKeys.Pubkeys()

		client.EXPECT().Duties(gomock.Any(), gomock.Any()).DoAndReturn(
			func(_ context.Context, req *ethpb.DutiesRequest) (*ethpb.ValidatorDutiesContainer, error) {
				require.Equal(t, primitives.Epoch(pqForkEpoch), req.Epoch)
				require.DeepEqual(t, [][]byte{pubkeys[0][:], pubkeys[1][:]}, req.PublicKeys)
				return &ethpb.ValidatorDutiesContainer{}, nil
			},
		)

		require.NoError(t, v.switchToPQKeymanager(t.Context(), forkSlot))
		require.NoError(t, v.UpdateDuties(t.Context()))
	})

	t.Run("checked keys stay checked", func(t *testing.T) {
		setPQForkEpoch(t, pqForkEpoch)
		enableDoppelGanger(t)
		v, _ := newValidator(t, 1)
		v.doppelGanger.startupDone = true
		v.doppelGanger.checked = map[pubkey]bool{blsKey.pub: true}

		require.NoError(t, v.switchToPQKeymanager(t.Context(), forkSlot))

		for _, pubkey := range v.pqKeys.Pubkeys() {
			require.Equal(t, false, v.isDoppelGangerPending(pubkey))
		}
	})

	t.Run("a pending key quarantines the new names", func(t *testing.T) {
		setPQForkEpoch(t, pqForkEpoch)
		enableDoppelGanger(t)
		v, _ := newValidator(t, 1)
		v.doppelGanger.startupDone = true
		v.doppelGanger.pending = map[pubkey]*doppelGangerPendingKey{blsKey.pub: {}}
		v.doppelGanger.pendingCount.Store(1)

		require.NoError(t, v.switchToPQKeymanager(t.Context(), forkSlot))

		for _, pubkey := range v.pqKeys.Pubkeys() {
			require.Equal(t, true, v.isDoppelGangerPending(pubkey))
		}
	})

	t.Run("nothing before the PQ fork", func(t *testing.T) {
		setPQForkEpoch(t, pqForkEpoch)
		v, _ := newValidator(t, 0)

		require.NoError(t, v.switchToPQKeymanager(t.Context(), forkSlot-1))

		_, ok := v.currentKeymanager().(*mockKeymanager)
		require.Equal(t, true, ok)
	})

	t.Run("nothing without post-quantum keys", func(t *testing.T) {
		setPQForkEpoch(t, pqForkEpoch)
		v, _ := newValidator(t, 0)
		v.pqKeys = nil

		require.NoError(t, v.switchToPQKeymanager(t.Context(), forkSlot))

		_, ok := v.currentKeymanager().(*mockKeymanager)
		require.Equal(t, true, ok)
	})
}

func TestValidator_WaitForKeymanagerInitialization_PQ(t *testing.T) {
	const pqForkEpoch = 2

	slotDuration := params.BeaconConfig().SlotDuration()
	slotsPerEpoch := params.BeaconConfig().SlotsPerEpoch

	// newValidator returns a validator with a wallet of one BLS key and the post-quantum keys of two accounts, in a
	// chain that started `epochs` epochs ago.
	newValidator := func(t *testing.T, epochs uint64) *validator {
		db := dbTest.SetupDB(t, t.TempDir(), [][fieldparams.BLSPubkeyLength]byte{}, false)
		require.NoError(t, db.SaveGenesisValidatorsRoot(t.Context(), make([]byte, fieldparams.RootLength)))

		return &validator{
			pqKeys:                  loadedTestPQRegistry(t),
			pqDataDir:               t.TempDir(),
			pqInitSigningProtection: true,
			wallet:                  walletBackedKeymanager(t, t.Context(), 1),
			db:                      db,
			genesisTime:             time.Now().Add(-time.Duration(epochs*uint64(slotsPerEpoch)) * slotDuration),
			accountsChangedChannel:  make(chan [][fieldparams.BLSPubkeyLength]byte, 1),
		}
	}

	t.Run("before the PQ fork, the BLS keymanager", func(t *testing.T) {
		setPQForkEpoch(t, pqForkEpoch)
		v := newValidator(t, pqForkEpoch-1)

		require.NoError(t, v.WaitForKeymanagerInitialization(t.Context()))

		_, ok := v.currentKeymanager().(pqKeymanager)
		require.Equal(t, false, ok)

		// The XMSS signer is ready for the PQ fork.
		require.NotNil(t, v.pqSigner)
	})

	t.Run("after the PQ fork, the post-quantum keymanager", func(t *testing.T) {
		setPQForkEpoch(t, pqForkEpoch)
		v := newValidator(t, pqForkEpoch+1)

		require.NoError(t, v.WaitForKeymanagerInitialization(t.Context()))

		_, ok := v.currentKeymanager().(pqKeymanager)
		require.Equal(t, true, ok)

		keys, err := v.currentKeymanager().FetchValidatingPublicKeys(t.Context())
		require.NoError(t, err)
		require.DeepEqual(t, v.pqKeys.Pubkeys(), keys)
	})

	t.Run("after the PQ fork, the signing protection records are required", func(t *testing.T) {
		setPQForkEpoch(t, pqForkEpoch)
		v := newValidator(t, pqForkEpoch+1)
		v.pqInitSigningProtection = false

		err := v.WaitForKeymanagerInitialization(t.Context())
		require.ErrorContains(t, "have no signing protection record", err)
	})

	t.Run("records created before the PQ fork are kept after it", func(t *testing.T) {
		setPQForkEpoch(t, pqForkEpoch)
		before := newValidator(t, pqForkEpoch-1)
		before.pqInitSigningProtection = false
		require.NoError(t, before.WaitForKeymanagerInitialization(t.Context()))

		// The validator client restarts after the PQ fork, with the same database and signing protection directory.
		after := &validator{
			pqKeys:                 loadedTestPQRegistry(t),
			pqDataDir:              before.pqDataDir,
			wallet:                 before.wallet,
			db:                     before.db,
			genesisTime:            before.genesisTime.Add(-2 * time.Duration(slotsPerEpoch) * slotDuration),
			accountsChangedChannel: make(chan [][fieldparams.BLSPubkeyLength]byte, 1),
		}
		require.NoError(t, after.WaitForKeymanagerInitialization(t.Context()))

		_, ok := after.currentKeymanager().(pqKeymanager)
		require.Equal(t, true, ok)
	})
}

func TestLogMissingPQKeys(t *testing.T) {
	t.Run("before the PQ fork", func(t *testing.T) {
		setPQForkEpoch(t, 2)
		hook := logTest.NewGlobal()

		(&validator{}).logMissingPQKeys(0)

		require.LogsContain(t, hook, "the validators will get no duty from the PQ fork on")
	})

	t.Run("after the PQ fork", func(t *testing.T) {
		setPQForkEpoch(t, 2)
		hook := logTest.NewGlobal()

		(&validator{}).logMissingPQKeys(2 * params.BeaconConfig().SlotsPerEpoch)

		require.LogsContain(t, hook, "the validators get no duty since the PQ fork")
	})

	t.Run("with post-quantum keys", func(t *testing.T) {
		setPQForkEpoch(t, 2)
		hook := logTest.NewGlobal()

		(&validator{pqKeys: pqkeys.NewRegistry(pqkeys.Config{})}).logMissingPQKeys(0)

		require.Equal(t, 0, len(hook.AllEntries()))
	})

	t.Run("PQ fork not scheduled", func(t *testing.T) {
		setPQForkEpoch(t, params.BeaconConfig().FarFutureEpoch)
		hook := logTest.NewGlobal()

		(&validator{}).logMissingPQKeys(0)

		require.Equal(t, 0, len(hook.AllEntries()))
	})
}
