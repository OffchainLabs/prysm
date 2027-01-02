package validator

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/OffchainLabs/prysm/v7/api"
	"github.com/OffchainLabs/prysm/v7/api/server/structs"
	blockchainTesting "github.com/OffchainLabs/prysm/v7/beacon-chain/blockchain/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/cache"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	dbutil "github.com/OffchainLabs/prysm/v7/beacon-chain/db/testing"
	p2pmock "github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/rpc/core"
	rewardtesting "github.com/OffchainLabs/prysm/v7/beacon-chain/rpc/eth/rewards/testing"
	validatorv1alpha1 "github.com/OffchainLabs/prysm/v7/beacon-chain/rpc/prysm/v1alpha1/validator"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/rpc/testutil"
	mockSync "github.com/OffchainLabs/prysm/v7/beacon-chain/sync/initial-sync/testing"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	eth "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	mock2 "github.com/OffchainLabs/prysm/v7/testing/mock"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func izarForkAtGenesis(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.GloasForkEpoch = 0
	cfg.HezeForkEpoch = 0
	cfg.IzarForkEpoch = 0
	params.OverrideBeaconConfig(cfg)
}

func testEnvelopeIzar() *eth.ExecutionPayloadEnvelopeIzar {
	gloas := testEnvelope()
	return &eth.ExecutionPayloadEnvelopeIzar{
		Payload: gloas.Payload,
		ExecutionRequests: &enginev1.ExecutionRequestsIzar{
			ValidatorDeposits: []*enginev1.ValidatorDepositRequest{{
				Pubkey:              bytes.Repeat([]byte{1}, fieldparams.XMSSPubkeyLength),
				VrfRoot:             bytes.Repeat([]byte{2}, fieldparams.VRFNodeLength),
				ExecutionAddress:    bytes.Repeat([]byte{3}, 20),
				MaxEffectiveBalance: 32_000_000_000,
				Amount:              32_000_000_000,
			}},
		},
		BuilderIndex:          gloas.BuilderIndex,
		BeaconBlockRoot:       gloas.BeaconBlockRoot,
		ParentBeaconBlockRoot: gloas.ParentBeaconBlockRoot,
	}
}

