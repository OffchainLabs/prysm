package execution

import (
	"context"
	"fmt"
	"time"

	"github.com/OffchainLabs/prysm/v7/api/server/structs"
	"github.com/OffchainLabs/prysm/v7/cmd/beacon-chain/flags"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	payloadattribute "github.com/OffchainLabs/prysm/v7/consensus-types/payload-attribute"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/monitoring/tracing/trace"
	pb "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/pkg/errors"
	"google.golang.org/protobuf/proto"
)

var (
	supportedEngineEndpoints = []string{
		NewPayloadMethod,
		NewPayloadMethodV2,
		NewPayloadMethodV3,
		ForkchoiceUpdatedMethod,
		ForkchoiceUpdatedMethodV2,
		ForkchoiceUpdatedMethodV3,
		GetPayloadMethod,
		GetPayloadMethodV2,
		GetPayloadMethodV3,
		GetPayloadBodiesByHashV1,
		GetPayloadBodiesByRangeV1,
		GetBlobsV1,
	}

	electraEngineEndpoints = []string{
		NewPayloadMethodV4,
		GetPayloadMethodV4,
	}

	fuluEngineEndpoints = []string{
		GetPayloadMethodV5,
		GetBlobsV2,
		GetBlobsV3,
		HasBlobs,
	}

	gloasEngineEndpoints = []string{
		NewPayloadMethodV5,
		GetPayloadMethodV6,
		ForkchoiceUpdatedMethodV4,
		GetPayloadBodiesByHashV2,
		GetPayloadBodiesByRangeV2,
	}

	hezeEngineEndpoints = []string{
		NewPayloadMethodV6,
		GetPayloadMethodV7,
		ForkchoiceUpdatedMethodV5,
		GetInclusionListV1,
	}
)

