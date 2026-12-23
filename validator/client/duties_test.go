package client

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	eventClient "github.com/OffchainLabs/prysm/v7/api/client/event"
	"github.com/OffchainLabs/prysm/v7/api/server/structs"
	"github.com/OffchainLabs/prysm/v7/async/event"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/assert"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
	validatormock "github.com/OffchainLabs/prysm/v7/testing/validator-mock"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"github.com/OffchainLabs/prysm/v7/validator/client/iface"
	logTest "github.com/sirupsen/logrus/hooks/test"
	"go.uber.org/mock/gomock"
	"google.golang.org/protobuf/types/known/emptypb"
)

func TestUpdateDuties_ReturnsError(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.GloasForkEpoch = cfg.FarFutureEpoch
	params.OverrideBeaconConfig(cfg)

	ctrl := gomock.NewController(t)
	defer ctrl.Finish()
	client := validatormock.NewMockValidatorClient(ctrl)

	kp := randKeypair(t)
	v := validator{
		validatorClient: client,
		km:              newMockKeymanager(t, kp),
		duties:          testDutyStore(&ethpb.ValidatorDuty{CommitteeIndex: 1}),
		pubkeyToStatus: map[pubkey]*validatorStatus{
			kp.pub: {publicKey: kp.pub[:], status: &ethpb.ValidatorStatusResponse{Status: ethpb.ValidatorStatus_ACTIVE}},
		},
	}

	expected := errors.New("bad")

	client.EXPECT().Duties(
		gomock.Any(),
		gomock.Any(),
	).Return(nil, expected)

	assert.ErrorContains(t, expected.Error(), v.UpdateDuties(t.Context()))
	assert.Equal(t, true, v.duties.isInitialized(), "Existing assignments should be preserved across transient errors")
}

func TestUpdateDuties_OK(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.GloasForkEpoch = cfg.FarFutureEpoch
	params.OverrideBeaconConfig(cfg)

	ctrl := gomock.NewController(t)
	defer ctrl.Finish()
	client := validatormock.NewMockValidatorClient(ctrl)

	resp := &ethpb.ValidatorDutiesContainer{
		CurrentEpochDuties: []*ethpb.ValidatorDuty{
			{
				AttesterSlot:    params.BeaconConfig().SlotsPerEpoch,
				ValidatorIndex:  200,
				CommitteeIndex:  100,
				CommitteeLength: 4,
				PublicKey:       []byte("testPubKey_1"),
				ProposerSlots:   []primitives.Slot{params.BeaconConfig().SlotsPerEpoch + 1},
				Status:          ethpb.ValidatorStatus_ACTIVE,
			},
		},
	}
	kp := randKeypair(t)
	v := validator{
		km:              newMockKeymanager(t, kp),
		validatorClient: client,
		duties:          &dutyStore{},
		pubkeyToStatus: map[pubkey]*validatorStatus{
			kp.pub: {publicKey: kp.pub[:], status: &ethpb.ValidatorStatusResponse{Status: ethpb.ValidatorStatus_ACTIVE}},
		},
	}
	// A canned proof lets the subnet subscription of the attester duty go through.
	v.aggSelector = &stubAggregatorSelector{proofs: map[pubkey][]byte{
		bytesutil.ToBytes48([]byte("testPubKey_1")): []byte("proof"),
	}}
	client.EXPECT().Duties(
		gomock.Any(),
		gomock.Any(),
	).Return(resp, nil)

	var wg sync.WaitGroup
	wg.Add(1)

	client.EXPECT().SubscribeCommitteeSubnets(
		gomock.Any(),
		gomock.Any(),
	).DoAndReturn(func(_ context.Context, _ *ethpb.CommitteeSubnetsSubscribeRequest) (*emptypb.Empty, error) {
		wg.Done()
		return nil, nil
	})

	require.NoError(t, v.UpdateDuties(t.Context()), "Could not update assignments")

	util.WaitTimeout(&wg, 2*time.Second)

	snap := v.duties.snapshot()
	require.Equal(t, 1, snap.currentDutyCount(), "Expected one duty")
	var gotDuty *ethpb.ValidatorDuty
	for _, d := range snap.currentDuties() {
		gotDuty = d
	}
	assert.Equal(t, params.BeaconConfig().SlotsPerEpoch+1, gotDuty.ProposerSlots[0], "Unexpected validator assignments")
	assert.Equal(t, params.BeaconConfig().SlotsPerEpoch, gotDuty.AttesterSlot, "Unexpected validator assignments")
	assert.Equal(t, resp.CurrentEpochDuties[0].CommitteeIndex, gotDuty.CommitteeIndex, "Unexpected validator assignments")
	assert.Equal(t, resp.CurrentEpochDuties[0].ValidatorIndex, gotDuty.ValidatorIndex, "Unexpected validator assignments")
}

func TestUpdateDuties_OK_FilterBlacklistedPublicKeys(t *testing.T) {
	hook := logTest.NewGlobal()
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()
	client := validatormock.NewMockValidatorClient(ctrl)

	numValidators := 10
	km := genMockKeymanager(t, numValidators)
	blacklistedPublicKeys := make(map[[fieldparams.BLSPubkeyLength]byte]bool)
	for _, k := range km.keys {
		blacklistedPublicKeys[k] = true
	}
	v := validator{
		km:                 km,
		validatorClient:    client,
		blacklistedPubkeys: blacklistedPublicKeys,
		duties:             &dutyStore{},
	}
	v.aggSelector = testLocalSelector(t, &v)

	// Every key is blacklisted, so no duty request is made at all (the mock
	// would fail the test on an unexpected call) and the store is known-empty.
	require.NoError(t, v.UpdateDuties(t.Context()), "Could not update assignments")
	require.Equal(t, true, v.duties.isInitialized())
	assert.Equal(t, 0, v.duties.snapshot().currentDutyCount())

	for range blacklistedPublicKeys {
		assert.LogsContain(t, hook, "Not including slashable public key")
	}
}

func TestUpdateDuties_AllValidatorsExited(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.GloasForkEpoch = cfg.FarFutureEpoch
	params.OverrideBeaconConfig(cfg)

	ctrl := gomock.NewController(t)
	defer ctrl.Finish()
	client := validatormock.NewMockValidatorClient(ctrl)

	resp := &ethpb.ValidatorDutiesContainer{
		CurrentEpochDuties: []*ethpb.ValidatorDuty{
			{
				AttesterSlot:    params.BeaconConfig().SlotsPerEpoch,
				ValidatorIndex:  200,
				CommitteeIndex:  100,
				CommitteeLength: 4,
				PublicKey:       []byte("testPubKey_1"),
				ProposerSlots:   []primitives.Slot{params.BeaconConfig().SlotsPerEpoch + 1},
				Status:          ethpb.ValidatorStatus_EXITED,
			},
			{
				AttesterSlot:    params.BeaconConfig().SlotsPerEpoch,
				ValidatorIndex:  201,
				CommitteeIndex:  101,
				CommitteeLength: 4,
				PublicKey:       []byte("testPubKey_2"),
				ProposerSlots:   []primitives.Slot{params.BeaconConfig().SlotsPerEpoch + 1},
				Status:          ethpb.ValidatorStatus_EXITED,
			},
		},
	}
	kp := randKeypair(t)
	v := validator{
		km:              newMockKeymanager(t, kp),
		validatorClient: client,
		duties:          &dutyStore{},
		pubkeyToStatus: map[pubkey]*validatorStatus{
			kp.pub: {publicKey: kp.pub[:], status: &ethpb.ValidatorStatusResponse{Status: ethpb.ValidatorStatus_ACTIVE}},
		},
	}
	client.EXPECT().Duties(
		gomock.Any(),
		gomock.Any(),
	).Return(resp, nil)

	err := v.UpdateDuties(t.Context())
	require.ErrorContains(t, ErrValidatorsAllExited.Error(), err)

}

func TestUpdateDuties_PreGloasRetainsExitedSyncCommitteeKey(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.GloasForkEpoch = cfg.FarFutureEpoch
	params.OverrideBeaconConfig(cfg)

	ctrl := gomock.NewController(t)
	client := validatormock.NewMockValidatorClient(ctrl)
	kp := randKeypair(t)
	v := validator{
		km:              newMockKeymanager(t, kp),
		validatorClient: client,
		duties:          &dutyStore{},
		pubkeyToStatus: map[pubkey]*validatorStatus{
			kp.pub: {
				publicKey: kp.pub[:],
				status:    &ethpb.ValidatorStatusResponse{Status: ethpb.ValidatorStatus_EXITED},
				index:     42,
			},
		},
		aggSelector: &stubAggregatorSelector{proofs: make(map[pubkey][]byte)},
	}

	resp := &ethpb.ValidatorDutiesContainer{
		CurrentEpochDuties: []*ethpb.ValidatorDuty{{
			PublicKey:       kp.pub[:],
			ValidatorIndex:  42,
			Status:          ethpb.ValidatorStatus_EXITED,
			IsSyncCommittee: true,
		}},
	}
	client.EXPECT().Duties(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, req *ethpb.DutiesRequest) (*ethpb.ValidatorDutiesContainer, error) {
			require.DeepEqual(t, [][]byte{kp.pub[:]}, req.PublicKeys)
			return resp, nil
		},
	)

	// No attester assignment, so no attestation subnet to subscribe to.
	expectNoSubnetSubscription(t, client)

	require.NoError(t, v.UpdateDuties(t.Context()))

	roles, err := v.RolesAt(t.Context(), 1)
	require.NoError(t, err)
	require.Equal(t, 2, len(roles[kp.pub]))
	assert.Equal(t, roleSyncCommittee, roles[kp.pub][0])
	assert.Equal(t, roleSyncCommitteeAggregator, roles[kp.pub][1])
}

func TestUpdateDuties_PostGloasRetainsExitedSyncCommitteeKey(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.AltairForkEpoch = 0
	cfg.FuluForkEpoch = 0
	cfg.GloasForkEpoch = 0
	params.OverrideBeaconConfig(cfg)

	ctrl := gomock.NewController(t)
	client := validatormock.NewMockValidatorClient(ctrl)
	kp := randKeypair(t)
	v := validator{
		km:              newMockKeymanager(t, kp),
		validatorClient: client,
		duties:          &dutyStore{},
		genesisTime:     time.Now(),
		pubkeyToStatus: map[pubkey]*validatorStatus{
			kp.pub: {
				publicKey: kp.pub[:],
				status:    &ethpb.ValidatorStatusResponse{Status: ethpb.ValidatorStatus_EXITED},
				index:     42,
			},
		},
		aggSelector: &stubAggregatorSelector{proofs: make(map[pubkey][]byte)},
	}

	// The exited key has no attester assignment, only its sync committee seat.
	exited := []primitives.ValidatorIndex{42}
	client.EXPECT().AttesterDuties(gomock.Any(), gomock.Any(), exited).Return(
		&ethpb.AttesterDutiesResponse{DependentRoot: make([]byte, 32)}, nil)
	client.EXPECT().ProposerDuties(gomock.Any(), gomock.Any()).Return(
		&ethpb.ProposerDutiesResponse{DependentRoot: make([]byte, 32)}, nil)
	client.EXPECT().SyncCommitteeDuties(gomock.Any(), gomock.Any(), exited).Return(
		&ethpb.SyncCommitteeDutiesResponse{
			Duties: []*ethpb.SyncCommitteeDuty{{Pubkey: kp.pub[:], ValidatorIndex: 42}},
		}, nil)
	client.EXPECT().PTCDuties(gomock.Any(), gomock.Any(), exited).Return(&ethpb.PTCDutiesResponse{}, nil)

	// No attester assignment, so no attestation subnet to subscribe to.
	expectNoSubnetSubscription(t, client)

	require.NoError(t, v.UpdateDuties(t.Context()))

	roles, err := v.RolesAt(t.Context(), 1)
	require.NoError(t, err)
	require.Equal(t, 2, len(roles[kp.pub]))
	assert.Equal(t, roleSyncCommittee, roles[kp.pub][0])
	assert.Equal(t, roleSyncCommitteeAggregator, roles[kp.pub][1])
}

func TestUpdateDuties_Distributed(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()
	client := validatormock.NewMockValidatorClient(ctrl)

	// Start of third epoch.
	slot := 2 * params.BeaconConfig().SlotsPerEpoch
	keys := randKeypair(t)
	resp := &ethpb.ValidatorDutiesContainer{
		CurrentEpochDuties: []*ethpb.ValidatorDuty{
			{
				AttesterSlot:   slot, // First slot in epoch.
				ValidatorIndex: 200,
				CommitteeIndex: 100,
				PublicKey:      keys.pub[:],
				Status:         ethpb.ValidatorStatus_ACTIVE,
			},
		},
		NextEpochDuties: []*ethpb.ValidatorDuty{
			{
				AttesterSlot:   slot + params.BeaconConfig().SlotsPerEpoch, // First slot in next epoch.
				ValidatorIndex: 200,
				CommitteeIndex: 100,
				PublicKey:      keys.pub[:],
				Status:         ethpb.ValidatorStatus_ACTIVE,
			},
		},
	}

	secsPerSlot := params.BeaconConfig().SecondsPerSlot
	genesis := time.Now().Add(-time.Duration(uint64(slot)*secsPerSlot) * time.Second)

	v := validator{
		km:              newMockKeymanager(t, keys),
		validatorClient: client,
		distributed:     true,
		duties:          &dutyStore{},
		genesisTime:     genesis,
		pubkeyToStatus: map[[fieldparams.BLSPubkeyLength]byte]*validatorStatus{
			keys.pub: {
				publicKey: keys.pub[:],
				status:    &ethpb.ValidatorStatusResponse{Status: ethpb.ValidatorStatus_ACTIVE},
				index:     200,
			},
		},
	}
	v.aggSelector = newDistributedSelector(&v)

	sigDomain := make([]byte, 32)

	client.EXPECT().Duties(
		gomock.Any(),
		gomock.Any(),
	).Return(resp, nil)

	client.EXPECT().DomainData(
		gomock.Any(), // ctx
		gomock.Any(), // epoch
	).Return(
		&ethpb.DomainResponse{SignatureDomain: sigDomain},
		nil, /*err*/
	)

	client.EXPECT().AggregatedSelections(
		gomock.Any(),
		gomock.Any(),
	).Return(
		[]iface.BeaconCommitteeSelection{
			{
				SelectionProof: make([]byte, 32),
				Slot:           slot,
				ValidatorIndex: 200,
			},
		},
		nil,
	)

	var wg sync.WaitGroup
	wg.Add(1)

	client.EXPECT().SubscribeCommitteeSubnets(
		gomock.Any(),
		gomock.Any(),
	).DoAndReturn(func(_ context.Context, _ *ethpb.CommitteeSubnetsSubscribeRequest) (*emptypb.Empty, error) {
		wg.Done()
		return nil, nil
	})

	require.NoError(t, v.UpdateDuties(t.Context()), "Could not update assignments")
	util.WaitTimeout(&wg, 2*time.Second)
	dvProvider, ok := v.aggSelector.(*distributedSelector)
	require.Equal(t, true, ok)
	require.Equal(t, 1, len(dvProvider.attSelections))
}

