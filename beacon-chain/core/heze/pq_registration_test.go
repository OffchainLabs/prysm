package heze_test

import (
	"bytes"
	"math/rand"
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/heze"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/validators"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	state_native "github.com/OffchainLabs/prysm/v7/beacon-chain/state/state-native"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
	"github.com/OffchainLabs/prysm/v7/time/slots"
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
	t.Helper()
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

func TestProcessValidatorPQRegistrationRequests_ExistingRegistry(t *testing.T) {
	st := pqState(t)
	require.NoError(t, heze.ProcessValidatorPQRegistrationRequests(st, []*enginev1.ValidatorPQRegistrationRequest{
		selfRequest(1, 1), selfRequest(4, 2), selfRequest(3, 3),
	}))
	before := st.Copy()
	require.NoError(t, st.SetSlot(43))
	require.NoError(t, heze.ProcessValidatorPQRegistrationRequests(st, []*enginev1.ValidatorPQRegistrationRequest{
		selfRequest(6, 2),
		selfRequest(4, 4),
		selfRequest(6, 2),
		selfRequest(1, 3),
		consolidationRequest(3, 4),
		selfRequest(1, 3),
		consolidationRequest(6, 3),
	}))

	regs, err := st.ValidatorPQRegistrations()
	require.NoError(t, err)
	require.Equal(t, 4, len(regs))
	want := []struct {
		validator, target primitives.ValidatorIndex
		data              byte
		slot              primitives.Slot
	}{{0, 0, 3, 43}, {3, 3, 4, 43}, {2, 3, 0, 43}, {5, 5, 2, 43}}
	for i, w := range want {
		require.Equal(t, w.validator, regs[i].ValidatorIndex)
		require.Equal(t, w.target, regs[i].TargetIndex)
		require.Equal(t, w.data, regs[i].PqData[0])
		require.Equal(t, w.slot, regs[i].Slot)
	}

	regs, err = before.ValidatorPQRegistrations()
	require.NoError(t, err)
	require.Equal(t, 3, len(regs))
	for i, data := range []byte{1, 2, 3} {
		require.Equal(t, data, regs[i].PqData[0])
		require.Equal(t, primitives.Slot(42), regs[i].Slot)
	}
}

func TestProcessValidatorPQRegistrationRequests_TargetExitsAfterRegistering(t *testing.T) {
	st := pqState(t)
	require.NoError(t, heze.ProcessValidatorPQRegistrationRequests(st, []*enginev1.ValidatorPQRegistrationRequest{selfRequest(4, 1)}))
	_, err := validators.InitiateValidatorExit(t.Context(), st, 3, nil)
	require.NoError(t, err)
	require.NoError(t, heze.ProcessValidatorPQRegistrationRequests(st, []*enginev1.ValidatorPQRegistrationRequest{consolidationRequest(1, 4)}))

	regs, err := st.ValidatorPQRegistrations()
	require.NoError(t, err)
	require.Equal(t, 1, len(regs))
	require.Equal(t, primitives.ValidatorIndex(3), regs[0].ValidatorIndex)
}

func TestProcessValidatorPQRegistrationRequests_DoesNotAliasRequest(t *testing.T) {
	st := pqState(t)
	req := selfRequest(1, 1)
	require.NoError(t, heze.ProcessValidatorPQRegistrationRequests(st, []*enginev1.ValidatorPQRegistrationRequest{req}))
	req.PqData[0], req.SweepThreshold[0] = 9, 9
	regs, err := st.ValidatorPQRegistrations()
	require.NoError(t, err)
	require.Equal(t, byte(1), regs[0].PqData[0])
	require.Equal(t, byte(1), regs[0].SweepThreshold[0])
}

func TestProcessPQRegistrationRequests_Malformed(t *testing.T) {
	st := pqState(t)
	short := selfRequest(1, 1)
	short.PqData = short.PqData[:79]
	require.ErrorContains(t, "invalid validator pq data length", heze.ProcessValidatorPQRegistrationRequests(st, []*enginev1.ValidatorPQRegistrationRequest{short}))
	threshold := selfRequest(1, 1)
	threshold.SweepThreshold = []byte{1}
	require.ErrorContains(t, "invalid sweep threshold length", heze.ProcessValidatorPQRegistrationRequests(st, []*enginev1.ValidatorPQRegistrationRequest{threshold}))
	require.ErrorContains(t, "nil validator pq registration request", heze.ProcessValidatorPQRegistrationRequests(st, []*enginev1.ValidatorPQRegistrationRequest{nil}))
	require.ErrorContains(t, "nil builder pq registration request", heze.ProcessBuilderPQRegistrationRequests(st, []*enginev1.BuilderPQRegistrationRequest{nil}))
	require.ErrorContains(t, "invalid builder pq data length", heze.ProcessBuilderPQRegistrationRequests(st, []*enginev1.BuilderPQRegistrationRequest{
		{SourceAddress: pqAddress(11), BuilderPubkey: pqPubkey(11), PqData: make([]byte, 39)},
	}))

	shortPubkey := selfRequest(1, 1)
	shortPubkey.ValidatorPubkey = shortPubkey.ValidatorPubkey[:47]
	require.ErrorContains(t, "invalid validator pubkey length 47", heze.ProcessValidatorPQRegistrationRequests(st, []*enginev1.ValidatorPQRegistrationRequest{shortPubkey}))
	shortAddress := selfRequest(1, 1)
	shortAddress.SourceAddress = shortAddress.SourceAddress[:19]
	require.ErrorContains(t, "invalid source address length 19", heze.ProcessValidatorPQRegistrationRequests(st, []*enginev1.ValidatorPQRegistrationRequest{shortAddress}))
	require.ErrorContains(t, "invalid builder pubkey length 47", heze.ProcessBuilderPQRegistrationRequests(st, []*enginev1.BuilderPQRegistrationRequest{
		{SourceAddress: pqAddress(11), BuilderPubkey: pqPubkey(11)[:47], PqData: pqData(fieldparams.BuilderPQDataLength, 1)},
	}))
	require.ErrorContains(t, "invalid source address length 21", heze.ProcessBuilderPQRegistrationRequests(st, []*enginev1.BuilderPQRegistrationRequest{
		{SourceAddress: append(pqAddress(11), 0), BuilderPubkey: pqPubkey(11), PqData: pqData(fieldparams.BuilderPQDataLength, 1)},
	}))
	validators, err := st.ValidatorPQRegistrations()
	require.NoError(t, err)
	require.Equal(t, 0, len(validators))
	builders, err := st.BuilderPQRegistrations()
	require.NoError(t, err)
	require.Equal(t, 0, len(builders))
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

func TestProcessBuilderPQRegistrationRequests_ExistingRegistry(t *testing.T) {
	st := pqState(t)
	request := func(builder, data byte) *enginev1.BuilderPQRegistrationRequest {
		return &enginev1.BuilderPQRegistrationRequest{SourceAddress: pqAddress(builder), BuilderPubkey: pqPubkey(builder), PqData: pqData(fieldparams.BuilderPQDataLength, data)}
	}
	require.NoError(t, heze.ProcessBuilderPQRegistrationRequests(st, []*enginev1.BuilderPQRegistrationRequest{request(11, 1), request(13, 2)}))
	before := st.Copy()
	require.NoError(t, st.SetSlot(43))
	require.NoError(t, heze.ProcessBuilderPQRegistrationRequests(st, []*enginev1.BuilderPQRegistrationRequest{
		request(13, 1),
		request(11, 1),
		request(11, 3),
		request(13, 1),
	}))

	regs, err := st.BuilderPQRegistrations()
	require.NoError(t, err)
	require.Equal(t, 2, len(regs))
	require.Equal(t, byte(3), regs[0].PqData[0])
	require.Equal(t, primitives.Slot(43), regs[0].Slot)
	require.Equal(t, byte(1), regs[1].PqData[0])
	require.Equal(t, primitives.Slot(43), regs[1].Slot)

	regs, err = before.BuilderPQRegistrations()
	require.NoError(t, err)
	require.Equal(t, byte(1), regs[0].PqData[0])
	require.Equal(t, byte(2), regs[1].PqData[0])
	require.Equal(t, primitives.Slot(42), regs[0].Slot)
}

func specValidatorPQRegistration(t *testing.T, st state.BeaconState, regs []*ethpb.ValidatorPQRegistration, req *enginev1.ValidatorPQRegistrationRequest) []*ethpb.ValidatorPQRegistration {
	t.Helper()
	cfg := params.BeaconConfig()
	idx, ok := st.ValidatorIndexByPubkey(bytesutil.ToBytes48(req.ValidatorPubkey))
	if !ok {
		return regs
	}
	val, err := st.ValidatorAtIndexReadOnly(idx)
	require.NoError(t, err)
	if val.ExitEpoch() != cfg.FarFutureEpoch || !val.HasExecutionWithdrawalCredentials() {
		return regs
	}
	if !bytes.Equal(val.GetWithdrawalCredentials()[12:], req.SourceAddress) {
		return regs
	}
	targetIdx := idx
	data := req.PqData
	if !bytes.Equal(req.PqData[:32], make([]byte, 32)) {
		for _, r := range regs {
			if r.ValidatorIndex != idx && bytes.Equal(r.PqData[:40], req.PqData[:40]) {
				return regs
			}
		}
	} else {
		targetIdx, ok = st.ValidatorIndexByPubkey(bytesutil.ToBytes48(req.PqData[32:]))
		if !ok || targetIdx == idx || !bytes.Equal(req.SweepThreshold, []byte{0, 0}) {
			return regs
		}
		data = make([]byte, 80)
		target, err := st.ValidatorAtIndexReadOnly(targetIdx)
		require.NoError(t, err)
		epoch := slots.ToEpoch(st.Slot())
		if target.ActivationEpoch() > epoch || epoch >= target.ExitEpoch() || target.ExitEpoch() != cfg.FarFutureEpoch {
			return regs
		}
		registered := false
		for _, r := range regs {
			if r.TargetIndex == r.ValidatorIndex && r.ValidatorIndex == targetIdx {
				registered = true
			}
		}
		if !registered {
			return regs
		}
	}
	written := &ethpb.ValidatorPQRegistration{ValidatorIndex: idx, PqData: data, TargetIndex: targetIdx, SweepThreshold: req.SweepThreshold, Slot: st.Slot()}
	for i, r := range regs {
		if r.ValidatorIndex == idx {
			regs[i] = written
			return regs
		}
	}
	return append(regs, written)
}

func specBuilderPQRegistration(t *testing.T, st state.BeaconState, regs []*ethpb.BuilderPQRegistration, req *enginev1.BuilderPQRegistrationRequest) []*ethpb.BuilderPQRegistration {
	t.Helper()
	idx, ok := st.BuilderIndexByPubkey(bytesutil.ToBytes48(req.BuilderPubkey))
	if !ok {
		return regs
	}
	builder, err := st.Builder(idx)
	require.NoError(t, err)
	if builder.WithdrawableEpoch != params.BeaconConfig().FarFutureEpoch || !bytes.Equal(builder.ExecutionAddress, req.SourceAddress) {
		return regs
	}
	for _, r := range regs {
		if bytes.Equal(r.PqData, req.PqData) {
			return regs
		}
	}
	written := &ethpb.BuilderPQRegistration{BuilderPubkey: req.BuilderPubkey, PqData: req.PqData, Slot: st.Slot()}
	for i, r := range regs {
		if bytes.Equal(r.BuilderPubkey, req.BuilderPubkey) {
			regs[i] = written
			return regs
		}
	}
	return append(regs, written)
}

func TestProcessPQRegistrationRequests_MatchesSpecOneRequestAtATime(t *testing.T) {
	cfg := params.BeaconConfig()
	const validatorCount, builderCount = 24, 8
	st, err := util.NewBeaconStateHeze(func(s *ethpb.BeaconStateHeze) error {
		s.Slot = 100
		for i := range validatorCount {
			v := &ethpb.Validator{
				PublicKey:             pqPubkey(byte(i + 1)),
				WithdrawalCredentials: pqCredentials(cfg.CompoundingWithdrawalPrefixByte, byte(i+1)),
				ExitEpoch:             cfg.FarFutureEpoch,
				WithdrawableEpoch:     cfg.FarFutureEpoch,
			}
			switch i % 8 {
			case 5:
				v.ExitEpoch = 1000
			case 6:
				v.ActivationEpoch = cfg.FarFutureEpoch
			case 7:
				v.WithdrawalCredentials = pqCredentials(cfg.BLSWithdrawalPrefixByte, byte(i+1))
			}
			s.Validators = append(s.Validators, v)
		}
		s.Balances = make([]uint64, validatorCount)
		for i := range builderCount {
			b := &ethpb.Builder{Pubkey: pqPubkey(byte(100 + i)), Version: []byte{0}, ExecutionAddress: pqAddress(byte(100 + i)), WithdrawableEpoch: cfg.FarFutureEpoch}
			if i == 3 {
				b.WithdrawableEpoch = 7
			}
			s.Builders = append(s.Builders, b)
		}
		return nil
	})
	require.NoError(t, err)

	rng := rand.New(rand.NewSource(8483))
	var wantValidators []*ethpb.ValidatorPQRegistration
	var wantBuilders []*ethpb.BuilderPQRegistration
	for round := range 400 {
		require.NoError(t, st.SetSlot(primitives.Slot(100+round)))

		validatorReqs := make([]*enginev1.ValidatorPQRegistrationRequest, rng.Intn(12))
		for i := range validatorReqs {
			key := byte(rng.Intn(validatorCount+1) + 1)
			req := selfRequest(key, byte(rng.Intn(6)+1))
			if rng.Intn(3) == 0 {
				req = consolidationRequest(key, byte(rng.Intn(validatorCount+1)+1))
			}
			switch rng.Intn(20) {
			case 0:
				req.SourceAddress = pqAddress(byte(rng.Intn(validatorCount) + 1))
			case 1:
				req.SweepThreshold = []byte{0, 1}
			case 2:
				req.PqData[39] = byte(rng.Intn(2))
			}
			validatorReqs[i] = req
			wantValidators = specValidatorPQRegistration(t, st, wantValidators, req)
		}
		require.NoError(t, heze.ProcessValidatorPQRegistrationRequests(st, validatorReqs))
		gotValidators, err := st.ValidatorPQRegistrations()
		require.NoError(t, err)
		require.Equal(t, len(wantValidators), len(gotValidators))
		for i := range wantValidators {
			require.DeepSSZEqual(t, wantValidators[i], gotValidators[i])
		}

		builderReqs := make([]*enginev1.BuilderPQRegistrationRequest, rng.Intn(6))
		for i := range builderReqs {
			builder := byte(100 + rng.Intn(builderCount+1))
			req := &enginev1.BuilderPQRegistrationRequest{SourceAddress: pqAddress(builder), BuilderPubkey: pqPubkey(builder), PqData: pqData(fieldparams.BuilderPQDataLength, byte(rng.Intn(6)+1))}
			if rng.Intn(20) == 0 {
				req.SourceAddress = pqAddress(byte(100 + rng.Intn(builderCount)))
			}
			builderReqs[i] = req
			wantBuilders = specBuilderPQRegistration(t, st, wantBuilders, req)
		}
		require.NoError(t, heze.ProcessBuilderPQRegistrationRequests(st, builderReqs))
		gotBuilders, err := st.BuilderPQRegistrations()
		require.NoError(t, err)
		require.Equal(t, len(wantBuilders), len(gotBuilders))
		for i := range wantBuilders {
			require.DeepSSZEqual(t, wantBuilders[i], gotBuilders[i])
		}
	}
	require.Equal(t, true, len(wantValidators) > 8)
	require.Equal(t, true, len(wantBuilders) > 4)

	root, err := st.HashTreeRoot(t.Context())
	require.NoError(t, err)
	container, err := state_native.ContainerFrom[*ethpb.BeaconStateHeze](st.ToContainer())
	require.NoError(t, err)
	want, err := container.HashTreeRoot()
	require.NoError(t, err)
	require.Equal(t, want, root)
}