const (
	// NewPayloadMethod v1 request string for JSON-RPC.
	NewPayloadMethod = "engine_newPayloadV1"
	// NewPayloadMethodV2 v2 request string for JSON-RPC.
	NewPayloadMethodV2 = "engine_newPayloadV2"
	NewPayloadMethodV3 = "engine_newPayloadV3"
	// NewPayloadMethodV4 is the engine_newPayloadVX method added at Electra.
	NewPayloadMethodV4 = "engine_newPayloadV4"
	// NewPayloadMethodV5 is the engine_newPayloadVX method added at Gloas.
	NewPayloadMethodV5 = "engine_newPayloadV5"
	// NewPayloadMethodV6 is the engine_newPayloadVX method added at Heze.
	NewPayloadMethodV6 = "engine_newPayloadV6"
	// ForkchoiceUpdatedMethod v1 request string for JSON-RPC.
	ForkchoiceUpdatedMethod = "engine_forkchoiceUpdatedV1"
	// ForkchoiceUpdatedMethodV2 v2 request string for JSON-RPC.
	ForkchoiceUpdatedMethodV2 = "engine_forkchoiceUpdatedV2"
	// ForkchoiceUpdatedMethodV3 v3 request string for JSON-RPC.
	ForkchoiceUpdatedMethodV3 = "engine_forkchoiceUpdatedV3"
	// GetPayloadMethod v1 request string for JSON-RPC.
	GetPayloadMethod = "engine_getPayloadV1"
	// GetPayloadMethodV2 v2 request string for JSON-RPC.
	GetPayloadMethodV2 = "engine_getPayloadV2"
	// GetPayloadMethodV3 is the get payload method added for deneb
	GetPayloadMethodV3 = "engine_getPayloadV3"
	// GetPayloadMethodV4 is the get payload method added for electra
	GetPayloadMethodV4 = "engine_getPayloadV4"
	// GetPayloadMethodV5 is the get payload method added for fulu
	GetPayloadMethodV5 = "engine_getPayloadV5"
	// GetPayloadMethodV6 is the get payload method added for gloas/amsterdam.
	GetPayloadMethodV6 = "engine_getPayloadV6"
	// GetPayloadMethodV7 is the get payload method added for heze/bogota. It returns the omission claims.
	GetPayloadMethodV7 = "engine_getPayloadV7"
	// ForkchoiceUpdatedMethodV4 is the forkchoice updated method added for gloas/amsterdam.
	ForkchoiceUpdatedMethodV4 = "engine_forkchoiceUpdatedV4"
	// ForkchoiceUpdatedMethodV5 is the forkchoice updated method added for heze/bogota.
	ForkchoiceUpdatedMethodV5 = "engine_forkchoiceUpdatedV5"
	// GetInclusionListV1 is the JSON-RPC method that returns the execution client's inclusion list.
	GetInclusionListV1 = "engine_getInclusionListV1"
	// BlockByHashMethod request string for JSON-RPC.
	BlockByHashMethod = "eth_getBlockByHash"
	// BlockByNumberMethod request string for JSON-RPC.
	BlockByNumberMethod = "eth_getBlockByNumber"
	// GetPayloadBodiesByHashV1 is the engine_getPayloadBodiesByHashX JSON-RPC method for pre-Electra payloads.
	GetPayloadBodiesByHashV1 = "engine_getPayloadBodiesByHashV1"
	// GetPayloadBodiesByRangeV1 is the engine_getPayloadBodiesByRangeX JSON-RPC method for pre-Electra payloads.
	GetPayloadBodiesByRangeV1 = "engine_getPayloadBodiesByRangeV1"
	// GetPayloadBodiesByHashV2 is the engine_getPayloadBodiesByHashV2 JSON-RPC method for amsterdam payloads.
	GetPayloadBodiesByHashV2 = "engine_getPayloadBodiesByHashV2"
	// GetPayloadBodiesByRangeV2 is the engine_getPayloadBodiesByRangeV2 JSON-RPC method for amsterdam payloads.
	GetPayloadBodiesByRangeV2 = "engine_getPayloadBodiesByRangeV2"
	// ExchangeCapabilities request string for JSON-RPC.
	ExchangeCapabilities = "engine_exchangeCapabilities"
	// GetBlobsV1 request string for JSON-RPC.
	GetBlobsV1 = "engine_getBlobsV1"
	// GetBlobsV2 request string for JSON-RPC.
	GetBlobsV2 = "engine_getBlobsV2"
	// GetBlobsV3 request string for JSON-RPC.
	GetBlobsV3 = "engine_getBlobsV3"
	// HasBlobs request string for JSON-RPC.
	HasBlobs = "engine_hasBlobs"
	// GetClientVersionV1 is the JSON-RPC method that identifies the execution client.
	GetClientVersionV1 = "engine_getClientVersionV1"
	// Defines the seconds before timing out engine endpoints with non-block execution semantics.
	defaultEngineTimeout = time.Second
	// gloasGetPayloadTimeout is the maximum time allowed for engine_getPayloadV6.
	gloasGetPayloadTimeout = 300 * time.Millisecond
)

