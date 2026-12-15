package heze_test

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/heze"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
)

func pqAddress(b byte) []byte {
	a := make([]byte, 20)
	a[19] = b
	return a
}

func pqPubkey(b byte) []byte {
	k := make([]byte, 48)
	k[0] = b
	return k
}

func pqData(n int, b byte) []byte {
	d := make([]byte, n)
	d[0], d[n-1] = b, b
	return d
}

func pqCredentials(prefix, addr byte) []byte {
	wc := make([]byte, 32)
	wc[0] = prefix
	copy(wc[12:], pqAddress(addr))
	return wc
}

func pqState(t *testing.T) state.BeaconState {
	cfg := params.BeaconConfig()
	st, err := util.NewBeaconStateHeze(func(s *ethpb.BeaconStateHeze) error {
		s.Validators = []*ethpb.Validator{
			{PublicKey: pqPubkey(1), WithdrawalCredentials: pqCredentials(cfg.CompoundingWithdrawalPrefixByte, 1), ExitEpoch: cfg.FarFutureEpoch, WithdrawableEpoch: cfg.FarFutureEpoch},
			{PublicKey: pqPubkey(2), WithdrawalCredentials: pqCredentials(cfg.CompoundingWithdrawalPrefixByte, 2), ExitEpoch: 5, WithdrawableEpoch: 10},
			{PublicKey: pqPubkey(3), WithdrawalCredentials: pqCredentials(cfg.ETH1AddressWithdrawalPrefixByte, 3), ExitEpoch: cfg.FarFutureEpoch, WithdrawableEpoch: cfg.FarFutureEpoch},
			{PublicKey: pqPubkey(4), WithdrawalCredentials: pqCredentials(cfg.CompoundingWithdrawalPrefixByte, 4), ExitEpoch: cfg.FarFutureEpoch, WithdrawableEpoch: cfg.FarFutureEpoch},
			{PublicKey: pqPubkey(5), WithdrawalCredentials: pqCredentials(cfg.BLSWithdrawalPrefixByte, 5), ExitEpoch: cfg.FarFutureEpoch, WithdrawableEpoch: cfg.FarFutureEpoch},
		}
		s.Balances = make([]uint64, len(s.Validators))
		s.Builders = []*ethpb.Builder{
			{Pubkey: pqPubkey(11), Version: []byte{0}, ExecutionAddress: pqAddress(11), WithdrawableEpoch: cfg.FarFutureEpoch},
			{Pubkey: pqPubkey(12), Version: []byte{0}, ExecutionAddress: pqAddress(12), WithdrawableEpoch: 7},
			{Pubkey: pqPubkey(13), Version: []byte{0}, ExecutionAddress: pqAddress(13), WithdrawableEpoch: cfg.FarFutureEpoch},
		}
		return nil
	})
	require.NoError(t, err)
	return st
}

func TestProcessValidatorPQRegistrationRequests(t *testing.T) {
	tests := []struct {
		name string
		req  *enginev1.ValidatorPQRegistrationRequest
		want []primitives.ValidatorIndex
	}{
		{"registers", &enginev1.ValidatorPQRegistrationRequest{SourceAddress: pqAddress(1), ValidatorPubkey: pqPubkey(1), PqData: pqData(72, 1)}, []primitives.ValidatorIndex{0}},
		{"unknown pubkey", &enginev1.ValidatorPQRegistrationRequest{SourceAddress: pqAddress(1), ValidatorPubkey: pqPubkey(9), PqData: pqData(72, 1)}, nil},
		{"exited", &enginev1.ValidatorPQRegistrationRequest{SourceAddress: pqAddress(2), ValidatorPubkey: pqPubkey(2), PqData: pqData(72, 1)}, nil},
		{"eth1 credentials", &enginev1.ValidatorPQRegistrationRequest{SourceAddress: pqAddress(3), ValidatorPubkey: pqPubkey(3), PqData: pqData(72, 1)}, []primitives.ValidatorIndex{2}},
		{"bls credentials", &enginev1.ValidatorPQRegistrationRequest{SourceAddress: pqAddress(5), ValidatorPubkey: pqPubkey(5), PqData: pqData(72, 1)}, nil},
		{"wrong source address", &enginev1.ValidatorPQRegistrationRequest{SourceAddress: pqAddress(9), ValidatorPubkey: pqPubkey(1), PqData: pqData(72, 1)}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			st := pqState(t)
			require.NoError(t, heze.ProcessValidatorPQRegistrationRequests(st, []*enginev1.ValidatorPQRegistrationRequest{tt.req}))
			regs, err := st.ValidatorPQRegistrations()
			require.NoError(t, err)
			require.Equal(t, len(tt.want), len(regs))
			for i, idx := range tt.want {
				require.Equal(t, idx, regs[i].ValidatorIndex)
				require.DeepEqual(t, tt.req.PqData, regs[i].PqData)
			}
		})
	}
}

