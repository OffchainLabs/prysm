package enginev1

import (
	"encoding/json"
	"testing"

	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
)

var hezeTestLimits = ExecutionRequestLimits{
	Deposits: 8192, Withdrawals: 16, Consolidations: 2, BuilderDeposits: 64, BuilderExits: 16,
	ValidatorPQRegistrations: 1024, BuilderPQRegistrations: 1024,
}

func toRaw(t *testing.T, r *ExecutionRequestsHeze) [][]byte {
	enc, err := EncodeExecutionRequestsHeze(r)
	require.NoError(t, err)
	raw := make([][]byte, len(enc))
	for i := range enc {
		raw[i] = enc[i]
	}
	return raw
}

func testHezeRequests() *ExecutionRequestsHeze {
	vr := func(b byte) *ValidatorPQRegistrationRequest {
		return &ValidatorPQRegistrationRequest{SourceAddress: make([]byte, 20), ValidatorPubkey: make([]byte, 48), PqData: append(make([]byte, 79), b), SweepThreshold: []byte{b, 0}}
	}
	return &ExecutionRequestsHeze{
		Deposits:                 []*DepositRequest{{Pubkey: make([]byte, 48), WithdrawalCredentials: make([]byte, 32), Amount: 1, Signature: make([]byte, 96)}},
		ValidatorPqRegistrations: []*ValidatorPQRegistrationRequest{vr(1), vr(2)},
		BuilderPqRegistrations:   []*BuilderPQRegistrationRequest{{SourceAddress: make([]byte, 20), BuilderPubkey: make([]byte, 48), PqData: make([]byte, 40)}},
	}
}

func TestExecutionRequestsHeze_RoundTrip(t *testing.T) {
	want := testHezeRequests()
	raw := toRaw(t, want)
	require.Equal(t, 3, len(raw))
	require.Equal(t, byte(0), raw[0][0])
	require.Equal(t, byte(5), raw[1][0])
	require.Equal(t, byte(6), raw[2][0])
	require.Equal(t, 1+192, len(raw[0]))
	require.Equal(t, 1+2*150, len(raw[1]))
	require.Equal(t, 1+108, len(raw[2]))
	got, err := decodeExecutionRequestListHeze(raw, hezeTestLimits)
	require.NoError(t, err)
	wantRoot, err := want.HashTreeRoot()
	require.NoError(t, err)
	gotRoot, err := got.HashTreeRoot()
	require.NoError(t, err)
	require.Equal(t, wantRoot, gotRoot)
}

func TestDecodeHeze_Rejects(t *testing.T) {
	good := toRaw(t, testHezeRequests())
	const order = "invalid execution request type order or duplicate requests"
	tests := []struct {
		name string
		raw  [][]byte
		want string
	}{
		{"wrong record length", [][]byte{append([]byte{5}, make([]byte, 200)...)}, "data size (200) is not a multiple of item size (150)"},
		{"builder before validator", [][]byte{good[2], good[1]}, order},
		{"no data", [][]byte{{5}}, "validator pq registration requests: invalid SSZ size, got 0 expected at least 150"},
		{"too many validator records", [][]byte{append([]byte{5}, make([]byte, 150*1025)...)}, "validator pq registration requests: invalid SSZ size, got 153750 max 153600"},
		{"too many builder records", [][]byte{append([]byte{6}, make([]byte, 108*1025)...)}, "builder pq registration requests: invalid SSZ size, got 110700 max 110592"},
		{"unknown type", [][]byte{append([]byte{7}, make([]byte, 32)...)}, "unsupported request type 7"},
		{"duplicate type", [][]byte{good[1], good[1]}, order},
		{"deposit after pq", [][]byte{good[1], good[0]}, "unsupported request type 5"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := decodeExecutionRequestListHeze(tt.raw, hezeTestLimits)
			require.ErrorContains(t, tt.want, err)
		})
	}
}

func TestExecutionBundleHeze_UnmarshalJSON(t *testing.T) {
	want := testHezeRequests()
	encoded, err := EncodeExecutionRequestsHeze(want)
	require.NoError(t, err)
	hash, address := common.Hash{1}, common.Address{2}
	bloom, accessList, n := hexutil.Bytes(make([]byte, 256)), hexutil.Bytes{}, hexutil.Uint64(9)
	enc, err := json.Marshal(&GetPayloadV6ResponseJson{
		ExecutionPayload: &ExecutionPayloadGloasJSON{
			ParentHash: &hash, FeeRecipient: &address, StateRoot: &hash, ReceiptsRoot: &hash, LogsBloom: &bloom, PrevRandao: &hash,
			BlockNumber: &n, GasLimit: &n, GasUsed: &n, Timestamp: &n, ExtraData: hexutil.Bytes{}, BaseFeePerGas: "0x1",
			BlobGasUsed: &n, ExcessBlobGas: &n, BlockHash: &hash, Transactions: []hexutil.Bytes{}, BlockAccessList: &accessList, SlotNumber: &n,
		},
		BlockValue:        "0x2",
		BlobsBundle:       &BlobBundleV2JSON{},
		ExecutionRequests: encoded,
	})
	require.NoError(t, err)

	bundle := &ExecutionBundleHeze{}
	require.NoError(t, bundle.UnmarshalJSON(enc))
	require.Equal(t, primitives.Slot(9), bundle.Payload.SlotNumber)
	require.NotNil(t, bundle.BlobsBundle)
	got, err := bundle.GetDecodedExecutionRequests(hezeTestLimits)
	require.NoError(t, err)
	require.Equal(t, 2, len(got.ValidatorPqRegistrations))
	require.Equal(t, 1, len(got.BuilderPqRegistrations))
	wantRoot, err := want.HashTreeRoot()
	require.NoError(t, err)
	gotRoot, err := got.HashTreeRoot()
	require.NoError(t, err)
	require.Equal(t, wantRoot, gotRoot)
}

func TestDecodeGloas_RejectsPQType(t *testing.T) {
	_, err := decodeExecutionRequestListGloas(toRaw(t, testHezeRequests()), hezeTestLimits)
	require.ErrorContains(t, "unsupported request type 5", err)
}
