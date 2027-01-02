package mockel

import (
	"bytes"
	"encoding/json"
	"math/big"
	"net/http"
	"testing"

	"github.com/OffchainLabs/prysm/v7/config/params"
	pb "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/ethereum/go-ethereum/beacon/engine"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
)

func start(t *testing.T) *Server {
	s, err := Start()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, s.Close()) })
	return s
}

func call(t *testing.T, s *Server, body any) []byte {
	b, err := json.Marshal(body)
	require.NoError(t, err)
	resp, err := http.Post(s.URL(), "application/json", bytes.NewReader(b))
	require.NoError(t, err)
	defer func() { require.NoError(t, resp.Body.Close()) }()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	var out bytes.Buffer
	_, err = out.ReadFrom(resp.Body)
	require.NoError(t, err)
	return out.Bytes()
}

type result struct {
	Result json.RawMessage `json:"result"`
	Error  *rpcError       `json:"error"`
}

func rpc(t *testing.T, s *Server, method string, ps ...any) result {
	var r result
	require.NoError(t, json.Unmarshal(call(t, s, map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": ps}), &r))
	return r
}

func status(t *testing.T, r result) string {
	require.Equal(t, (*rpcError)(nil), r.Error)
	var st struct {
		Status string `json:"status"`
	}
	require.NoError(t, json.Unmarshal(r.Result, &st))
	return st.Status
}

func payload(t *testing.T, withdrawals, blob bool, beaconRoot *common.Hash, requests [][]byte) engine.ExecutableData {
	d := engine.ExecutableData{
		LogsBloom:     make([]byte, 256),
		Number:        7,
		GasLimit:      30_000_000,
		Timestamp:     1,
		ExtraData:     []byte{},
		BaseFeePerGas: big.NewInt(7),
		Transactions:  [][]byte{},
	}
	if withdrawals {
		d.Withdrawals = []*types.Withdrawal{{Index: 1, Validator: 2, Address: common.Address{3}, Amount: 4}}
	}
	if blob {
		zero := uint64(0)
		d.BlobGasUsed, d.ExcessBlobGas = &zero, &zero
	}
	blk, err := engine.ExecutableDataToBlockNoHash(d, []common.Hash{}, beaconRoot, requests)
	require.NoError(t, err)
	d.BlockHash = blk.Hash()
	return d
}

func TestNewPayloadVersions(t *testing.T) {
	root := common.Hash{9}
	requests := [][]byte{{0, 1}, {2, 3}}
	hexRequests := []string{"0x0001", "0x0203"}
	v1 := payload(t, false, false, nil, nil)
	v2 := payload(t, true, false, nil, nil)
	v3 := payload(t, true, true, &root, nil)
	v4 := payload(t, true, true, &root, requests)
	bad := v2
	bad.GasUsed++

	tests := []struct {
		name   string
		method string
		params []any
		valid  bool
	}{
		{"V1", "engine_newPayloadV1", []any{v1}, true},
		{"V1 with withdrawals", "engine_newPayloadV1", []any{v2}, false},
		{"V2", "engine_newPayloadV2", []any{v2}, true},
		{"V2 without withdrawals", "engine_newPayloadV2", []any{v1}, false},
		{"V2 with blob fields", "engine_newPayloadV2", []any{v3}, false},
		{"V2 wrong block hash", "engine_newPayloadV2", []any{bad}, false},
		{"V3", "engine_newPayloadV3", []any{v3, []string{}, root}, true},
		{"V3 without parent root", "engine_newPayloadV3", []any{v3, []string{}}, false},
		{"V3 wrong parent root", "engine_newPayloadV3", []any{v3, []string{}, common.Hash{8}}, false},
		{"V3 with a missing versioned hash", "engine_newPayloadV3", []any{v3, []string{common.Hash{1}.Hex()}, root}, false},
		{"V4", "engine_newPayloadV4", []any{v4, []string{}, root, hexRequests}, true},
		{"V4 sent as V3", "engine_newPayloadV3", []any{v4, []string{}, root}, false},
		{"V4 requests out of order", "engine_newPayloadV4", []any{v4, []string{}, root, []string{"0x0203", "0x0001"}}, false},
		{"V4 null requests", "engine_newPayloadV4", []any{v3, []string{}, root, nil}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := start(t)
			r := rpc(t, s, tt.method, tt.params...)
			if tt.valid {
				require.Equal(t, "VALID", status(t, r))
				require.Equal(t, 0, len(s.Failures()))
				return
			}
			require.Equal(t, true, r.Error != nil || status(t, r) == "INVALID", "the call must fail")
			require.Equal(t, 1, len(s.Failures()))
			require.Equal(t, 1, s.Calls()[tt.method])
		})
	}
}

func TestTerminalBlock(t *testing.T) {
	s := start(t)
	ttd, ok := new(big.Int).SetString(params.BeaconConfig().TerminalTotalDifficulty, 10)
	require.Equal(t, true, ok)
	get := func(h common.Hash) *pb.ExecutionBlock {
		r := rpc(t, s, "eth_getBlockByHash", h, false)
		require.Equal(t, (*rpcError)(nil), r.Error)
		b := &pb.ExecutionBlock{}
		require.NoError(t, json.Unmarshal(r.Result, b))
		require.Equal(t, h, b.Hash)
		return b
	}
	terminal := get(common.Hash{1})
	td, ok := new(big.Int).SetString(terminal.TotalDifficulty[2:], 16)
	require.Equal(t, true, ok)
	require.Equal(t, 0, td.Cmp(ttd))

	parent := get(terminal.ParentHash)
	td, ok = new(big.Int).SetString(parent.TotalDifficulty[2:], 16)
	require.Equal(t, true, ok)
	require.Equal(t, -1, td.Cmp(ttd))
}

func TestBatchAndUnknownMethod(t *testing.T) {
	s := start(t)
	var out []result
	require.NoError(t, json.Unmarshal(call(t, s, []map[string]any{
		{"jsonrpc": "2.0", "id": 1, "method": "eth_chainId", "params": []any{}},
		{"jsonrpc": "2.0", "id": 2, "method": "eth_getLogs", "params": []any{}},
	}), &out))
	require.Equal(t, 2, len(out))
	require.Equal(t, `"0x1"`, string(out[0].Result))
	require.Equal(t, codeMethodNotFound, out[1].Error.Code)
	require.Equal(t, 0, len(s.Failures()))
	require.Equal(t, "eth_chainId=1 eth_getLogs=1", s.CallSummary())
}