func TestProduceBlockV4_Izar(t *testing.T) {
	izarForkAtGenesis(t)

	vrfProof := make([]byte, fieldparams.VRFProofNodes*fieldparams.VRFNodeLength)
	for i := range vrfProof {
		vrfProof[i] = byte(i)
	}
	block := func() *eth.BeaconBlockIzar {
		return util.HydrateSignedBeaconBlockIzar(&eth.SignedBeaconBlockIzar{}).Block
	}
	izarContents := func() *eth.GenericBeaconBlock {
		return &eth.GenericBeaconBlock{Block: &eth.GenericBeaconBlock_IzarContents{IzarContents: &eth.BeaconBlockContentsIzar{
			Block:                    block(),
			ExecutionPayloadEnvelope: testEnvelopeIzar(),
		}}}
	}
	produce := func(t *testing.T, blk *eth.GenericBeaconBlock, query string, ssz bool, captured **eth.BlockRequest) *httptest.ResponseRecorder {
		v1alpha1Server := mock2.NewMockBeaconNodeValidatorServer(gomock.NewController(t))
		v1alpha1Server.EXPECT().GetBeaconBlock(gomock.Any(), gomock.Any()).DoAndReturn(
			func(_ context.Context, req *eth.BlockRequest) (*eth.GenericBeaconBlock, error) {
				if captured != nil {
					*captured = req
				}
				return blk, nil
			}).AnyTimes()
		server := &Server{
			V1Alpha1Server:        v1alpha1Server,
			SyncChecker:           &mockSync.Sync{IsSyncing: false},
			OptimisticModeFetcher: &blockchainTesting.ChainService{},
			BlockRewardFetcher:    &rewardtesting.MockBlockRewardFetcher{Rewards: &structs.BlockRewards{Total: "10"}},
		}
		request := produceV4Request(t, "http://foo.example/eth/v4/validator/blocks/1?"+query)
		request.SetPathValue("slot", "1")
		if ssz {
			request.Header.Set("Accept", api.OctetStreamMediaType)
		}
		writer := httptest.NewRecorder()
		writer.Body = &bytes.Buffer{}
		server.ProduceBlockV4(writer, request)
		return writer
	}
	proofQuery := fmt.Sprintf("randao_reveal=%s&graffiti=%s&include_payload=true", hexutil.Encode(vrfProof), testGraffiti)

	t.Run("contents json", func(t *testing.T) {
		var captured *eth.BlockRequest
		writer := produce(t, izarContents(), proofQuery, false, &captured)
		require.Equal(t, http.StatusOK, writer.Code)
		require.Equal(t, "izar", writer.Header().Get(api.VersionHeader))
		require.Equal(t, "true", writer.Header().Get(api.ExecutionPayloadIncludedHeader))
		require.DeepEqual(t, vrfProof, captured.RandaoReveal)
		var resp structs.ProduceBlockV4Response
		require.NoError(t, json.Unmarshal(writer.Body.Bytes(), &resp))
		require.Equal(t, "izar", resp.Version)
		require.Equal(t, true, resp.ExecutionPayloadIncluded)
		var contents structs.BlockContentsIzar
		require.NoError(t, json.Unmarshal(resp.Data, &contents))
		gotBlock, gotEnvelope, _, _, err := contents.ToConsensus()
		require.NoError(t, err)
		wantRoot, err := block().HashTreeRoot()
		require.NoError(t, err)
		gotRoot, err := gotBlock.HashTreeRoot()
		require.NoError(t, err)
		require.Equal(t, wantRoot, gotRoot)
		wantRoot, err = testEnvelopeIzar().HashTreeRoot()
		require.NoError(t, err)
		gotRoot, err = gotEnvelope.HashTreeRoot()
		require.NoError(t, err)
		require.Equal(t, wantRoot, gotRoot)
	})
	t.Run("contents ssz", func(t *testing.T) {
		blk := izarContents()
		writer := produce(t, blk, proofQuery, true, nil)
		require.Equal(t, http.StatusOK, writer.Code)
		require.Equal(t, "izar", writer.Header().Get(api.VersionHeader))
		want, err := blk.GetIzarContents().MarshalSSZ()
		require.NoError(t, err)
		require.DeepEqual(t, want, writer.Body.Bytes())
	})
	t.Run("block alone", func(t *testing.T) {
		blk := &eth.GenericBeaconBlock{Block: &eth.GenericBeaconBlock_Izar{Izar: block()}}
		writer := produce(t, blk, proofQuery, false, nil)
		require.Equal(t, http.StatusOK, writer.Code)
		require.Equal(t, "izar", writer.Header().Get(api.VersionHeader))
		require.Equal(t, "false", writer.Header().Get(api.ExecutionPayloadIncludedHeader))
		var resp structs.ProduceBlockV4Response
		require.NoError(t, json.Unmarshal(writer.Body.Bytes(), &resp))
		var got structs.BeaconBlockIzar
		require.NoError(t, json.Unmarshal(resp.Data, &got))
		consensus, err := got.ToConsensus()
		require.NoError(t, err)
		wantRoot, err := block().HashTreeRoot()
		require.NoError(t, err)
		gotRoot, err := consensus.HashTreeRoot()
		require.NoError(t, err)
		require.Equal(t, wantRoot, gotRoot)
	})
	t.Run("a BLS signature is not a randao reveal", func(t *testing.T) {
		query := fmt.Sprintf("randao_reveal=%s&include_payload=true", testRandao)
		writer := produce(t, izarContents(), query, false, nil)
		require.Equal(t, http.StatusBadRequest, writer.Code)
		require.StringContains(t, "unable to decode randao reveal", writer.Body.String())
	})
	t.Run("skipped randao verification sends an empty proof", func(t *testing.T) {
		var captured *eth.BlockRequest
		writer := produce(t, izarContents(), "skip_randao_verification&include_payload=true", false, &captured)
		require.Equal(t, http.StatusOK, writer.Code)
		require.DeepEqual(t, make([]byte, len(vrfProof)), captured.RandaoReveal)
	})
}