// NewPayload request calls the engine_newPayloadVX method via JSON-RPC.
func (s *Service) NewPayload(ctx context.Context, payload interfaces.ExecutionData, versionedHashes []common.Hash, parentBlockRoot *common.Hash, executionRequests pb.ExecutionRequester) ([]byte, error) {
	ctx, span := trace.StartSpan(ctx, "powchain.engine-api-client.NewPayload")
	defer span.End()
	defer func(start time.Time) {
		newPayloadLatency.Observe(float64(time.Since(start).Milliseconds()))
	}(time.Now())

	d := time.Now().Add(time.Duration(params.BeaconConfig().ExecutionEngineTimeoutValue) * time.Second)
	ctx, cancel := context.WithDeadline(ctx, d)
	defer cancel()
	result := &pb.PayloadStatus{}

	switch payloadPb := payload.Proto().(type) {
	case *pb.ExecutionPayload:
		err := s.rpcClient.CallContext(ctx, result, NewPayloadMethod, payloadPb)
		if err != nil {
			return nil, handleRPCError(err)
		}
	case *pb.ExecutionPayloadCapella:
		err := s.rpcClient.CallContext(ctx, result, NewPayloadMethodV2, payloadPb)
		if err != nil {
			return nil, handleRPCError(err)
		}
	case *pb.ExecutionPayloadDeneb:
		if executionRequests == nil {
			err := s.rpcClient.CallContext(ctx, result, NewPayloadMethodV3, payloadPb, versionedHashes, parentBlockRoot)
			if err != nil {
				return nil, handleRPCError(err)
			}
		} else {
			flattenedRequests, err := executionRequests.FlattenRequests()
			if err != nil {
				return nil, errors.Wrap(err, "failed to encode execution requests")
			}
			err = s.rpcClient.CallContext(ctx, result, NewPayloadMethodV4, payloadPb, versionedHashes, parentBlockRoot, flattenedRequests)
			if err != nil {
				return nil, handleRPCError(err)
			}
		}
	case *pb.ExecutionPayloadGloas:
		flattenedRequests, err := executionRequests.FlattenRequests()
		if err != nil {
			return nil, errors.Wrap(err, "failed to encode execution requests")
		}
		err = s.rpcClient.CallContext(ctx, result, NewPayloadMethodV5, payloadPb, versionedHashes, parentBlockRoot, flattenedRequests)
		if err != nil {
			return nil, handleRPCError(err)
		}
	default:
		return nil, errors.New("unknown execution data type")
	}
	return newPayloadStatusResult(result, parentBlockRoot)
}

// NewPayloadWithInclusionList calls engine_newPayloadV6 for a Heze payload.
// The returned inclusionListSatisfied is nil unless the status is VALID and the EL set it.
func (s *Service) NewPayloadWithInclusionList(
	ctx context.Context,
	payload interfaces.ExecutionData,
	versionedHashes []common.Hash,
	parentBlockRoot *common.Hash,
	executionRequests pb.ExecutionRequester,
	inclusionLists [][][]byte,
	omissionClaims []*pb.OmissionClaim,
) ([]byte, *bool, error) {
	ctx, span := trace.StartSpan(ctx, "powchain.engine-api-client.NewPayloadWithInclusionList")
	defer span.End()
	defer func(start time.Time) {
		newPayloadLatency.Observe(float64(time.Since(start).Milliseconds()))
	}(time.Now())

	d := time.Now().Add(time.Duration(params.BeaconConfig().ExecutionEngineTimeoutValue) * time.Second)
	ctx, cancel := context.WithDeadline(ctx, d)
	defer cancel()

	payloadPb, ok := payload.Proto().(*pb.ExecutionPayloadGloas)
	if !ok {
		return nil, nil, errors.Errorf("unexpected execution data type %T for %s", payload.Proto(), NewPayloadMethodV6)
	}
	if executionRequests == nil {
		return nil, nil, errors.New("nil execution requests")
	}
	flattenedRequests, err := executionRequests.FlattenRequests()
	if err != nil {
		return nil, nil, errors.Wrap(err, "failed to encode execution requests")
	}
	ils := make([][]hexutil.Bytes, len(inclusionLists))
	for i, il := range inclusionLists {
		ils[i] = make([]hexutil.Bytes, len(il))
		for j, tx := range il {
			ils[i][j] = tx
		}
	}
	if omissionClaims == nil {
		omissionClaims = []*pb.OmissionClaim{}
	}
	result := &pb.PayloadStatus{}
	if err := s.rpcClient.CallContext(ctx, result, NewPayloadMethodV6, payloadPb, versionedHashes, parentBlockRoot, flattenedRequests, ils, omissionClaims); err != nil {
		return nil, nil, handleRPCError(err)
	}
	lvh, err := newPayloadStatusResult(result, parentBlockRoot)
	if err != nil || result.Status != pb.PayloadStatus_VALID {
		return lvh, nil, err
	}
	return lvh, result.InclusionListSatisfied, nil
}

