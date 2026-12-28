package client

import (
	"context"
	"fmt"
	"testing"

	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/config/proposer"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/validator/client/iface"
	"github.com/OffchainLabs/prysm/v7/validator/pqkeys"
	"github.com/ethereum/go-ethereum/common"
	"github.com/sirupsen/logrus"
	logTest "github.com/sirupsen/logrus/hooks/test"
)

// fakePQRegistrationsClient is a validator client whose only implemented method returns `registrations`. It records
// the indices of each request.
type fakePQRegistrationsClient struct {
	iface.ValidatorClient
	iface.PQValidatorClient

	registrations []*iface.ValidatorPQRegistration
	requests      [][]primitives.ValidatorIndex
}

// ValidatorPQRegistrations returns the registrations of `indices` among `registrations`.
func (c *fakePQRegistrationsClient) ValidatorPQRegistrations(_ context.Context, indices []primitives.ValidatorIndex) ([]*iface.ValidatorPQRegistration, error) {
	c.requests = append(c.requests, indices)

	asked := make(map[primitives.ValidatorIndex]bool, len(indices))
	for _, index := range indices {
		asked[index] = true
	}

	registrations := make([]*iface.ValidatorPQRegistration, 0, len(c.registrations))
	for _, registration := range c.registrations {
		if asked[registration.Index] {
			registrations = append(registrations, registration)
		}
	}

	return registrations, nil
}

// setPQRegistrationForks schedules the Hegota (Heze) fork at `hezeEpoch` and the PQ fork at `pqEpoch`.
func setPQRegistrationForks(t *testing.T, hezeEpoch, pqEpoch primitives.Epoch) {
	params.SetupTestConfigCleanup(t)
	config := params.BeaconConfig().Copy()
	config.HezeForkEpoch = hezeEpoch
	config.PQForkEpoch = pqEpoch
	params.OverrideBeaconConfig(config)
}

// countLogs returns the number of entries of `hook` of message `message`.
func countLogs(hook *logTest.Hook, message string) int {
	count := 0
	for _, entry := range hook.AllEntries() {
		if entry.Message == message {
			count++
		}
	}

	return count
}

