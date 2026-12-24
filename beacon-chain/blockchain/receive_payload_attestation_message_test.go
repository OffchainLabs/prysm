package blockchain

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/transition"
	mockExecution "github.com/OffchainLabs/prysm/v7/beacon-chain/execution/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
)

func TestReceivePayloadAttestationMessage_NilMessage(t *testing.T) {
	s, _ := setupGloasService(t, &mockExecution.EngineClient{})
	err := s.ReceivePayloadAttestationMessage(t.Context(), nil)
	require.ErrorContains(t, "nil payload attestation message", err)
}

func TestReceivePayloadAttestationMessage_NilData(t *testing.T) {
	s, _ := setupGloasService(t, &mockExecution.EngineClient{})
	msg := &ethpb.PayloadAttestationMessage{}
	err := s.ReceivePayloadAttestationMessage(t.Context(), msg)
	require.ErrorContains(t, "nil payload attestation message", err)
}

func TestReceivePayloadAttestationMessage_ValidatorNotInPTC(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig()
	cfg.GloasForkEpoch = 0
	params.OverrideBeaconConfig(cfg)

	s, _ := setupGloasService(t, &mockExecution.EngineClient{})
	ctx := t.Context()

	blockRoot := bytesutil.ToBytes32([]byte("root1"))
	parentRoot := params.BeaconConfig().ZeroHash
	blockHash := bytesutil.ToBytes32([]byte("hash1"))

	numVals := 2048
	headState := gloasStateWithValidators(t, 1, numVals)

	base, blk := testGloasState(t, 1, parentRoot, blockHash)
	insertGloasBlock(t, s, base, blk, blockRoot)

	wsb, err := blocks.NewSignedBeaconBlock(blk)
	require.NoError(t, err)
	s.head = &head{root: blockRoot, block: wsb, state: headState, slot: 1}

	ptc, err := headState.PayloadCommitteeReadOnly(1)
	require.NoError(t, err)

	// Pick a validator index not in the PTC.
	inPTC := make(map[primitives.ValidatorIndex]bool)
	for _, idx := range ptc {
		inPTC[idx] = true
	}
	var notInPTC primitives.ValidatorIndex
	for i := primitives.ValidatorIndex(0); int(i) < numVals; i++ {
		if !inPTC[i] {
			notInPTC = i
			break
		}
	}

	msg := &ethpb.PayloadAttestationMessage{
		ValidatorIndex: notInPTC,
		Data: &ethpb.PayloadAttestationData{
			BeaconBlockRoot: blockRoot[:],
			Slot:            1,
		},
	}
	err = s.ReceivePayloadAttestationMessage(ctx, msg)
	require.ErrorContains(t, "validator not in PTC", err)
}

func TestReceivePayloadAttestationMessage_OK(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig()
	cfg.GloasForkEpoch = 0
	params.OverrideBeaconConfig(cfg)

	s, _ := setupGloasService(t, &mockExecution.EngineClient{})
	ctx := t.Context()

	blockRoot := bytesutil.ToBytes32([]byte("root1"))
	parentRoot := params.BeaconConfig().ZeroHash
	blockHash := bytesutil.ToBytes32([]byte("hash1"))

	headState := gloasStateWithValidators(t, 1, 2048)

	base, blk := testGloasState(t, 1, parentRoot, blockHash)
	insertGloasBlock(t, s, base, blk, blockRoot)

	wsb, err := blocks.NewSignedBeaconBlock(blk)
	require.NoError(t, err)
	s.head = &head{root: blockRoot, block: wsb, state: headState, slot: 1}

	ptc, err := headState.PayloadCommitteeReadOnly(1)
	require.NoError(t, err)
	require.NotEqual(t, 0, len(ptc))

	msg := &ethpb.PayloadAttestationMessage{
		ValidatorIndex: ptc[0],
		Data: &ethpb.PayloadAttestationData{
			BeaconBlockRoot:   blockRoot[:],
			Slot:              1,
			PayloadPresent:    true,
			BlobDataAvailable: true,
		},
	}
	require.NoError(t, s.ReceivePayloadAttestationMessage(ctx, msg))
}

func TestPtcLookupState_UsesBlockStateAtEpochBoundary(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig()
	cfg.GloasForkEpoch = 0
	params.OverrideBeaconConfig(cfg)

	s, _ := setupGloasService(t, &mockExecution.EngineClient{})
	transition.ClearNextSlotCache()
	blockSlot := params.BeaconConfig().SlotsPerEpoch
	headRoot, blockRoot := [32]byte{'h'}, [32]byte{'b'}

	base, blk := testGloasState(t, blockSlot-1, params.BeaconConfig().ZeroHash, [32]byte{'1'})
	insertGloasBlock(t, s, base, blk, headRoot)
	wsb, err := blocks.NewSignedBeaconBlock(blk)
	require.NoError(t, err)
	headState := gloasStateWithValidators(t, blockSlot-1, 2048)
	require.NoError(t, headState.SetInactivityScores(make([]uint64, 2048)))
	require.NoError(t, headState.SetPreviousParticipationBits(make([]byte, 2048)))
	require.NoError(t, headState.SetCurrentParticipationBits(make([]byte, 2048)))
	s.head = &head{root: headRoot, block: wsb, state: headState, slot: blockSlot - 1}

	base, blk = testGloasState(t, blockSlot, headRoot, [32]byte{'2'})
	insertGloasBlock(t, s, base, blk, blockRoot)

	blockState := s.cfg.StateGen.StateByRootIfCachedNoCopy(blockRoot)
	require.NotNil(t, blockState)
	st, err := s.PtcLookupState(t.Context(), blockRoot, blockSlot)
	require.NoError(t, err)
	require.Equal(t, true, st == blockState, "Did not return the cached block state")

	require.NoError(t, s.cfg.StateGen.DeleteStateFromCaches(t.Context(), blockRoot))
	st, err = s.PtcLookupState(t.Context(), blockRoot, blockSlot)
	require.NoError(t, err)
	require.Equal(t, true, st == nil, "Did not return nil for an uncached block state")
}

// gloasStateWithValidators returns a Gloas beacon state with active validators
// for PTC committee computation.
func gloasStateWithValidators(t *testing.T, slot primitives.Slot, numVals int) state.BeaconState {
	t.Helper()
	validators := make([]*ethpb.Validator, numVals)
	balances := make([]uint64, numVals)
	for i := range validators {
		validators[i] = &ethpb.Validator{
			PublicKey:             make([]byte, 48),
			WithdrawalCredentials: make([]byte, 32),
			EffectiveBalance:      params.BeaconConfig().MaxEffectiveBalanceElectra,
			ActivationEpoch:       0,
			ExitEpoch:             params.BeaconConfig().FarFutureEpoch,
		}
		balances[i] = params.BeaconConfig().MaxEffectiveBalanceElectra
	}
	st, err := util.NewBeaconStateGloas(func(s *ethpb.BeaconStateGloas) error {
		s.Slot = slot
		s.Validators = validators
		s.Balances = balances
		return nil
	})
	require.NoError(t, err)
	return st
}
