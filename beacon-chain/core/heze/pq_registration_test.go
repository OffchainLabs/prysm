package heze_test

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/heze"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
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

// pqData returns n bytes of PQ data whose first and last bytes are b.
func pqData(n int, b byte) []byte {
	d := make([]byte, n)
	d[0], d[n-1] = b, b
	return d
}

// selfRequest returns a request of the validator with public key pqPubkey(key), sent from its
// withdrawal address pqAddress(key), to register the PQ data pqData(80, data) for itself.
func selfRequest(key, data byte) *enginev1.ValidatorPQRegistrationRequest {
	return &enginev1.ValidatorPQRegistrationRequest{
		SourceAddress:   pqAddress(key),
		ValidatorPubkey: pqPubkey(key),
		PqData:          pqData(fieldparams.ValidatorPQDataLength, data),
		SweepThreshold:  []byte{data, 0},
	}
}

// consolidationRequest returns a request of the validator with public key pqPubkey(key), sent
// from its withdrawal address pqAddress(key), to consolidate into the validator with public key
// pqPubkey(target).
func consolidationRequest(key, target byte) *enginev1.ValidatorPQRegistrationRequest {
	d := make([]byte, fieldparams.ValidatorPQDataLength)
	copy(d[fieldparams.ValidatorPQDataLength-fieldparams.BLSPubkeyLength:], pqPubkey(target))
	return &enginev1.ValidatorPQRegistrationRequest{
		SourceAddress:   pqAddress(key),
		ValidatorPubkey: pqPubkey(key),
		PqData:          d,
		SweepThreshold:  make([]byte, fieldparams.SweepThresholdLength),
	}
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
			{PublicKey: pqPubkey(6), WithdrawalCredentials: pqCredentials(cfg.CompoundingWithdrawalPrefixByte, 6), ActivationEpoch: cfg.FarFutureEpoch, ExitEpoch: cfg.FarFutureEpoch, WithdrawableEpoch: cfg.FarFutureEpoch},
		}
		s.Slot = 42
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
	// withSource returns req sent from pqAddress(addr).
	withSource := func(req *enginev1.ValidatorPQRegistrationRequest, addr byte) *enginev1.ValidatorPQRegistrationRequest {
		req.SourceAddress = pqAddress(addr)
		return req
	}
	// withThreshold returns req with the sweep threshold v.
	withThreshold := func(req *enginev1.ValidatorPQRegistrationRequest, v uint16) *enginev1.ValidatorPQRegistrationRequest {
		req.SweepThreshold = []byte{byte(v), byte(v >> 8)}
		return req
	}
	// withByte returns req with byte i of its PQ data set to b.
	withByte := func(req *enginev1.ValidatorPQRegistrationRequest, i int, b byte) *enginev1.ValidatorPQRegistrationRequest {
		req.PqData[i] = b
		return req
	}

	// self is the registration that selfRequest(key, data) writes for the validator idx.
	self := func(idx primitives.ValidatorIndex, data byte) *ethpb.ValidatorPQRegistration {
		return &ethpb.ValidatorPQRegistration{
			ValidatorIndex: idx,
			PqData:         pqData(fieldparams.ValidatorPQDataLength, data),
			TargetIndex:    idx,
			SweepThreshold: []byte{data, 0},
			Slot:           42,
		}
	}
	// into is the registration that consolidates the validator idx into target.
	into := func(idx, target primitives.ValidatorIndex) *ethpb.ValidatorPQRegistration {
		return &ethpb.ValidatorPQRegistration{
			ValidatorIndex: idx,
			PqData:         make([]byte, fieldparams.ValidatorPQDataLength),
			TargetIndex:    target,
			SweepThreshold: make([]byte, fieldparams.SweepThresholdLength),
			Slot:           42,
		}
	}

	tests := []struct {
		name string
		reqs []*enginev1.ValidatorPQRegistrationRequest
		want []*ethpb.ValidatorPQRegistration
	}{
		{"registers", []*enginev1.ValidatorPQRegistrationRequest{selfRequest(1, 1)}, []*ethpb.ValidatorPQRegistration{self(0, 1)}},
		{"registers a pending validator", []*enginev1.ValidatorPQRegistrationRequest{selfRequest(6, 1)}, []*ethpb.ValidatorPQRegistration{self(5, 1)}},
		{"unknown pubkey", []*enginev1.ValidatorPQRegistrationRequest{withSource(selfRequest(9, 1), 1)}, nil},
		{"exited", []*enginev1.ValidatorPQRegistrationRequest{selfRequest(2, 1)}, nil},
		{"eth1 credentials", []*enginev1.ValidatorPQRegistrationRequest{selfRequest(3, 1)}, []*ethpb.ValidatorPQRegistration{self(2, 1)}},
		{"bls credentials", []*enginev1.ValidatorPQRegistrationRequest{selfRequest(5, 1)}, nil},
		{"wrong source address", []*enginev1.ValidatorPQRegistrationRequest{withSource(selfRequest(1, 1), 9)}, nil},
		{"non-zero byte 31 is not a consolidation", []*enginev1.ValidatorPQRegistrationRequest{withByte(consolidationRequest(1, 4), 31, 1)}, []*ethpb.ValidatorPQRegistration{
			{ValidatorIndex: 0, PqData: withByte(consolidationRequest(1, 4), 31, 1).PqData, TargetIndex: 0, SweepThreshold: []byte{0, 0}, Slot: 42},
		}},
		{"replaces", []*enginev1.ValidatorPQRegistrationRequest{selfRequest(1, 1), selfRequest(1, 2)}, []*ethpb.ValidatorPQRegistration{self(0, 2)}},
		{"duplicate pq public key", []*enginev1.ValidatorPQRegistrationRequest{selfRequest(1, 1), selfRequest(4, 1)}, []*ethpb.ValidatorPQRegistration{self(0, 1)}},
		{"duplicate after the pq public key", []*enginev1.ValidatorPQRegistrationRequest{selfRequest(1, 1), withByte(selfRequest(4, 1), 39, 7)}, []*ethpb.ValidatorPQRegistration{
			self(0, 1),
			{ValidatorIndex: 3, PqData: withByte(selfRequest(4, 1), 39, 7).PqData, TargetIndex: 3, SweepThreshold: []byte{1, 0}, Slot: 42},
		}},
		{"consolidates", []*enginev1.ValidatorPQRegistrationRequest{selfRequest(4, 1), consolidationRequest(1, 4)}, []*ethpb.ValidatorPQRegistration{self(3, 1), into(0, 3)}},
		{"consolidations share zero pq data", []*enginev1.ValidatorPQRegistrationRequest{selfRequest(4, 1), consolidationRequest(1, 4), consolidationRequest(3, 4)}, []*ethpb.ValidatorPQRegistration{
			self(3, 1), into(0, 3), into(2, 3),
		}},
		{"consolidation replaces a self registration", []*enginev1.ValidatorPQRegistrationRequest{selfRequest(4, 1), selfRequest(1, 2), consolidationRequest(1, 4)}, []*ethpb.ValidatorPQRegistration{self(3, 1), into(0, 3)}},
		{"consolidation into an unregistered target", []*enginev1.ValidatorPQRegistrationRequest{consolidationRequest(1, 4)}, nil},
		{"consolidation into a consolidating target", []*enginev1.ValidatorPQRegistrationRequest{selfRequest(4, 1), consolidationRequest(3, 4), consolidationRequest(1, 3)}, []*ethpb.ValidatorPQRegistration{self(3, 1), into(2, 3)}},
		{"consolidation into an unknown target", []*enginev1.ValidatorPQRegistrationRequest{consolidationRequest(1, 9)}, nil},
		{"consolidation into itself", []*enginev1.ValidatorPQRegistrationRequest{selfRequest(1, 1), consolidationRequest(1, 1)}, []*ethpb.ValidatorPQRegistration{self(0, 1)}},
		{"consolidation with a sweep threshold", []*enginev1.ValidatorPQRegistrationRequest{selfRequest(4, 1), withThreshold(consolidationRequest(1, 4), 256)}, []*ethpb.ValidatorPQRegistration{self(3, 1)}},
		{"consolidation into an inactive target", []*enginev1.ValidatorPQRegistrationRequest{selfRequest(6, 1), consolidationRequest(1, 6)}, []*ethpb.ValidatorPQRegistration{self(5, 1)}},
		{"consolidation into an exited target", []*enginev1.ValidatorPQRegistrationRequest{consolidationRequest(1, 2)}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			st := pqState(t)
			require.NoError(t, heze.ProcessValidatorPQRegistrationRequests(st, tt.reqs))
			regs, err := st.ValidatorPQRegistrations()
			require.NoError(t, err)
			require.Equal(t, len(tt.want), len(regs))
			for i, want := range tt.want {
				require.DeepEqual(t, want, regs[i])
			}
		})
	}
}