func TestCheckPQRegistrations(t *testing.T) {
	const (
		noRegistration = "The validator has no PQ registration: it gets no duty from the PQ fork on"
		badKey         = "The XMSS key registered for this validator cannot be used: it gets no duty from the PQ fork on"
		goodKey        = "The validator registered a local XMSS key"
	)

	var (
		pubkey      = [fieldparams.BLSPubkeyLength]byte{0xb3, 0x84}
		otherPubkey = [fieldparams.BLSPubkeyLength]byte{0xb3, 0xd8}
	)

	// newValidator returns a validator with the post-quantum keys of two accounts, the validators `pubkey` of index 3
	// and `otherPubkey` of index 5, and a client returning `registrations`.
	newValidator := func(t *testing.T, registrations ...*iface.ValidatorPQRegistration) (*validator, *fakePQRegistrationsClient) {
		registry := loadedTestPQRegistry(t)

		client := &fakePQRegistrationsClient{registrations: registrations}
		v := &validator{
			pqKeys:          registry,
			validatorClient: client,
			pubkeyToStatus: map[[fieldparams.BLSPubkeyLength]byte]*validatorStatus{
				pubkey:      {status: &ethpb.ValidatorStatusResponse{Status: ethpb.ValidatorStatus_ACTIVE}, index: 3},
				otherPubkey: {status: &ethpb.ValidatorStatusResponse{Status: ethpb.ValidatorStatus_ACTIVE}, index: 5},
			},
		}

		return v, client
	}

	// windowSlot is a slot between the Hegota fork at epoch 1 and the PQ fork at epoch 3.
	windowSlot := 2 * params.BeaconConfig().SlotsPerEpoch

	t.Run("logs each status once", func(t *testing.T) {
		setPQRegistrationForks(t, 1, 3)
		hook := logTest.NewGlobal()
		v, client := newValidator(t)
		client.registrations = []*iface.ValidatorPQRegistration{testPQRegistration(t, v.pqKeys, 3, pubkey, v.pqKeys.Pubkeys()[1])}

		v.checkPQRegistrations(t.Context(), windowSlot)
		v.checkPQRegistrations(t.Context(), windowSlot)

		require.DeepEqual(t, [][]primitives.ValidatorIndex{{3, 5}, {3, 5}}, client.requests)
		require.Equal(t, 1, countLogs(hook, goodKey))
		require.Equal(t, 1, countLogs(hook, noRegistration))
		require.Equal(t, 0, countLogs(hook, badKey))
	})

	t.Run("a registration for an unknown key", func(t *testing.T) {
		setPQRegistrationForks(t, 1, 3)
		hook := logTest.NewGlobal()
		v, _ := newValidator(t, &iface.ValidatorPQRegistration{Index: 3, BLSPubkey: pubkey, XMSSPubkey: [fieldparams.XMSSPubkeyLength]byte{0x01}})

		v.checkPQRegistrations(t.Context(), windowSlot)

		require.Equal(t, 1, countLogs(hook, badKey))
		require.LogsContain(t, hook, pqkeys.ErrUnknownXMSSKey.Error())
	})

	t.Run("one XMSS key registered twice", func(t *testing.T) {
		setPQRegistrationForks(t, 1, 3)
		hook := logTest.NewGlobal()
		v, client := newValidator(t)
		local := v.pqKeys.Pubkeys()[0]
		client.registrations = []*iface.ValidatorPQRegistration{
			testPQRegistration(t, v.pqKeys, 3, pubkey, local),
			testPQRegistration(t, v.pqKeys, 5, otherPubkey, local),
		}

		v.checkPQRegistrations(t.Context(), windowSlot)

		require.Equal(t, 2, countLogs(hook, badKey))
		require.LogsContain(t, hook, errXMSSKeyRegisteredTwice.Error())
	})

	t.Run("a changed status is logged again", func(t *testing.T) {
		setPQRegistrationForks(t, 1, 3)
		hook := logTest.NewGlobal()
		v, client := newValidator(t)

		v.checkPQRegistrations(t.Context(), windowSlot)
		client.registrations = []*iface.ValidatorPQRegistration{testPQRegistration(t, v.pqKeys, 3, pubkey, v.pqKeys.Pubkeys()[0])}
		v.checkPQRegistrations(t.Context(), windowSlot)
		client.registrations = nil
		v.checkPQRegistrations(t.Context(), windowSlot)

		// Validator 3: none, registered, none. Validator 5: none.
		require.Equal(t, 3, countLogs(hook, noRegistration))
		require.Equal(t, 1, countLogs(hook, goodKey))
	})

	t.Run("validators without index are not asked", func(t *testing.T) {
		setPQRegistrationForks(t, 1, 3)
		v, client := newValidator(t)
		v.pubkeyToStatus[otherPubkey].status.Status = ethpb.ValidatorStatus_DEPOSITED

		v.checkPQRegistrations(t.Context(), windowSlot)

		require.DeepEqual(t, [][]primitives.ValidatorIndex{{3}}, client.requests)
	})

	t.Run("nothing asked outside the registration window", func(t *testing.T) {
		for _, tt := range []struct {
			name      string
			hezeEpoch primitives.Epoch
			pqEpoch   primitives.Epoch
		}{
			{name: "before Hegota", hezeEpoch: 3, pqEpoch: 4},
			{name: "after the PQ fork", hezeEpoch: 0, pqEpoch: 1},
			{name: "PQ fork at genesis", hezeEpoch: 0, pqEpoch: 0},
		} {
			t.Run(tt.name, func(t *testing.T) {
				setPQRegistrationForks(t, tt.hezeEpoch, tt.pqEpoch)
				v, client := newValidator(t)

				v.checkPQRegistrations(t.Context(), windowSlot)

				require.Equal(t, 0, len(client.requests))
			})
		}
	})

	t.Run("nothing asked without post-quantum keys", func(t *testing.T) {
		setPQRegistrationForks(t, 1, 3)
		v, client := newValidator(t)
		v.pqKeys = nil

		v.checkPQRegistrations(t.Context(), windowSlot)

		require.Equal(t, 0, len(client.requests))
	})
}

