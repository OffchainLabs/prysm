package beacon

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"testing"

	"github.com/OffchainLabs/prysm/v7/api"
	"github.com/OffchainLabs/prysm/v7/api/server"
	"github.com/OffchainLabs/prysm/v7/api/server/structs"
	blockchainmock "github.com/OffchainLabs/prysm/v7/beacon-chain/blockchain/testing"
	corehelpers "github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/signing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/operations/attestations/izarpool"
	p2pMock "github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/rpc/testutil"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	mockSync "github.com/OffchainLabs/prysm/v7/beacon-chain/sync/initial-sync/testing"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	payloadattestation "github.com/OffchainLabs/prysm/v7/consensus-types/payload-attestation"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	xmsstest "github.com/OffchainLabs/prysm/v7/crypto/xmss/testing"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	eth "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	mock2 "github.com/OffchainLabs/prysm/v7/testing/mock"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/pkg/errors"
	"go.uber.org/mock/gomock"
	"google.golang.org/protobuf/types/known/emptypb"
)

func izarForkAtGenesis(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.GloasForkEpoch = 0
	cfg.HezeForkEpoch = 0
	cfg.IzarForkEpoch = 0
	params.OverrideBeaconConfig(cfg)
}

func testSignedBlockIzar() *eth.SignedBeaconBlockIzar {
	blk := util.HydrateSignedBeaconBlockIzar(&eth.SignedBeaconBlockIzar{})
	blk.Block.Slot = 9
	blk.Block.ProposerIndex = 4
	blk.Signature = bytes.Repeat([]byte{0x5a}, fieldparams.XMSSSignatureLength)
	return blk
}

func TestPublishBlockV2_Izar(t *testing.T) {
	izarForkAtGenesis(t)

	blk := testSignedBlockIzar()
	wantRoot, err := blk.HashTreeRoot()
	require.NoError(t, err)
	jsonBody, err := json.Marshal(structs.SignedBeaconBlockIzarFromConsensus(blk))
	require.NoError(t, err)
	sszBody, err := blk.MarshalSSZ()
	require.NoError(t, err)

	tests := []struct {
		name string
		body []byte
		ssz  bool
	}{
		{"json", jsonBody, false},
		{"ssz", sszBody, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v1alpha1Server := mock2.NewMockBeaconNodeValidatorServer(gomock.NewController(t))
			v1alpha1Server.EXPECT().ProposeBeaconBlock(gomock.Any(), gomock.Any()).DoAndReturn(
				func(_ context.Context, req *eth.GenericSignedBeaconBlock) (*eth.ProposeResponse, error) {
					gotRoot, err := req.GetIzar().HashTreeRoot()
					require.NoError(t, err)
					require.Equal(t, wantRoot, gotRoot)
					return &eth.ProposeResponse{}, nil
				})
			server := &Server{
				V1Alpha1ValidatorServer: v1alpha1Server,
				SyncChecker:             &mockSync.Sync{IsSyncing: false},
			}
			request := httptest.NewRequest(http.MethodPost, "http://foo.example", bytes.NewReader(tt.body))
			if tt.ssz {
				request.Header.Set("Content-Type", api.OctetStreamMediaType)
			}
			writer := httptest.NewRecorder()
			writer.Body = &bytes.Buffer{}
			request.Header.Set(api.VersionHeader, version.String(version.Izar))
			server.PublishBlockV2(writer, request)
			require.Equal(t, http.StatusOK, writer.Code)
		})
	}

	t.Run("an izar body under the heze version is rejected", func(t *testing.T) {
		for _, ssz := range []bool{false, true} {
			server := &Server{SyncChecker: &mockSync.Sync{IsSyncing: false}}
			body := jsonBody
			if ssz {
				body = sszBody
			}
			request := httptest.NewRequest(http.MethodPost, "http://foo.example", bytes.NewReader(body))
			if ssz {
				request.Header.Set("Content-Type", api.OctetStreamMediaType)
			}
			request.Header.Set(api.VersionHeader, version.String(version.Heze))
			writer := httptest.NewRecorder()
			writer.Body = &bytes.Buffer{}
			server.PublishBlockV2(writer, request)
			require.Equal(t, http.StatusBadRequest, writer.Code)
		}
	})
}