func TestExecutionPayloadEnvelope_Izar(t *testing.T) {
	izarForkAtGenesis(t)

	envelope := testEnvelopeIzar()
	wantHTR, err := envelope.HashTreeRoot()
	require.NoError(t, err)
	bbrHex := hexutil.Encode(envelope.BeaconBlockRoot)

	get := func(t *testing.T, accept string) *httptest.ResponseRecorder {
		v1alpha1Server := mock2.NewMockBeaconNodeValidatorServer(gomock.NewController(t))
		v1alpha1Server.EXPECT().GetExecutionPayloadEnvelopeV2(gomock.Any(), gomock.Any()).Return(
			&eth.ExecutionPayloadEnvelopeResponse{Envelope: &eth.ExecutionPayloadEnvelopeResponse_Izar{Izar: envelope}}, nil,
		)
		server := &Server{V1Alpha1Server: v1alpha1Server}
		request := httptest.NewRequest(http.MethodGet, "http://foo.example/eth/v1/validator/execution_payload_envelope/1/"+bbrHex, nil)
		request.SetPathValue("slot", "1")
		request.SetPathValue("beacon_block_root", bbrHex)
		request.Header.Set("Accept", accept)
		writer := httptest.NewRecorder()
		writer.Body = &bytes.Buffer{}
		server.ExecutionPayloadEnvelope(writer, request)
		require.Equal(t, http.StatusOK, writer.Code)
		require.Equal(t, version.String(version.Izar), writer.Header().Get(api.VersionHeader))
		return writer
	}

	t.Run("ssz", func(t *testing.T) {
		decoded := &eth.ExecutionPayloadEnvelopeIzar{}
		require.NoError(t, decoded.UnmarshalSSZ(get(t, api.OctetStreamMediaType).Body.Bytes()))
		gotHTR, err := decoded.HashTreeRoot()
		require.NoError(t, err)
		require.Equal(t, wantHTR, gotHTR)
	})
	t.Run("json", func(t *testing.T) {
		resp := &struct {
			Version string                                `json:"version"`
			Data    *structs.ExecutionPayloadEnvelopeIzar `json:"data"`
		}{}
		require.NoError(t, json.Unmarshal(get(t, api.JsonMediaType).Body.Bytes(), resp))
		require.Equal(t, version.String(version.Izar), resp.Version)
		decoded, err := resp.Data.ToConsensus()
		require.NoError(t, err)
		gotHTR, err := decoded.HashTreeRoot()
		require.NoError(t, err)
		require.Equal(t, wantHTR, gotHTR)
	})
}

type izarPreferencesStub struct {
	err error
	got []*eth.SignedProposerPreferencesIzar
}

func (s *izarPreferencesStub) SubmitSignedProposerPreferencesIzar(_ context.Context, prefs []*eth.SignedProposerPreferencesIzar) error {
	s.got = prefs
	return s.err
}