func TestProcessBuilderPQRegistrationRequests(t *testing.T) {
	tests := []struct {
		name string
		req  *enginev1.BuilderPQRegistrationRequest
		want int
	}{
		{"registers", &enginev1.BuilderPQRegistrationRequest{SourceAddress: pqAddress(11), BuilderPubkey: pqPubkey(11), PqData: pqData(fieldparams.BuilderPQDataLength, 1)}, 1},
		{"unknown pubkey", &enginev1.BuilderPQRegistrationRequest{SourceAddress: pqAddress(11), BuilderPubkey: pqPubkey(99), PqData: pqData(fieldparams.BuilderPQDataLength, 1)}, 0},
		{"exiting", &enginev1.BuilderPQRegistrationRequest{SourceAddress: pqAddress(12), BuilderPubkey: pqPubkey(12), PqData: pqData(fieldparams.BuilderPQDataLength, 1)}, 0},
		{"wrong source address", &enginev1.BuilderPQRegistrationRequest{SourceAddress: pqAddress(9), BuilderPubkey: pqPubkey(11), PqData: pqData(fieldparams.BuilderPQDataLength, 1)}, 0},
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
				require.Equal(t, primitives.Slot(42), regs[0].Slot)
			}
		})
	}
}

func TestProcessBuilderPQRegistrationRequests_ReplaceAndDedup(t *testing.T) {
	st := pqState(t)
	require.NoError(t, heze.ProcessBuilderPQRegistrationRequests(st, []*enginev1.BuilderPQRegistrationRequest{
		{SourceAddress: pqAddress(11), BuilderPubkey: pqPubkey(11), PqData: pqData(fieldparams.BuilderPQDataLength, 1)},
		{SourceAddress: pqAddress(13), BuilderPubkey: pqPubkey(13), PqData: pqData(fieldparams.BuilderPQDataLength, 1)},
		{SourceAddress: pqAddress(13), BuilderPubkey: pqPubkey(13), PqData: pqData(fieldparams.BuilderPQDataLength, 2)},
		{SourceAddress: pqAddress(11), BuilderPubkey: pqPubkey(11), PqData: pqData(fieldparams.BuilderPQDataLength, 3)},
	}))
	regs, err := st.BuilderPQRegistrations()
	require.NoError(t, err)
	require.Equal(t, 2, len(regs))
	require.DeepEqual(t, pqPubkey(11), regs[0].BuilderPubkey)
	require.DeepEqual(t, pqData(fieldparams.BuilderPQDataLength, 3), regs[0].PqData)
	require.DeepEqual(t, pqPubkey(13), regs[1].BuilderPubkey)
	require.DeepEqual(t, pqData(fieldparams.BuilderPQDataLength, 2), regs[1].PqData)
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