func TestValidator_CheckDependentRoots(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.GloasForkEpoch = cfg.FarFutureEpoch
	params.OverrideBeaconConfig(cfg)

	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	ctx := t.Context()
	client := validatormock.NewMockValidatorClient(ctrl)

	dutiesContainer := &ethpb.ValidatorDutiesContainer{
		CurrentEpochDuties: []*ethpb.ValidatorDuty{
			{
				AttesterSlot:    params.BeaconConfig().SlotsPerEpoch,
				ValidatorIndex:  200,
				CommitteeIndex:  100,
				CommitteeLength: 4,
				PublicKey:       []byte("testPubKey_1"),
				ProposerSlots:   []primitives.Slot{params.BeaconConfig().SlotsPerEpoch + 1},
			},
		},
		PrevDependentRoot: bytesutil.PadTo([]byte{0x01, 0x02, 0x03}, fieldparams.RootLength),
		CurrDependentRoot: bytesutil.PadTo([]byte{0x04, 0x05, 0x06}, fieldparams.RootLength),
	}
	ds := &dutyStore{}
	{
		var data dutyStoreData
		data.setFromContainer(dutiesContainer)
		ds.write(data)
	}
	kp := randKeypair(t)
	v := &validator{
		km:              newMockKeymanager(t, kp),
		validatorClient: client,
		pubkeyToStatus:  activeStatusFor(kp),
		duties:          ds,
	}
	v.aggSelector = testLocalSelector(t, v)

	t.Run("dependent root missing", func(t *testing.T) {
		err := v.checkDependentRoots(ctx, "", "")
		require.ErrorContains(t, "dependent root missing from head event", err)
	})

	t.Run("invalid previous duty dependent root", func(t *testing.T) {
		head := &structs.HeadEvent{
			PreviousDutyDependentRoot: "invalid_hex",
			CurrentDutyDependentRoot:  "0x0405060000000000000000000000000000000000000000000000000000000000",
		}
		err := v.checkDependentRoots(ctx, head.PreviousDutyDependentRoot, head.CurrentDutyDependentRoot)
		require.ErrorContains(t, "failed to decode previous duty dependent root", err)
	})

	t.Run("invalid current duty dependent root", func(t *testing.T) {
		head := &structs.HeadEvent{
			PreviousDutyDependentRoot: "0x0102030000000000000000000000000000000000000000000000000000000000",
			CurrentDutyDependentRoot:  "invalid_hex",
		}
		err := v.checkDependentRoots(ctx, head.PreviousDutyDependentRoot, head.CurrentDutyDependentRoot)
		require.ErrorContains(t, "failed to decode current duty dependent root", err)
	})

	t.Run("update duties for previous root mismatch", func(t *testing.T) {
		head := &structs.HeadEvent{
			PreviousDutyDependentRoot: "0xe3f7a1b2c489d56f03a6b8d9c7e1fa2456bb09f3de42a67c8910fc3e7a5d4b12",
			CurrentDutyDependentRoot:  "0xe3f7a1b2c489d56f03a6b8d9c7e1fa2456bb09f3de42a67c8910fc3e7a5d4b12",
		}
		client.EXPECT().SubscribeCommitteeSubnets(
			gomock.Any(),
			gomock.Any(),
		).DoAndReturn(func(_ context.Context, _ *ethpb.CommitteeSubnetsSubscribeRequest) (*emptypb.Empty, error) {
			return nil, nil
		}).AnyTimes()
		client.EXPECT().Duties(gomock.Any(), gomock.Any()).Return(dutiesContainer, nil)
		err := v.checkDependentRoots(ctx, head.PreviousDutyDependentRoot, head.CurrentDutyDependentRoot)
		require.NoError(t, err)
	})

	t.Run("update duties for current root mismatch", func(t *testing.T) {
		head := &structs.HeadEvent{
			PreviousDutyDependentRoot: "0x0102030000000000000000000000000000000000000000000000000000000000",
			CurrentDutyDependentRoot:  "0xe3f7a1b2c489d56f03a6b8d9c7e1fa2456bb09f3de42a67c8910fc3e7a5d4b12",
		}
		client.EXPECT().Duties(gomock.Any(), gomock.Any()).Return(dutiesContainer, nil)
		var wg sync.WaitGroup
		wg.Add(1)

		client.EXPECT().SubscribeCommitteeSubnets(
			gomock.Any(),
			gomock.Any(),
		).DoAndReturn(func(_ context.Context, _ *ethpb.CommitteeSubnetsSubscribeRequest) (*emptypb.Empty, error) {
			wg.Done()
			return nil, nil
		}).AnyTimes()
		err := v.checkDependentRoots(ctx, head.PreviousDutyDependentRoot, head.CurrentDutyDependentRoot)
		require.NoError(t, err)
		util.WaitTimeout(&wg, 2*time.Second)
	})
	t.Run("no updates needed", func(t *testing.T) {
		head := &structs.HeadEvent{
			PreviousDutyDependentRoot: "0x0102030000000000000000000000000000000000000000000000000000000000",
			CurrentDutyDependentRoot:  "0x0405060000000000000000000000000000000000000000000000000000000000",
		}
		curr, err := bytesutil.DecodeHexWithLength(head.CurrentDutyDependentRoot, fieldparams.RootLength)
		require.NoError(t, err)
		require.DeepEqual(t, curr, v.duties.currDependentRoot())
		require.NoError(t, v.checkDependentRoots(ctx, head.PreviousDutyDependentRoot, head.CurrentDutyDependentRoot))
	})
}

func TestProcessEvent_HeadV2(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.GloasForkEpoch = cfg.FarFutureEpoch
	params.OverrideBeaconConfig(cfg)

	ctrl := gomock.NewController(t)
	defer ctrl.Finish()
	ctx := t.Context()
	client := validatormock.NewMockValidatorClient(ctrl)

	dutiesContainer := &ethpb.ValidatorDutiesContainer{
		CurrentEpochDuties: []*ethpb.ValidatorDuty{{
			AttesterSlot:   params.BeaconConfig().SlotsPerEpoch,
			ValidatorIndex: 200,
			PublicKey:      []byte("testPubKey_1"),
		}},
		PrevDependentRoot: bytesutil.PadTo([]byte{0x01, 0x02, 0x03}, fieldparams.RootLength),
		CurrDependentRoot: bytesutil.PadTo([]byte{0x04, 0x05, 0x06}, fieldparams.RootLength),
	}
	ds := &dutyStore{}
	{
		var data dutyStoreData
		data.setFromContainer(dutiesContainer)
		ds.write(data)
	}
	kp := randKeypair(t)
	v := &validator{
		km:              newMockKeymanager(t, kp),
		validatorClient: client,
		pubkeyToStatus:  activeStatusFor(kp),
		duties:          ds,
		slotFeed:        &event.Feed{},
	}
	v.aggSelector = testLocalSelector(t, v)
	client.EXPECT().SubscribeCommitteeSubnets(gomock.Any(), gomock.Any()).
		Return(&emptypb.Empty{}, nil).AnyTimes()

	const divergent = "0xe3f7a1b2c489d56f03a6b8d9c7e1fa2456bb09f3de42a67c8910fc3e7a5d4b12"
	emit := func(d *structs.HeadEventV2Data) {
		data, err := json.Marshal(&structs.HeadEventV2{Version: "deneb", Data: d})
		require.NoError(t, err)
		v.ProcessEvent(ctx, &eventClient.Event{Type: eventClient.EventHeadV2, Data: data})
	}

	t.Run("refetches when current_epoch_dependent_root diverges", func(t *testing.T) {
		// Refetch returns the same container, so stored roots stay 0x010203/0x040506
		// for the later subtests. Exactly one Duties call expected.
		client.EXPECT().Duties(gomock.Any(), gomock.Any()).Return(dutiesContainer, nil)
		emit(&structs.HeadEventV2Data{
			Slot:                      "7",
			CurrentEpochDependentRoot: divergent,
			NextEpochDependentRoot:    divergent,
		})
		require.Equal(t, primitives.Slot(7), v.highestSlot())
	})

	t.Run("no refetch when roots match stored, idempotent on double-fire", func(t *testing.T) {
		// No Duties expectation: any refetch here fails the mock controller.
		matching := &structs.HeadEventV2Data{
			Slot:                      "8",
			CurrentEpochDependentRoot: "0x0102030000000000000000000000000000000000000000000000000000000000",
			NextEpochDependentRoot:    "0x0405060000000000000000000000000000000000000000000000000000000000",
		}
		emit(matching)
		emit(matching) // head_v2 may fire twice per slot (Gloas payload transition).
	})

	t.Run("zero-hash current_epoch_dependent_root short-circuits", func(t *testing.T) {
		emit(&structs.HeadEventV2Data{
			Slot:                      "9",
			CurrentEpochDependentRoot: "0x0000000000000000000000000000000000000000000000000000000000000000",
			NextEpochDependentRoot:    divergent,
		})
	})
}

// TestValidator_CheckDependentRoots_UnknownCurrentRootSkips asserts that when
// the cached current dependent root is unknown (nil) — e.g. after a soft
// next-epoch attester failure — a head event does NOT trigger a full
// UpdateDuties. Recovery is owned by the epoch boundary and per-slot retry.
func TestValidator_CheckDependentRoots_UnknownCurrentRootSkips(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()
	client := validatormock.NewMockValidatorClient(ctrl)

	ds := &dutyStore{}
	{
		var data dutyStoreData
		// PrevDependentRoot set so the prev check passes; CurrDependentRoot left nil.
		data.setFromContainer(&ethpb.ValidatorDutiesContainer{
			PrevDependentRoot: bytesutil.PadTo([]byte{0x01, 0x02, 0x03}, fieldparams.RootLength),
		})
		ds.write(data)
	}
	require.Equal(t, true, ds.isInitialized())
	require.IsNil(t, ds.currDependentRoot())

	kp := randKeypair(t)
	v := &validator{
		km:              newMockKeymanager(t, kp),
		validatorClient: client,
		pubkeyToStatus:  activeStatusFor(kp),
		duties:          ds,
		genesisTime:     time.Now(),
	}

	prevRoot := "0x0102030000000000000000000000000000000000000000000000000000000000"
	currRoot := "0xe3f7a1b2c489d56f03a6b8d9c7e1fa2456bb09f3de42a67c8910fc3e7a5d4b12"
	// No Duties/AttesterDuties expectations: a triggered UpdateDuties would fail the test.
	require.NoError(t, v.checkDependentRoots(t.Context(), prevRoot, currRoot))
}

// TestValidator_CheckDependentRoots_NoEmptyWindowDuringRefetch asserts that
// concurrent readers of the duty store never observe an empty store while
// checkDependentRoots is refetching. A previous implementation called
// clearDuties() before UpdateDuties(), leaving a window in which other
// goroutines would fail with "no duties for validators".
func TestValidator_CheckDependentRoots_NoEmptyWindowDuringRefetch(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.GloasForkEpoch = cfg.FarFutureEpoch
	params.OverrideBeaconConfig(cfg)

	ctrl := gomock.NewController(t)
	defer ctrl.Finish()
	ctx := t.Context()
	client := validatormock.NewMockValidatorClient(ctrl)

	oldContainer := &ethpb.ValidatorDutiesContainer{
		CurrentEpochDuties: []*ethpb.ValidatorDuty{{
			AttesterSlot:    params.BeaconConfig().SlotsPerEpoch,
			ValidatorIndex:  200,
			CommitteeIndex:  100,
			CommitteeLength: 4,
			PublicKey:       []byte("testPubKey_1"),
		}},
		PrevDependentRoot: bytesutil.PadTo([]byte{0x01, 0x02, 0x03}, fieldparams.RootLength),
		CurrDependentRoot: bytesutil.PadTo([]byte{0x04, 0x05, 0x06}, fieldparams.RootLength),
	}
	newContainer := &ethpb.ValidatorDutiesContainer{
		CurrentEpochDuties: oldContainer.CurrentEpochDuties,
		PrevDependentRoot:  bytesutil.PadTo([]byte{0xaa, 0xbb, 0xcc}, fieldparams.RootLength),
		CurrDependentRoot:  bytesutil.PadTo([]byte{0xdd, 0xee, 0xff}, fieldparams.RootLength),
	}
	ds := &dutyStore{}
	{
		var data dutyStoreData
		data.setFromContainer(oldContainer)
		ds.write(data)
	}
	kp := randKeypair(t)
	v := &validator{
		km:              newMockKeymanager(t, kp),
		validatorClient: client,
		pubkeyToStatus:  activeStatusFor(kp),
		duties:          ds,
	}
	v.aggSelector = testLocalSelector(t, v)

	// Block the RPC inside UpdateDuties until we release it, and signal when
	// the goroutine is actually inside the call so we can probe store state.
	entered := make(chan struct{})
	release := make(chan struct{})
	client.EXPECT().Duties(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, _ *ethpb.DutiesRequest) (*ethpb.ValidatorDutiesContainer, error) {
			close(entered)
			<-release
			return newContainer, nil
		},
	)
	client.EXPECT().SubscribeCommitteeSubnets(
		gomock.Any(), gomock.Any(),
	).Return(&emptypb.Empty{}, nil).AnyTimes()

	// Head event with a prev root that differs from stored — triggers
	// needsPrevUpdate.
	head := &structs.HeadEvent{
		Slot:                      "1",
		PreviousDutyDependentRoot: "0xe3f7a1b2c489d56f03a6b8d9c7e1fa2456bb09f3de42a67c8910fc3e7a5d4b12",
		CurrentDutyDependentRoot:  "0xe3f7a1b2c489d56f03a6b8d9c7e1fa2456bb09f3de42a67c8910fc3e7a5d4b12",
	}

	done := make(chan error, 1)
	go func() {
		done <- v.checkDependentRoots(ctx, head.PreviousDutyDependentRoot, head.CurrentDutyDependentRoot)
	}()

	<-entered // refetch is in flight

	// The bug: with clearDuties() before UpdateDuties(), the dependent roots
	// would be (nil, nil) here. The fix keeps the OLD values visible until
	// the atomic swap at the end of updateDuties.
	prev := v.duties.prevDependentRoot()
	curr := v.duties.currDependentRoot()
	require.NotNil(t, prev, "duty store was cleared mid-refetch (prev)")
	require.NotNil(t, curr, "duty store was cleared mid-refetch (curr)")
	require.DeepEqual(t, oldContainer.PrevDependentRoot, prev)
	require.DeepEqual(t, oldContainer.CurrDependentRoot, curr)
	require.Equal(t, true, v.duties.isInitialized())

	close(release)
	require.NoError(t, <-done)

	// After completion, the new roots must be in place.
	require.DeepEqual(t, newContainer.PrevDependentRoot, v.duties.prevDependentRoot())
	require.DeepEqual(t, newContainer.CurrDependentRoot, v.duties.currDependentRoot())
}