func TestProcessValidatorPQRegistrationRequests_ReplaceAndDedup(t *testing.T) {
	st := pqState(t)
	shared := pqData(72, 1)
	sameKey := pqData(72, 1)
	sameKey[63] = 9
	reqs := []*enginev1.ValidatorPQRegistrationRequest{
		{SourceAddress: pqAddress(1), ValidatorPubkey: pqPubkey(1), PqData: shared},
		{SourceAddress: pqAddress(4), ValidatorPubkey: pqPubkey(4), PqData: sameKey},
		{SourceAddress: pqAddress(1), ValidatorPubkey: pqPubkey(1), PqData: pqData(72, 2)},
		{SourceAddress: pqAddress(4), ValidatorPubkey: pqPubkey(4), PqData: sameKey},
	}
	require.NoError(t, heze.ProcessValidatorPQRegistrationRequests(st, reqs[:2]))
	regs, err := st.ValidatorPQRegistrations()
	require.NoError(t, err)
	require.Equal(t, 1, len(regs))
	require.Equal(t, primitives.ValidatorIndex(0), regs[0].ValidatorIndex)

	require.NoError(t, heze.ProcessValidatorPQRegistrationRequests(st, reqs[2:]))
	regs, err = st.ValidatorPQRegistrations()
	require.NoError(t, err)
	require.Equal(t, 2, len(regs))
	require.Equal(t, primitives.ValidatorIndex(0), regs[0].ValidatorIndex)
	require.DeepEqual(t, pqData(72, 2), regs[0].PqData)
	require.Equal(t, primitives.ValidatorIndex(3), regs[1].ValidatorIndex)
	require.DeepEqual(t, sameKey, regs[1].PqData)
}

func TestProcessBuilderPQRegistrationRequests(t *testing.T) {
	tests := []struct {
		name string
		req  *enginev1.BuilderPQRegistrationRequest
		want int
	}{
		{"registers", &enginev1.BuilderPQRegistrationRequest{SourceAddress: pqAddress(11), BuilderPubkey: pqPubkey(11), PqData: pqData(36, 1)}, 1},
		{"unknown pubkey", &enginev1.BuilderPQRegistrationRequest{SourceAddress: pqAddress(11), BuilderPubkey: pqPubkey(99), PqData: pqData(36, 1)}, 0},
		{"exiting", &enginev1.BuilderPQRegistrationRequest{SourceAddress: pqAddress(12), BuilderPubkey: pqPubkey(12), PqData: pqData(36, 1)}, 0},
		{"wrong source address", &enginev1.BuilderPQRegistrationRequest{SourceAddress: pqAddress(9), BuilderPubkey: pqPubkey(11), PqData: pqData(36, 1)}, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			st := pqState(t)
			require.NoError(t, heze.ProcessBuilderPQRegistrationRequests(st, []*enginev1.BuilderPQRegistrationRequest{tt.req}))
			regs, err := st.BuilderPQRegistrations()
			require.NoError(t, err)
			require.Equal(t, tt.want, len(regs))
			if tt.want == 1 {
				require.DeepEqual(t, tt.req.BuilderPubkey, regs[0].BuilderPubkey)
				require.DeepEqual(t, tt.req.PqData, regs[0].PqData)
			}
		})
	}
}

func TestProcessBuilderPQRegistrationRequests_ReplaceAndDedup(t *testing.T) {
	st := pqState(t)
	require.NoError(t, heze.ProcessBuilderPQRegistrationRequests(st, []*enginev1.BuilderPQRegistrationRequest{
		{SourceAddress: pqAddress(11), BuilderPubkey: pqPubkey(11), PqData: pqData(36, 1)},
		{SourceAddress: pqAddress(13), BuilderPubkey: pqPubkey(13), PqData: pqData(36, 1)},
		{SourceAddress: pqAddress(13), BuilderPubkey: pqPubkey(13), PqData: pqData(36, 2)},
		{SourceAddress: pqAddress(11), BuilderPubkey: pqPubkey(11), PqData: pqData(36, 3)},
	}))
	regs, err := st.BuilderPQRegistrations()
	require.NoError(t, err)
	require.Equal(t, 2, len(regs))
	require.DeepEqual(t, pqPubkey(11), regs[0].BuilderPubkey)
	require.DeepEqual(t, pqData(36, 3), regs[0].PqData)
	require.DeepEqual(t, pqPubkey(13), regs[1].BuilderPubkey)
	require.DeepEqual(t, pqData(36, 2), regs[1].PqData)
}

func TestApplyParent_Limits(t *testing.T) {
	cfg := params.BeaconConfig()
	st := pqState(t)

	tooManyValidators := &enginev1.ExecutionRequestsHeze{
		ValidatorPqRegistrations: make([]*enginev1.ValidatorPQRegistrationRequest, cfg.MaxValidatorPQRegistrationRequestsPerPayload+1),
	}
	require.ErrorContains(t, "too many validator pq registration requests", heze.ApplyParentExecutionPayload(t.Context(), st, tooManyValidators))

	tooManyBuilders := &enginev1.ExecutionRequestsHeze{
		BuilderPqRegistrations: make([]*enginev1.BuilderPQRegistrationRequest, cfg.MaxBuilderPQRegistrationRequestsPerPayload+1),
	}
	require.ErrorContains(t, "too many builder pq registration requests", heze.ApplyParentExecutionPayload(t.Context(), st, tooManyBuilders))

	require.ErrorContains(t, "nil execution requests", heze.ApplyParentExecutionPayload(t.Context(), st, nil))
}
