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
	"github.com/OffchainLabs/prysm/v7/validator/izarkeys"
	logTest "github.com/sirupsen/logrus/hooks/test"
	"go.uber.org/mock/gomock"
	"google.golang.org/protobuf/types/known/emptypb"
)

// setIzarForkEpoch schedules the Izar fork at `epoch` for the duration of the test.
func setIzarForkEpoch(t *testing.T, epoch primitives.Epoch) {
	params.SetupTestConfigCleanup(t)
	config := params.BeaconConfig().Copy()
	config.IzarForkEpoch = epoch
	params.OverrideBeaconConfig(config)
}

func TestIsIzarSlot(t *testing.T) {
	t.Run("not scheduled", func(t *testing.T) {
		setIzarForkEpoch(t, params.BeaconConfig().FarFutureEpoch)

		require.Equal(t, false, isIzarSlot(0))
		require.Equal(t, false, isIzarSlot(1_000_000))
	})

	t.Run("at genesis", func(t *testing.T) {
		setIzarForkEpoch(t, 0)

		require.Equal(t, true, isIzarSlot(0))
	})

	t.Run("after genesis", func(t *testing.T) {
		setIzarForkEpoch(t, 2)
		forkSlot := 2 * params.BeaconConfig().SlotsPerEpoch

		require.Equal(t, false, isIzarSlot(0))
		require.Equal(t, false, isIzarSlot(forkSlot-1))
		require.Equal(t, true, isIzarSlot(forkSlot))
		require.Equal(t, true, isIzarSlot(forkSlot+1))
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
		setIzarForkEpoch(t, 2)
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
		setIzarForkEpoch(t, 2)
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

		// The validator has no Izar beacon API client: submitting the preferences of the Izar fork fails.
		err := v.submitProposerPreferences(t.Context(), []*ethpb.SignedProposerPreferences{signed(forkSlot - 1), signed(forkSlot)})
		require.ErrorContains(t, "submit Izar proposer preferences", err)
		require.DeepEqual(t, []primitives.Slot{forkSlot - 1}, submitted)
	})

	t.Run("after the fork only", func(t *testing.T) {
		setIzarForkEpoch(t, 0)

		// No call is expected on the BLS endpoint.
		client := validatormock.NewMockValidatorClient(gomock.NewController(t))
		v := &validator{validatorClient: client}

		err := v.submitProposerPreferences(t.Context(), []*ethpb.SignedProposerPreferences{signed(1)})
		require.ErrorContains(t, "submit Izar proposer preferences", err)
	})
}

func TestNewIzarKeys(t *testing.T) {
	// mnemonicFile returns the path of a file holding a valid BIP-39 test mnemonic.
	mnemonicFile := func(t *testing.T) string {
		path := filepath.Join(t.TempDir(), "mnemonic.txt")
		mnemonic := strings.Repeat("abandon ", 23) + "art"
		require.NoError(t, os.WriteFile(path, []byte(mnemonic), 0o600))

		return path
	}

	t.Run("Izar fork not scheduled", func(t *testing.T) {
		setIzarForkEpoch(t, params.BeaconConfig().FarFutureEpoch)

		keys, err := newIzarKeys(izarKeysConfig{mnemonicFile: mnemonicFile(t), accounts: "0:1", xmssLeaves: "full", vrfSlots: "full"})
		require.NoError(t, err)
		require.Equal(t, true, keys == nil)
	})

	t.Run("Izar fork at genesis without XMSS keys", func(t *testing.T) {
		setIzarForkEpoch(t, 0)

		_, err := newIzarKeys(izarKeysConfig{xmssLeaves: "full", vrfSlots: "full"})
		require.ErrorContains(t, "the Izar fork requires", err)
	})

	t.Run("Izar fork after genesis without XMSS keys", func(t *testing.T) {
		setIzarForkEpoch(t, 2)

		keys, err := newIzarKeys(izarKeysConfig{xmssLeaves: "full", vrfSlots: "full"})
		require.NoError(t, err)
		require.Equal(t, true, keys == nil)
	})

	t.Run("Izar fork after genesis with XMSS keys", func(t *testing.T) {
		setIzarForkEpoch(t, 2)

		keys, err := newIzarKeys(izarKeysConfig{mnemonicFile: mnemonicFile(t), accounts: "0:1", xmssLeaves: "full", vrfSlots: "full"})
		require.NoError(t, err)
		require.Equal(t, false, keys == nil)
	})

	t.Run("Izar fork after genesis with incomplete XMSS keys", func(t *testing.T) {
		setIzarForkEpoch(t, 2)

		_, err := newIzarKeys(izarKeysConfig{accounts: "0:1", xmssLeaves: "full", vrfSlots: "full"})
		require.ErrorContains(t, "the Izar fork requires", err)
	})
}