func TestUpdateDutiesSplit(t *testing.T) {
	epoch := primitives.Epoch(5)

	setup := func(t *testing.T) (*validator, *validatormock.MockValidatorClient, keypair) {
		params.SetupTestConfigCleanup(t)
		cfg := params.BeaconConfig().Copy()
		cfg.AltairForkEpoch = 0
		cfg.FuluForkEpoch = 0
		cfg.GloasForkEpoch = 0
		params.OverrideBeaconConfig(cfg)

		ctrl := gomock.NewController(t)
		client := validatormock.NewMockValidatorClient(ctrl)
		keys := randKeypair(t)
		v := &validator{
			validatorClient: client,
			duties:          &dutyStore{},
			pubkeyToStatus: map[pubkey]*validatorStatus{
				keys.pub: {
					publicKey: keys.pub[:],
					status:    &ethpb.ValidatorStatusResponse{Status: ethpb.ValidatorStatus_ACTIVE},
					index:     42,
				},
			},
		}
		return v, client, keys
	}

	t.Run("OK", func(t *testing.T) {
		v, client, keys := setup(t)
		spe := params.BeaconConfig().SlotsPerEpoch

		client.EXPECT().AttesterDuties(gomock.Any(), epoch, gomock.Any()).Return(&ethpb.AttesterDutiesResponse{
			DependentRoot: make([]byte, 32),
			Duties: []*ethpb.AttesterDuty{{
				Pubkey: keys.pub[:], ValidatorIndex: 42,
				Slot: primitives.Slot(epoch)*spe + 3, CommitteeIndex: 1, CommitteeLength: 64, CommitteesAtSlot: 4,
			}},
		}, nil)
		client.EXPECT().ProposerDuties(gomock.Any(), epoch).Return(&ethpb.ProposerDutiesResponse{
			DependentRoot: make([]byte, 32),
			Duties:        []*ethpb.ProposerDutyV2{{Pubkey: keys.pub[:], ValidatorIndex: 42, Slot: primitives.Slot(epoch)*spe + 1}},
		}, nil)
		client.EXPECT().SyncCommitteeDuties(gomock.Any(), epoch, gomock.Any()).Return(&ethpb.SyncCommitteeDutiesResponse{
			Duties: []*ethpb.SyncCommitteeDuty{{Pubkey: keys.pub[:], ValidatorIndex: 42}},
		}, nil)
		client.EXPECT().PTCDuties(gomock.Any(), epoch, gomock.Any()).Return(&ethpb.PTCDutiesResponse{
			Duties: []*ethpb.PTCDuty{{Pubkey: keys.pub[:], ValidatorIndex: 42, Slot: primitives.Slot(epoch)*spe + 5}},
		}, nil)

		require.NoError(t, v.updateDutiesSplit(t.Context(), epoch, []primitives.ValidatorIndex{42}))

		snap := v.duties.snapshot()
		// Current epoch: attester + proposer + sync + PTC.
		require.Equal(t, 1, snap.currentDutyCount())
		for _, d := range snap.currentDuties() {
			assert.Equal(t, primitives.Slot(epoch)*spe+3, d.AttesterSlot)
			require.Equal(t, 1, len(d.ProposerSlots))
			assert.Equal(t, primitives.Slot(epoch)*spe+1, d.ProposerSlots[0])
			assert.Equal(t, true, d.IsSyncCommittee)
			require.Equal(t, 1, len(d.PtcSlots))
			assert.Equal(t, primitives.Slot(epoch)*spe+5, d.PtcSlots[0])
		}

		// Next epoch is deferred to the mid-epoch fetch: empty here, all flagged missing.
		assert.Equal(t, 0, snap.nextDutyCount())
		assert.Equal(t, missingNextAll, snap.missingNext())

		// Duty store accessors.
		assert.DeepEqual(t, []primitives.Slot{primitives.Slot(epoch)*spe + 1}, v.duties.proposerSlots(42))
		assert.DeepEqual(t, []primitives.Slot{primitives.Slot(epoch)*spe + 5}, v.duties.ptcSlots(42))
		assert.Equal(t, true, v.duties.isSyncCommittee(42))
		assert.Equal(t, false, v.duties.isNextSyncCommittee(42))
	})

	t.Run("attester error preserves existing duties", func(t *testing.T) {
		v, client, keys := setup(t)
		spe := params.BeaconConfig().SlotsPerEpoch
		seedDuty := &ethpb.ValidatorDuty{
			PublicKey: keys.pub[:], ValidatorIndex: 42,
			AttesterSlot: primitives.Slot(epoch)*spe + 3, Status: ethpb.ValidatorStatus_ACTIVE,
		}
		{
			var data dutyStoreData
			data.setFromContainer(&ethpb.ValidatorDutiesContainer{
				CurrentEpochDuties: []*ethpb.ValidatorDuty{seedDuty},
			})
			v.duties.write(data)
		}

		client.EXPECT().AttesterDuties(gomock.Any(), epoch, gomock.Any()).Return(nil, errors.New("attester fail"))
		client.EXPECT().AttesterDuties(gomock.Any(), epoch+1, gomock.Any()).Return(nil, nil).AnyTimes()
		client.EXPECT().ProposerDuties(gomock.Any(), gomock.Any()).Return(&ethpb.ProposerDutiesResponse{}, nil).AnyTimes()
		client.EXPECT().SyncCommitteeDuties(gomock.Any(), gomock.Any(), gomock.Any()).Return(&ethpb.SyncCommitteeDutiesResponse{}, nil).AnyTimes()
		client.EXPECT().PTCDuties(gomock.Any(), gomock.Any(), gomock.Any()).Return(&ethpb.PTCDutiesResponse{}, nil).AnyTimes()

		err := v.updateDutiesSplit(t.Context(), epoch, []primitives.ValidatorIndex{42})
		require.ErrorContains(t, "attester fail", err)
		assert.Equal(t, true, v.duties.isInitialized())
		assert.Equal(t, 1, v.duties.snapshot().currentDutyCount())
	})

	t.Run("proposer error preserves existing duties", func(t *testing.T) {
		v, client, keys := setup(t)
		spe := params.BeaconConfig().SlotsPerEpoch
		seedDuty := &ethpb.ValidatorDuty{
			PublicKey: keys.pub[:], ValidatorIndex: 42,
			AttesterSlot: primitives.Slot(epoch)*spe + 3, Status: ethpb.ValidatorStatus_ACTIVE,
		}
		{
			var data dutyStoreData
			data.setFromContainer(&ethpb.ValidatorDutiesContainer{
				CurrentEpochDuties: []*ethpb.ValidatorDuty{seedDuty},
			})
			v.duties.write(data)
		}

		client.EXPECT().AttesterDuties(gomock.Any(), gomock.Any(), gomock.Any()).Return(&ethpb.AttesterDutiesResponse{}, nil).AnyTimes()
		client.EXPECT().ProposerDuties(gomock.Any(), epoch).Return(nil, errors.New("proposer fail"))
		client.EXPECT().ProposerDuties(gomock.Any(), epoch+1).Return(nil, nil).AnyTimes()
		client.EXPECT().SyncCommitteeDuties(gomock.Any(), gomock.Any(), gomock.Any()).Return(&ethpb.SyncCommitteeDutiesResponse{}, nil).AnyTimes()
		client.EXPECT().PTCDuties(gomock.Any(), gomock.Any(), gomock.Any()).Return(&ethpb.PTCDutiesResponse{}, nil).AnyTimes()

		err := v.updateDutiesSplit(t.Context(), epoch, []primitives.ValidatorIndex{42})
		require.ErrorContains(t, "proposer fail", err)
		assert.Equal(t, true, v.duties.isInitialized())
		assert.Equal(t, 1, v.duties.snapshot().currentDutyCount())
	})

	t.Run("PTC error is non-fatal", func(t *testing.T) {
		v, client, keys := setup(t)
		spe := params.BeaconConfig().SlotsPerEpoch

		client.EXPECT().AttesterDuties(gomock.Any(), epoch, gomock.Any()).Return(&ethpb.AttesterDutiesResponse{
			DependentRoot: make([]byte, 32),
			Duties: []*ethpb.AttesterDuty{{
				Pubkey: keys.pub[:], ValidatorIndex: 42,
				Slot: primitives.Slot(epoch)*spe + 3, CommitteeIndex: 1, CommitteeLength: 64, CommitteesAtSlot: 4,
			}},
		}, nil)
		client.EXPECT().ProposerDuties(gomock.Any(), epoch).Return(&ethpb.ProposerDutiesResponse{DependentRoot: make([]byte, 32)}, nil)
		client.EXPECT().SyncCommitteeDuties(gomock.Any(), gomock.Any(), gomock.Any()).Return(&ethpb.SyncCommitteeDutiesResponse{}, nil).AnyTimes()
		client.EXPECT().PTCDuties(gomock.Any(), epoch, gomock.Any()).Return(nil, errors.New("ptc fail"))

		require.NoError(t, v.updateDutiesSplit(t.Context(), epoch, []primitives.ValidatorIndex{42}))
		assert.Equal(t, true, v.duties.isInitialized())
		assert.Equal(t, 0, len(v.duties.ptcSlots(42)))
	})

	t.Run("no known indices clears existing duties", func(t *testing.T) {
		v, _, keys := setup(t)
		v.pubkeyToStatus = map[pubkey]*validatorStatus{}

		// Seed the store with prior duties so the test verifies they're cleared
		// (rather than passing tautologically against an empty store).
		{
			var data dutyStoreData
			data.setFromContainer(&ethpb.ValidatorDutiesContainer{
				CurrentEpochDuties: []*ethpb.ValidatorDuty{{
					PublicKey: keys.pub[:], ValidatorIndex: 42,
					Status: ethpb.ValidatorStatus_ACTIVE,
				}},
			})
			v.duties.write(data)
			require.Equal(t, true, v.duties.isInitialized())
		}

		require.NoError(t, v.updateDutiesSplit(t.Context(), epoch, nil))
		// The store stays initialized (role lookups must not error) but holds an
		// empty set: the prior duties are gone.
		require.Equal(t, true, v.duties.isInitialized())
		assert.Equal(t, 0, v.duties.snapshot().currentDutyCount())
	})

	t.Run("dirty missing mask forces a fetch instead of promote", func(t *testing.T) {
		v, client, keys := setup(t)
		spe := params.BeaconConfig().SlotsPerEpoch

		// First iteration at epoch: fetchAllDuties is current-only and defers next,
		// so the full missing mask is set.
		client.EXPECT().AttesterDuties(gomock.Any(), epoch, gomock.Any()).Return(&ethpb.AttesterDutiesResponse{
			DependentRoot: make([]byte, 32),
			Duties: []*ethpb.AttesterDuty{{
				Pubkey: keys.pub[:], ValidatorIndex: 42,
				Slot: primitives.Slot(epoch) * spe, CommitteeIndex: 1, CommitteeLength: 64, CommitteesAtSlot: 4,
			}},
		}, nil)
		client.EXPECT().ProposerDuties(gomock.Any(), epoch).Return(&ethpb.ProposerDutiesResponse{}, nil)
		client.EXPECT().SyncCommitteeDuties(gomock.Any(), epoch, gomock.Any()).Return(&ethpb.SyncCommitteeDutiesResponse{}, nil)
		client.EXPECT().PTCDuties(gomock.Any(), epoch, gomock.Any()).Return(&ethpb.PTCDutiesResponse{}, nil)

		require.NoError(t, v.updateDutiesSplit(t.Context(), epoch, []primitives.ValidatorIndex{42}))
		require.Equal(t, missingNextAll, v.duties.data.missingNext)

		// Second iteration at epoch+1: a non-zero missing mask makes canPromote false,
		// so we fetch the current epoch again (current-only), not promote.
		nextEpoch := epoch + 1
		require.Equal(t, false, v.duties.canPromote(nextEpoch, []primitives.ValidatorIndex{42}))
		client.EXPECT().AttesterDuties(gomock.Any(), nextEpoch, gomock.Any()).Return(&ethpb.AttesterDutiesResponse{
			DependentRoot: make([]byte, 32),
			Duties: []*ethpb.AttesterDuty{{
				Pubkey: keys.pub[:], ValidatorIndex: 42,
				Slot: primitives.Slot(nextEpoch) * spe, CommitteeIndex: 1, CommitteeLength: 64, CommitteesAtSlot: 4,
			}},
		}, nil)
		client.EXPECT().ProposerDuties(gomock.Any(), nextEpoch).Return(&ethpb.ProposerDutiesResponse{}, nil)
		client.EXPECT().SyncCommitteeDuties(gomock.Any(), nextEpoch, gomock.Any()).Return(&ethpb.SyncCommitteeDutiesResponse{}, nil)
		client.EXPECT().PTCDuties(gomock.Any(), nextEpoch, gomock.Any()).Return(&ethpb.PTCDutiesResponse{}, nil)

		require.NoError(t, v.updateDutiesSplit(t.Context(), nextEpoch, []primitives.ValidatorIndex{42}))
		require.Equal(t, nextEpoch, v.duties.data.epoch)
		require.Equal(t, missingNextAll, v.duties.data.missingNext)
	})

	t.Run("unfilled next duties force a current fetch at boundary", func(t *testing.T) {
		v, client, keys := setup(t)
		spe := params.BeaconConfig().SlotsPerEpoch

		// End of epoch E with the gap never closed: missingNextPtc still set, and a
		// cached next-epoch attester sentinel (+99) that must NOT survive as current.
		{
			var data dutyStoreData
			data.setFromContainer(&ethpb.ValidatorDutiesContainer{
				CurrentEpochDuties: []*ethpb.ValidatorDuty{{
					PublicKey: keys.pub[:], ValidatorIndex: 42, AttesterSlot: primitives.Slot(epoch) * spe,
				}},
				NextEpochDuties: []*ethpb.ValidatorDuty{{
					PublicKey: keys.pub[:], ValidatorIndex: 42, AttesterSlot: primitives.Slot(epoch+1)*spe + 99,
				}},
			})
			data.epoch = epoch
			data.indices = []primitives.ValidatorIndex{42}
			data.missingNext = missingNextPtc
			v.duties.write(data)
		}

		// Gap still open => promotion refused at the boundary.
		require.Equal(t, false, v.duties.canPromote(epoch+1, []primitives.ValidatorIndex{42}))

		next := epoch + 1
		// Current-only fetch for the new epoch; next is deferred.
		client.EXPECT().AttesterDuties(gomock.Any(), next, gomock.Any()).Return(&ethpb.AttesterDutiesResponse{
			DependentRoot: make([]byte, 32),
			Duties: []*ethpb.AttesterDuty{{
				Pubkey: keys.pub[:], ValidatorIndex: 42,
				Slot: primitives.Slot(next)*spe + 3, CommitteeIndex: 1, CommitteeLength: 64, CommitteesAtSlot: 4,
			}},
		}, nil)
		client.EXPECT().ProposerDuties(gomock.Any(), next).Return(&ethpb.ProposerDutiesResponse{}, nil)
		client.EXPECT().SyncCommitteeDuties(gomock.Any(), next, gomock.Any()).Return(&ethpb.SyncCommitteeDutiesResponse{}, nil)
		client.EXPECT().PTCDuties(gomock.Any(), next, gomock.Any()).Return(&ethpb.PTCDutiesResponse{}, nil)

		require.NoError(t, v.updateDutiesSplit(t.Context(), next, []primitives.ValidatorIndex{42}))

		// Current came from the fresh AttesterDuties(next)=+3, not the cached +99
		// sentinel; next is deferred (empty), so the sentinel is gone.
		cur, ok := v.duties.currentDuty(keys.pub)
		require.Equal(t, true, ok)
		assert.Equal(t, primitives.Slot(next)*spe+3, cur.AttesterSlot)
		assert.Equal(t, 0, v.duties.snapshot().nextDutyCount())
		require.Equal(t, missingNextAll, v.duties.data.missingNext)
	})

	t.Run("validator set drift forces full refetch instead of promote", func(t *testing.T) {
		v, client, keys := setup(t)
		spe := params.BeaconConfig().SlotsPerEpoch

		// Seed the store with indices=[42] and a complete next-epoch cache so
		// that, ignoring drift, canPromote would otherwise return true.
		{
			var data dutyStoreData
			data.setFromContainer(&ethpb.ValidatorDutiesContainer{
				NextEpochDuties: []*ethpb.ValidatorDuty{{
					PublicKey: keys.pub[:], ValidatorIndex: 42,
					Status: ethpb.ValidatorStatus_ACTIVE,
				}},
			})
			data.epoch = epoch - 1
			data.indices = []primitives.ValidatorIndex{42}
			v.duties.write(data)
		}

		// Caller now presents a different (larger) index set; canPromote must
		// reject promotion and fall through to fetchAllDuties (current-only).
		client.EXPECT().AttesterDuties(gomock.Any(), epoch, gomock.Any()).Return(&ethpb.AttesterDutiesResponse{
			DependentRoot: make([]byte, 32),
			Duties: []*ethpb.AttesterDuty{{
				Pubkey: keys.pub[:], ValidatorIndex: 42,
				Slot: primitives.Slot(epoch) * spe, CommitteeIndex: 1, CommitteeLength: 64, CommitteesAtSlot: 4,
			}},
		}, nil)
		client.EXPECT().ProposerDuties(gomock.Any(), epoch).Return(&ethpb.ProposerDutiesResponse{}, nil)
		client.EXPECT().SyncCommitteeDuties(gomock.Any(), epoch, gomock.Any()).Return(&ethpb.SyncCommitteeDutiesResponse{}, nil)
		client.EXPECT().PTCDuties(gomock.Any(), epoch, gomock.Any()).Return(&ethpb.PTCDutiesResponse{}, nil)

		require.NoError(t, v.updateDutiesSplit(t.Context(), epoch, []primitives.ValidatorIndex{42, 99}))
		require.DeepEqual(t, []primitives.ValidatorIndex{42, 99}, v.duties.data.indices)
	})

	t.Run("combined-endpoint cache cannot promote into split", func(t *testing.T) {
		v, client, keys := setup(t)
		spe := params.BeaconConfig().SlotsPerEpoch

		// Simulate what updateDutiesCombined leaves behind: a populated next-
		// epoch cache, missingNext=missingNextPtc, and indices empty (combined
		// path doesn't track them). The first split call must refetch.
		{
			var data dutyStoreData
			data.setFromContainer(&ethpb.ValidatorDutiesContainer{
				NextEpochDuties: []*ethpb.ValidatorDuty{{
					PublicKey: keys.pub[:], ValidatorIndex: 42,
					Status: ethpb.ValidatorStatus_ACTIVE,
				}},
			})
			data.missingNext = missingNextPtc
			v.duties.write(data)
		}

		// Expect current-only fetch (4 endpoints), not promote (0).
		client.EXPECT().AttesterDuties(gomock.Any(), epoch, gomock.Any()).Return(&ethpb.AttesterDutiesResponse{
			DependentRoot: make([]byte, 32),
			Duties: []*ethpb.AttesterDuty{{
				Pubkey: keys.pub[:], ValidatorIndex: 42,
				Slot: primitives.Slot(epoch) * spe, CommitteeIndex: 1, CommitteeLength: 64, CommitteesAtSlot: 4,
			}},
		}, nil)
		client.EXPECT().ProposerDuties(gomock.Any(), epoch).Return(&ethpb.ProposerDutiesResponse{}, nil)
		client.EXPECT().SyncCommitteeDuties(gomock.Any(), epoch, gomock.Any()).Return(&ethpb.SyncCommitteeDutiesResponse{}, nil)
		client.EXPECT().PTCDuties(gomock.Any(), epoch, gomock.Any()).Return(&ethpb.PTCDutiesResponse{}, nil)

		require.NoError(t, v.updateDutiesSplit(t.Context(), epoch, []primitives.ValidatorIndex{42}))
		// Fetched the current epoch; next is deferred.
		cur, ok := v.duties.currentDuty(keys.pub)
		require.Equal(t, true, ok)
		assert.Equal(t, primitives.Slot(epoch)*spe, cur.AttesterSlot)
		require.Equal(t, missingNextAll, v.duties.data.missingNext)
	})

	t.Run("promote refreshes Status from pubkeyToStatus", func(t *testing.T) {
		v, _, keys := setup(t)
		spe := params.BeaconConfig().SlotsPerEpoch

		// Seed the store as if the prior fetch saw the validator as PENDING
		// (activation epoch reached, so it was admitted into the duty set).
		{
			var data dutyStoreData
			data.setFromContainer(&ethpb.ValidatorDutiesContainer{
				NextEpochDuties: []*ethpb.ValidatorDuty{{
					PublicKey: keys.pub[:], ValidatorIndex: 42,
					AttesterSlot: primitives.Slot(epoch)*spe + 3,
					Status:       ethpb.ValidatorStatus_PENDING,
				}},
				CurrDependentRoot: bytesutil.PadTo([]byte{0xaa}, 32),
			})
			data.epoch = epoch - 1
			data.indices = []primitives.ValidatorIndex{42}
			v.duties.write(data)
		}

		require.NoError(t, v.updateDutiesSplit(t.Context(), epoch, []primitives.ValidatorIndex{42}))

		// Promotion is in-memory with no next-epoch RPCs; next is flagged missing
		// so the mid-epoch retry fetches it off the slot-0 path.
		snap := v.duties.snapshot()
		require.Equal(t, 1, snap.currentDutyCount())
		for _, d := range snap.currentDuties() {
			assert.Equal(t, ethpb.ValidatorStatus_ACTIVE, d.Status)
			// Promoted duty carries the cached next-epoch content.
			assert.Equal(t, primitives.Slot(epoch)*spe+3, d.AttesterSlot)
		}
		assert.Equal(t, missingNextAll, snap.missingNext())
	})
}

