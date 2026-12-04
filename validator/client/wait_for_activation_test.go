package client

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/assert"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	validatormock "github.com/OffchainLabs/prysm/v7/testing/validator-mock"
	walletMock "github.com/OffchainLabs/prysm/v7/validator/accounts/testing"
	"github.com/OffchainLabs/prysm/v7/validator/keymanager/derived"
	constant "github.com/OffchainLabs/prysm/v7/validator/testing"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"
	logTest "github.com/sirupsen/logrus/hooks/test"
	"github.com/tyler-smith/go-bip39"
	util "github.com/wealdtech/go-eth2-util"
	"go.uber.org/mock/gomock"
)

func TestWaitActivation_Exiting_OK(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()
	validatorClient := validatormock.NewMockValidatorClient(ctrl)
	chainClient := validatormock.NewMockChainClient(ctrl)
	kp := randKeypair(t)
	v := validator{
		validatorClient:        validatorClient,
		km:                     newMockKeymanager(t, kp),
		chainClient:            chainClient,
		accountsChangedChannel: make(chan [][fieldparams.BLSPubkeyLength]byte, 1),
	}
	ctx := t.Context()
	resp := generateMultipleValidatorStatusResponse([][]byte{kp.pub[:]})
	resp.Statuses[0].Status = ethpb.ValidatorStatus_EXITING
	validatorClient.EXPECT().MultipleValidatorStatus(
		gomock.Any(),
		&ethpb.MultipleValidatorStatusRequest{
			PublicKeys: [][]byte{kp.pub[:]},
		},
	).Return(resp, nil)

	require.NoError(t, v.WaitForActivation(ctx))
	require.Equal(t, 1, len(v.pubkeyToStatus))
}

func TestWaitForActivation_RefetchKeys(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.MainnetConfig()
	cfg.ConfigName = "test"
	cfg.SlotDurationMilliseconds = 1000
	params.OverrideBeaconConfig(cfg)
	hook := logTest.NewGlobal()
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()
	validatorClient := validatormock.NewMockValidatorClient(ctrl)
	chainClient := validatormock.NewMockChainClient(ctrl)

	kp := randKeypair(t)
	km := newMockKeymanager(t)

	v := validator{
		validatorClient: validatorClient,
		km:              km,
		chainClient:     chainClient,
		pubkeyToStatus:  make(map[[48]byte]*validatorStatus),
	}
	resp := generateMultipleValidatorStatusResponse([][]byte{kp.pub[:]})
	resp.Statuses[0].Status = ethpb.ValidatorStatus_ACTIVE

	validatorClient.EXPECT().MultipleValidatorStatus(
		gomock.Any(),
		&ethpb.MultipleValidatorStatusRequest{
			PublicKeys: [][]byte{kp.pub[:]},
		},
	).Return(resp, nil)

	accountChan := make(chan [][fieldparams.BLSPubkeyLength]byte, 1)
	sub := km.SubscribeAccountChanges(accountChan)
	defer func() {
		sub.Unsubscribe()
		close(accountChan)
	}()
	v.accountsChangedChannel = accountChan
	// update the accounts from 0 to 1 after a delay
	go func() {
		time.Sleep(1 * time.Second)
		require.NoError(t, km.add(kp))
		km.SimulateAccountChanges([][48]byte{kp.pub})
	}()
	assert.NoError(t, v.WaitForActivation(t.Context()), "Could not wait for activation")
	assert.LogsContain(t, hook, msgNoKeysFetched)
	assert.LogsContain(t, hook, "Validator activated")
}

// quarantineTestValidator wires a validator with the given keymanager and a
// subscribed accounts-changed channel, for doppelganger quarantine tests.
func quarantineTestValidator(t *testing.T, ctrl *gomock.Controller, km *mockKeymanager) (*validator, *validatormock.MockValidatorClient) {
	client := validatormock.NewMockValidatorClient(ctrl)
	v := &validator{
		validatorClient: client,
		km:              km,
		pubkeyToStatus:  make(map[[48]byte]*validatorStatus),
	}
	accountChan := make(chan [][fieldparams.BLSPubkeyLength]byte, 1)
	sub := km.SubscribeAccountChanges(accountChan)
	t.Cleanup(func() {
		sub.Unsubscribe()
		close(accountChan)
	})
	v.accountsChangedChannel = accountChan
	return v, client
}