// newPayloadStatusResult maps a newPayload status to the latest valid hash and an error.
func newPayloadStatusResult(result *pb.PayloadStatus, parentBlockRoot *common.Hash) ([]byte, error) {
	if result.ValidationError != "" {
		log.WithField("status", result.Status.String()).
			WithField("parentRoot", fmt.Sprintf("%#x", parentBlockRoot)).
			WithError(errors.New(result.ValidationError)).
			Error("Got a validation error in newPayload")
	}
	switch result.Status {
	case pb.PayloadStatus_INVALID_BLOCK_HASH:
		return nil, ErrInvalidBlockHashPayloadStatus
	case pb.PayloadStatus_ACCEPTED, pb.PayloadStatus_SYNCING:
		return nil, ErrAcceptedSyncingPayloadStatus
	case pb.PayloadStatus_INVALID:
		return result.LatestValidHash, ErrInvalidPayloadStatus
	case pb.PayloadStatus_VALID:
		return result.LatestValidHash, nil
	default:
		return nil, errors.Wrapf(ErrUnknownPayloadStatus, "unknown payload status: %s", result.Status.String())
	}
}

// ForkchoiceUpdatedResponse is the response kind received by the
// engine_forkchoiceUpdatedV1 endpoint.
type ForkchoiceUpdatedResponse struct {
	Status          *pb.PayloadStatus  `json:"payloadStatus"`
	PayloadId       *pb.PayloadIDBytes `json:"payloadId"`
	ValidationError string             `json:"validationError"`
}

// ForkchoiceUpdated calls the engine_forkchoiceUpdated method via JSON-RPC.
// The flag is the inclusionListSatisfied value of a VALID response, nil otherwise.
func (s *Service) ForkchoiceUpdated(
	ctx context.Context, state *pb.ForkchoiceState, attrs payloadattribute.Attributer,
) (*pb.PayloadIDBytes, []byte, *bool, error) {
	ctx, span := trace.StartSpan(ctx, "powchain.engine-api-client.ForkchoiceUpdated")
	defer span.End()
	start := time.Now()
	defer func() {
		forkchoiceUpdatedLatency.Observe(float64(time.Since(start).Milliseconds()))
	}()

	d := time.Now().Add(time.Duration(params.BeaconConfig().ExecutionEngineTimeoutValue) * time.Second)
	ctx, cancel := context.WithDeadline(ctx, d)
	defer cancel()
	result := &ForkchoiceUpdatedResponse{}

	if attrs == nil {
		return nil, nil, nil, errors.New("nil payload attributer")
	}
	switch attrs.Version() {
	case version.Bellatrix:
		a, err := attrs.PbV1()
		if err != nil {
			return nil, nil, nil, err
		}
		err = s.rpcClient.CallContext(ctx, result, ForkchoiceUpdatedMethod, state, a)
		if err != nil {
			return nil, nil, nil, handleRPCError(err)
		}
	case version.Capella:
		a, err := attrs.PbV2()
		if err != nil {
			return nil, nil, nil, err
		}
		err = s.rpcClient.CallContext(ctx, result, ForkchoiceUpdatedMethodV2, state, a)
		if err != nil {
			return nil, nil, nil, handleRPCError(err)
		}
	case version.Deneb, version.Electra, version.Fulu:
		a, err := attrs.PbV3()
		if err != nil {
			return nil, nil, nil, err
		}
		err = s.rpcClient.CallContext(ctx, result, ForkchoiceUpdatedMethodV3, state, a)
		if err != nil {
			return nil, nil, nil, handleRPCError(err)
		}
	case version.Gloas:
		a, err := attrs.PbV4()
		if err != nil {
			return nil, nil, nil, err
		}
		err = s.rpcClient.CallContext(ctx, result, ForkchoiceUpdatedMethodV4, state, a)
		if err != nil {
			return nil, nil, nil, handleRPCError(err)
		}
	case version.Heze:
		a, err := attrs.PbV5()
		if err != nil {
			return nil, nil, nil, err
		}
		err = s.rpcClient.CallContext(ctx, result, ForkchoiceUpdatedMethodV5, state, a)
		if err != nil {
			return nil, nil, nil, handleRPCError(err)
		}
	default:
		return nil, nil, nil, fmt.Errorf("unknown payload attribute version: %v", attrs.Version())
	}

	if result.Status == nil {
		return nil, nil, nil, ErrNilResponse
	}
	if result.ValidationError != "" {
		log.WithError(errors.New(result.ValidationError)).Error("Got a validation error in forkChoiceUpdated")
	}
	resp := result.Status
	switch resp.Status {
	case pb.PayloadStatus_SYNCING:
		return nil, nil, nil, ErrAcceptedSyncingPayloadStatus
	case pb.PayloadStatus_INVALID:
		return nil, resp.LatestValidHash, nil, ErrInvalidPayloadStatus
	case pb.PayloadStatus_VALID:
		return result.PayloadId, resp.LatestValidHash, resp.InclusionListSatisfied, nil
	default:
		return nil, nil, nil, ErrUnknownPayloadStatus
	}
}