func TestEnsureNextEpochDuties(t *testing.T) {
	epoch := primitives.Epoch(5)
	spe := params.BeaconConfig().SlotsPerEpoch

	setup := func(t *testing.T) (*validator, *validatormock.MockValidatorClient, keypair) {
		params.SetupTestConfigCleanup(t)
		cfg := params.BeaconConfig().Copy()
		cfg.AltairForkEpoch = 0
		cfg.FuluForkEpoch = 0
		cfg.GloasForkEpoch = 0
		params.OverrideBeaconConfig(cfg)

		ctrl := gomock.NewController(t)
		client := validatormock.NewMockValidatorClient(ctrl)
		keys := randKeypair(t)
		v := &validator{
			validatorClient: client,
			duties:          &dutyStore{},
			pubkeyToStatus: map[pubkey]*validatorStatus{
				keys.pub: {publicKey: keys.pub[:], status: &ethpb.ValidatorStatusResponse{Status: ethpb.ValidatorStatus_ACTIVE}, index: 42},
			},
		}
		// Canned proofs let the async subnet subscription run without a keymanager.
		v.aggSelector = &stubAggregatorSelector{proofs: map[pubkey][]byte{keys.pub: []byte("proof")}}
		return v, client, keys
	}

	// expectResubscribe arms one SubscribeCommitteeSubnets call and waits for the
	// async subscription goroutine at cleanup, so it can't leak into the next subtest.
	expectResubscribe := func(t *testing.T, client *validatormock.MockValidatorClient) {
		var wg sync.WaitGroup
		wg.Add(1)
		client.EXPECT().SubscribeCommitteeSubnets(gomock.Any(), gomock.Any()).DoAndReturn(
			func(context.Context, *ethpb.CommitteeSubnetsSubscribeRequest) (*emptypb.Empty, error) {
				wg.Done()
				return &emptypb.Empty{}, nil
			})
		t.Cleanup(func() { util.WaitTimeout(&wg, 2*time.Second) })
	}

	// seed writes current + next duties with the given missing mask.
	seed := func(v *validator, keys keypair, missing missingNextDuties) {
		var data dutyStoreData
		data.setFromContainer(&ethpb.ValidatorDutiesContainer{
			CurrentEpochDuties: []*ethpb.ValidatorDuty{{
				PublicKey: keys.pub[:], ValidatorIndex: 42,
				AttesterSlot: primitives.Slot(epoch)*spe + 3, Status: ethpb.ValidatorStatus_ACTIVE,
			}},
			NextEpochDuties: []*ethpb.ValidatorDuty{{
				PublicKey: keys.pub[:], ValidatorIndex: 42,
				AttesterSlot: primitives.Slot(epoch+1)*spe + 7, Status: ethpb.ValidatorStatus_ACTIVE,
			}},
		})
		data.epoch = epoch
		data.indices = []primitives.ValidatorIndex{42}
		data.missingNext = missing
		v.duties.write(data)
	}

	t.Run("overlay fills the missing type without refetching the spine", func(t *testing.T) {
		v, client, keys := setup(t)
		seed(v, keys, missingNextPtc)

		// Only PTC is re-fetched. No attester/proposer/sync expectations: if the
		// targeted retry fetched them, gomock would fail the test.
		client.EXPECT().PTCDuties(gomock.Any(), epoch+1, gomock.Any()).Return(&ethpb.PTCDutiesResponse{
			Duties: []*ethpb.PTCDuty{{Pubkey: keys.pub[:], ValidatorIndex: 42, Slot: primitives.Slot(epoch+1)*spe + 2}},
		}, nil)
		expectResubscribe(t, client)

		require.NoError(t, v.ensureNextEpochDuties(t.Context()))

		snap := v.duties.snapshot()
		require.Equal(t, 1, snap.nextDutyCount())
		for _, d := range snap.nextDuties() {
			require.Equal(t, 1, len(d.PtcSlots))
			assert.Equal(t, primitives.Slot(epoch+1)*spe+2, d.PtcSlots[0])
			// Attester spine preserved from the existing duties (not re-fetched).
			assert.Equal(t, primitives.Slot(epoch+1)*spe+7, d.AttesterSlot)
		}
		assert.Equal(t, true, v.duties.canPromote(epoch+1, []primitives.ValidatorIndex{42}))
	})

	t.Run("missing attester spine is rebuilt; failure retries next slot", func(t *testing.T) {
		v, client, keys := setup(t)
		// Spine missing -> rebuild path (re-fetch the whole epoch). The fetch fails,
		// so existing duties are left intact and promotion stays blocked; the bit
		// stays set so MaybeRetry will try again next slot.
		seed(v, keys, missingNextAttester)

		client.EXPECT().AttesterDuties(gomock.Any(), epoch+1, gomock.Any()).Return(nil, errors.New("att down"))
		client.EXPECT().ProposerDuties(gomock.Any(), gomock.Any()).Return(&ethpb.ProposerDutiesResponse{}, nil).AnyTimes()
		client.EXPECT().SyncCommitteeDuties(gomock.Any(), gomock.Any(), gomock.Any()).Return(&ethpb.SyncCommitteeDutiesResponse{}, nil).AnyTimes()
		client.EXPECT().PTCDuties(gomock.Any(), gomock.Any(), gomock.Any()).Return(&ethpb.PTCDutiesResponse{}, nil).AnyTimes()

		assert.Equal(t, true, v.duties.needsNextFetch()) // attester is retried like any other type
		require.NoError(t, v.ensureNextEpochDuties(t.Context()))

		snap := v.duties.snapshot()
		require.Equal(t, 1, snap.nextDutyCount())
		for _, d := range snap.nextDuties() {
			assert.Equal(t, primitives.Slot(epoch+1)*spe+7, d.AttesterSlot)
		}
		assert.Equal(t, false, v.duties.canPromote(epoch+1, []primitives.ValidatorIndex{42}))
	})

	t.Run("rebuild from the promote/fetch shape converges to promotable", func(t *testing.T) {
		v, client, keys := setup(t)
		// Mirror what promoteDuties/fetchAllDuties leave: current present, next
		// empty, every next type flagged missing.
		{
			var data dutyStoreData
			data.setFromContainer(&ethpb.ValidatorDutiesContainer{
				CurrentEpochDuties: []*ethpb.ValidatorDuty{{
					PublicKey: keys.pub[:], ValidatorIndex: 42,
					AttesterSlot: primitives.Slot(epoch)*spe + 3, Status: ethpb.ValidatorStatus_ACTIVE,
				}},
			})
			data.epoch = epoch
			data.indices = []primitives.ValidatorIndex{42}
			data.missingNext = missingNextAll
			v.duties.write(data)
		}
		require.Equal(t, false, v.duties.canPromote(epoch+1, []primitives.ValidatorIndex{42}))

		root := make([]byte, 32)
		client.EXPECT().AttesterDuties(gomock.Any(), epoch+1, gomock.Any()).Return(&ethpb.AttesterDutiesResponse{
			DependentRoot: root,
			Duties: []*ethpb.AttesterDuty{{
				Pubkey: keys.pub[:], ValidatorIndex: 42,
				Slot: primitives.Slot(epoch+1)*spe + 7, CommitteeIndex: 1, CommitteeLength: 64, CommitteesAtSlot: 4,
			}},
		}, nil)
		client.EXPECT().ProposerDuties(gomock.Any(), epoch+1).Return(&ethpb.ProposerDutiesResponse{DependentRoot: root}, nil)
		client.EXPECT().SyncCommitteeDuties(gomock.Any(), epoch+1, gomock.Any()).Return(&ethpb.SyncCommitteeDutiesResponse{}, nil)
		client.EXPECT().PTCDuties(gomock.Any(), epoch+1, gomock.Any()).Return(&ethpb.PTCDutiesResponse{}, nil)
		expectResubscribe(t, client)

		require.NoError(t, v.ensureNextEpochDuties(t.Context()))

		snap := v.duties.snapshot()
		assert.Equal(t, missingNextDuties(0), snap.missingNext())
		require.Equal(t, 1, snap.nextDutyCount())
		// Convergence: the next boundary can now promote.
		assert.Equal(t, true, v.duties.canPromote(epoch+1, []primitives.ValidatorIndex{42}))
		assert.DeepEqual(t, root, v.duties.currDependentRoot())
	})

	t.Run("no missing duties is a no-op", func(t *testing.T) {
		v, _, keys := setup(t)
		seed(v, keys, 0)
		// No client calls expected.
		require.NoError(t, v.ensureNextEpochDuties(t.Context()))
		assert.Equal(t, true, v.duties.canPromote(epoch+1, []primitives.ValidatorIndex{42}))
	})

	t.Run("no progress leaves the store untouched", func(t *testing.T) {
		v, client, keys := setup(t)
		seed(v, keys, missingNextPtc)

		// Only PTC is retried and it keeps failing, so the missing set is unchanged
		// and the no-progress guard must skip the write (and the re-subscribe).
		client.EXPECT().PTCDuties(gomock.Any(), epoch+1, gomock.Any()).Return(nil, errors.New("ptc still down"))

		require.NoError(t, v.ensureNextEpochDuties(t.Context()))

		snap := v.duties.snapshot()
		require.Equal(t, 1, snap.nextDutyCount())
		for _, d := range snap.nextDuties() {
			// Seeded spine preserved, PTC still empty -> store was not replaced.
			assert.Equal(t, primitives.Slot(epoch+1)*spe+7, d.AttesterSlot)
			assert.Equal(t, 0, len(d.PtcSlots))
		}
		assert.Equal(t, false, v.duties.canPromote(epoch+1, []primitives.ValidatorIndex{42}))
	})

	t.Run("partial progress clears only the filled type", func(t *testing.T) {
		v, client, keys := setup(t)
		seed(v, keys, missingNextProposer|missingNextPtc)

		// Only the two flagged types are re-fetched (attester/sync are not): proposer
		// succeeds, PTC still fails.
		client.EXPECT().ProposerDuties(gomock.Any(), epoch+1).Return(&ethpb.ProposerDutiesResponse{
			Duties: []*ethpb.ProposerDutyV2{{Pubkey: keys.pub[:], ValidatorIndex: 42, Slot: primitives.Slot(epoch+1)*spe + 1}},
		}, nil)
		client.EXPECT().PTCDuties(gomock.Any(), epoch+1, gomock.Any()).Return(nil, errors.New("ptc still down"))
		expectResubscribe(t, client)

		require.NoError(t, v.ensureNextEpochDuties(t.Context()))

		snap := v.duties.snapshot()
		for _, d := range snap.nextDuties() {
			require.Equal(t, 1, len(d.ProposerSlots))                       // proposer filled
			assert.Equal(t, 0, len(d.PtcSlots))                             // ptc still missing
			assert.Equal(t, primitives.Slot(epoch+1)*spe+7, d.AttesterSlot) // spine untouched
		}
		// PTC still missing keeps promotion blocked.
		assert.Equal(t, false, v.duties.canPromote(epoch+1, []primitives.ValidatorIndex{42}))
	})

	// seedWithRoot is seed with an explicit stored currDependentRoot.
	seedWithRoot := func(v *validator, keys keypair, missing missingNextDuties, currDepRoot []byte) {
		var data dutyStoreData
		data.setFromContainer(&ethpb.ValidatorDutiesContainer{
			CurrDependentRoot: currDepRoot,
			CurrentEpochDuties: []*ethpb.ValidatorDuty{{
				PublicKey: keys.pub[:], ValidatorIndex: 42,
				AttesterSlot: primitives.Slot(epoch)*spe + 3, Status: ethpb.ValidatorStatus_ACTIVE,
			}},
			NextEpochDuties: []*ethpb.ValidatorDuty{{
				PublicKey: keys.pub[:], ValidatorIndex: 42,
				AttesterSlot: primitives.Slot(epoch+1)*spe + 7, Status: ethpb.ValidatorStatus_ACTIVE,
			}},
		})
		data.epoch = epoch
		data.indices = []primitives.ValidatorIndex{42}
		data.missingNext = missing
		v.duties.write(data)
	}

	t.Run("proposer retry with divergent dependent root keeps gap open", func(t *testing.T) {
		v, client, keys := setup(t)
		cachedRoot := bytesutil.PadTo([]byte{0xaa}, fieldparams.RootLength)
		retryRoot := bytesutil.PadTo([]byte{0xbb}, fieldparams.RootLength)
		seedWithRoot(v, keys, missingNextProposer, cachedRoot)

		// Retried proposer duties contradict the stored attester dependent root.
		client.EXPECT().ProposerDuties(gomock.Any(), epoch+1).Return(&ethpb.ProposerDutiesResponse{
			DependentRoot: retryRoot,
			Duties: []*ethpb.ProposerDutyV2{{
				Pubkey: keys.pub[:], ValidatorIndex: 42, Slot: primitives.Slot(epoch+1)*spe + 1,
			}},
		}, nil)

		require.NoError(t, v.ensureNextEpochDuties(t.Context()))

		snap := v.duties.snapshot()
		assert.Equal(t, true, snap.missingNext()&missingNextProposer != 0)
		assert.Equal(t, false, v.duties.canPromote(epoch+1, []primitives.ValidatorIndex{42}))
		for _, d := range snap.nextDuties() {
			assert.Equal(t, 0, len(d.ProposerSlots))
			assert.Equal(t, primitives.Slot(epoch+1)*spe+7, d.AttesterSlot)
		}
	})

	t.Run("PTC retry with divergent dependent root keeps gap open", func(t *testing.T) {
		v, client, keys := setup(t)
		cachedRoot := bytesutil.PadTo([]byte{0xaa}, fieldparams.RootLength)
		retryRoot := bytesutil.PadTo([]byte{0xbb}, fieldparams.RootLength)
		seedWithRoot(v, keys, missingNextPtc, cachedRoot)

		client.EXPECT().PTCDuties(gomock.Any(), epoch+1, gomock.Any()).Return(&ethpb.PTCDutiesResponse{
			DependentRoot: retryRoot,
			Duties:        []*ethpb.PTCDuty{{Pubkey: keys.pub[:], ValidatorIndex: 42, Slot: primitives.Slot(epoch+1)*spe + 2}},
		}, nil)

		require.NoError(t, v.ensureNextEpochDuties(t.Context()))

		snap := v.duties.snapshot()
		assert.Equal(t, true, snap.missingNext()&missingNextPtc != 0)
		assert.Equal(t, false, v.duties.canPromote(epoch+1, []primitives.ValidatorIndex{42}))
		for _, d := range snap.nextDuties() {
			assert.Equal(t, 0, len(d.PtcSlots))
			assert.Equal(t, primitives.Slot(epoch+1)*spe+7, d.AttesterSlot)
		}
	})

	t.Run("rebuilt spine drops divergent proposer duties but keeps the rest", func(t *testing.T) {
		v, client, keys := setup(t)
		attRoot := bytesutil.PadTo([]byte{0xaa}, fieldparams.RootLength)
		divergentRoot := bytesutil.PadTo([]byte{0xbb}, fieldparams.RootLength)
		seedWithRoot(v, keys, missingNextAttester, nil)

		// Attester and PTC agree on the root; the divergent proposer stays missing.
		client.EXPECT().AttesterDuties(gomock.Any(), epoch+1, gomock.Any()).Return(&ethpb.AttesterDutiesResponse{
			DependentRoot: attRoot,
			Duties:        []*ethpb.AttesterDuty{{Pubkey: keys.pub[:], ValidatorIndex: 42, Slot: primitives.Slot(epoch+1)*spe + 9}},
		}, nil)
		client.EXPECT().ProposerDuties(gomock.Any(), epoch+1).Return(&ethpb.ProposerDutiesResponse{
			DependentRoot: divergentRoot,
			Duties: []*ethpb.ProposerDutyV2{{
				Pubkey: keys.pub[:], ValidatorIndex: 42, Slot: primitives.Slot(epoch+1)*spe + 1,
			}},
		}, nil)
		client.EXPECT().SyncCommitteeDuties(gomock.Any(), epoch+1, gomock.Any()).Return(&ethpb.SyncCommitteeDutiesResponse{}, nil)
		client.EXPECT().PTCDuties(gomock.Any(), epoch+1, gomock.Any()).Return(&ethpb.PTCDutiesResponse{
			DependentRoot: attRoot,
			Duties:        []*ethpb.PTCDuty{{Pubkey: keys.pub[:], ValidatorIndex: 42, Slot: primitives.Slot(epoch+1)*spe + 2}},
		}, nil)
		expectResubscribe(t, client)

		require.NoError(t, v.ensureNextEpochDuties(t.Context()))

		snap := v.duties.snapshot()
		assert.Equal(t, missingNextProposer, snap.missingNext())
		assert.Equal(t, false, v.duties.canPromote(epoch+1, []primitives.ValidatorIndex{42}))
		require.Equal(t, 1, snap.nextDutyCount())
		for _, d := range snap.nextDuties() {
			assert.Equal(t, 0, len(d.ProposerSlots)) // divergent proposer dropped
			assert.Equal(t, primitives.Slot(epoch+1)*spe+9, d.AttesterSlot)
			require.Equal(t, 1, len(d.PtcSlots))
			assert.Equal(t, primitives.Slot(epoch+1)*spe+2, d.PtcSlots[0])
		}
		assert.DeepEqual(t, attRoot, snap.currDependentRoot())
	})

	t.Run("self-gates with no network call when indices are empty", func(t *testing.T) {
		v, _, keys := setup(t)
		// Combined-path-like state: missing flagged but no indices recorded.
		var data dutyStoreData
		data.setFromContainer(&ethpb.ValidatorDutiesContainer{
			NextEpochDuties: []*ethpb.ValidatorDuty{{PublicKey: keys.pub[:], ValidatorIndex: 42}},
		})
		data.epoch = epoch
		data.missingNext = missingNextPtc // indices left nil
		v.duties.write(data)

		// No duty-fetch expectations: a call would fail the test.
		require.NoError(t, v.ensureNextEpochDuties(t.Context()))
	})

	t.Run("MaybeRetry is a no-op when nothing is missing", func(t *testing.T) {
		v, _, keys := setup(t)
		v.genesisTime = time.Now()
		seed(v, keys, 0)
		// needsNextFetch() is false: returns synchronously, no goroutine, flag untouched.
		v.MaybeFetchNextDuties(t.Context(), 0)
		assert.Equal(t, false, v.nextFetchInFlight.Load())
	})

	t.Run("MaybeRetry skips when a retry is already in flight", func(t *testing.T) {
		v, _, keys := setup(t)
		v.genesisTime = time.Now()
		seed(v, keys, missingNextPtc)
		v.nextFetchInFlight.Store(true) // simulate one already running
		// CAS fails: no goroutine spawned, no duty fetches (none are mocked).
		v.MaybeFetchNextDuties(t.Context(), 0)
		assert.Equal(t, true, v.nextFetchInFlight.Load())
	})

	t.Run("MaybeRetry spawns a retry that fills missing duties", func(t *testing.T) {
		v, client, keys := setup(t)
		// Mid-slot of slot 0 already passed, slot deadline not: fetch fires at once.
		v.genesisTime = time.Now().Add(-3 * params.BeaconConfig().SlotDuration() / 4)
		seed(v, keys, missingNextPtc)

		// Targeted overlay: only the flagged PTC type is re-fetched.
		client.EXPECT().PTCDuties(gomock.Any(), epoch+1, gomock.Any()).Return(&ethpb.PTCDutiesResponse{
			Duties: []*ethpb.PTCDuty{{Pubkey: keys.pub[:], ValidatorIndex: 42, Slot: primitives.Slot(epoch+1)*spe + 2}},
		}, nil).AnyTimes()
		expectResubscribe(t, client)

		v.MaybeFetchNextDuties(t.Context(), 0)

		// Poll until the spawned goroutine finishes (in-flight flag reset). The flag
		// is cleared last, so by then the duties are filled too.
		deadline := time.Now().Add(2 * time.Second)
		for v.nextFetchInFlight.Load() && time.Now().Before(deadline) {
			time.Sleep(5 * time.Millisecond)
		}
		assert.Equal(t, false, v.nextFetchInFlight.Load()) // flag released for the next retry
		assert.Equal(t, true, v.duties.canPromote(epoch+1, []primitives.ValidatorIndex{42}))
	})

	t.Run("retry result is discarded when the store was updated mid-retry", func(t *testing.T) {
		v, client, keys := setup(t)
		seed(v, keys, missingNextPtc)

		// An UpdateDuties (boundary, head event, key reload) lands while the retry's
		// fetch is in flight; the revision guard must drop the retry's write.
		client.EXPECT().PTCDuties(gomock.Any(), epoch+1, gomock.Any()).DoAndReturn(
			func(_ context.Context, _ primitives.Epoch, _ []primitives.ValidatorIndex) (*ethpb.PTCDutiesResponse, error) {
				seed(v, keys, missingNextSync)
				return &ethpb.PTCDutiesResponse{
					Duties: []*ethpb.PTCDuty{{Pubkey: keys.pub[:], ValidatorIndex: 42, Slot: primitives.Slot(epoch+1)*spe + 2}},
				}, nil
			})

		require.NoError(t, v.ensureNextEpochDuties(t.Context()))

		snap := v.duties.snapshot()
		assert.Equal(t, missingNextSync, snap.missingNext()) // the concurrent write won
		for _, d := range snap.nextDuties() {
			assert.Equal(t, 0, len(d.PtcSlots)) // stale PTC overlay was dropped
		}
	})

	t.Run("MaybeRetry releases the in-flight flag when the slot deadline expires", func(t *testing.T) {
		v, client, keys := setup(t)
		// Genesis far enough back that SlotDeadline(0) already passed: the retry ctx
		// is born expired, so even a hung fetch unblocks immediately.
		v.genesisTime = time.Now().Add(-2 * time.Duration(params.BeaconConfig().SecondsPerSlot) * time.Second)
		seed(v, keys, missingNextPtc)

		client.EXPECT().PTCDuties(gomock.Any(), epoch+1, gomock.Any()).DoAndReturn(
			func(ctx context.Context, _ primitives.Epoch, _ []primitives.ValidatorIndex) (*ethpb.PTCDutiesResponse, error) {
				<-ctx.Done() // hung fetch: only the deadline unblocks it
				return nil, ctx.Err()
			}).AnyTimes()

		v.MaybeFetchNextDuties(t.Context(), 0)

		deadline := time.Now().Add(2 * time.Second)
		for v.nextFetchInFlight.Load() && time.Now().Before(deadline) {
			time.Sleep(5 * time.Millisecond)
		}
		assert.Equal(t, false, v.nextFetchInFlight.Load()) // a wedged retry must not block future slots
		assert.Equal(t, missingNextPtc, v.duties.snapshot().missingNext())
	})
}