// allActiveStatuses answers a status request marking every requested key ACTIVE.
func allActiveStatuses(_ context.Context, req *ethpb.MultipleValidatorStatusRequest) (*ethpb.MultipleValidatorStatusResponse, error) {
	resp := generateMultipleValidatorStatusResponse(req.PublicKeys)
	for i := range resp.Statuses {
		resp.Statuses[i].Status = ethpb.ValidatorStatus_ACTIVE
	}
	return resp, nil
}

// allUnknownStatuses answers a status request marking every requested key UNKNOWN.
func allUnknownStatuses(_ context.Context, req *ethpb.MultipleValidatorStatusRequest) (*ethpb.MultipleValidatorStatusResponse, error) {
	return generateMultipleValidatorStatusResponse(req.PublicKeys), nil
}

func TestWaitForActivation_DoppelGangerQuarantine(t *testing.T) {
	t.Run("keys present at boot are not quarantined", func(t *testing.T) {
		enableDoppelGanger(t)
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()
		kp := randKeypair(t)
		v, client := quarantineTestValidator(t, ctrl, newMockKeymanager(t, kp))
		client.EXPECT().MultipleValidatorStatus(gomock.Any(), gomock.Any()).DoAndReturn(allActiveStatuses)

		// The initial call leaves boot keys for the startup check to vet.
		require.NoError(t, v.WaitForActivation(t.Context()))
		assert.Equal(t, false, v.isDoppelGangerPending(kp.pub))
	})

	t.Run("a key imported while waiting with no validating keys is quarantined", func(t *testing.T) {
		enableDoppelGanger(t)
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()
		kp := randKeypair(t)
		km := newMockKeymanager(t)
		v, client := quarantineTestValidator(t, ctrl, km)
		client.EXPECT().MultipleValidatorStatus(gomock.Any(), gomock.Any()).DoAndReturn(allActiveStatuses)

		// The import lands while WaitForActivation is blocked on the accounts
		// channel: this path bypasses HandleKeyReload entirely.
		go func() {
			time.Sleep(100 * time.Millisecond)
			require.NoError(t, km.add(kp))
			km.SimulateAccountChanges([][48]byte{kp.pub})
		}()
		require.NoError(t, v.WaitForActivation(t.Context()))
		assert.Equal(t, true, v.isDoppelGangerPending(kp.pub))
	})

	t.Run("a key imported during the connection-retry wait is quarantined", func(t *testing.T) {
		enableDoppelGanger(t)
		params.SetupTestConfigCleanup(t)
		cfg := params.MainnetConfig().Copy()
		cfg.SlotDurationMilliseconds = 50
		params.OverrideBeaconConfig(cfg)
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()
		kp := randKeypair(t)
		late := randKeypair(t)
		km := newMockKeymanager(t)
		v, client := quarantineTestValidator(t, ctrl, km)
		monitor, healthy := testHealthMonitor(t)
		v.healthMonitor = monitor
		monitor.Start()

		// A status failure sends the accounts-changed entry into its retry wait;
		// the retry's fetch is the first to ever see the late key, so it must
		// inherit the entry's accounts-changed origin to quarantine it.
		gomock.InOrder(
			client.EXPECT().MultipleValidatorStatus(gomock.Any(), gomock.Any()).Return(nil, errors.New("connection refused")),
			client.EXPECT().MultipleValidatorStatus(gomock.Any(), gomock.Any()).DoAndReturn(allActiveStatuses),
		)

		go func() {
			time.Sleep(100 * time.Millisecond)
			require.NoError(t, km.add(kp))
			km.SimulateAccountChanges([][48]byte{kp.pub})
			time.Sleep(100 * time.Millisecond) // the retry is now blocked on the health monitor
			require.NoError(t, km.add(late))
			healthy.Store(true)
		}()
		require.NoError(t, v.WaitForActivation(t.Context()))
		assert.Equal(t, true, v.isDoppelGangerPending(kp.pub))
		assert.Equal(t, true, v.isDoppelGangerPending(late.pub))
	})

	t.Run("a key imported during the next-epoch wait is quarantined", func(t *testing.T) {
		enableDoppelGanger(t)
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()
		kp := randKeypair(t)
		late := randKeypair(t)
		km := newMockKeymanager(t, kp)
		v, client := quarantineTestValidator(t, ctrl, km)
		v.genesisTime = time.Now() // a full epoch until the next one, so only the import ends the wait

		// An inactive key sends the loop into its next-epoch wait; the import
		// cuts that wait short and must count as an accounts change.
		gomock.InOrder(
			client.EXPECT().MultipleValidatorStatus(gomock.Any(), gomock.Any()).DoAndReturn(allUnknownStatuses),
			client.EXPECT().MultipleValidatorStatus(gomock.Any(), gomock.Any()).DoAndReturn(allActiveStatuses),
		)

		go func() {
			time.Sleep(100 * time.Millisecond)
			require.NoError(t, km.add(late))
			km.SimulateAccountChanges([][48]byte{kp.pub, late.pub})
		}()
		require.NoError(t, v.WaitForActivation(t.Context()))
		assert.Equal(t, true, v.isDoppelGangerPending(late.pub))
	})
}