func getPayloadMethodAndMessage(slot primitives.Slot) (string, proto.Message) {
	epoch := slots.ToEpoch(slot)
	if epoch >= params.BeaconConfig().HezeForkEpoch {
		return GetPayloadMethodV7, &pb.ExecutionBundleHeze{}
	}
	if epoch >= params.BeaconConfig().GloasForkEpoch {
		return GetPayloadMethodV6, &pb.ExecutionBundleGloas{}
	}
	if epoch >= params.BeaconConfig().FuluForkEpoch {
		return GetPayloadMethodV5, &pb.ExecutionBundleFulu{}
	}
	if epoch >= params.BeaconConfig().ElectraForkEpoch {
		return GetPayloadMethodV4, &pb.ExecutionBundleElectra{}
	}
	if epoch >= params.BeaconConfig().DenebForkEpoch {
		return GetPayloadMethodV3, &pb.ExecutionPayloadDenebWithValueAndBlobsBundle{}
	}
	if epoch >= params.BeaconConfig().CapellaForkEpoch {
		return GetPayloadMethodV2, &pb.ExecutionPayloadCapellaWithValue{}
	}
	return GetPayloadMethod, &pb.ExecutionPayload{}
}

func getPayloadTimeout(slot primitives.Slot) time.Duration {
	if slots.ToEpoch(slot) >= params.BeaconConfig().GloasForkEpoch {
		return gloasGetPayloadTimeout
	}
	return defaultEngineTimeout
}

// GetPayload calls the engine_getPayloadVX method via JSON-RPC.
// It returns the execution data as well as the blobs bundle.
func (s *Service) GetPayload(ctx context.Context, payloadId [8]byte, slot primitives.Slot) (*blocks.GetPayloadResponse, error) {
	ctx, span := trace.StartSpan(ctx, "powchain.engine-api-client.GetPayload")
	defer span.End()
	start := time.Now()
	defer func() {
		getPayloadLatency.Observe(float64(time.Since(start).Milliseconds()))
	}()
	d := time.Now().Add(getPayloadTimeout(slot))
	ctx, cancel := context.WithDeadline(ctx, d)
	defer cancel()

	method, result := getPayloadMethodAndMessage(slot)
	err := s.rpcClient.CallContext(ctx, result, method, pb.PayloadIDBytes(payloadId))
	if err != nil {
		return nil, handleRPCError(err)
	}
	res, err := blocks.NewGetPayloadResponse(result)
	if err != nil {
		return nil, errors.Wrap(err, "new get payload response")
	}
	return res, nil
}