func TestWarnPQProposerSettings(t *testing.T) {
	const message = "The proposer settings of this validator are keyed by its BLS public key: from the PQ fork on, its default settings apply. Add an entry for addPubkey"

	pubkey := [fieldparams.BLSPubkeyLength]byte{0xb3, 0x84}
	xmss := [fieldparams.XMSSPubkeyLength]byte{0x45, 0xd1}
	registration := &iface.ValidatorPQRegistration{Index: 3, BLSPubkey: pubkey, XMSSPubkey: xmss}
	option := &proposer.Option{FeeRecipientConfig: &proposer.FeeRecipientConfig{FeeRecipient: common.Address{0x5b}}}
	slotsPerEpoch := params.BeaconConfig().SlotsPerEpoch

	for _, tt := range []struct {
		name     string
		settings *proposer.Settings
		slot     primitives.Slot
		logged   bool
		level    logrus.Level
	}{
		{
			name:     "BLS entry only, long before the fork",
			settings: &proposer.Settings{ProposeConfig: map[[fieldparams.BLSPubkeyLength]byte]*proposer.Option{pubkey: option}},
			slot:     slotsPerEpoch,
			logged:   true,
			level:    logrus.WarnLevel,
		},
		{
			name:     "BLS entry only, right before the fork",
			settings: &proposer.Settings{ProposeConfig: map[[fieldparams.BLSPubkeyLength]byte]*proposer.Option{pubkey: option}},
			slot:     (10 - pqProposerSettingsErrorEpochs) * slotsPerEpoch,
			logged:   true,
			level:    logrus.ErrorLevel,
		},
		{
			name: "BLS and XMSS entries",
			settings: &proposer.Settings{ProposeConfig: map[[fieldparams.BLSPubkeyLength]byte]*proposer.Option{
				pubkey:                    option,
				pqkeys.ClientPubkey(xmss): option,
			}},
			slot: slotsPerEpoch,
		},
		{
			name:     "no BLS entry",
			settings: &proposer.Settings{DefaultConfig: option},
			slot:     slotsPerEpoch,
		},
		{
			name: "no proposer settings",
			slot: slotsPerEpoch,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			setPQRegistrationForks(t, 1, 10)
			hook := logTest.NewGlobal()
			v := &validator{proposerSettings: tt.settings}

			v.warnPQProposerSettings(pubkey, registration, tt.slot)

			if !tt.logged {
				require.Equal(t, 0, countLogs(hook, message))
				return
			}

			require.Equal(t, 1, countLogs(hook, message))
			require.Equal(t, tt.level, hook.LastEntry().Level)
			require.Equal(t, fmt.Sprintf("%#x", pqkeys.ClientPubkey(xmss)), hook.LastEntry().Data["addPubkey"])
		})
	}
}

// testPQRegistration returns the registration of the validator `pubkey` of index `index` for the local key of name
// `local`, as `registry` holds it.
func testPQRegistration(t *testing.T, registry *pqkeys.Registry, index primitives.ValidatorIndex, pubkey, local [fieldparams.BLSPubkeyLength]byte) *iface.ValidatorPQRegistration {
	xmss, ok := registry.XMSSPubkey(local)
	require.Equal(t, true, ok)

	keys, ok := registry.Keys(local)
	require.Equal(t, true, ok)

	return &iface.ValidatorPQRegistration{Index: index, BLSPubkey: pubkey, XMSSPubkey: xmss, VRFRoot: keys.VRFRoot}
}

func TestIsPQRegistrationSlot(t *testing.T) {
	setPQRegistrationForks(t, 1, 3)
	slotsPerEpoch := params.BeaconConfig().SlotsPerEpoch

	require.Equal(t, false, isPQRegistrationSlot(slotsPerEpoch-1))
	require.Equal(t, true, isPQRegistrationSlot(slotsPerEpoch))
	require.Equal(t, true, isPQRegistrationSlot(3*slotsPerEpoch-1))
	require.Equal(t, false, isPQRegistrationSlot(3*slotsPerEpoch))
}

// loadedTestPQRegistry returns a registry holding the post-quantum keys of two accounts of a zero seed.
func loadedTestPQRegistry(t *testing.T) *pqkeys.Registry {
	registry := pqkeys.NewRegistry(pqkeys.Config{
		Seed:       make([]byte, 32),
		Accounts:   pqkeys.Range{First: 0, Last: 1},
		ChainID:    1,
		XMSSLeaves: pqkeys.Range{Last: 1},
		VRFSlots:   pqkeys.Range{Last: 1},
	})
	require.NoError(t, registry.Load(t.Context()))

	return registry
}