func TestVersionHeaderFromRequest_Izar(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.GloasForkEpoch = 6
	cfg.HezeForkEpoch = 7
	cfg.IzarForkEpoch = 8
	params.OverrideBeaconConfig(cfg)

	slotsPerEpoch := uint64(cfg.SlotsPerEpoch)
	got, err := versionHeaderFromRequest([]byte(fmt.Sprintf(`{"message":{"slot":"%d"}}`, 8*slotsPerEpoch)))
	require.NoError(t, err)
	require.Equal(t, version.String(version.Izar), got)
	got, err = versionHeaderFromRequest([]byte(fmt.Sprintf(`{"message":{"slot":"%d"}}`, 8*slotsPerEpoch-1)))
	require.NoError(t, err)
	require.Equal(t, version.String(version.Heze), got)
}

func TestPublishExecutionPayloadEnvelope_Izar(t *testing.T) {
	izarForkAtGenesis(t)

	gloas := testSignedEnvelope()
	signed := &eth.SignedExecutionPayloadEnvelopeIzar{
		Message: &eth.ExecutionPayloadEnvelopeIzar{
			Payload: gloas.Message.Payload,
			ExecutionRequests: &enginev1.ExecutionRequestsIzar{
				ValidatorDeposits: []*enginev1.ValidatorDepositRequest{{
					Pubkey:              bytes.Repeat([]byte{1}, fieldparams.XMSSPubkeyLength),
					VrfRoot:             bytes.Repeat([]byte{2}, fieldparams.VRFNodeLength),
					ExecutionAddress:    bytes.Repeat([]byte{3}, 20),
					MaxEffectiveBalance: 32_000_000_000,
					Amount:              32_000_000_000,
				}},
			},
			BuilderIndex:          gloas.Message.BuilderIndex,
			BeaconBlockRoot:       gloas.Message.BeaconBlockRoot,
			ParentBeaconBlockRoot: gloas.Message.ParentBeaconBlockRoot,
		},
		Signature: bytes.Repeat([]byte{0x5a}, fieldparams.XMSSSignatureLength),
	}
	wantRoot, err := signed.HashTreeRoot()
	require.NoError(t, err)
	sszBody, err := signed.MarshalSSZ()
	require.NoError(t, err)
	jsonBody, err := structs.SignedExecutionPayloadEnvelopeJSON(signed)
	require.NoError(t, err)
	blobs := [][]byte{bytes.Repeat([]byte{7}, fieldparams.BlobSize)}
	proofs := [][]byte{bytes.Repeat([]byte{8}, 48)}
	contents := &eth.SignedExecutionPayloadEnvelopeContentsIzar{SignedExecutionPayloadEnvelope: signed, KzgProofs: proofs, Blobs: blobs}
	contentsSSZ, err := contents.MarshalSSZ()
	require.NoError(t, err)
	contentsStruct, err := structs.SignedExecutionPayloadEnvelopeContentsIzarFromConsensus(signed, proofs, blobs)
	require.NoError(t, err)
	contentsJSON, err := json.Marshal(contentsStruct)
	require.NoError(t, err)

	tests := []struct {
		name         string
		body         []byte
		ssz          bool
		blobIncluded bool
	}{
		{"json", jsonBody, false, false},
		{"json contents", contentsJSON, false, true},
		{"ssz", sszBody, true, false},
		{"ssz contents", contentsSSZ, true, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v1alpha1Server := mock2.NewMockBeaconNodeValidatorServer(gomock.NewController(t))
			v1alpha1Server.EXPECT().PublishExecutionPayloadEnvelopeV2(gomock.Any(), gomock.Any()).DoAndReturn(
				func(_ context.Context, in *eth.GenericSignedExecutionPayloadEnvelope) (*emptypb.Empty, error) {
					got := in.GetSignedEnvelopeIzar()
					if tt.blobIncluded {
						got = in.GetContentsIzar().GetSignedExecutionPayloadEnvelope()
						require.DeepEqual(t, blobs, in.GetContentsIzar().GetBlobs())
						require.DeepEqual(t, proofs, in.GetContentsIzar().GetKzgProofs())
					}
					gotRoot, err := got.HashTreeRoot()
					require.NoError(t, err)
					require.Equal(t, wantRoot, gotRoot)
					return &emptypb.Empty{}, nil
				})
			s := &Server{V1Alpha1ValidatorServer: v1alpha1Server}
			wireEnvelopeGossipDeps(t, s)
			req := httptest.NewRequest(http.MethodPost, "/eth/v1/beacon/execution_payload_envelope", bytes.NewReader(tt.body))
			if tt.ssz {
				req.Header.Set("Content-Type", api.OctetStreamMediaType)
			}
			req.Header.Set(api.VersionHeader, version.String(version.Izar))
			req.Header.Set(api.BlobDataIncludedHeader, strconv.FormatBool(tt.blobIncluded))
			w := httptest.NewRecorder()
			w.Body = &bytes.Buffer{}
			s.PublishExecutionPayloadEnvelope(w, req)
			require.Equal(t, http.StatusOK, w.Code)
		})
	}

	t.Run("an izar body under the heze version is rejected", func(t *testing.T) {
		s := &Server{}
		wireEnvelopeGossipDeps(t, s)
		req := httptest.NewRequest(http.MethodPost, "/eth/v1/beacon/execution_payload_envelope", bytes.NewReader(sszBody))
		req.Header.Set("Content-Type", api.OctetStreamMediaType)
		req.Header.Set(api.VersionHeader, version.String(version.Heze))
		req.Header.Set(api.BlobDataIncludedHeader, "false")
		w := httptest.NewRecorder()
		w.Body = &bytes.Buffer{}
		s.PublishExecutionPayloadEnvelope(w, req)
		require.Equal(t, http.StatusBadRequest, w.Code)
	})
}