func TestWaitForActivation_AccountsChanged(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	hook := logTest.NewGlobal()
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()
	t.Run("Imported keymanager", func(t *testing.T) {
		inactive := randKeypair(t)
		active := randKeypair(t)
		km := newMockKeymanager(t, inactive)
		validatorClient := validatormock.NewMockValidatorClient(ctrl)
		chainClient := validatormock.NewMockChainClient(ctrl)
		ch := make(chan [][fieldparams.BLSPubkeyLength]byte, 1)
		v := validator{
			validatorClient:        validatorClient,
			km:                     km,
			genesisTime:            time.Unix(1, 0),
			chainClient:            chainClient,
			pubkeyToStatus:         make(map[[48]byte]*validatorStatus),
			accountsChangedChannel: ch,
			accountChangedSub:      km.SubscribeAccountChanges(ch),
		}
		defer func() {
			close(v.accountsChangedChannel)
			v.accountChangedSub.Unsubscribe()
		}()

		inactiveResp := generateMultipleValidatorStatusResponse([][]byte{inactive.pub[:]})
		inactiveResp.Statuses[0].Status = ethpb.ValidatorStatus_UNKNOWN_STATUS

		activeResp := generateMultipleValidatorStatusResponse([][]byte{inactive.pub[:], active.pub[:]})
		activeResp.Statuses[0].Status = ethpb.ValidatorStatus_UNKNOWN_STATUS
		activeResp.Statuses[1].Status = ethpb.ValidatorStatus_ACTIVE
		gomock.InOrder(
			validatorClient.EXPECT().MultipleValidatorStatus(
				gomock.Any(),
				&ethpb.MultipleValidatorStatusRequest{
					PublicKeys: [][]byte{inactive.pub[:]},
				},
			).Return(inactiveResp, nil).Do(func(arg0, arg1 any) {
				require.NoError(t, km.add(active))
				km.SimulateAccountChanges([][fieldparams.BLSPubkeyLength]byte{inactive.pub, active.pub})
			}),
			validatorClient.EXPECT().MultipleValidatorStatus(
				gomock.Any(),
				&ethpb.MultipleValidatorStatusRequest{
					PublicKeys: [][]byte{inactive.pub[:], active.pub[:]},
				},
			).Return(activeResp, nil))

		chainClient.EXPECT().ChainHead(
			gomock.Any(),
			gomock.Any(),
		).Return(
			&ethpb.ChainHead{HeadEpoch: 0},
			nil,
		).AnyTimes()
		assert.NoError(t, v.WaitForActivation(t.Context()))
		assert.LogsContain(t, hook, "Waiting for deposit to be observed by beacon node")
		assert.LogsContain(t, hook, "Validator activated")
	})

	t.Run("Derived keymanager", func(t *testing.T) {
		seed := bip39.NewSeed(constant.TestMnemonic, "")
		inactivePrivKey, err :=
			util.PrivateKeyFromSeedAndPath(seed, fmt.Sprintf(derived.ValidatingKeyDerivationPathTemplate, 0))
		require.NoError(t, err)
		var inactivePubKey [fieldparams.BLSPubkeyLength]byte
		copy(inactivePubKey[:], inactivePrivKey.PublicKey().Marshal())
		activePrivKey, err :=
			util.PrivateKeyFromSeedAndPath(seed, fmt.Sprintf(derived.ValidatingKeyDerivationPathTemplate, 1))
		require.NoError(t, err)
		var activePubKey [fieldparams.BLSPubkeyLength]byte
		copy(activePubKey[:], activePrivKey.PublicKey().Marshal())
		wallet := &walletMock.Wallet{
			Files:            make(map[string]map[string][]byte),
			AccountPasswords: make(map[string]string),
			WalletPassword:   "secretPassw0rd$1999",
		}
		ctx := t.Context()
		km, err := derived.NewKeymanager(ctx, &derived.SetupConfig{
			Wallet:           wallet,
			ListenForChanges: true,
		})
		require.NoError(t, err)
		err = km.RecoverAccountsFromMnemonic(ctx, constant.TestMnemonic, derived.DefaultMnemonicLanguage, "", 1)
		require.NoError(t, err)
		validatorClient := validatormock.NewMockValidatorClient(ctrl)
		chainClient := validatormock.NewMockChainClient(ctrl)
		v := validator{
			validatorClient: validatorClient,
			km:              km,
			genesisTime:     time.Unix(1, 0),
			chainClient:     chainClient,
			pubkeyToStatus:  make(map[[48]byte]*validatorStatus),
		}

		inactiveResp := generateMultipleValidatorStatusResponse([][]byte{inactivePubKey[:]})
		inactiveResp.Statuses[0].Status = ethpb.ValidatorStatus_UNKNOWN_STATUS

		activeResp := generateMultipleValidatorStatusResponse([][]byte{inactivePubKey[:], activePubKey[:]})
		activeResp.Statuses[0].Status = ethpb.ValidatorStatus_UNKNOWN_STATUS
		activeResp.Statuses[1].Status = ethpb.ValidatorStatus_ACTIVE
		channel := make(chan [][fieldparams.BLSPubkeyLength]byte, 1)
		km.SubscribeAccountChanges(channel)
		v.accountsChangedChannel = channel
		gomock.InOrder(
			validatorClient.EXPECT().MultipleValidatorStatus(
				gomock.Any(),
				&ethpb.MultipleValidatorStatusRequest{
					PublicKeys: [][]byte{inactivePubKey[:]},
				},
			).Return(inactiveResp, nil).Do(func(arg0, arg1 any) {
				err = km.RecoverAccountsFromMnemonic(ctx, constant.TestMnemonic, derived.DefaultMnemonicLanguage, "", 2)
				require.NoError(t, err)
				pks, err := km.FetchValidatingPublicKeys(ctx)
				require.NoError(t, err)
				require.DeepEqual(t, pks, [][fieldparams.BLSPubkeyLength]byte{inactivePubKey, activePubKey})
				channel <- [][fieldparams.BLSPubkeyLength]byte{inactivePubKey, activePubKey}
			}),
			validatorClient.EXPECT().MultipleValidatorStatus(
				gomock.Any(),
				&ethpb.MultipleValidatorStatusRequest{
					PublicKeys: [][]byte{inactivePubKey[:], activePubKey[:]},
				},
			).Return(activeResp, nil))

		chainClient.EXPECT().ChainHead(
			gomock.Any(),
			gomock.Any(),
		).Return(
			&ethpb.ChainHead{HeadEpoch: 0},
			nil,
		).AnyTimes()
		assert.NoError(t, v.WaitForActivation(t.Context()))
		assert.LogsContain(t, hook, "Waiting for deposit to be observed by beacon node")
		assert.LogsContain(t, hook, "Validator activated")
	})
}