func TestUsesIzarKeymanager(t *testing.T) {
	registry := izarkeys.NewRegistry(izarkeys.Config{})
	slotDuration := params.BeaconConfig().SlotDuration()
	slotsPerEpoch := params.BeaconConfig().SlotsPerEpoch

	// genesisEpochsAgo returns the genesis time of a chain that started `epochs` epochs ago.
	genesisEpochsAgo := func(epochs uint64) time.Time {
		return time.Now().Add(-time.Duration(epochs*uint64(slotsPerEpoch)) * slotDuration)
	}

	t.Run("Izar fork at genesis", func(t *testing.T) {
		setIzarForkEpoch(t, 0)
		require.Equal(t, true, (&validator{izarKeys: registry, genesisTime: genesisEpochsAgo(0)}).usesIzarKeymanager())
	})

	t.Run("before the Izar fork", func(t *testing.T) {
		setIzarForkEpoch(t, 2)
		require.Equal(t, false, (&validator{izarKeys: registry, genesisTime: genesisEpochsAgo(1)}).usesIzarKeymanager())
	})

	t.Run("after the Izar fork", func(t *testing.T) {
		setIzarForkEpoch(t, 2)
		require.Equal(t, true, (&validator{izarKeys: registry, genesisTime: genesisEpochsAgo(3)}).usesIzarKeymanager())
	})

	t.Run("no XMSS key", func(t *testing.T) {
		setIzarForkEpoch(t, 0)
		require.Equal(t, false, (&validator{genesisTime: genesisEpochsAgo(0)}).usesIzarKeymanager())
	})
}