const izarSubmissionValidators = 64

type izarPayloadAttestationReceiver struct {
	*blockchainmock.ChainService
	received []payloadattestation.Message
}

func (r *izarPayloadAttestationReceiver) ReceivePayloadAttestationMessage(_ context.Context, msg payloadattestation.Message) error {
	r.received = append(r.received, msg)
	return nil
}

type izarSubmissions struct {
	s           *Server
	chain       *blockchainmock.ChainService
	receiver    *izarPayloadAttestationReceiver
	broadcaster *p2pMock.MockBroadcaster
	pool        *izarpool.Pool
	st          state.BeaconState
	key         xmsstest.Key
	slot        primitives.Slot
	root        [32]byte
}

// Every validator holds the same key and validator 0 fills the payload committee of every slot.
func newIzarSubmissions(t *testing.T) *izarSubmissions {
	corehelpers.ClearCache()
	izarForkAtGenesis(t)
	slot := primitives.Slot(1)
	key := xmsstest.NewKey(t, 1)
	everyone := make([]primitives.ValidatorIndex, izarSubmissionValidators)
	for i := range everyone {
		everyone[i] = primitives.ValidatorIndex(i)
	}
	st, err := util.NewBeaconStateIzar(util.WithActiveValidatorsIzar(izarSubmissionValidators, 32_000_000_000), func(s *eth.BeaconStateIzar) error {
		s.Slot = slot
		for _, v := range s.Validators {
			v.PublicKey = key.Pubkey
		}
		s.AttestingSets[0] = &eth.AttestingSet{Epoch: 0, Core: everyone}
		return nil
	})
	require.NoError(t, err)

	chain := &blockchainmock.ChainService{State: st, Slot: &slot, BlockSlot: 0}
	receiver := &izarPayloadAttestationReceiver{ChainService: chain}
	broadcaster := &p2pMock.MockBroadcaster{}
	pool := izarpool.New()
	return &izarSubmissions{
		s: &Server{
			SyncChecker:                &mockSync.Sync{IsSyncing: false},
			HeadFetcher:                chain,
			TimeFetcher:                chain,
			OptimisticModeFetcher:      chain,
			ForkchoiceFetcher:          chain,
			AttestationStateFetcher:    chain,
			PayloadAttestationReceiver: receiver,
			Broadcaster:                broadcaster,
			IzarAttestationsPool:       pool,
		},
		chain:       chain,
		receiver:    receiver,
		broadcaster: broadcaster,
		pool:        pool,
		st:          st,
		key:         key,
		slot:        slot,
		root:        [32]byte{'r'},
	}
}

func (f *izarSubmissions) attestation(t *testing.T, signer xmsstest.Key, change func(*eth.SingleAttestationIzar)) *eth.SingleAttestationIzar {
	committee, err := corehelpers.BeaconCommitteeFromState(t.Context(), f.st, f.slot, 0)
	require.NoError(t, err)
	att := &eth.SingleAttestationIzar{
		AttesterIndex: committee[0],
		Data: &eth.AttestationData{
			Slot:            f.slot,
			BeaconBlockRoot: f.root[:],
			Source:          &eth.Checkpoint{Root: make([]byte, 32)},
			Target:          &eth.Checkpoint{Epoch: slots.ToEpoch(f.slot), Root: f.root[:]},
		},
	}
	if change != nil {
		change(att)
	}
	domain, err := signing.Domain(f.st.Fork(), att.Data.Target.Epoch, params.BeaconConfig().DomainBeaconAttester, f.st.GenesisValidatorsRoot())
	require.NoError(t, err)
	signingRoot, err := signing.ComputeSigningRoot(att.Data, domain)
	require.NoError(t, err)
	att.Signature = signer.Sign(t, signingRoot)
	return att
}