func TestWaitForActivation_NextEpoch(t *testing.T) {
	t.Run("re-checks statuses once the next epoch starts", func(t *testing.T) {
		params.SetupTestConfigCleanup(t)
		cfg := params.MainnetConfig().Copy()
		cfg.SlotDurationMilliseconds = 50
		params.OverrideBeaconConfig(cfg)
		hook := logTest.NewGlobal()
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()
		validatorClient := validatormock.NewMockValidatorClient(ctrl)
		kp := randKeypair(t)
		// Start in the last slot of the epoch so the wait ends within a second.
		lastSlot := time.Duration(params.BeaconConfig().SlotsPerEpoch-1) * params.BeaconConfig().SlotDuration()
		v := &validator{
			validatorClient:        validatorClient,
			km:                     newMockKeymanager(t, kp),
			pubkeyToStatus:         make(map[[48]byte]*validatorStatus),
			accountsChangedChannel: make(chan [][fieldparams.BLSPubkeyLength]byte, 1),
			genesisTime:            time.Now().Add(-lastSlot),
		}
		gomock.InOrder(
			validatorClient.EXPECT().MultipleValidatorStatus(gomock.Any(), gomock.Any()).DoAndReturn(allUnknownStatuses),
			validatorClient.EXPECT().MultipleValidatorStatus(gomock.Any(), gomock.Any()).DoAndReturn(allActiveStatuses),
		)

		require.NoError(t, v.WaitForActivation(t.Context()))
		assert.LogsContain(t, hook, "Waiting until next epoch to check again")
		assert.LogsContain(t, hook, "Validator activated")
	})

	t.Run("returns the context error when cancelled mid-wait", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		validatorClient := validatormock.NewMockValidatorClient(ctrl)
		kp := randKeypair(t)
		v := &validator{
			validatorClient:        validatorClient,
			km:                     newMockKeymanager(t, kp),
			pubkeyToStatus:         make(map[[48]byte]*validatorStatus),
			accountsChangedChannel: make(chan [][fieldparams.BLSPubkeyLength]byte, 1),
			genesisTime:            time.Now(), // a full epoch until the next one, so only the cancel ends the wait
		}
		validatorClient.EXPECT().MultipleValidatorStatus(gomock.Any(), gomock.Any()).DoAndReturn(allUnknownStatuses)
		ctx, cancel := context.WithCancel(t.Context())
		time.AfterFunc(100*time.Millisecond, cancel)

		require.ErrorIs(t, v.WaitForActivation(ctx), context.Canceled)
	})
}