func TestMissingNextDutiesString(t *testing.T) {
	assert.Equal(t, "none", missingNextDuties(0).String())
	assert.Equal(t, "ptc", missingNextPtc.String())
	assert.Equal(t, "proposer|sync|ptc|attester",
		(missingNextProposer | missingNextSync | missingNextPtc | missingNextAttester).String())
}

func TestDropIfDivergent(t *testing.T) {
	root := bytesutil.PadTo([]byte{0xaa}, fieldparams.RootLength)
	other := bytesutil.PadTo([]byte{0xbb}, fieldparams.RootLength)
	resp := &ethpb.ProposerDutiesResponse{DependentRoot: root}
	noRoot := &ethpb.ProposerDutiesResponse{}

	assert.Equal(t, resp, dropIfDivergent(resp, root, "proposer"))
	assert.Equal(t, true, dropIfDivergent(resp, other, "proposer") == nil)
	// A response without a dependent root can't contradict anything: kept.
	assert.Equal(t, noRoot, dropIfDivergent(noRoot, root, "proposer"))
	var nilResp *ethpb.ProposerDutiesResponse
	assert.Equal(t, true, dropIfDivergent(nilResp, root, "proposer") == nil)
	// Unknown attester root with a set response root is contradictory: dropped.
	assert.Equal(t, true, dropIfDivergent(resp, nil, "proposer") == nil)
}