func (f *izarSubmissions) payloadAttestation(t *testing.T, signer xmsstest.Key, index primitives.ValidatorIndex, slot primitives.Slot) *eth.PayloadAttestationMessageIzar {
	data := &eth.PayloadAttestationData{BeaconBlockRoot: f.root[:], Slot: slot, PayloadPresent: true}
	domain, err := signing.Domain(f.st.Fork(), slots.ToEpoch(slot), params.BeaconConfig().DomainPTCAttester, f.st.GenesisValidatorsRoot())
	require.NoError(t, err)
	signingRoot, err := signing.ComputeSigningRoot(data, domain)
	require.NoError(t, err)
	return &eth.PayloadAttestationMessageIzar{ValidatorIndex: index, Data: data, Signature: signer.Sign(t, signingRoot)}
}

func izarSubmission(t *testing.T, body []byte, ssz bool, v int) (*http.Request, *httptest.ResponseRecorder) {
	req := httptest.NewRequest(http.MethodPost, "http://example.com", bytes.NewReader(body))
	req.Header.Set(api.VersionHeader, version.String(v))
	if ssz {
		req.Header.Set("Content-Type", api.OctetStreamMediaType)
	}
	w := httptest.NewRecorder()
	w.Body = &bytes.Buffer{}
	return req, w
}

func TestSubmitAttestationsV2_Izar(t *testing.T) {
	other := xmsstest.NewKey(t, 2)
	jsonBody := func(t *testing.T, atts ...*eth.SingleAttestationIzar) []byte {
		list := make([]*structs.SingleAttestation, len(atts))
		for i, att := range atts {
			list[i] = structs.SingleAttIzarFromConsensus(att)
		}
		body, err := json.Marshal(list)
		require.NoError(t, err)
		return body
	}

	t.Run("json is verified, pooled and broadcast", func(t *testing.T) {
		f := newIzarSubmissions(t)
		att := f.attestation(t, f.key, nil)
		req, w := izarSubmission(t, jsonBody(t, att), false, version.Izar)
		f.s.SubmitAttestationsV2(w, req)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		require.DeepEqual(t, []*eth.SingleAttestationIzar{att}, f.pool.Pending())
		require.Equal(t, 1, f.broadcaster.NumAttestations())
		require.DeepEqual(t, att, f.broadcaster.BroadcastAttestations[0])
	})

	t.Run("ssz is verified, pooled and broadcast", func(t *testing.T) {
		f := newIzarSubmissions(t)
		att := f.attestation(t, f.key, nil)
		body, err := att.MarshalSSZ()
		require.NoError(t, err)
		req, w := izarSubmission(t, body, true, version.Izar)
		f.s.SubmitAttestationsV2(w, req)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		require.DeepEqual(t, []*eth.SingleAttestationIzar{att}, f.pool.Pending())
		require.Equal(t, 1, f.broadcaster.NumAttestations())
	})

	t.Run("a payload present vote for an earlier block", func(t *testing.T) {
		f := newIzarSubmissions(t)
		att := f.attestation(t, f.key, func(a *eth.SingleAttestationIzar) { a.Data.CommitteeIndex = 1 })
		req, w := izarSubmission(t, jsonBody(t, att), false, version.Izar)
		f.s.SubmitAttestationsV2(w, req)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		require.Equal(t, 1, len(f.pool.Pending()))
	})

	rejected := []struct {
		name   string
		att    func(t *testing.T, f *izarSubmissions) *eth.SingleAttestationIzar
		reason string
	}{
		{
			name: "signed by another key",
			att: func(t *testing.T, f *izarSubmissions) *eth.SingleAttestationIzar {
				return f.attestation(t, other, nil)
			},
			reason: "incorrect attestation signature",
		},
		{
			name: "attester outside the committee",
			att: func(t *testing.T, f *izarSubmissions) *eth.SingleAttestationIzar {
				committee, err := corehelpers.BeaconCommitteeFromState(t.Context(), f.st, f.slot, 0)
				require.NoError(t, err)
				var outsider primitives.ValidatorIndex
				for slices.Contains(committee, outsider) {
					outsider++
				}
				return f.attestation(t, f.key, func(a *eth.SingleAttestationIzar) { a.AttesterIndex = outsider })
			},
			reason: "attester is not a member of the committee",
		},
		{
			name: "slot outside the target epoch",
			att: func(t *testing.T, f *izarSubmissions) *eth.SingleAttestationIzar {
				return f.attestation(t, f.key, func(a *eth.SingleAttestationIzar) { a.Data.Target.Epoch = 1 })
			},
			reason: "attestation slot does not match the target epoch",
		},
		{
			name: "data index 2",
			att: func(t *testing.T, f *izarSubmissions) *eth.SingleAttestationIzar {
				return f.attestation(t, f.key, func(a *eth.SingleAttestationIzar) { a.Data.CommitteeIndex = 2 })
			},
			reason: "attestation data index must be 0 or 1",
		},
		{
			name: "payload present vote for the block of the same slot",
			att: func(t *testing.T, f *izarSubmissions) *eth.SingleAttestationIzar {
				f.chain.BlockSlot = f.slot
				return f.attestation(t, f.key, func(a *eth.SingleAttestationIzar) { a.Data.CommitteeIndex = 1 })
			},
			reason: "same slot attestations must use index 0",
		},
		{
			name: "block missing from fork choice",
			att: func(t *testing.T, f *izarSubmissions) *eth.SingleAttestationIzar {
				f.chain.RecentBlockSlotErr = errors.New("unknown block")
				return f.attestation(t, f.key, func(a *eth.SingleAttestationIzar) { a.Data.CommitteeIndex = 1 })
			},
			reason: "could not determine block slot: unknown block",
		},
	}
	for _, tc := range rejected {
		t.Run(tc.name, func(t *testing.T) {
			f := newIzarSubmissions(t)
			valid := f.attestation(t, f.key, nil)
			req, w := izarSubmission(t, jsonBody(t, tc.att(t, f), valid), false, version.Izar)
			f.s.SubmitAttestationsV2(w, req)
			require.Equal(t, http.StatusBadRequest, w.Code)
			e := &server.IndexedErrorContainer{}
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), e))
			require.Equal(t, 1, len(e.Failures))
			require.Equal(t, 0, e.Failures[0].Index)
			require.StringContains(t, tc.reason, e.Failures[0].Message)
			require.DeepEqual(t, []*eth.SingleAttestationIzar{valid}, f.pool.Pending())
			require.Equal(t, 1, f.broadcaster.NumAttestations())
		})
	}

	t.Run("before the fork", func(t *testing.T) {
		f := newIzarSubmissions(t)
		att := f.attestation(t, f.key, nil)
		cfg := params.BeaconConfig().Copy()
		cfg.IzarForkEpoch = 5
		params.OverrideBeaconConfig(cfg)
		req, w := izarSubmission(t, jsonBody(t, att), false, version.Izar)
		f.s.SubmitAttestationsV2(w, req)
		require.Equal(t, http.StatusBadRequest, w.Code)
		require.StringContains(t, "izar attestations have not been enabled", w.Body.String())
		require.Equal(t, 0, f.broadcaster.NumAttestations())
	})

	t.Run("no data", func(t *testing.T) {
		f := newIzarSubmissions(t)
		req, w := izarSubmission(t, []byte("[]"), false, version.Izar)
		f.s.SubmitAttestationsV2(w, req)
		require.Equal(t, http.StatusBadRequest, w.Code)
		require.StringContains(t, "no data submitted", w.Body.String())
	})
}