func TestSubmitSignedProposerPreferences_Izar(t *testing.T) {
	izarForkAtGenesis(t)
	currentSlot, proposalSlot := primitives.Slot(31), primitives.Slot(32)
	signed := &eth.SignedProposerPreferencesIzar{
		Message: &eth.ProposerPreferences{
			DependentRoot:  bytes.Repeat([]byte{0xcc}, 32),
			ProposalSlot:   proposalSlot,
			ValidatorIndex: 2,
			FeeRecipient:   bytes.Repeat([]byte{0x11}, 20),
			TargetGasLimit: 30_000_000,
		},
		Signature: bytes.Repeat([]byte{0x5a}, fieldparams.XMSSSignatureLength),
	}
	jsonBody, err := json.Marshal([]*structs.SignedProposerPreferences{structs.SignedProposerPreferencesIzarFromConsensus(signed)})
	require.NoError(t, err)
	sszBody, err := signed.MarshalSSZ()
	require.NoError(t, err)
	submit := func(s *Server, body []byte, ssz bool, v int) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "http://example.com/eth/v1/validator/proposer_preferences", bytes.NewReader(body))
		req.Header.Set(api.VersionHeader, version.String(v))
		if ssz {
			req.Header.Set("Content-Type", api.OctetStreamMediaType)
		}
		w := httptest.NewRecorder()
		w.Body = &bytes.Buffer{}
		s.SubmitSignedProposerPreferences(w, req)
		return w
	}
	nodeServer := func() *validatorv1alpha1.Server {
		return &validatorv1alpha1.Server{
			SyncChecker:              &mockSync.Sync{IsSyncing: false},
			TimeFetcher:              &blockchainTesting.ChainService{Slot: &currentSlot},
			P2P:                      &p2pmock.MockBroadcaster{},
			ProposerPreferencesCache: cache.NewProposerPreferencesCache(),
			OperationNotifier:        (&blockchainTesting.ChainService{}).OperationNotifier(),
		}
	}

	for _, tc := range []struct {
		name string
		body []byte
		ssz  bool
	}{
		{name: "json", body: jsonBody},
		{name: "ssz", body: sszBody, ssz: true},
	} {
		t.Run(tc.name+" reaches the cache with the XMSS signature", func(t *testing.T) {
			node := nodeServer()
			w := submit(&Server{V1Alpha1Server: node, IzarPreferencesSubmitter: node}, tc.body, tc.ssz, version.Izar)
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			pref, ok := node.ProposerPreferencesCache.Get([32]byte(signed.Message.DependentRoot), proposalSlot)
			require.Equal(t, true, ok)
			require.Equal(t, primitives.ValidatorIndex(2), pref.ValidatorIndex)
			require.DeepEqual(t, signed.Signature, pref.XMSSSignature)
		})
	}

	t.Run("the decoded list is handed over unchanged", func(t *testing.T) {
		stub := &izarPreferencesStub{}
		w := submit(&Server{IzarPreferencesSubmitter: stub}, jsonBody, false, version.Izar)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		require.DeepEqual(t, []*eth.SignedProposerPreferencesIzar{signed}, stub.got)
	})

	t.Run("BLS preferences after the fork", func(t *testing.T) {
		node := nodeServer()
		w := submit(&Server{V1Alpha1Server: node, IzarPreferencesSubmitter: node}, []byte(validProposerPreferencesBody()), false, version.Heze)
		require.Equal(t, http.StatusBadRequest, w.Code)
		require.StringContains(t, "do not match the fork of slot", w.Body.String())
	})

	for _, tc := range []struct {
		code codes.Code
		want int
	}{
		{code: codes.InvalidArgument, want: http.StatusBadRequest},
		{code: codes.Unavailable, want: http.StatusServiceUnavailable},
		{code: codes.Internal, want: http.StatusInternalServerError},
	} {
		t.Run(tc.code.String(), func(t *testing.T) {
			stub := &izarPreferencesStub{err: status.Error(tc.code, "boom")}
			w := submit(&Server{IzarPreferencesSubmitter: stub}, jsonBody, false, version.Izar)
			require.Equal(t, tc.want, w.Code)
			require.StringContains(t, "boom", w.Body.String())
		})
	}

	t.Run("empty list", func(t *testing.T) {
		stub := &izarPreferencesStub{}
		w := submit(&Server{IzarPreferencesSubmitter: stub}, []byte("[]"), false, version.Izar)
		require.Equal(t, http.StatusBadRequest, w.Code)
		require.StringContains(t, "No data submitted", w.Body.String())
	})

	t.Run("ssz of the wrong size", func(t *testing.T) {
		stub := &izarPreferencesStub{}
		w := submit(&Server{IzarPreferencesSubmitter: stub}, sszBody[:len(sszBody)-1], true, version.Izar)
		require.Equal(t, http.StatusBadRequest, w.Code)
		require.Equal(t, 0, len(stub.got))
	})

	t.Run("json with a BLS signature", func(t *testing.T) {
		stub := &izarPreferencesStub{}
		w := submit(&Server{IzarPreferencesSubmitter: stub}, []byte(validProposerPreferencesBody()), false, version.Izar)
		require.Equal(t, http.StatusBadRequest, w.Code)
		require.Equal(t, 0, len(stub.got))
	})
}

const izarDutyValidators = 64

func izarDutyKey(index int) []byte {
	return bytes.Repeat([]byte{byte(index + 1)}, fieldparams.XMSSPubkeyLength)
}

// The first half of the registry is the attesting set, validator 0 proposes and fills the payload committee of every slot.
func izarDutiesServer(t *testing.T) *Server {
	helpers.ClearCache()
	izarForkAtGenesis(t)
	core32 := make([]primitives.ValidatorIndex, izarDutyValidators/2)
	for i := range core32 {
		core32[i] = primitives.ValidatorIndex(i)
	}
	st, err := util.NewBeaconStateIzar(util.WithActiveValidatorsIzar(izarDutyValidators, 32_000_000_000), func(s *eth.BeaconStateIzar) error {
		for i, v := range s.Validators {
			v.PublicKey = izarDutyKey(i)
		}
		s.AttestingSets[0] = &eth.AttestingSet{Epoch: 0, Core: core32}
		s.AttestingSets[1] = &eth.AttestingSet{Epoch: 1, Core: core32}
		return nil
	})
	require.NoError(t, err)
	db := dbutil.SetupDB(t)
	require.NoError(t, db.SaveGenesisBlockRoot(t.Context(), [32]byte{1, 2, 3}))
	slot := primitives.Slot(0)
	chain := &blockchainTesting.ChainService{State: st, Slot: &slot}
	return &Server{
		Stater:                &testutil.MockStater{BeaconState: st},
		TimeFetcher:           chain,
		SyncChecker:           &mockSync.Sync{IsSyncing: false},
		OptimisticModeFetcher: chain,
		HeadFetcher:           chain,
		BeaconDB:              db,
		CoreService:           &core.Service{},
	}
}