func TestIsActiveForDuties(t *testing.T) {
	tests := []struct {
		name     string
		status   *ethpb.ValidatorStatusResponse
		epoch    primitives.Epoch
		expected bool
	}{
		{"nil", nil, 5, false},
		{"unknown", &ethpb.ValidatorStatusResponse{Status: ethpb.ValidatorStatus_UNKNOWN_STATUS}, 5, false},
		{"deposited", &ethpb.ValidatorStatusResponse{Status: ethpb.ValidatorStatus_DEPOSITED}, 5, false},
		{"pending before activation", &ethpb.ValidatorStatusResponse{Status: ethpb.ValidatorStatus_PENDING, ActivationEpoch: 10}, 5, false},
		{"pending at activation", &ethpb.ValidatorStatusResponse{Status: ethpb.ValidatorStatus_PENDING, ActivationEpoch: 5}, 5, true},
		{"pending after activation", &ethpb.ValidatorStatusResponse{Status: ethpb.ValidatorStatus_PENDING, ActivationEpoch: 3}, 5, true},
		{"active", &ethpb.ValidatorStatusResponse{Status: ethpb.ValidatorStatus_ACTIVE}, 5, true},
		{"exiting", &ethpb.ValidatorStatusResponse{Status: ethpb.ValidatorStatus_EXITING}, 5, true},
		{"slashing", &ethpb.ValidatorStatusResponse{Status: ethpb.ValidatorStatus_SLASHING}, 5, false},
		{"exited", &ethpb.ValidatorStatusResponse{Status: ethpb.ValidatorStatus_EXITED}, 5, false},
		{"invalid", &ethpb.ValidatorStatusResponse{Status: ethpb.ValidatorStatus_INVALID}, 5, false},
		{"partially deposited", &ethpb.ValidatorStatusResponse{Status: ethpb.ValidatorStatus_PARTIALLY_DEPOSITED}, 5, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.expected, isActiveForDuties(tt.status, tt.epoch))
		})
	}
}

func TestMayHoldSyncDuty(t *testing.T) {
	assert.Equal(t, false, mayHoldSyncDuty(nil))
	for status := range ethpb.ValidatorStatus_name {
		s := ethpb.ValidatorStatus(status)
		assert.Equal(t, s == ethpb.ValidatorStatus_EXITED, mayHoldSyncDuty(&ethpb.ValidatorStatusResponse{Status: s}), s.String())
	}
}

func TestAppendSyncOnlyDuties(t *testing.T) {
	pkAttester := bytesutil.ToBytes48([]byte{1})
	pkExited := bytesutil.ToBytes48([]byte{2})
	pkStranger := bytesutil.ToBytes48([]byte{3}) // not in pubkeyToStatus
	v := &validator{
		pubkeyToStatus: map[pubkey]*validatorStatus{
			pkAttester: {status: &ethpb.ValidatorStatusResponse{Status: ethpb.ValidatorStatus_ACTIVE}, index: 1},
			pkExited:   {status: &ethpb.ValidatorStatusResponse{Status: ethpb.ValidatorStatus_EXITED}, index: 2},
		},
	}
	existing := []*ethpb.ValidatorDuty{{PublicKey: pkAttester[:], ValidatorIndex: 1, AttesterSlot: 9, IsSyncCommittee: true}}

	require.Equal(t, 1, len(v.appendSyncOnlyDuties(existing, nil)))

	// A key the client does not hold is skipped without ending the scan, a member
	// with a row keeps it, and a member listed twice gets a single row.
	got := v.appendSyncOnlyDuties(existing, &ethpb.SyncCommitteeDutiesResponse{Duties: []*ethpb.SyncCommitteeDuty{
		{Pubkey: pkStranger[:], ValidatorIndex: 3},
		{Pubkey: pkAttester[:], ValidatorIndex: 1},
		{Pubkey: pkExited[:], ValidatorIndex: 2},
		{Pubkey: pkExited[:], ValidatorIndex: 2},
	}})

	require.Equal(t, 2, len(got))
	assert.Equal(t, primitives.Slot(9), got[0].AttesterSlot)
	assert.DeepEqual(t, pkExited[:], got[1].PublicKey)
	assert.Equal(t, primitives.ValidatorIndex(2), got[1].ValidatorIndex)
	assert.Equal(t, true, got[1].IsSyncCommittee)
	assert.Equal(t, ethpb.ValidatorStatus_EXITED, got[1].Status)
}

func TestFilteredKeysAndIndices(t *testing.T) {
	pkActive := bytesutil.ToBytes48([]byte{1})
	pkPending := bytesutil.ToBytes48([]byte{2})
	pkExited := bytesutil.ToBytes48([]byte{3})
	pkUnknown := bytesutil.ToBytes48([]byte{4}) // not in pubkeyToStatus
	pkActive2 := bytesutil.ToBytes48([]byte{5})

	v := &validator{
		pubkeyToStatus: map[pubkey]*validatorStatus{
			pkActive:  {status: &ethpb.ValidatorStatusResponse{Status: ethpb.ValidatorStatus_ACTIVE}, index: 99},
			pkPending: {status: &ethpb.ValidatorStatusResponse{Status: ethpb.ValidatorStatus_PENDING, ActivationEpoch: 10}, index: 50},
			pkExited:  {status: &ethpb.ValidatorStatusResponse{Status: ethpb.ValidatorStatus_EXITED}, index: 7},
			// pkActive2 has a smaller index than pkActive to verify sorting.
			pkActive2: {status: &ethpb.ValidatorStatusResponse{Status: ethpb.ValidatorStatus_ACTIVE}, index: 3},
		},
	}

	// At epoch 5, pkPending's activation epoch (10) hasn't been reached. pkExited
	// (7) stays in: it may still have a sync committee duty to serve.
	keys, idx := v.filteredKeysAndIndices([][fieldparams.BLSPubkeyLength]byte{pkActive, pkPending, pkExited, pkUnknown, pkActive2}, 5)

	// Indices are sorted; pkActive2 (3) precedes pkExited (7) and pkActive (99).
	require.DeepEqual(t, []primitives.ValidatorIndex{3, 7, 99}, idx)
	require.Equal(t, 3, len(keys))

	// At epoch 10, pkPending qualifies (activation epoch reached).
	keys, idx = v.filteredKeysAndIndices([][fieldparams.BLSPubkeyLength]byte{pkActive, pkPending, pkExited, pkUnknown, pkActive2}, 10)
	require.DeepEqual(t, []primitives.ValidatorIndex{3, 7, 50, 99}, idx)
	require.Equal(t, 4, len(keys))
}

// expectNoSubnetSubscription fails the test on any SubscribeCommitteeSubnets call.
// The subscription runs in its own goroutine, so cleanup leaves it time to land.
func expectNoSubnetSubscription(t *testing.T, client *validatormock.MockValidatorClient) {
	client.EXPECT().SubscribeCommitteeSubnets(gomock.Any(), gomock.Any()).Times(0)
	t.Cleanup(func() { time.Sleep(100 * time.Millisecond) })
}