func TestSubmitPayloadAttestations_Izar(t *testing.T) {
	other := xmsstest.NewKey(t, 2)
	jsonBody := func(t *testing.T, msgs ...*eth.PayloadAttestationMessageIzar) []byte {
		list := make([]*structs.PayloadAttestationMessage, len(msgs))
		for i, msg := range msgs {
			list[i] = structs.PayloadAttestationMessageIzarFromConsensus(msg)
		}
		body, err := json.Marshal(list)
		require.NoError(t, err)
		return body
	}
	accepted := func(t *testing.T, f *izarSubmissions, msg *eth.PayloadAttestationMessageIzar) {
		require.Equal(t, 1, f.broadcaster.NumMessages())
		require.DeepEqual(t, msg, f.broadcaster.BroadcastMessages[0])
		require.Equal(t, 1, len(f.receiver.received))
		require.DeepEqual(t, payloadattestation.Message(msg), f.receiver.received[0])
	}

	t.Run("json is verified, broadcast and sent to fork choice", func(t *testing.T) {
		f := newIzarSubmissions(t)
		msg := f.payloadAttestation(t, f.key, 0, f.slot)
		req, w := izarSubmission(t, jsonBody(t, msg), false, version.Izar)
		f.s.SubmitPayloadAttestations(w, req)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		accepted(t, f, msg)
	})

	t.Run("ssz is verified, broadcast and sent to fork choice", func(t *testing.T) {
		f := newIzarSubmissions(t)
		msg := f.payloadAttestation(t, f.key, 0, f.slot)
		body, err := msg.MarshalSSZ()
		require.NoError(t, err)
		req, w := izarSubmission(t, body, true, version.Izar)
		f.s.SubmitPayloadAttestations(w, req)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		accepted(t, f, msg)
	})

	rejected := []struct {
		name   string
		msg    func(t *testing.T, f *izarSubmissions) *eth.PayloadAttestationMessageIzar
		reason string
	}{
		{
			name: "signed by another key",
			msg: func(t *testing.T, f *izarSubmissions) *eth.PayloadAttestationMessageIzar {
				return f.payloadAttestation(t, other, 0, f.slot)
			},
			reason: "incorrect payload attestation signature",
		},
		{
			name: "validator outside the payload committee",
			msg: func(t *testing.T, f *izarSubmissions) *eth.PayloadAttestationMessageIzar {
				return f.payloadAttestation(t, f.key, 1, f.slot)
			},
			reason: "could not determine PTC committee index",
		},
		{
			name: "slot other than the current one",
			msg: func(t *testing.T, f *izarSubmissions) *eth.PayloadAttestationMessageIzar {
				return f.payloadAttestation(t, f.key, 0, f.slot+1)
			},
			reason: "payload attestation slot 2 does not match current slot 1",
		},
		{
			name: "block state unavailable",
			msg: func(t *testing.T, f *izarSubmissions) *eth.PayloadAttestationMessageIzar {
				f.chain.PtcLookupStateErr = errors.New("no state")
				return f.payloadAttestation(t, f.key, 0, f.slot)
			},
			reason: "could not find state for payload attestation: no state",
		},
	}
	for _, tc := range rejected {
		t.Run(tc.name, func(t *testing.T) {
			f := newIzarSubmissions(t)
			req, w := izarSubmission(t, jsonBody(t, tc.msg(t, f)), false, version.Izar)
			f.s.SubmitPayloadAttestations(w, req)
			require.Equal(t, http.StatusBadRequest, w.Code)
			e := &server.IndexedErrorContainer{}
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), e))
			require.Equal(t, 1, len(e.Failures))
			require.StringContains(t, tc.reason, e.Failures[0].Message)
			require.Equal(t, 0, f.broadcaster.NumMessages())
			require.Equal(t, 0, len(f.receiver.received))
		})
	}

	t.Run("a BLS message is not decoded after the fork", func(t *testing.T) {
		f := newIzarSubmissions(t)
		bls := &eth.PayloadAttestationMessage{
			Data:      &eth.PayloadAttestationData{BeaconBlockRoot: f.root[:], Slot: f.slot},
			Signature: make([]byte, fieldparams.BLSSignatureLength),
		}
		body, err := bls.MarshalSSZ()
		require.NoError(t, err)
		req, w := izarSubmission(t, body, true, version.Heze)
		f.s.SubmitPayloadAttestations(w, req)
		require.Equal(t, http.StatusBadRequest, w.Code)
		require.Equal(t, 0, f.broadcaster.NumMessages())
	})

	t.Run("no data", func(t *testing.T) {
		f := newIzarSubmissions(t)
		req, w := izarSubmission(t, []byte("[]"), false, version.Izar)
		f.s.SubmitPayloadAttestations(w, req)
		require.Equal(t, http.StatusBadRequest, w.Code)
		require.StringContains(t, "No data submitted", w.Body.String())
	})
}