// An exited validator keeps its sync committee seat until the period ends, so a
// client left without any active key must still start and serve that duty.
func TestWaitForActivation_ExitedKeyWithSyncDuty(t *testing.T) {
	const exitedIdx = primitives.ValidatorIndex(42)
	indices := []primitives.ValidatorIndex{exitedIdx}

	exitedStatuses := func(_ context.Context, req *ethpb.MultipleValidatorStatusRequest) (*ethpb.MultipleValidatorStatusResponse, error) {
		resp := generateMultipleValidatorStatusResponse(req.PublicKeys)
		for i := range resp.Statuses {
			resp.Statuses[i].Status = ethpb.ValidatorStatus_EXITED
			resp.Indices[i] = exitedIdx
		}
		return resp, nil
	}

	// setup returns a validator whose only key has exited, at the given epoch.
	setup := func(t *testing.T, epoch primitives.Epoch) (*validator, *validatormock.MockValidatorClient, keypair) {
		params.SetupTestConfigCleanup(t)
		cfg := params.BeaconConfig().Copy()
		cfg.AltairForkEpoch = 0
		params.OverrideBeaconConfig(cfg)

		ctrl := gomock.NewController(t)
		client := validatormock.NewMockValidatorClient(ctrl)
		kp := randKeypair(t)
		sinceGenesis := time.Duration(uint64(epoch)*uint64(params.BeaconConfig().SlotsPerEpoch)) * params.BeaconConfig().SlotDuration()
		v := &validator{
			validatorClient:        client,
			km:                     newMockKeymanager(t, kp),
			pubkeyToStatus:         make(map[[48]byte]*validatorStatus),
			accountsChangedChannel: make(chan [][fieldparams.BLSPubkeyLength]byte, 1),
			genesisTime:            time.Now().Add(-sinceGenesis),
		}
		client.EXPECT().MultipleValidatorStatus(gomock.Any(), gomock.Any()).DoAndReturn(exitedStatuses)
		return v, client, kp
	}

	member := func(kp keypair) *ethpb.SyncCommitteeDutiesResponse {
		return &ethpb.SyncCommitteeDutiesResponse{
			Duties: []*ethpb.SyncCommitteeDuty{{Pubkey: kp.pub[:], ValidatorIndex: exitedIdx}},
		}
	}

	// waitBriefly runs WaitForActivation under a deadline far shorter than an
	// epoch: only a return that does not wait for the next epoch beats it.
	waitBriefly := func(t *testing.T, v *validator) error {
		ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
		defer cancel()
		return v.WaitForActivation(ctx)
	}

	t.Run("starts when an exited key sits in the current sync committee", func(t *testing.T) {
		hook := logTest.NewGlobal()
		v, client, kp := setup(t, 3)
		// Epochs 3 and 4 share a committee: a single request settles it.
		client.EXPECT().SyncCommitteeDuties(gomock.Any(), primitives.Epoch(3), indices).Return(member(kp), nil)

		require.NoError(t, waitBriefly(t, v))
		assert.LogsContain(t, hook, "still holds a sync committee duty")
	})

	t.Run("starts when an exited key joins the sync committee at the next epoch", func(t *testing.T) {
		// The last epoch of a period: the next epoch's committee is a different one,
		// and its first sync message is due in this epoch's last slot.
		last := params.BeaconConfig().EpochsPerSyncCommitteePeriod - 1
		v, client, kp := setup(t, last)
		client.EXPECT().SyncCommitteeDuties(gomock.Any(), last, indices).Return(&ethpb.SyncCommitteeDutiesResponse{}, nil)
		client.EXPECT().SyncCommitteeDuties(gomock.Any(), last+1, indices).Return(member(kp), nil)

		require.NoError(t, waitBriefly(t, v))
	})

	t.Run("a failed lookup for the current epoch does not skip the next one", func(t *testing.T) {
		last := params.BeaconConfig().EpochsPerSyncCommitteePeriod - 1
		v, client, kp := setup(t, last)
		client.EXPECT().SyncCommitteeDuties(gomock.Any(), last, indices).Return(nil, errors.New("unavailable"))
		client.EXPECT().SyncCommitteeDuties(gomock.Any(), last+1, indices).Return(member(kp), nil)

		require.NoError(t, waitBriefly(t, v))
	})

	t.Run("asks for the current epoch only one epoch short of the period boundary", func(t *testing.T) {
		// The next epoch still shares the committee: gomock fails the test on a
		// request for it.
		beforeLast := params.BeaconConfig().EpochsPerSyncCommitteePeriod - 2
		v, client, _ := setup(t, beforeLast)
		client.EXPECT().SyncCommitteeDuties(gomock.Any(), beforeLast, indices).Return(&ethpb.SyncCommitteeDutiesResponse{}, nil)

		require.ErrorIs(t, waitBriefly(t, v), context.DeadlineExceeded)
	})

	t.Run("keeps waiting when no exited key holds a sync duty", func(t *testing.T) {
		v, client, _ := setup(t, 3)
		client.EXPECT().SyncCommitteeDuties(gomock.Any(), primitives.Epoch(3), indices).Return(&ethpb.SyncCommitteeDutiesResponse{}, nil)

		require.ErrorIs(t, waitBriefly(t, v), context.DeadlineExceeded)
	})

	t.Run("keeps waiting when the sync duties cannot be fetched", func(t *testing.T) {
		hook := logTest.NewGlobal()
		v, client, _ := setup(t, 3)
		client.EXPECT().SyncCommitteeDuties(gomock.Any(), primitives.Epoch(3), indices).Return(nil, errors.New("unimplemented"))

		require.ErrorIs(t, waitBriefly(t, v), context.DeadlineExceeded)
		// Said out loud, at a level shown by default: a duty may be going unserved.
		warned := false
		for _, entry := range hook.AllEntries() {
			if entry.Message == "Could not check the sync committee duties of exited validators" {
				warned = entry.Level == logrus.WarnLevel
			}
		}
		assert.Equal(t, true, warned, "Expected a warning about the failed lookup")
	})

	t.Run("does not look for sync duties before Altair", func(t *testing.T) {
		v, _, _ := setup(t, 3)
		cfg := params.BeaconConfig().Copy()
		cfg.AltairForkEpoch = 4
		params.OverrideBeaconConfig(cfg)

		// No SyncCommitteeDuties expectation: gomock fails the test on a request.
		require.ErrorIs(t, waitBriefly(t, v), context.DeadlineExceeded)
	})

	t.Run("looks for sync duties from the Altair fork epoch on", func(t *testing.T) {
		v, client, kp := setup(t, 3)
		cfg := params.BeaconConfig().Copy()
		cfg.AltairForkEpoch = 3
		params.OverrideBeaconConfig(cfg)
		client.EXPECT().SyncCommitteeDuties(gomock.Any(), primitives.Epoch(3), indices).Return(member(kp), nil)

		require.NoError(t, waitBriefly(t, v))
	})
}

