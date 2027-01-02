package enginev1

import (
	"encoding/json"
	"testing"

	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
)

var izarTestLimits = ExecutionRequestLimits{
	Deposits: 8192, Withdrawals: 16, Consolidations: 2, BuilderDeposits: 64, BuilderExits: 16,
	ValidatorPQRegistrations: 1024, BuilderPQRegistrations: 1024, LegacyBuilderDeposits: 2, ValidatorDeposits: 64,
}

func izarToRaw(t *testing.T, r *ExecutionRequestsIzar) [][]byte {
	enc, err := EncodeExecutionRequestsIzar(r)
	require.NoError(t, err)
	raw := make([][]byte, len(enc))
	for i := range enc {
		raw[i] = enc[i]
	}
	return raw
}

func testIzarRequests() *ExecutionRequestsIzar {
	r := ExecutionRequestsIzarFromHeze(testHezeRequests())
	r.LegacyBuilderDeposits = []*BuilderDepositRequest{{Pubkey: make([]byte, 48), WithdrawalCredentials: make([]byte, 32), Amount: 2, Signature: make([]byte, 96)}}
	r.ValidatorDeposits = []*ValidatorDepositRequest{
		{Pubkey: make([]byte, 40), VrfRoot: make([]byte, 40), ExecutionAddress: make([]byte, 20), MaxEffectiveBalance: 3, Amount: 4},
		{Pubkey: make([]byte, 40), VrfRoot: make([]byte, 40), ExecutionAddress: make([]byte, 20), MaxEffectiveBalance: 5, Amount: 6},
	}
	r.BuilderDeposits = []*BuilderDepositRequestIzar{{Pubkey: make([]byte, 40), ExecutionAddress: make([]byte, 20), Amount: 7}}
	return r
}

func TestExecutionRequestsIzar_RoundTrip(t *testing.T) {
	want := testIzarRequests()
	raw := izarToRaw(t, want)
	require.Equal(t, 6, len(raw))
	for i, requestType := range []byte{0, 3, 5, 6, 7, 8} {
		require.Equal(t, requestType, raw[i][0])
	}
	require.Equal(t, 1+2*116, len(raw[4]))
	require.Equal(t, 1+68, len(raw[5]))
	got, err := DecodeExecutionRequestsIzar(raw, izarTestLimits)
	require.NoError(t, err)
	wantRoot, err := want.HashTreeRoot()
	require.NoError(t, err)
	gotRoot, err := got.HashTreeRoot()
	require.NoError(t, err)
	require.Equal(t, wantRoot, gotRoot)
}

func TestDecodeIzar_Rejects(t *testing.T) {
	good := izarToRaw(t, testIzarRequests())
	const order = "invalid execution request type order or duplicate requests"
	tests := []struct {
		name string
		raw  [][]byte
		want string
	}{
		{"wrong record length", [][]byte{append([]byte{7}, make([]byte, 200)...)}, "data size (200) is not a multiple of item size (116)"},
		{"builder before validator", [][]byte{good[5], good[4]}, order},
		{"duplicate type", [][]byte{good[4], good[4]}, order},
		{"no data", [][]byte{{7}}, "validator deposit requests: invalid SSZ size, got 0 expected at least 116"},
		{"too many validator deposits", [][]byte{append([]byte{7}, make([]byte, 116*65)...)}, "validator deposit requests: invalid SSZ size, got 7540 max 7424"},
		{"too many builder deposits", [][]byte{append([]byte{8}, make([]byte, 68*65)...)}, "builder deposit requests: invalid SSZ size, got 4420 max 4352"},
		{"too many legacy builder deposits", [][]byte{append([]byte{3}, make([]byte, 184*3)...)}, "max 368"},
		{"unknown type", [][]byte{append([]byte{9}, make([]byte, 32)...)}, "unsupported request type 9"},
		{"registration after deposit", [][]byte{good[4], good[2]}, "unsupported request type 7"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := DecodeExecutionRequestsIzar(tt.raw, izarTestLimits)
			require.ErrorContains(t, tt.want, err)
		})
	}
}

func TestDecodeHeze_RejectsIzarType(t *testing.T) {
	_, err := decodeExecutionRequestListHeze(izarToRaw(t, testIzarRequests()), izarTestLimits)
	require.ErrorContains(t, "unsupported request type 7", err)
}

func TestExecutionBundleIzar_UnmarshalJSON(t *testing.T) {
	want := testIzarRequests()
	encoded, err := EncodeExecutionRequestsIzar(want)
	require.NoError(t, err)
	hash, address := common.Hash{1}, common.Address{2}
	bloom, accessList, n := hexutil.Bytes(make([]byte, 256)), hexutil.Bytes{}, hexutil.Uint64(9)
	enc, err := json.Marshal(&GetPayloadV6ResponseJson{
		ExecutionPayload: &ExecutionPayloadGloasJSON{
			ParentHash: &hash, FeeRecipient: &address, StateRoot: &hash, ReceiptsRoot: &hash, LogsBloom: &bloom, PrevRandao: &hash,
			BlockNumber: &n, GasLimit: &n, GasUsed: &n, Timestamp: &n, ExtraData: hexutil.Bytes{}, BaseFeePerGas: "0x1",
			BlobGasUsed: &n, ExcessBlobGas: &n, BlockHash: &hash, Transactions: []hexutil.Bytes{}, BlockAccessList: &accessList, SlotNumber: &n,
		},
		BlockValue:            "0x2",
		BlobsBundle:           &BlobBundleV2JSON{},
		ShouldOverrideBuilder: true,
		ExecutionRequests:     encoded,
	})
	require.NoError(t, err)

	bundle := &ExecutionBundleIzar{}
	require.NoError(t, bundle.UnmarshalJSON(enc))
	require.Equal(t, primitives.Slot(9), bundle.Payload.SlotNumber)
	require.NotNil(t, bundle.BlobsBundle)
	require.Equal(t, true, bundle.ShouldOverrideBuilder)
	require.Equal(t, byte(2), bundle.Value[0])
	got, err := bundle.GetDecodedExecutionRequests(izarTestLimits)
	require.NoError(t, err)
	require.Equal(t, 2, len(got.ValidatorDeposits))
	require.Equal(t, 1, len(got.BuilderDeposits))
	wantRoot, err := want.HashTreeRoot()
	require.NoError(t, err)
	gotRoot, err := got.HashTreeRoot()
	require.NoError(t, err)
	require.Equal(t, wantRoot, gotRoot)

	require.NotNil(t, (&ExecutionBundleIzar{}).UnmarshalJSON([]byte("{")))
	tight := izarTestLimits
	tight.ValidatorDeposits = 1
	_, err = bundle.GetDecodedExecutionRequests(tight)
	require.ErrorContains(t, "validator deposit requests", err)
}