// A validator that exits keeps its sync committee seat until the period ends, so
// the split duties path must carry that duty without an attester assignment.
func TestSplitDuties_ExitedSyncCommitteeMember(t *testing.T) {
	const (
		epoch     = primitives.Epoch(5)
		activeIdx = primitives.ValidatorIndex(42)
		exitedIdx = primitives.ValidatorIndex(7)
	)
	spe := params.BeaconConfig().SlotsPerEpoch
	indices := []primitives.ValidatorIndex{exitedIdx, activeIdx}
	root := make([]byte, 32)

	// setup returns a validator holding an active key and a second key whose cached
	// status is exitedStatus.
	setup := func(t *testing.T, exitedStatus ethpb.ValidatorStatus) (*validator, *validatormock.MockValidatorClient, keypair, keypair) {
		params.SetupTestConfigCleanup(t)
		cfg := params.BeaconConfig().Copy()
		cfg.AltairForkEpoch = 0
		cfg.FuluForkEpoch = 0
		cfg.GloasForkEpoch = 0
		params.OverrideBeaconConfig(cfg)

		ctrl := gomock.NewController(t)
		client := validatormock.NewMockValidatorClient(ctrl)
		active, exited := randKeypair(t), randKeypair(t)
		v := &validator{
			validatorClient: client,
			duties:          &dutyStore{},
			pubkeyToStatus: map[pubkey]*validatorStatus{
				active.pub: {publicKey: active.pub[:], status: &ethpb.ValidatorStatusResponse{Status: ethpb.ValidatorStatus_ACTIVE}, index: activeIdx},
				exited.pub: {publicKey: exited.pub[:], status: &ethpb.ValidatorStatusResponse{Status: exitedStatus}, index: exitedIdx},
			},
			// Canned proofs let the async subnet subscription run without a keymanager.
			aggSelector: &stubAggregatorSelector{proofs: map[pubkey][]byte{active.pub: []byte("proof")}},
		}
		return v, client, active, exited
	}

	// expectDuties arms the four split endpoints for e: only the active key has an
	// attester assignment, and syncMembers sit in the sync committee.
	expectDuties := func(client *validatormock.MockValidatorClient, e primitives.Epoch, active keypair, syncMembers ...*ethpb.SyncCommitteeDuty) {
		client.EXPECT().AttesterDuties(gomock.Any(), e, indices).Return(&ethpb.AttesterDutiesResponse{
			DependentRoot: root,
			Duties: []*ethpb.AttesterDuty{{
				Pubkey: active.pub[:], ValidatorIndex: activeIdx,
				Slot: primitives.Slot(e)*spe + 3, CommitteeIndex: 1, CommitteeLength: 64, CommitteesAtSlot: 4,
			}},
		}, nil)
		client.EXPECT().ProposerDuties(gomock.Any(), e).Return(&ethpb.ProposerDutiesResponse{DependentRoot: root}, nil)
		client.EXPECT().SyncCommitteeDuties(gomock.Any(), e, indices).Return(&ethpb.SyncCommitteeDutiesResponse{Duties: syncMembers}, nil)
		client.EXPECT().PTCDuties(gomock.Any(), e, indices).Return(&ethpb.PTCDutiesResponse{DependentRoot: root}, nil)
	}

	// expectResubscribe arms one SubscribeCommitteeSubnets call and waits for the
	// async subscription goroutine at cleanup, so it can't leak into the next subtest.
	expectResubscribe := func(t *testing.T, client *validatormock.MockValidatorClient) {
		var wg sync.WaitGroup
		wg.Add(1)
		client.EXPECT().SubscribeCommitteeSubnets(gomock.Any(), gomock.Any()).DoAndReturn(
			func(_ context.Context, req *ethpb.CommitteeSubnetsSubscribeRequest) (*emptypb.Empty, error) {
				// An exited key has no attestation subnet to subscribe to.
				for _, idx := range req.ValidatorIndices {
					assert.Equal(t, activeIdx, idx)
				}
				wg.Done()
				return &emptypb.Empty{}, nil
			})
		t.Cleanup(func() { util.WaitTimeout(&wg, 2*time.Second) })
	}

	// seedMissingNext writes current as the epoch's duties with every next-epoch
	// type still to fetch: the shape promoteDuties and fetchAllDuties leave behind.
	seedMissingNext := func(v *validator, idx []primitives.ValidatorIndex, current ...*ethpb.ValidatorDuty) {
		var data dutyStoreData
		data.setFromContainer(&ethpb.ValidatorDutiesContainer{CurrentEpochDuties: current})
		data.epoch = epoch
		data.indices = idx
		data.missingNext = missingNextAll
		v.duties.write(data)
	}

	requireSyncRoles := func(t *testing.T, roles []validatorRole) {
		require.Equal(t, 2, len(roles))
		assert.Equal(t, roleSyncCommittee, roles[0])
		assert.Equal(t, roleSyncCommitteeAggregator, roles[1])
	}

	t.Run("gets a sync-only duty for the current epoch", func(t *testing.T) {
		v, client, active, exited := setup(t, ethpb.ValidatorStatus_EXITED)
		expectDuties(client, epoch, active,
			&ethpb.SyncCommitteeDuty{Pubkey: active.pub[:], ValidatorIndex: activeIdx},
			&ethpb.SyncCommitteeDuty{Pubkey: exited.pub[:], ValidatorIndex: exitedIdx},
		)

		require.NoError(t, v.updateDutiesSplit(t.Context(), epoch, indices))

		require.Equal(t, 2, v.duties.snapshot().currentDutyCount())
		d, ok := v.duties.currentDuty(exited.pub)
		require.Equal(t, true, ok)
		assert.Equal(t, exitedIdx, d.ValidatorIndex)
		assert.Equal(t, true, d.IsSyncCommittee)
		assert.Equal(t, ethpb.ValidatorStatus_EXITED, d.Status)
		assert.Equal(t, uint64(0), d.CommitteeLength)

		// The active key is untouched: a single row carrying both of its duties.
		d, ok = v.duties.currentDuty(active.pub)
		require.Equal(t, true, ok)
		assert.Equal(t, primitives.Slot(epoch)*spe+3, d.AttesterSlot)
		assert.Equal(t, true, d.IsSyncCommittee)
		assert.Equal(t, ethpb.ValidatorStatus_ACTIVE, d.Status)

		roles, err := v.RolesAt(t.Context(), primitives.Slot(epoch)*spe+1)
		require.NoError(t, err)
		requireSyncRoles(t, roles[exited.pub])
	})

	t.Run("is recorded as exited while the status cache lags behind the exit", func(t *testing.T) {
		// The cache is refreshed after the duties at an epoch boundary, so during the
		// exit epoch it still reports the validator as exiting.
		v, client, active, exited := setup(t, ethpb.ValidatorStatus_EXITING)
		expectDuties(client, epoch, active, &ethpb.SyncCommitteeDuty{Pubkey: exited.pub[:], ValidatorIndex: exitedIdx})

		require.NoError(t, v.updateDutiesSplit(t.Context(), epoch, indices))

		d, ok := v.duties.currentDuty(exited.pub)
		require.Equal(t, true, ok)
		assert.Equal(t, true, d.IsSyncCommittee)
		// An exiting status would have the row handled as an attester's.
		assert.Equal(t, ethpb.ValidatorStatus_EXITED, d.Status)
	})

	t.Run("is carried into the next epoch and across promotion", func(t *testing.T) {
		v, client, active, exited := setup(t, ethpb.ValidatorStatus_EXITING)
		// The exited key's committee only starts at epoch+1.
		expectDuties(client, epoch, active)
		require.NoError(t, v.updateDutiesSplit(t.Context(), epoch, indices))
		require.Equal(t, 1, v.duties.snapshot().currentDutyCount())

		expectDuties(client, epoch+1, active, &ethpb.SyncCommitteeDuty{Pubkey: exited.pub[:], ValidatorIndex: exitedIdx})
		expectResubscribe(t, client)
		require.NoError(t, v.ensureNextEpochDuties(t.Context()))

		snap := v.duties.snapshot()
		assert.Equal(t, missingNextDuties(0), snap.missingNext())
		require.Equal(t, 2, snap.nextDutyCount())
		assert.Equal(t, true, v.duties.isNextSyncCommittee(exitedIdx))
		assert.Equal(t, false, v.duties.isSyncCommittee(exitedIdx))

		// No role before the boundary, except at the last slot: that sync message
		// belongs to the next epoch's committee.
		roles, err := v.RolesAt(t.Context(), primitives.Slot(epoch)*spe+1)
		require.NoError(t, err)
		require.Equal(t, 1, len(roles[exited.pub]))
		assert.Equal(t, roleUnknown, roles[exited.pub][0])
		roles, err = v.RolesAt(t.Context(), primitives.Slot(epoch+1)*spe-1)
		require.NoError(t, err)
		requireSyncRoles(t, roles[exited.pub])

		// The boundary promotes the cached duties without any request. The cache
		// still says exiting; the promoted row must not go back to it.
		require.Equal(t, true, v.duties.canPromote(epoch+1, indices))
		require.NoError(t, v.updateDutiesSplit(t.Context(), epoch+1, indices))

		d, ok := v.duties.currentDuty(exited.pub)
		require.Equal(t, true, ok)
		assert.Equal(t, true, d.IsSyncCommittee)
		assert.Equal(t, ethpb.ValidatorStatus_EXITED, d.Status)
		roles, err = v.RolesAt(t.Context(), primitives.Slot(epoch+1)*spe+1)
		require.NoError(t, err)
		requireSyncRoles(t, roles[exited.pub])
	})

	t.Run("is added when only the sync duties were still missing", func(t *testing.T) {
		v, client, active, exited := setup(t, ethpb.ValidatorStatus_EXITED)
		// The attester spine is cached for both epochs; the sync fetch had failed.
		{
			var data dutyStoreData
			data.setFromContainer(&ethpb.ValidatorDutiesContainer{
				CurrentEpochDuties: []*ethpb.ValidatorDuty{{
					PublicKey: active.pub[:], ValidatorIndex: activeIdx, CommitteeLength: 64,
					AttesterSlot: primitives.Slot(epoch)*spe + 3, Status: ethpb.ValidatorStatus_ACTIVE,
				}},
				NextEpochDuties: []*ethpb.ValidatorDuty{{
					PublicKey: active.pub[:], ValidatorIndex: activeIdx, CommitteeLength: 64,
					AttesterSlot: primitives.Slot(epoch+1)*spe + 7, Status: ethpb.ValidatorStatus_ACTIVE,
				}},
			})
			data.epoch = epoch
			data.indices = indices
			data.missingNext = missingNextSync
			v.duties.write(data)
		}

		// Only the sync duties are re-fetched.
		client.EXPECT().SyncCommitteeDuties(gomock.Any(), epoch+1, indices).Return(&ethpb.SyncCommitteeDutiesResponse{
			Duties: []*ethpb.SyncCommitteeDuty{{Pubkey: exited.pub[:], ValidatorIndex: exitedIdx}},
		}, nil)
		expectResubscribe(t, client)

		require.NoError(t, v.ensureNextEpochDuties(t.Context()))

		snap := v.duties.snapshot()
		assert.Equal(t, missingNextDuties(0), snap.missingNext())
		require.Equal(t, 2, snap.nextDutyCount())
		assert.Equal(t, true, v.duties.isNextSyncCommittee(exitedIdx))
		assert.Equal(t, false, v.duties.isNextSyncCommittee(activeIdx))
	})

	t.Run("alone in the wallet, empty attester duties are final", func(t *testing.T) {
		v, client, active, _ := setup(t, ethpb.ValidatorStatus_EXITED)
		delete(v.pubkeyToStatus, active.pub)
		only := []primitives.ValidatorIndex{exitedIdx}
		seedMissingNext(v, only)

		client.EXPECT().AttesterDuties(gomock.Any(), epoch+1, only).Return(&ethpb.AttesterDutiesResponse{DependentRoot: root}, nil)
		client.EXPECT().ProposerDuties(gomock.Any(), epoch+1).Return(&ethpb.ProposerDutiesResponse{DependentRoot: root}, nil)
		client.EXPECT().SyncCommitteeDuties(gomock.Any(), epoch+1, only).Return(&ethpb.SyncCommitteeDutiesResponse{}, nil)
		client.EXPECT().PTCDuties(gomock.Any(), epoch+1, only).Return(&ethpb.PTCDutiesResponse{DependentRoot: root}, nil)
		// With no duty at all there is no subnet to subscribe to.
		expectNoSubnetSubscription(t, client)

		require.NoError(t, v.ensureNextEpochDuties(t.Context()))

		// Settled: nothing is left to re-fetch on every remaining slot of the epoch.
		assert.Equal(t, missingNextDuties(0), v.duties.snapshot().missingNext())
		assert.Equal(t, false, v.duties.needsNextFetch())
	})

	t.Run("an active key outside the requested set does not force a retry", func(t *testing.T) {
		// The active key is held but not requested (quarantined pending its
		// doppelganger check, say), so no attester duty can come back for it.
		v, client, _, _ := setup(t, ethpb.ValidatorStatus_EXITED)
		only := []primitives.ValidatorIndex{exitedIdx}
		seedMissingNext(v, only)

		client.EXPECT().AttesterDuties(gomock.Any(), epoch+1, only).Return(&ethpb.AttesterDutiesResponse{DependentRoot: root}, nil)
		client.EXPECT().ProposerDuties(gomock.Any(), epoch+1).Return(&ethpb.ProposerDutiesResponse{DependentRoot: root}, nil)
		client.EXPECT().SyncCommitteeDuties(gomock.Any(), epoch+1, only).Return(&ethpb.SyncCommitteeDutiesResponse{}, nil)
		client.EXPECT().PTCDuties(gomock.Any(), epoch+1, only).Return(&ethpb.PTCDutiesResponse{DependentRoot: root}, nil)
		expectNoSubnetSubscription(t, client)

		require.NoError(t, v.ensureNextEpochDuties(t.Context()))

		assert.Equal(t, missingNextDuties(0), v.duties.snapshot().missingNext())
	})

	t.Run("empty attester duties are still retried while a key is active", func(t *testing.T) {
		// No assignment for a key that counts as active: a wrong answer, or the
		// last attester of the wallet exiting at the next epoch.
		v, client, _, exited := setup(t, ethpb.ValidatorStatus_EXITED)
		seedMissingNext(v, indices)

		client.EXPECT().AttesterDuties(gomock.Any(), epoch+1, indices).Return(&ethpb.AttesterDutiesResponse{DependentRoot: root}, nil).Times(2)
		client.EXPECT().ProposerDuties(gomock.Any(), epoch+1).Return(&ethpb.ProposerDutiesResponse{DependentRoot: root}, nil).Times(2)
		client.EXPECT().SyncCommitteeDuties(gomock.Any(), epoch+1, indices).Return(&ethpb.SyncCommitteeDutiesResponse{
			Duties: []*ethpb.SyncCommitteeDuty{{Pubkey: exited.pub[:], ValidatorIndex: exitedIdx}},
		}, nil).Times(2)
		client.EXPECT().PTCDuties(gomock.Any(), epoch+1, indices).Return(&ethpb.PTCDutiesResponse{DependentRoot: root}, nil).Times(2)
		expectNoSubnetSubscription(t, client)

		require.NoError(t, v.ensureNextEpochDuties(t.Context()))

		// The attester duties stay flagged: fetched again next slot, never promoted.
		snap := v.duties.snapshot()
		assert.Equal(t, missingNextAttester, snap.missingNext())
		assert.Equal(t, true, v.duties.needsNextFetch())
		assert.Equal(t, false, v.duties.canPromote(epoch+1, indices))
		// An answer that may be wrong does not set the dependent root to compare
		// head events against.
		assert.Equal(t, 0, len(v.duties.currDependentRoot()))
		// The sync committee seat is kept: the epoch's last slot signs for it.
		assert.Equal(t, true, v.duties.isNextSyncCommittee(exitedIdx))
		roles, err := v.RolesAt(t.Context(), primitives.Slot(epoch+1)*spe-1)
		require.NoError(t, err)
		requireSyncRoles(t, roles[exited.pub])

		// The next slot fetches again and, with nothing new, leaves the store alone.
		require.NoError(t, v.ensureNextEpochDuties(t.Context()))
		assert.Equal(t, snap.revision, v.duties.snapshot().revision)
	})

	t.Run("empty attester duties do not hide another type that failed", func(t *testing.T) {
		v, client, _, _ := setup(t, ethpb.ValidatorStatus_EXITED)
		seedMissingNext(v, indices)

		client.EXPECT().AttesterDuties(gomock.Any(), epoch+1, indices).Return(&ethpb.AttesterDutiesResponse{DependentRoot: root}, nil)
		client.EXPECT().ProposerDuties(gomock.Any(), epoch+1).Return(&ethpb.ProposerDutiesResponse{DependentRoot: root}, nil)
		client.EXPECT().SyncCommitteeDuties(gomock.Any(), epoch+1, indices).Return(&ethpb.SyncCommitteeDutiesResponse{}, nil)
		client.EXPECT().PTCDuties(gomock.Any(), epoch+1, indices).Return(nil, errors.New("unavailable"))
		expectNoSubnetSubscription(t, client)

		require.NoError(t, v.ensureNextEpochDuties(t.Context()))

		// Flagging the attester duties keeps the PTC duties flagged too.
		assert.Equal(t, missingNextAttester|missingNextPtc, v.duties.snapshot().missingNext())
	})

	t.Run("a sync duty for a key the client does not hold is ignored", func(t *testing.T) {
		v, client, active, _ := setup(t, ethpb.ValidatorStatus_EXITED)
		stranger := randKeypair(t)
		expectDuties(client, epoch, active, &ethpb.SyncCommitteeDuty{Pubkey: stranger.pub[:], ValidatorIndex: 99})

		require.NoError(t, v.updateDutiesSplit(t.Context(), epoch, indices))

		require.Equal(t, 1, v.duties.snapshot().currentDutyCount())
		_, ok := v.duties.currentDuty(stranger.pub)
		assert.Equal(t, false, ok)
	})
}