// GetInclusionList calls engine_getInclusionListV1 and returns the transactions as the EL sent them.
// It rejects a result with an empty transaction or with more than MAX_TRANSACTIONS_BYTES_PER_INCLUSION_LIST bytes.
func (s *Service) GetInclusionList(ctx context.Context) ([][]byte, error) {
	ctx, span := trace.StartSpan(ctx, "powchain.engine-api-client.GetInclusionList")
	defer span.End()
	defer func(start time.Time) {
		getInclusionListLatency.Observe(float64(time.Since(start).Milliseconds()))
	}(time.Now())

	ctx, cancel := context.WithDeadline(ctx, time.Now().Add(defaultEngineTimeout))
	defer cancel()

	var result []hexutil.Bytes
	if err := s.rpcClient.CallContext(ctx, &result, GetInclusionListV1); err != nil {
		return nil, handleRPCError(err)
	}
	maxBytes := params.BeaconConfig().MaxTransactionsBytesPerInclusionList
	var total uint64
	txs := make([][]byte, len(result))
	for i, tx := range result {
		if len(tx) == 0 {
			return nil, errors.Errorf("inclusion list transaction %d is empty", i)
		}
		total += uint64(len(tx))
		if total > maxBytes {
			return nil, errors.Errorf("inclusion list transactions exceed %d bytes", maxBytes)
		}
		txs[i] = tx
	}
	return txs, nil
}

func (s *Service) ExchangeCapabilities(ctx context.Context) ([]string, error) {
	ctx, span := trace.StartSpan(ctx, "powchain.engine-api-client.ExchangeCapabilities")
	defer span.End()

	capacity := len(supportedEngineEndpoints)
	if params.ElectraEnabled() {
		capacity += len(electraEngineEndpoints)
	}
	if params.FuluEnabled() {
		capacity += len(fuluEngineEndpoints)
	}
	if params.GloasEnabled() {
		capacity += len(gloasEngineEndpoints)
	}
	if params.HezeEnabled() {
		capacity += len(hezeEngineEndpoints)
	}

	endpoints := make([]string, 0, capacity)
	endpoints = append(endpoints, supportedEngineEndpoints...)
	if params.ElectraEnabled() {
		endpoints = append(endpoints, electraEngineEndpoints...)
	}
	if params.FuluEnabled() {
		endpoints = append(endpoints, fuluEngineEndpoints...)
	}
	if params.GloasEnabled() {
		endpoints = append(endpoints, gloasEngineEndpoints...)
	}
	if params.HezeEnabled() {
		endpoints = append(endpoints, hezeEngineEndpoints...)
	}

	elSupportedEndpointsSlice := make([]string, 0, len(endpoints))
	if err := s.rpcClient.CallContext(ctx, &elSupportedEndpointsSlice, ExchangeCapabilities, endpoints); err != nil {
		return nil, handleRPCError(err)
	}

	elSupportedEndpoints := make(map[string]bool, len(elSupportedEndpointsSlice))
	for _, method := range elSupportedEndpointsSlice {
		elSupportedEndpoints[method] = true
	}

	unsupported := make([]string, 0)
	for _, method := range endpoints {
		if !elSupportedEndpoints[method] {
			unsupported = append(unsupported, method)
		}
	}

	if len(unsupported) != 0 {
		log.WithField("methods", unsupported).Warning("Connected execution client does not support some requested engine methods")
	}

	return elSupportedEndpointsSlice, nil
}