func TestSwitchToIzarKeymanager(t *testing.T) {
	const izarForkEpoch = 2

	forkSlot := izarForkEpoch * params.BeaconConfig().SlotsPerEpoch
	blsKey := randKeypair(t)

	// newValidator returns a validator with the BLS key `blsKey`, the XMSS keys of two accounts, and a client
	// expecting `statusRequests` status requests for the XMSS keys.
	newValidator := func(t *testing.T, statusRequests int) (*validator, *validatormock.MockValidatorClient) {
		registry := loadedTestIzarRegistry(t)

		pubkeys := registry.Pubkeys()
		client := validatormock.NewMockValidatorClient(gomock.NewController(t))
		client.EXPECT().MultipleValidatorStatus(
			gomock.Any(),
			&ethpb.MultipleValidatorStatusRequest{PublicKeys: [][]byte{pubkeys[0][:], pubkeys[1][:]}},
		).Return(generateMultipleValidatorStatusResponse([][]byte{pubkeys[0][:], pubkeys[1][:]}), nil).Times(statusRequests)

		v := &validator{
			izarKeys:        registry,
			km:              newMockKeymanager(t, blsKey),
			db:              dbTest.SetupDB(t, t.TempDir(), [][fieldparams.BLSPubkeyLength]byte{blsKey.pub}, false),
			validatorClient: client,
			pubkeyToStatus:  map[[fieldparams.BLSPubkeyLength]byte]*validatorStatus{blsKey.pub: {}},
		}

		return v, client
	}

	t.Run("switches at the Izar fork", func(t *testing.T) {
		setIzarForkEpoch(t, izarForkEpoch)
		hook := logTest.NewGlobal()
		v, _ := newValidator(t, 1)

		require.NoError(t, v.switchToIzarKeymanager(t.Context(), forkSlot))

		_, ok := v.currentKeymanager().(izarKeymanager)
		require.Equal(t, true, ok)

		statuses := v.statusCache()
		require.Equal(t, 2, len(statuses))
		for _, pubkey := range v.izarKeys.Pubkeys() {
			_, ok := statuses[pubkey]
			require.Equal(t, true, ok)
		}

		require.LogsContain(t, hook, "Named the validators by their XMSS keys at the Izar fork")

		// Once switched, nothing changes.
		require.NoError(t, v.switchToIzarKeymanager(t.Context(), forkSlot+1))
	})

	t.Run("the duties are asked for the XMSS names", func(t *testing.T) {
		params.SetupTestConfigCleanup(t)
		config := params.BeaconConfig().Copy()
		config.IzarForkEpoch = izarForkEpoch
		config.GloasForkEpoch = config.FarFutureEpoch // The combined duties request names the validators.
		params.OverrideBeaconConfig(config)

		v, client := newValidator(t, 1)
		v.duties = &dutyStore{}
		v.genesisTime = time.Now().Add(-time.Duration(forkSlot) * config.SlotDuration())
		pubkeys := v.izarKeys.Pubkeys()

		client.EXPECT().Duties(gomock.Any(), gomock.Any()).DoAndReturn(
			func(_ context.Context, req *ethpb.DutiesRequest) (*ethpb.ValidatorDutiesContainer, error) {
				require.Equal(t, primitives.Epoch(izarForkEpoch), req.Epoch)
				require.DeepEqual(t, [][]byte{pubkeys[0][:], pubkeys[1][:]}, req.PublicKeys)
				return &ethpb.ValidatorDutiesContainer{}, nil
			},
		)

		require.NoError(t, v.switchToIzarKeymanager(t.Context(), forkSlot))
		require.NoError(t, v.UpdateDuties(t.Context()))
	})

	t.Run("checked keys stay checked", func(t *testing.T) {
		setIzarForkEpoch(t, izarForkEpoch)
		enableDoppelGanger(t)
		v, _ := newValidator(t, 1)
		v.doppelGanger.startupDone = true
		v.doppelGanger.checked = map[pubkey]bool{blsKey.pub: true}

		require.NoError(t, v.switchToIzarKeymanager(t.Context(), forkSlot))

		for _, pubkey := range v.izarKeys.Pubkeys() {
			require.Equal(t, false, v.isDoppelGangerPending(pubkey))
		}
	})

	t.Run("a pending key quarantines the new names", func(t *testing.T) {
		setIzarForkEpoch(t, izarForkEpoch)
		enableDoppelGanger(t)
		v, _ := newValidator(t, 1)
		v.doppelGanger.startupDone = true
		v.doppelGanger.pending = map[pubkey]*doppelGangerPendingKey{blsKey.pub: {}}
		v.doppelGanger.pendingCount.Store(1)

		require.NoError(t, v.switchToIzarKeymanager(t.Context(), forkSlot))

		for _, pubkey := range v.izarKeys.Pubkeys() {
			require.Equal(t, true, v.isDoppelGangerPending(pubkey))
		}
	})

	t.Run("nothing before the Izar fork", func(t *testing.T) {
		setIzarForkEpoch(t, izarForkEpoch)
		v, _ := newValidator(t, 0)

		require.NoError(t, v.switchToIzarKeymanager(t.Context(), forkSlot-1))

		_, ok := v.currentKeymanager().(*mockKeymanager)
		require.Equal(t, true, ok)
	})

	t.Run("nothing without XMSS keys", func(t *testing.T) {
		setIzarForkEpoch(t, izarForkEpoch)
		v, _ := newValidator(t, 0)
		v.izarKeys = nil

		require.NoError(t, v.switchToIzarKeymanager(t.Context(), forkSlot))

		_, ok := v.currentKeymanager().(*mockKeymanager)
		require.Equal(t, true, ok)
	})
}

