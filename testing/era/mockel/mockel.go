// Package mockel is an execution client that checks the shape and block hash of each payload and answers VALID.
package mockel

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/ethereum/go-ethereum/beacon/engine"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
)

const (
	codeMethodNotFound = -32601
	codeInvalidParams  = -32602
	maxBody            = 64 << 20
)

type request struct {
	ID     json.RawMessage   `json:"id"`
	Method string            `json:"method"`
	Params []json.RawMessage `json:"params"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type Server struct {
	srv *http.Server
	url string
	ttd *big.Int

	mu       sync.Mutex
	calls    map[string]int
	parents  map[common.Hash]bool
	failures []string
}

func Start() (*Server, error) {
	ttd, ok := new(big.Int).SetString(params.BeaconConfig().TerminalTotalDifficulty, 10)
	if !ok {
		return nil, fmt.Errorf("parse terminal total difficulty %q", params.BeaconConfig().TerminalTotalDifficulty)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("listen: %w", err)
	}
	s := &Server{ttd: ttd, calls: map[string]int{}, parents: map[common.Hash]bool{}, url: "http://" + l.Addr().String()}
	s.srv = &http.Server{Handler: s, ReadHeaderTimeout: time.Minute}
	go func() { _ = s.srv.Serve(l) }()
	return s, nil
}

func (s *Server) URL() string {
	return s.url
}

func (s *Server) Close() error {
	return s.srv.Close()
}

func (s *Server) Calls() map[string]int {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := make(map[string]int, len(s.calls))
	for k, v := range s.calls {
		c[k] = v
	}
	return c
}

func (s *Server) CallSummary() string {
	c := s.Calls()
	keys := make([]string, 0, len(c))
	for k := range c {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = fmt.Sprintf("%s=%d", k, c[k])
	}
	return strings.Join(parts, " ")
}

func (s *Server) Failures() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.failures...)
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body := http.MaxBytesReader(w, r.Body, maxBody)
	var raw json.RawMessage
	if err := json.NewDecoder(body).Decode(&raw); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	var out any
	if trimmed := bytes.TrimSpace(raw); len(trimmed) > 0 && trimmed[0] == '[' {
		var reqs []request
		if err := json.Unmarshal(raw, &reqs); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		resps := make([]response, len(reqs))
		for i, q := range reqs {
			resps[i] = s.answer(q)
		}
		out = resps
	} else {
		var q request
		if err := json.Unmarshal(raw, &q); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		out = s.answer(q)
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}

func (s *Server) answer(q request) response {
	s.mu.Lock()
	s.calls[q.Method]++
	s.mu.Unlock()
	resp := response{JSONRPC: "2.0", ID: q.ID}
	result, err := s.call(q)
	if err != nil {
		resp.Error = err
	} else {
		resp.Result = result
	}
	return resp
}

func (s *Server) call(q request) (any, *rpcError) {
	switch q.Method {
	case "eth_chainId":
		return hexutil.Uint64(params.BeaconConfig().DepositChainID), nil
	case "engine_exchangeCapabilities":
		var theirs []string
		if len(q.Params) > 0 {
			_ = json.Unmarshal(q.Params[0], &theirs)
		}
		return theirs, nil
	case "engine_getClientVersionV1":
		return []map[string]string{{"code": "XX", "name": "mockel", "version": "0", "commit": "00000000"}}, nil
	case "engine_newPayloadV1", "engine_newPayloadV2", "engine_newPayloadV3", "engine_newPayloadV4":
		hash, err := checkPayload(q.Method, q.Params)
		if err != nil {
			s.fail(fmt.Sprintf("%s: %v", q.Method, err))
			if errors.Is(err, errInvalidPayload) {
				return map[string]any{"status": "INVALID", "latestValidHash": nil, "validationError": err.Error()}, nil
			}
			return nil, &rpcError{Code: codeInvalidParams, Message: err.Error()}
		}
		return map[string]any{"status": "VALID", "latestValidHash": hash, "validationError": nil}, nil
	case "engine_forkchoiceUpdatedV1", "engine_forkchoiceUpdatedV2", "engine_forkchoiceUpdatedV3":
		var fc struct {
			HeadBlockHash common.Hash `json:"headBlockHash"`
		}
		if len(q.Params) > 0 {
			_ = json.Unmarshal(q.Params[0], &fc)
		}
		return map[string]any{"payloadStatus": map[string]any{"status": "VALID", "latestValidHash": fc.HeadBlockHash}, "payloadId": nil}, nil
	case "eth_getBlockByHash":
		var h common.Hash
		if len(q.Params) == 0 || json.Unmarshal(q.Params[0], &h) != nil {
			return nil, &rpcError{Code: codeInvalidParams, Message: "want a block hash"}
		}
		return s.powBlock(h)
	}
	return nil, &rpcError{Code: codeMethodNotFound, Message: "mockel: method not implemented: " + q.Method}
}

func (s *Server) fail(msg string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failures = append(s.failures, msg)
}

// A parent hash that powBlock gave out gets a total difficulty below the terminal one, so any first hash is terminal.
func (s *Server) powBlock(h common.Hash) (any, *rpcError) {
	s.mu.Lock()
	isParent := s.parents[h]
	parent := crypto.Keccak256Hash(h[:])
	s.parents[parent] = true
	s.mu.Unlock()
	td := new(big.Int).Set(s.ttd)
	if isParent {
		td.Sub(td, big.NewInt(1))
	}
	header := &types.Header{ParentHash: parent, Difficulty: big.NewInt(1), Number: big.NewInt(1), Extra: []byte{}}
	b, err := header.MarshalJSON()
	if err != nil {
		return nil, &rpcError{Code: codeInvalidParams, Message: err.Error()}
	}
	fields := map[string]any{}
	if err := json.Unmarshal(b, &fields); err != nil {
		return nil, &rpcError{Code: codeInvalidParams, Message: err.Error()}
	}
	fields["hash"] = h
	fields["totalDifficulty"] = (*hexutil.Big)(td)
	return fields, nil
}

var errInvalidPayload = errors.New("invalid payload")

func checkPayload(method string, ps []json.RawMessage) (common.Hash, error) {
	wantParams := map[string]int{"engine_newPayloadV1": 1, "engine_newPayloadV2": 1, "engine_newPayloadV3": 3, "engine_newPayloadV4": 4}[method]
	if len(ps) != wantParams {
		return common.Hash{}, fmt.Errorf("got %d parameters, want %d", len(ps), wantParams)
	}
	var data engine.ExecutableData
	if err := json.Unmarshal(ps[0], &data); err != nil {
		return common.Hash{}, fmt.Errorf("decode payload: %w", err)
	}
	hasBlobFields := data.BlobGasUsed != nil || data.ExcessBlobGas != nil
	switch method {
	case "engine_newPayloadV1":
		if data.Withdrawals != nil || hasBlobFields {
			return common.Hash{}, errors.New("a V1 payload has no withdrawals and no blob gas fields")
		}
	case "engine_newPayloadV2":
		if data.Withdrawals == nil || hasBlobFields {
			return common.Hash{}, errors.New("a V2 payload after Shanghai has withdrawals and no blob gas fields")
		}
	default:
		if data.Withdrawals == nil || data.BlobGasUsed == nil || data.ExcessBlobGas == nil {
			return common.Hash{}, errors.New("a V3 or V4 payload has withdrawals and blob gas fields")
		}
	}
	var versionedHashes []common.Hash
	var beaconRoot *common.Hash
	var requests [][]byte
	if wantParams >= 3 {
		if err := json.Unmarshal(ps[1], &versionedHashes); err != nil || versionedHashes == nil {
			return common.Hash{}, fmt.Errorf("decode versioned hashes: %v", err)
		}
		if err := json.Unmarshal(ps[2], &beaconRoot); err != nil || beaconRoot == nil {
			return common.Hash{}, fmt.Errorf("decode parent beacon block root: %v", err)
		}
	}
	if wantParams == 4 {
		var hexRequests []hexutil.Bytes
		if err := json.Unmarshal(ps[3], &hexRequests); err != nil || hexRequests == nil {
			return common.Hash{}, fmt.Errorf("decode execution requests: %v", err)
		}
		requests = make([][]byte, len(hexRequests))
		for i, r := range hexRequests {
			if len(r) < 2 || (i > 0 && r[0] <= requests[i-1][0]) {
				return common.Hash{}, fmt.Errorf("execution request %d is empty or out of type order", i)
			}
			requests[i] = r
		}
	}
	if _, err := engine.ExecutableDataToBlock(data, versionedHashes, beaconRoot, requests); err != nil {
		return common.Hash{}, fmt.Errorf("%w: block %d: %v", errInvalidPayload, data.Number, err)
	}
	return data.BlockHash, nil
}