// GetClientVersion calls engine_getClientVersionV1 to retrieve EL client information.
func (s *Service) GetClientVersionV1(ctx context.Context) ([]*structs.ClientVersionV1, error) {
	ctx, span := trace.StartSpan(ctx, "powchain.engine-api-client.GetClientVersionV1")
	defer span.End()

	// First 4 bytes of the git commit are used.
	commit := version.GitCommit()
	if len(commit) >= 8 {
		commit = commit[:8]
	}

	var result []*structs.ClientVersionV1
	err := s.rpcClient.CallContext(
		ctx,
		&result,
		GetClientVersionV1,
		structs.ClientVersionV1{
			Code:    PrysmClientCode,
			Name:    PrysmClientName,
			Version: version.SemanticVersion(),
			Commit:  commit,
		},
	)
	if err != nil {
		return nil, handleRPCError(err)
	}

	if len(result) == 0 {
		return nil, errors.New("execution client returned no result")
	}

	return result, nil
}

// GetBlobs returns the blob and proof from the execution engine for the given versioned hashes.
func (s *Service) GetBlobs(ctx context.Context, versionedHashes []common.Hash) ([]*pb.BlobAndProof, error) {
	ctx, span := trace.StartSpan(ctx, "powchain.engine-api-client.GetBlobs")
	defer span.End()

	// If the execution engine does not support `GetBlobsV1`, return early to prevent encountering an error later.
	if !s.capabilityCache.has(GetBlobsV1) {
		return nil, errors.New(fmt.Sprintf("%s is not supported", GetBlobsV1))
	}

	result := make([]*pb.BlobAndProof, len(versionedHashes))
	err := s.rpcClient.CallContext(ctx, &result, GetBlobsV1, versionedHashes)
	return result, handleRPCError(err)
}

func (s *Service) GetBlobsV2(ctx context.Context, versionedHashes []common.Hash) ([]*pb.BlobAndProofV2, error) {
	ctx, span := trace.StartSpan(ctx, "powchain.engine-api-client.GetBlobsV2")
	defer span.End()

	start := time.Now()

	if !s.capabilityCache.has(GetBlobsV2) {
		return nil, errors.New(fmt.Sprintf("%s is not supported", GetBlobsV2))
	}

	if flags.Get().DisableGetBlobsV2 {
		return []*pb.BlobAndProofV2{}, nil
	}

	result := make([]*pb.BlobAndProofV2, len(versionedHashes))
	err := s.rpcClient.CallContext(ctx, &result, GetBlobsV2, versionedHashes)

	if len(result) != 0 {
		getBlobsV2Latency.Observe(float64(time.Since(start).Milliseconds()))
	}

	return result, handleRPCError(err)
}

func (s *Service) GetBlobsV3(ctx context.Context, versionedHashes []common.Hash) ([]*pb.BlobAndProofV2, error) {
	ctx, span := trace.StartSpan(ctx, "powchain.engine-api-client.GetBlobsV3")
	defer span.End()
	start := time.Now()

	getBlobsV3RequestsTotal.Inc()
	result := make([]*pb.BlobAndProofV2, len(versionedHashes))
	if err := s.rpcClient.CallContext(ctx, &result, GetBlobsV3, versionedHashes); err != nil {
		return nil, handleRPCError(err)
	}
	getBlobsV3Latency.Observe(float64(time.Since(start).Seconds()))
	return result, nil
}

// HasBlobs checks whether the given versioned hashes are available in the
// execution client's blob pool without fetching the actual blob data.
// It returns a boolean slice parallel to the input hashes.
func (s *Service) HasBlobs(ctx context.Context, versionedHashes []common.Hash) ([]bool, error) {
	ctx, span := trace.StartSpan(ctx, "powchain.engine-api-client.HasBlobs")
	defer span.End()
	start := time.Now()

	hasBlobsRequestsTotal.Inc()
	var result []bool
	if err := s.rpcClient.CallContext(ctx, &result, HasBlobs, versionedHashes); err != nil {
		return nil, handleRPCError(err)
	}
	hasBlobsLatency.Observe(float64(time.Since(start).Seconds()))
	return result, nil
}