const izarLookupValidators = 8

func izarLookupKey(index int) []byte {
	return bytes.Repeat([]byte{byte(index + 1)}, fieldparams.XMSSPubkeyLength)
}

// Validator 3 has exited, the others are active.
func izarLookupState(t *testing.T, slot primitives.Slot) state.BeaconState {
	st, err := util.NewBeaconStateIzar(util.WithActiveValidatorsIzar(izarLookupValidators, 32_000_000_000), func(s *eth.BeaconStateIzar) error {
		s.Slot = slot
		for i, v := range s.Validators {
			v.PublicKey = izarLookupKey(i)
			v.VrfRoot = bytes.Repeat([]byte{byte(0xa0 + i)}, fieldparams.VRFNodeLength)
			v.ExecutionAddress = bytes.Repeat([]byte{byte(0xb0 + i)}, fieldparams.FeeRecipientLength)
			v.MaxEffectiveBalance = uint64(64_000_000_000 + i)
		}
		s.Validators[3].ExitEpoch = 0
		s.Validators[3].WithdrawableEpoch = 0
		return nil
	})
	require.NoError(t, err)
	return st
}

func izarLookupServer(st state.BeaconState) *Server {
	chain := &blockchainmock.ChainService{}
	return &Server{
		Stater:                &testutil.MockStater{BeaconState: st},
		HeadFetcher:           chain,
		OptimisticModeFetcher: chain,
		FinalizationFetcher:   chain,
	}
}