// Drives the split duties path through an exit and a sync committee period
// boundary the way the runner does (duties at the epoch boundary, the status cache
// refreshed after them and an epoch behind, next-epoch duties fetched during the
// epoch) and checks the roles of every slot against the protocol: a validator
// attests while it is active, and signs for the sync committee of the next slot's
// epoch whether it is active or not.
func TestSplitDuties_RolesAcrossExitAndSyncPeriodBoundary(t *testing.T) {
	type member struct {
		kp         keypair
		index      primitives.ValidatorIndex
		exits      bool
		syncPeriod uint64 // the one period it sits in the sync committee for
	}

	run := func(t *testing.T, members []*member) {
		params.SetupTestConfigCleanup(t)
		cfg := params.BeaconConfig().Copy()
		cfg.AltairForkEpoch = 0
		cfg.FuluForkEpoch = 0
		cfg.GloasForkEpoch = 0
		params.OverrideBeaconConfig(cfg)

		spe := params.BeaconConfig().SlotsPerEpoch
		// The first epoch of the second sync committee period.
		boundary := params.BeaconConfig().EpochsPerSyncCommitteePeriod
		exitEpoch := boundary - 4

		byIndex := make(map[primitives.ValidatorIndex]*member, len(members))
		keys := make([][fieldparams.BLSPubkeyLength]byte, 0, len(members))
		proofs := make(map[pubkey][]byte, len(members))
		for _, m := range members {
			byIndex[m.index] = m
			keys = append(keys, m.kp.pub)
			proofs[m.kp.pub] = []byte("proof")
		}

		// The chain as the beacon node sees it at an epoch.
		active := func(m *member, e primitives.Epoch) bool { return !m.exits || e < exitEpoch }
		inSyncCommittee := func(m *member, e primitives.Epoch) bool {
			return slots.SyncCommitteePeriod(e) == m.syncPeriod
		}
		attesterSlot := func(m *member, e primitives.Epoch) primitives.Slot {
			return primitives.Slot(e)*spe + primitives.Slot(m.index)%spe
		}
		status := func(m *member, e primitives.Epoch) ethpb.ValidatorStatus {
			switch {
			case !m.exits:
				return ethpb.ValidatorStatus_ACTIVE
			case e < exitEpoch:
				return ethpb.ValidatorStatus_EXITING
			default:
				return ethpb.ValidatorStatus_EXITED
			}
		}

		ctrl := gomock.NewController(t)
		client := validatormock.NewMockValidatorClient(ctrl)
		root := make([]byte, 32)
		client.EXPECT().AttesterDuties(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
			func(_ context.Context, e primitives.Epoch, indices []primitives.ValidatorIndex) (*ethpb.AttesterDutiesResponse, error) {
				resp := &ethpb.AttesterDutiesResponse{DependentRoot: root}
				for _, idx := range indices {
					m := byIndex[idx]
					if !active(m, e) {
						continue
					}
					resp.Duties = append(resp.Duties, &ethpb.AttesterDuty{
						Pubkey: m.kp.pub[:], ValidatorIndex: idx, Slot: attesterSlot(m, e),
						CommitteeIndex: 1, CommitteeLength: 64, CommitteesAtSlot: 4,
					})
				}
				return resp, nil
			}).AnyTimes()
		client.EXPECT().ProposerDuties(gomock.Any(), gomock.Any()).Return(&ethpb.ProposerDutiesResponse{DependentRoot: root}, nil).AnyTimes()
		client.EXPECT().SyncCommitteeDuties(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
			func(_ context.Context, e primitives.Epoch, indices []primitives.ValidatorIndex) (*ethpb.SyncCommitteeDutiesResponse, error) {
				resp := &ethpb.SyncCommitteeDutiesResponse{}
				for _, idx := range indices {
					if m := byIndex[idx]; inSyncCommittee(m, e) {
						resp.Duties = append(resp.Duties, &ethpb.SyncCommitteeDuty{Pubkey: m.kp.pub[:], ValidatorIndex: idx})
					}
				}
				return resp, nil
			}).AnyTimes()
		client.EXPECT().PTCDuties(gomock.Any(), gomock.Any(), gomock.Any()).Return(&ethpb.PTCDutiesResponse{DependentRoot: root}, nil).AnyTimes()
		// Subscriptions are sent from their own goroutines. Each one is waited for
		// below, so that none outlives the test.
		subscribed := make(chan struct{}, 1)
		client.EXPECT().SubscribeCommitteeSubnets(gomock.Any(), gomock.Any()).DoAndReturn(
			func(_ context.Context, req *ethpb.CommitteeSubnetsSubscribeRequest) (*emptypb.Empty, error) {
				// The beacon node rejects an empty subscription, and only an attester
				// has a subnet to subscribe to, for the slot it attests in.
				assert.Equal(t, true, len(req.ValidatorIndices) > 0, "Sent an empty subnet subscription")
				for i, idx := range req.ValidatorIndices {
					m, e := byIndex[idx], slots.ToEpoch(req.Slots[i])
					assert.Equal(t, true, active(m, e) && req.Slots[i] == attesterSlot(m, e), "Subscribed a validator to a slot it does not attest in")
				}
				subscribed <- struct{}{}
				return &emptypb.Empty{}, nil
			}).AnyTimes()
		attesting := func(e primitives.Epoch) bool {
			return slices.ContainsFunc(members, func(m *member) bool { return active(m, e) })
		}

		v := &validator{
			validatorClient: client,
			duties:          &dutyStore{},
			aggSelector:     &stubAggregatorSelector{proofs: proofs},
		}
		// refreshStatuses fills the status cache with the statuses as of epoch e.
		refreshStatuses := func(e primitives.Epoch) {
			cache := make(map[pubkey]*validatorStatus, len(members))
			for _, m := range members {
				cache[m.kp.pub] = &validatorStatus{
					publicKey: m.kp.pub[:],
					status:    &ethpb.ValidatorStatusResponse{Status: status(m, e)},
					index:     m.index,
				}
			}
			v.pubkeyToStatusLock.Lock()
			v.pubkeyToStatus = cache
			v.pubkeyToStatusLock.Unlock()
		}

		start, end := exitEpoch-2, boundary+2
		refreshStatuses(start - 2)
		for e := start; e <= end; e++ {
			// The runner updates the duties at the epoch boundary and only then
			// refreshes the status cache, from a head state still in the last epoch.
			_, indices := v.filteredKeysAndIndices(keys, e)
			require.NoError(t, v.updateDutiesSplit(t.Context(), e, indices))
			refreshStatuses(e - 1)

			first := primitives.Slot(e) * spe
			for s := first; s < first+spe; s++ {
				// Next-epoch duties are fetched in the background, slot after slot
				// until none is missing.
				if s >= first+nextDutiesFetchSlot() && v.duties.needsNextFetch() {
					revision := v.duties.snapshot().revision
					require.NoError(t, v.ensureNextEpochDuties(t.Context()))
					// Newly stored duties are followed by a subnet subscription for
					// the attesters among them.
					if v.duties.snapshot().revision != revision && attesting(e) {
						select {
						case <-subscribed:
						case <-time.After(2 * time.Second):
							t.Fatalf("No subnet subscription after fetching the duties of epoch %d", e+1)
						}
					}
				}
				roles, err := v.RolesAt(t.Context(), s)
				require.NoError(t, err)
				rewarded := false
				for _, m := range members {
					got := roles[m.kp.pub]
					wantAttester := active(m, e) && s == attesterSlot(m, e)
					// A sync message is included in the next slot, so the committee of
					// that slot's epoch signs it.
					wantSync := inSyncCommittee(m, slots.ToEpoch(s+1))
					if slices.Contains(got, roleAttester) != wantAttester {
						t.Fatalf("Validator %d at slot %d of epoch %d: attester role is %t, want %t", m.index, s-first, e, !wantAttester, wantAttester)
					}
					if slices.Contains(got, roleSyncCommittee) != wantSync {
						t.Fatalf("Validator %d at slot %d of epoch %d: sync committee role is %t, want %t", m.index, s-first, e, !wantSync, wantSync)
					}
					rewarded = rewarded || wantAttester || wantSync
				}
				// The duty-aware shutdown must see the same duties.
				if v.hasRewardedDutyAt(s) != rewarded {
					t.Fatalf("Slot %d of epoch %d: rewarded duty reported as %t, want %t", s-first, e, !rewarded, rewarded)
				}
			}
		}
		select {
		case <-subscribed:
			t.Fatal("A subnet subscription was sent with no attester among the duties")
		default:
		}
	}

	t.Run("beside a validator that stays active", func(t *testing.T) {
		run(t, []*member{
			{kp: randKeypair(t), index: 11, syncPeriod: 1},              // stays active
			{kp: randKeypair(t), index: 22, exits: true, syncPeriod: 0}, // exits during its period
			{kp: randKeypair(t), index: 33, exits: true, syncPeriod: 1}, // exits before its period
		})
	})

	t.Run("when every validator exits", func(t *testing.T) {
		run(t, []*member{
			{kp: randKeypair(t), index: 22, exits: true, syncPeriod: 0},
			{kp: randKeypair(t), index: 33, exits: true, syncPeriod: 1},
		})
	})

	t.Run("a single validator exiting during its period", func(t *testing.T) {
		run(t, []*member{{kp: randKeypair(t), index: 22, exits: true, syncPeriod: 0}})
	})
}

func TestUpdateDutiesSplit_NoEligibleKeysStoresEmptySet(t *testing.T) {
	v := &validator{duties: &dutyStore{}, aggSelector: &distributedSelector{}}
	require.NoError(t, v.updateDutiesSplit(t.Context(), 5, nil))
	require.Equal(t, true, v.duties.isInitialized())

	// Role lookups must return no roles rather than erroring every slot.
	roles, err := v.RolesAt(t.Context(), primitives.Slot(5*uint64(params.BeaconConfig().SlotsPerEpoch)))
	require.NoError(t, err)
	assert.Equal(t, 0, len(roles))
}

func TestUpdateDutiesCombined_NoEligibleKeysStoresEmptySet(t *testing.T) {
	// No mock client: with zero keys the pre-Gloas path must not issue a Duties
	// RPC (which on REST would fetch the entire validator set).
	v := &validator{duties: &dutyStore{}, aggSelector: &distributedSelector{}}
	require.NoError(t, v.updateDutiesCombined(t.Context(), 3, nil))
	require.Equal(t, true, v.duties.isInitialized())

	roles, err := v.RolesAt(t.Context(), primitives.Slot(3*uint64(params.BeaconConfig().SlotsPerEpoch)))
	require.NoError(t, err)
	assert.Equal(t, 0, len(roles))
}

// activeStatusFor seeds a status map marking kp active, so duty filtering
// keeps it eligible.
func activeStatusFor(kp keypair) map[pubkey]*validatorStatus {
	return map[pubkey]*validatorStatus{
		kp.pub: {publicKey: kp.pub[:], status: &ethpb.ValidatorStatusResponse{Status: ethpb.ValidatorStatus_ACTIVE}},
	}
}