func TestValidator_WaitForKeymanagerInitialization_Izar(t *testing.T) {
	const izarForkEpoch = 2

	slotDuration := params.BeaconConfig().SlotDuration()
	slotsPerEpoch := params.BeaconConfig().SlotsPerEpoch

	// newValidator returns a validator with a wallet of one BLS key and the XMSS keys of two accounts, in a
	// chain that started `epochs` epochs ago.
	newValidator := func(t *testing.T, epochs uint64) *validator {
		db := dbTest.SetupDB(t, t.TempDir(), [][fieldparams.BLSPubkeyLength]byte{}, false)
		require.NoError(t, db.SaveGenesisValidatorsRoot(t.Context(), make([]byte, fieldparams.RootLength)))

		return &validator{
			izarKeys:                  loadedTestIzarRegistry(t),
			izarDataDir:               t.TempDir(),
			izarInitSigningProtection: true,
			wallet:                    walletBackedKeymanager(t, t.Context(), 1),
			db:                        db,
			genesisTime:               time.Now().Add(-time.Duration(epochs*uint64(slotsPerEpoch)) * slotDuration),
			accountsChangedChannel:    make(chan [][fieldparams.BLSPubkeyLength]byte, 1),
		}
	}

	t.Run("before the Izar fork, the BLS keymanager", func(t *testing.T) {
		setIzarForkEpoch(t, izarForkEpoch)
		v := newValidator(t, izarForkEpoch-1)

		require.NoError(t, v.WaitForKeymanagerInitialization(t.Context()))

		_, ok := v.currentKeymanager().(izarKeymanager)
		require.Equal(t, false, ok)

		// The XMSS signer is ready for the Izar fork.
		require.NotNil(t, v.izarSigner)
	})

	t.Run("after the Izar fork, the XMSS keymanager", func(t *testing.T) {
		setIzarForkEpoch(t, izarForkEpoch)
		v := newValidator(t, izarForkEpoch+1)

		require.NoError(t, v.WaitForKeymanagerInitialization(t.Context()))

		_, ok := v.currentKeymanager().(izarKeymanager)
		require.Equal(t, true, ok)

		keys, err := v.currentKeymanager().FetchValidatingPublicKeys(t.Context())
		require.NoError(t, err)
		require.DeepEqual(t, v.izarKeys.Pubkeys(), keys)
	})

	t.Run("after the Izar fork, the signing protection records are required", func(t *testing.T) {
		setIzarForkEpoch(t, izarForkEpoch)
		v := newValidator(t, izarForkEpoch+1)
		v.izarInitSigningProtection = false

		err := v.WaitForKeymanagerInitialization(t.Context())
		require.ErrorContains(t, "have no signing protection record", err)
	})

	t.Run("records created before the Izar fork are kept after it", func(t *testing.T) {
		setIzarForkEpoch(t, izarForkEpoch)
		before := newValidator(t, izarForkEpoch-1)
		before.izarInitSigningProtection = false
		require.NoError(t, before.WaitForKeymanagerInitialization(t.Context()))

		// The validator client restarts after the Izar fork, with the same database and signing protection directory.
		after := &validator{
			izarKeys:               loadedTestIzarRegistry(t),
			izarDataDir:            before.izarDataDir,
			wallet:                 before.wallet,
			db:                     before.db,
			genesisTime:            before.genesisTime.Add(-2 * time.Duration(slotsPerEpoch) * slotDuration),
			accountsChangedChannel: make(chan [][fieldparams.BLSPubkeyLength]byte, 1),
		}
		require.NoError(t, after.WaitForKeymanagerInitialization(t.Context()))

		_, ok := after.currentKeymanager().(izarKeymanager)
		require.Equal(t, true, ok)
	})
}

func TestLogMissingIzarKeys(t *testing.T) {
	t.Run("before the Izar fork", func(t *testing.T) {
		setIzarForkEpoch(t, 2)
		hook := logTest.NewGlobal()

		(&validator{}).logMissingIzarKeys(0)

		require.LogsContain(t, hook, "the validators will get no duty from the Izar fork on")
	})

	t.Run("after the Izar fork", func(t *testing.T) {
		setIzarForkEpoch(t, 2)
		hook := logTest.NewGlobal()

		(&validator{}).logMissingIzarKeys(2 * params.BeaconConfig().SlotsPerEpoch)

		require.LogsContain(t, hook, "the validators get no duty since the Izar fork")
	})

	t.Run("with XMSS keys", func(t *testing.T) {
		setIzarForkEpoch(t, 2)
		hook := logTest.NewGlobal()

		(&validator{izarKeys: izarkeys.NewRegistry(izarkeys.Config{})}).logMissingIzarKeys(0)

		require.Equal(t, 0, len(hook.AllEntries()))
	})

	t.Run("Izar fork not scheduled", func(t *testing.T) {
		setIzarForkEpoch(t, params.BeaconConfig().FarFutureEpoch)
		hook := logTest.NewGlobal()

		(&validator{}).logMissingIzarKeys(0)

		require.Equal(t, 0, len(hook.AllEntries()))
	})
}

func loadedTestIzarRegistry(t *testing.T) *izarkeys.Registry {
	registry := izarkeys.NewRegistry(izarkeys.Config{
		Seed:       make([]byte, 32),
		Accounts:   izarkeys.Range{First: 0, Last: 1},
		ChainID:    1,
		XMSSLeaves: izarkeys.Range{Last: 1},
		VRFSlots:   izarkeys.Range{Last: 1},
	})
	require.NoError(t, registry.Load(t.Context()))

	return registry
}