func izarLookup(handler http.HandlerFunc, method, query, body string, pathValues map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "http://example.com/eth/v1/beacon/states/{state_id}/validators"+query, bytes.NewBufferString(body))
	for k, v := range pathValues {
		req.SetPathValue(k, v)
	}
	w := httptest.NewRecorder()
	w.Body = &bytes.Buffer{}
	handler(w, req)
	return w
}

func requireIzarValidator(t *testing.T, index int, got *structs.ValidatorContainerIzar) {
	require.Equal(t, strconv.Itoa(index), got.Index)
	require.Equal(t, "32000000000", got.Balance)
	require.DeepEqual(t, &structs.ValidatorIzar{
		Version:                    "3",
		Pubkey:                     hexutil.Encode(izarLookupKey(index)),
		VrfRoot:                    hexutil.Encode(bytes.Repeat([]byte{byte(0xa0 + index)}, fieldparams.VRFNodeLength)),
		ExecutionAddress:           hexutil.Encode(bytes.Repeat([]byte{byte(0xb0 + index)}, fieldparams.FeeRecipientLength)),
		MaxEffectiveBalance:        strconv.Itoa(64_000_000_000 + index),
		EffectiveBalance:           "32000000000",
		ActivationEligibilityEpoch: "0",
		ActivationEpoch:            "0",
		ExitEpoch:                  "18446744073709551615",
		WithdrawableEpoch:          "18446744073709551615",
	}, got.Validator)
}

func TestGetValidators_Izar(t *testing.T) {
	izarForkAtGenesis(t)
	s := izarLookupServer(izarLookupState(t, 0))
	head := map[string]string{"state_id": "head"}
	key := func(index int) string { return hexutil.Encode(izarLookupKey(index)) }
	decode := func(t *testing.T, w *httptest.ResponseRecorder) []*structs.ValidatorContainerIzar {
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		resp := &structs.GetValidatorsResponseIzar{}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), resp))
		return resp.Data
	}

	t.Run("every validator in the Izar container", func(t *testing.T) {
		data := decode(t, izarLookup(s.GetValidators, http.MethodGet, "", "", head))
		require.Equal(t, izarLookupValidators, len(data))
		requireIzarValidator(t, 0, data[0])
		require.Equal(t, "active_ongoing", data[0].Status)
		requireIzarValidator(t, 5, data[5])
		require.Equal(t, "withdrawal_possible", data[3].Status)
		require.Equal(t, key(3), data[3].Validator.Pubkey)
	})

	t.Run("by XMSS key and by index", func(t *testing.T) {
		data := decode(t, izarLookup(s.GetValidators, http.MethodGet, "?id="+key(5)+"&id=2", "", head))
		require.Equal(t, 2, len(data))
		requireIzarValidator(t, 5, data[0])
		requireIzarValidator(t, 2, data[1])
	})

	t.Run("POST by XMSS key", func(t *testing.T) {
		body, err := json.Marshal(&structs.GetValidatorsRequest{Ids: []string{key(6)}})
		require.NoError(t, err)
		data := decode(t, izarLookup(s.GetValidators, http.MethodPost, "", string(body), head))
		require.Equal(t, 1, len(data))
		requireIzarValidator(t, 6, data[0])
	})

	t.Run("unknown XMSS key", func(t *testing.T) {
		data := decode(t, izarLookup(s.GetValidators, http.MethodGet, "?id="+key(100), "", head))
		require.Equal(t, 0, len(data))
	})

	t.Run("filtered by status", func(t *testing.T) {
		data := decode(t, izarLookup(s.GetValidators, http.MethodGet, "?status=withdrawal", "", head))
		require.Equal(t, 1, len(data))
		require.Equal(t, "3", data[0].Index)
		data = decode(t, izarLookup(s.GetValidators, http.MethodGet, "?status=active_ongoing&id=2&id=3", "", head))
		require.Equal(t, 1, len(data))
		require.Equal(t, "2", data[0].Index)
		data = decode(t, izarLookup(s.GetValidators, http.MethodGet, "?status=active_exiting", "", head))
		require.Equal(t, 0, len(data))
	})

	t.Run("invalid status", func(t *testing.T) {
		w := izarLookup(s.GetValidators, http.MethodGet, "?status=foo", "", head)
		require.Equal(t, http.StatusBadRequest, w.Code)
		require.StringContains(t, "Invalid status foo", w.Body.String())
	})

	t.Run("a key of another length", func(t *testing.T) {
		w := izarLookup(s.GetValidators, http.MethodGet, "?id="+hexutil.Encode(make([]byte, 39)), "", head)
		require.Equal(t, http.StatusBadRequest, w.Code)
		require.StringContains(t, "Pubkey length is 39", w.Body.String())
	})
}

