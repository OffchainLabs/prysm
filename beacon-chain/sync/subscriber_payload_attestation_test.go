package sync

import (
	"errors"
	"testing"

	mock "github.com/OffchainLabs/prysm/v7/beacon-chain/blockchain/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/cache"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/operations/payloadattestation"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/crypto/bls"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
)

func TestPayloadAttestationSubscriber_WrongMessage(t *testing.T) {
	s := &Service{
		payloadAttestationCache: &cache.PayloadAttestationCache{},
		cfg:                     &config{chain: &mock.ChainService{}},
	}
	err := s.payloadAttestationSubscriber(t.Context(), &ethpb.SignedVoluntaryExit{})
	require.ErrorIs(t, err, errWrongMessage)
}

func TestPayloadAttestationSubscriber_NilData(t *testing.T) {
	s := &Service{
		payloadAttestationCache: &cache.PayloadAttestationCache{},
		cfg:                     &config{chain: &mock.ChainService{}},
	}
	err := s.payloadAttestationSubscriber(t.Context(), &ethpb.PayloadAttestationMessage{})
	require.ErrorIs(t, err, errNilMessage)
}

func TestPayloadAttestationSubscriber_NoPool(t *testing.T) {
	setGloasAtGenesis(t)
	st, _ := util.DeterministicGenesisStateGloas(t, 64)
	ptc, err := st.PayloadCommitteeReadOnly(0)
	require.NoError(t, err)
	require.NotEmpty(t, ptc)

	s := &Service{
		payloadAttestationCache: &cache.PayloadAttestationCache{},
		cfg: &config{
			chain:                  &mock.ChainService{State: st},
			payloadAttestationPool: payloadattestation.NewPool(),
			operationNotifier:      &mock.MockOperationNotifier{},
		},
	}
	msg := &ethpb.PayloadAttestationMessage{
		ValidatorIndex: ptc[0],
		Data: &ethpb.PayloadAttestationData{
			BeaconBlockRoot: make([]byte, 32),
			Slot:            0,
		},
		Signature: bls.NewAggregateSignature().Marshal(),
	}
	require.NoError(t, s.payloadAttestationSubscriber(t.Context(), msg))
}

func TestPayloadAttestationSubscriber_StateLookupError(t *testing.T) {
	lookupErr := errors.New("state lookup failed")
	s := &Service{
		payloadAttestationCache: &cache.PayloadAttestationCache{},
		cfg: &config{
			chain: &mock.ChainService{
				PtcLookupStateErr: lookupErr,
			},
			payloadAttestationPool: payloadattestation.NewPool(),
			operationNotifier:      &mock.MockOperationNotifier{},
		},
	}
	msg := &ethpb.PayloadAttestationMessage{
		ValidatorIndex: 0,
		Data: &ethpb.PayloadAttestationData{
			BeaconBlockRoot: make([]byte, 32),
			Slot:            0,
		},
		Signature: make([]byte, 96),
	}
	require.ErrorIs(t, s.payloadAttestationSubscriber(t.Context(), msg), lookupErr)
}

func TestPayloadAttestationSubscriber_NoCoveringState(t *testing.T) {
	pool := payloadattestation.NewPool()
	s := &Service{
		payloadAttestationCache: &cache.PayloadAttestationCache{},
		cfg: &config{
			chain:                  &mock.ChainService{},
			payloadAttestationPool: pool,
			operationNotifier:      &mock.MockOperationNotifier{},
		},
	}
	msg := &ethpb.PayloadAttestationMessage{
		ValidatorIndex: 0,
		Data: &ethpb.PayloadAttestationData{
			BeaconBlockRoot: make([]byte, 32),
			Slot:            0,
		},
		Signature: make([]byte, 96),
	}
	require.NoError(t, s.payloadAttestationSubscriber(t.Context(), msg))
	require.Equal(t, 0, len(pool.PendingPayloadAttestations(0)))
}

func TestPayloadAttestationSubscriber_ValidatorInPTC(t *testing.T) {
	setGloasAtGenesis(t)
	st, _ := util.DeterministicGenesisStateGloas(t, 64)
	ptc, err := st.PayloadCommitteeReadOnly(0)
	require.NoError(t, err)
	require.NotEmpty(t, ptc)

	pool := payloadattestation.NewPool()
	s := &Service{
		payloadAttestationCache: &cache.PayloadAttestationCache{},
		cfg: &config{
			chain:                  &mock.ChainService{State: st},
			payloadAttestationPool: pool,
			operationNotifier:      &mock.MockOperationNotifier{},
		},
	}
	msg := &ethpb.PayloadAttestationMessage{
		ValidatorIndex: ptc[0],
		Data: &ethpb.PayloadAttestationData{
			BeaconBlockRoot: make([]byte, 32),
			Slot:            0,
		},
		Signature: bls.NewAggregateSignature().Marshal(),
	}
	require.NoError(t, s.payloadAttestationSubscriber(t.Context(), msg))
	require.Equal(t, 1, len(pool.PendingPayloadAttestations(0)))
}

func TestPayloadAttestationSubscriber_ValidatorNotInPTC(t *testing.T) {
	setGloasAtGenesis(t)
	st, _ := util.DeterministicGenesisStateGloas(t, 64)
	ptc, err := st.PayloadCommitteeReadOnly(0)
	require.NoError(t, err)

	ptcSet := make(map[primitives.ValidatorIndex]bool, len(ptc))
	for _, idx := range ptc {
		ptcSet[idx] = true
	}
	var notInPTC primitives.ValidatorIndex
	for i := range primitives.ValidatorIndex(64) {
		if !ptcSet[i] {
			notInPTC = i
			break
		}
	}

	s := &Service{
		payloadAttestationCache: &cache.PayloadAttestationCache{},
		cfg: &config{
			chain:                  &mock.ChainService{State: st},
			payloadAttestationPool: payloadattestation.NewPool(),
			operationNotifier:      &mock.MockOperationNotifier{},
		},
	}
	msg := &ethpb.PayloadAttestationMessage{
		ValidatorIndex: notInPTC,
		Data: &ethpb.PayloadAttestationData{
			BeaconBlockRoot: make([]byte, 32),
			Slot:            0,
		},
		Signature: make([]byte, 96),
	}
	require.ErrorContains(t, "not in PTC", s.payloadAttestationSubscriber(t.Context(), msg))
}

func setGloasAtGenesis(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.FuluForkEpoch = 0
	cfg.GloasForkEpoch = 0
	params.OverrideBeaconConfig(cfg)
}