func TestWaitForActivation_AttemptsReconnectionOnFailure(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.MainnetConfig()
	cfg.ConfigName = "test"
	cfg.SlotDurationMilliseconds = 50
	params.OverrideBeaconConfig(cfg)

	// reconnectionTestValidator wires a validator whose first status call fails
	// and whose second reports an active key; its health monitor is not started.
	reconnectionTestValidator := func(t *testing.T) (*validator, *atomic.Bool) {
		ctrl := gomock.NewController(t)
		validatorClient := validatormock.NewMockValidatorClient(ctrl)
		chainClient := validatormock.NewMockChainClient(ctrl)
		kp := randKeypair(t)
		monitor, healthy := testHealthMonitor(t)
		v := &validator{
			validatorClient:        validatorClient,
			km:                     newMockKeymanager(t, kp),
			chainClient:            chainClient,
			pubkeyToStatus:         make(map[[48]byte]*validatorStatus),
			accountsChangedChannel: make(chan [][fieldparams.BLSPubkeyLength]byte, 1),
			healthMonitor:          monitor,
		}
		active := randKeypair(t)
		activeResp := generateMultipleValidatorStatusResponse([][]byte{active.pub[:]})
		activeResp.Statuses[0].Status = ethpb.ValidatorStatus_ACTIVE
		gomock.InOrder(
			validatorClient.EXPECT().MultipleValidatorStatus(
				gomock.Any(),
				gomock.Any(),
			).Return(nil, errors.New("some random connection error")),
			validatorClient.EXPECT().MultipleValidatorStatus(
				gomock.Any(),
				gomock.Any(),
			).Return(activeResp, nil))
		chainClient.EXPECT().ChainHead(
			gomock.Any(),
			gomock.Any(),
		).Return(
			&ethpb.ChainHead{HeadEpoch: 0},
			nil,
		).AnyTimes()
		return v, healthy
	}

	t.Run("retries once a probe reports the beacon node healthy", func(t *testing.T) {
		v, healthy := reconnectionTestValidator(t)
		healthy.Store(true)
		v.healthMonitor.Start()
		assert.NoError(t, v.WaitForActivation(t.Context()))
	})

	t.Run("retry blocks until a probe reports the beacon node healthy", func(t *testing.T) {
		hook := logTest.NewGlobal()
		v, healthy := reconnectionTestValidator(t)
		v.healthMonitor.Start()
		flipped := make(chan time.Time, 1)
		go func() {
			time.Sleep(200 * time.Millisecond)
			healthy.Store(true)
			flipped <- time.Now()
		}()
		assert.NoError(t, v.WaitForActivation(t.Context()))
		assert.Equal(t, false, time.Now().Before(<-flipped), "retry completed before the monitor became healthy")
		assert.LogsContain(t, hook, "Beacon node still unhealthy, waiting before retrying")
	})

	t.Run("returns the context error instead of waiting when the context is cancelled", func(t *testing.T) {
		hook := logTest.NewGlobal()
		ctrl := gomock.NewController(t)
		validatorClient := validatormock.NewMockValidatorClient(ctrl)
		kp := randKeypair(t)
		v := &validator{
			validatorClient:        validatorClient,
			km:                     newMockKeymanager(t, kp),
			pubkeyToStatus:         make(map[[48]byte]*validatorStatus),
			accountsChangedChannel: make(chan [][fieldparams.BLSPubkeyLength]byte, 1),
		}
		ctx, cancel := context.WithCancel(t.Context())
		validatorClient.EXPECT().MultipleValidatorStatus(gomock.Any(), gomock.Any()).DoAndReturn(
			func(context.Context, *ethpb.MultipleValidatorStatusRequest) (*ethpb.MultipleValidatorStatusResponse, error) {
				cancel()
				return nil, context.Canceled
			})

		require.ErrorIs(t, v.WaitForActivation(ctx), context.Canceled)
		assert.LogsDoNotContain(t, hook, "Connection broken while waiting for activation")
	})
}