func TestGetValidator_Izar(t *testing.T) {
	izarForkAtGenesis(t)
	s := izarLookupServer(izarLookupState(t, 0))

	for name, id := range map[string]string{"XMSS key": hexutil.Encode(izarLookupKey(4)), "index": "4"} {
		t.Run("by "+name, func(t *testing.T) {
			w := izarLookup(s.GetValidator, http.MethodGet, "", "", map[string]string{"state_id": "head", "validator_id": id})
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			resp := &structs.GetValidatorResponseIzar{}
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), resp))
			requireIzarValidator(t, 4, resp.Data)
			require.Equal(t, "active_ongoing", resp.Data.Status)
		})
	}

	t.Run("unknown XMSS key", func(t *testing.T) {
		w := izarLookup(s.GetValidator, http.MethodGet, "", "", map[string]string{"state_id": "head", "validator_id": hexutil.Encode(izarLookupKey(100))})
		require.Equal(t, http.StatusNotFound, w.Code)
	})
}

func TestValidatorState(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.GloasForkEpoch, cfg.HezeForkEpoch, cfg.IzarForkEpoch = 0, 0, 2
	params.OverrideBeaconConfig(cfg)
	forkSlot := 2 * cfg.SlotsPerEpoch
	heze := func(t *testing.T, slot primitives.Slot) state.BeaconState {
		st, err := util.NewBeaconStateHeze(func(s *eth.BeaconStateHeze) error {
			s.Slot = slot
			return nil
		})
		require.NoError(t, err)
		return st
	}
	upgraded := izarLookupState(t, forkSlot)
	server := func(head state.BeaconState, currentSlot primitives.Slot) *Server {
		return &Server{
			Stater:      &testutil.MockStater{BeaconState: head, StatesByEpoch: map[primitives.Epoch]state.BeaconState{2: upgraded, 3: upgraded}},
			TimeFetcher: &blockchainmock.ChainService{Slot: &currentSlot},
		}
	}

	t.Run("the head before the first Izar block is upgraded", func(t *testing.T) {
		st, err := server(heze(t, forkSlot-1), forkSlot).validatorState(t.Context(), "head")
		require.NoError(t, err)
		require.Equal(t, version.Izar, st.Version())
		st, err = server(heze(t, forkSlot-1), forkSlot+cfg.SlotsPerEpoch).validatorState(t.Context(), "head")
		require.NoError(t, err)
		require.Equal(t, version.Izar, st.Version())
	})

	t.Run("the head before the fork stays", func(t *testing.T) {
		st, err := server(heze(t, forkSlot-1), forkSlot-1).validatorState(t.Context(), "head")
		require.NoError(t, err)
		require.Equal(t, version.Heze, st.Version())
	})

	t.Run("a head more than an epoch behind the fork stays", func(t *testing.T) {
		s := server(heze(t, cfg.SlotsPerEpoch-1), forkSlot)
		s.TimeFetcher = nil
		st, err := s.validatorState(t.Context(), "head")
		require.NoError(t, err)
		require.Equal(t, version.Heze, st.Version())
	})

	t.Run("another state id stays", func(t *testing.T) {
		st, err := server(heze(t, forkSlot-1), forkSlot).validatorState(t.Context(), "finalized")
		require.NoError(t, err)
		require.Equal(t, version.Heze, st.Version())
	})

	t.Run("an Izar head is returned as it is", func(t *testing.T) {
		head := izarLookupState(t, forkSlot+1)
		s := server(head, forkSlot+1)
		s.TimeFetcher = nil
		st, err := s.validatorState(t.Context(), "head")
		require.NoError(t, err)
		require.Equal(t, forkSlot+1, st.Slot())
	})

	t.Run("a lookup by XMSS key reaches the upgraded head", func(t *testing.T) {
		s := server(heze(t, forkSlot-1), forkSlot)
		chain := &blockchainmock.ChainService{}
		s.HeadFetcher, s.OptimisticModeFetcher, s.FinalizationFetcher = chain, chain, chain
		w := izarLookup(s.GetValidators, http.MethodGet, "?id="+hexutil.Encode(izarLookupKey(1)), "", map[string]string{"state_id": "head"})
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		resp := &structs.GetValidatorsResponseIzar{}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), resp))
		require.Equal(t, 1, len(resp.Data))
		requireIzarValidator(t, 1, resp.Data[0])
	})
}