func izarDutiesRequest(t *testing.T, handler http.HandlerFunc, epoch string, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "http://www.example.com/eth/v1/validator/duties/{epoch}", bytes.NewBufferString(body))
	req.SetPathValue("epoch", epoch)
	w := httptest.NewRecorder()
	w.Body = &bytes.Buffer{}
	handler(w, req)
	return w
}

func TestDuties_Izar(t *testing.T) {
	key0 := hexutil.Encode(izarDutyKey(0))

	t.Run("attester duties name the XMSS key and skip validators outside the attesting set", func(t *testing.T) {
		s := izarDutiesServer(t)
		w := izarDutiesRequest(t, s.GetAttesterDuties, "0", `["0","40"]`)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		resp := &structs.GetAttesterDutiesResponse{}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), resp))
		require.Equal(t, 1, len(resp.Data))
		require.Equal(t, "0", resp.Data[0].ValidatorIndex)
		require.Equal(t, key0, resp.Data[0].Pubkey)
	})

	for name, handler := range map[string]func(*Server) http.HandlerFunc{
		"proposer duties":    func(s *Server) http.HandlerFunc { return s.GetProposerDuties },
		"proposer duties v2": func(s *Server) http.HandlerFunc { return s.GetProposerDutiesV2 },
	} {
		t.Run(name+" name the XMSS key", func(t *testing.T) {
			s := izarDutiesServer(t)
			w := izarDutiesRequest(t, handler(s), "0", "")
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			resp := &structs.GetProposerDutiesResponse{}
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), resp))
			require.Equal(t, int(params.BeaconConfig().SlotsPerEpoch)-1, len(resp.Data))
			for _, duty := range resp.Data {
				require.Equal(t, "0", duty.ValidatorIndex)
				require.Equal(t, key0, duty.Pubkey)
			}
		})
	}

	t.Run("PTC duties name the XMSS key", func(t *testing.T) {
		s := izarDutiesServer(t)
		w := izarDutiesRequest(t, s.GetPTCDuties, "0", `["0","1"]`)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		resp := &structs.GetPTCDutiesResponse{}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), resp))
		require.Equal(t, int(params.BeaconConfig().SlotsPerEpoch), len(resp.Data))
		for _, duty := range resp.Data {
			require.Equal(t, "0", duty.ValidatorIndex)
			require.Equal(t, key0, duty.Pubkey)
		}
	})

	t.Run("no sync committee duties", func(t *testing.T) {
		s := izarDutiesServer(t)
		s.Stater = nil
		epoch := strconv.FormatUint(uint64(params.BeaconConfig().AltairForkEpoch), 10)
		w := izarDutiesRequest(t, s.GetSyncCommitteeDuties, epoch, `["0"]`)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		resp := &structs.GetSyncCommitteeDutiesResponse{}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), resp))
		require.NotNil(t, resp.Data)
		require.Equal(t, 0, len(resp.Data))
	})
}

func TestDuties_IzarForkEpochBeforeTheFork(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.GloasForkEpoch, cfg.HezeForkEpoch, cfg.IzarForkEpoch = 0, 0, 2
	params.OverrideBeaconConfig(cfg)
	slot := cfg.SlotsPerEpoch
	chain := &blockchainTesting.ChainService{Slot: &slot}
	s := &Server{
		TimeFetcher:           chain,
		SyncChecker:           &mockSync.Sync{IsSyncing: false},
		OptimisticModeFetcher: chain,
		HeadFetcher:           chain,
	}
	for name, handler := range map[string]http.HandlerFunc{
		"attester":    s.GetAttesterDuties,
		"proposer":    s.GetProposerDuties,
		"proposer v2": s.GetProposerDutiesV2,
		"ptc":         s.GetPTCDuties,
	} {
		t.Run(name, func(t *testing.T) {
			w := izarDutiesRequest(t, handler, "2", `["0"]`)
			require.Equal(t, http.StatusBadRequest, w.Code)
			require.StringContains(t, "Duties for the Izar fork epoch 2 are not available until the fork", w.Body.String())
		})
	}

	for _, tc := range []struct {
		requested, current primitives.Epoch
		unavailable        bool
	}{
		{requested: 2, current: 0, unavailable: true},
		{requested: 2, current: 1, unavailable: true},
		{requested: 2, current: 2},
		{requested: 2, current: 3},
		{requested: 1, current: 0},
		{requested: 3, current: 2},
	} {
		w := httptest.NewRecorder()
		w.Body = &bytes.Buffer{}
		require.Equal(t, tc.unavailable, izarUpgradeDutiesUnavailable(w, tc.requested, tc.current), "requested %d current %d", tc.requested, tc.current)
	}
}
