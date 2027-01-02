package beacon

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/OffchainLabs/go-bitfield"
	"github.com/OffchainLabs/prysm/v7/api"
	"github.com/OffchainLabs/prysm/v7/api/server"
	"github.com/OffchainLabs/prysm/v7/api/server/structs"
	blockchainmock "github.com/OffchainLabs/prysm/v7/beacon-chain/blockchain/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/feed"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/feed/operation"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/signing"
	prysmtime "github.com/OffchainLabs/prysm/v7/beacon-chain/core/time"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/transition"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/operations/attestations"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/operations/blstoexec"
	blstoexecmock "github.com/OffchainLabs/prysm/v7/beacon-chain/operations/blstoexec/mock"
	payloadattestationmock "github.com/OffchainLabs/prysm/v7/beacon-chain/operations/payloadattestation/mock"
	slashingsmock "github.com/OffchainLabs/prysm/v7/beacon-chain/operations/slashings/mock"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/operations/synccommittee"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/operations/voluntaryexits/mock"
	p2pMock "github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/rpc/core"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	state_native "github.com/OffchainLabs/prysm/v7/beacon-chain/state/state-native"
	mockSync "github.com/OffchainLabs/prysm/v7/beacon-chain/sync/initial-sync/testing"
	"github.com/OffchainLabs/prysm/v7/config/features"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/crypto/bls"
	"github.com/OffchainLabs/prysm/v7/crypto/bls/common"
	"github.com/OffchainLabs/prysm/v7/crypto/hash"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	"github.com/OffchainLabs/prysm/v7/encoding/ssz"
	"github.com/OffchainLabs/prysm/v7/network/httputil"
	ethpbv1alpha1 "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/testing/assert"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/pkg/errors"
)

type recordingPayloadAttestationReceiver struct {
	*blockchainmock.ChainService
	received bool
}

func (r *recordingPayloadAttestationReceiver) ReceivePayloadAttestationMessage(_ context.Context, _ *ethpbv1alpha1.PayloadAttestationMessage) error {
	r.received = true
	return nil
}

func signPayloadAttestationForTest(t *testing.T, st state.ReadOnlyBeaconState, data *ethpbv1alpha1.PayloadAttestationData, key common.SecretKey) []byte {
	t.Helper()
	domain, err := signing.Domain(st.Fork(), slots.ToEpoch(data.Slot), params.BeaconConfig().DomainPTCAttester, st.GenesisValidatorsRoot())
	require.NoError(t, err)
	root, err := signing.ComputeSigningRoot(data, domain)
	require.NoError(t, err)
	return key.Sign(root[:]).Marshal()
}

func TestListAttestationsV2(t *testing.T) {
	att1 := &ethpbv1alpha1.Attestation{
		AggregationBits: []byte{1, 10},
		Data: &ethpbv1alpha1.AttestationData{
			Slot:            1,
			CommitteeIndex:  1,
			BeaconBlockRoot: bytesutil.PadTo([]byte("blockroot1"), 32),
			Source: &ethpbv1alpha1.Checkpoint{
				Epoch: 1,
				Root:  bytesutil.PadTo([]byte("sourceroot1"), 32),
			},
			Target: &ethpbv1alpha1.Checkpoint{
				Epoch: 10,
				Root:  bytesutil.PadTo([]byte("targetroot1"), 32),
			},
		},
		Signature: bytesutil.PadTo([]byte("signature1"), 96),
	}
	att2 := &ethpbv1alpha1.Attestation{
		AggregationBits: []byte{1, 10},
		Data: &ethpbv1alpha1.AttestationData{
			Slot:            1,
			CommitteeIndex:  4,
			BeaconBlockRoot: bytesutil.PadTo([]byte("blockroot2"), 32),
			Source: &ethpbv1alpha1.Checkpoint{
				Epoch: 1,
				Root:  bytesutil.PadTo([]byte("sourceroot2"), 32),
			},
			Target: &ethpbv1alpha1.Checkpoint{
				Epoch: 10,
				Root:  bytesutil.PadTo([]byte("targetroot2"), 32),
			},
		},
		Signature: bytesutil.PadTo([]byte("signature2"), 96),
	}
	att3 := &ethpbv1alpha1.Attestation{
		AggregationBits: bitfield.NewBitlist(8),
		Data: &ethpbv1alpha1.AttestationData{
			Slot:            2,
			CommitteeIndex:  2,
			BeaconBlockRoot: bytesutil.PadTo([]byte("blockroot3"), 32),
			Source: &ethpbv1alpha1.Checkpoint{
				Epoch: 1,
				Root:  bytesutil.PadTo([]byte("sourceroot3"), 32),
			},
			Target: &ethpbv1alpha1.Checkpoint{
				Epoch: 10,
				Root:  bytesutil.PadTo([]byte("targetroot3"), 32),
			},
		},
		Signature: bytesutil.PadTo([]byte("signature3"), 96),
	}
	att4 := &ethpbv1alpha1.Attestation{
		AggregationBits: bitfield.NewBitlist(8),
		Data: &ethpbv1alpha1.AttestationData{
			Slot:            2,
			CommitteeIndex:  4,
			BeaconBlockRoot: bytesutil.PadTo([]byte("blockroot4"), 32),
			Source: &ethpbv1alpha1.Checkpoint{
				Epoch: 1,
				Root:  bytesutil.PadTo([]byte("sourceroot4"), 32),
			},
			Target: &ethpbv1alpha1.Checkpoint{
				Epoch: 10,
				Root:  bytesutil.PadTo([]byte("targetroot4"), 32),
			},
		},
		Signature: bytesutil.PadTo([]byte("signature4"), 96),
	}

	t.Run("Pre-Electra", func(t *testing.T) {
		bs, err := util.NewBeaconState()
		require.NoError(t, err)
		slot := primitives.Slot(0)
		chainService := &blockchainmock.ChainService{State: bs, Slot: &slot}
		s := &Server{
			ChainInfoFetcher: chainService,
			TimeFetcher:      chainService,
			AttestationsPool: attestations.NewPool(),
		}

		params.SetupTestConfigCleanup(t)
		config := params.BeaconConfig()
		config.DenebForkEpoch = 0
		params.OverrideBeaconConfig(config)

		require.NoError(t, s.AttestationsPool.SaveAggregatedAttestations([]ethpbv1alpha1.Att{att1, att2}))
		require.NoError(t, s.AttestationsPool.SaveUnaggregatedAttestations([]ethpbv1alpha1.Att{att3, att4}))
		t.Run("empty request", func(t *testing.T) {
			url := "http://example.com"
			request := httptest.NewRequest(http.MethodGet, url, nil)
			writer := httptest.NewRecorder()
			writer.Body = &bytes.Buffer{}

			s.ListAttestationsV2(writer, request)
			assert.Equal(t, http.StatusOK, writer.Code)
			resp := &structs.ListAttestationsResponse{}
			require.NoError(t, json.Unmarshal(writer.Body.Bytes(), resp))
			require.NotNil(t, resp)
			require.NotNil(t, resp.Data)

			var atts []*structs.Attestation
			require.NoError(t, json.Unmarshal(resp.Data, &atts))
			assert.Equal(t, 4, len(atts))
			assert.Equal(t, "deneb", resp.Version)
		})
		t.Run("slot request", func(t *testing.T) {
			url := "http://example.com?slot=2"
			request := httptest.NewRequest(http.MethodGet, url, nil)
			writer := httptest.NewRecorder()
			writer.Body = &bytes.Buffer{}

			s.ListAttestationsV2(writer, request)
			assert.Equal(t, http.StatusOK, writer.Code)
			resp := &structs.ListAttestationsResponse{}
			require.NoError(t, json.Unmarshal(writer.Body.Bytes(), resp))
			require.NotNil(t, resp)
			require.NotNil(t, resp.Data)

			var atts []*structs.Attestation
			require.NoError(t, json.Unmarshal(resp.Data, &atts))
			assert.Equal(t, 2, len(atts))
			assert.Equal(t, "deneb", resp.Version)
			for _, a := range atts {
				assert.Equal(t, "2", a.Data.Slot)
			}
		})
		t.Run("index request", func(t *testing.T) {
			url := "http://example.com?committee_index=4"
			request := httptest.NewRequest(http.MethodGet, url, nil)
			writer := httptest.NewRecorder()
			writer.Body = &bytes.Buffer{}

			s.ListAttestationsV2(writer, request)
			assert.Equal(t, http.StatusOK, writer.Code)
			resp := &structs.ListAttestationsResponse{}
			require.NoError(t, json.Unmarshal(writer.Body.Bytes(), resp))
			require.NotNil(t, resp)
			require.NotNil(t, resp.Data)

			var atts []*structs.Attestation
			require.NoError(t, json.Unmarshal(resp.Data, &atts))
			assert.Equal(t, 2, len(atts))
			assert.Equal(t, "deneb", resp.Version)
			for _, a := range atts {
				assert.Equal(t, "4", a.Data.CommitteeIndex)
			}
		})
		t.Run("both slot + index request", func(t *testing.T) {
			url := "http://example.com?slot=2&committee_index=4"
			request := httptest.NewRequest(http.MethodGet, url, nil)
			writer := httptest.NewRecorder()
			writer.Body = &bytes.Buffer{}

			s.ListAttestationsV2(writer, request)
			assert.Equal(t, http.StatusOK, writer.Code)
			resp := &structs.ListAttestationsResponse{}
			require.NoError(t, json.Unmarshal(writer.Body.Bytes(), resp))
			require.NotNil(t, resp)
			require.NotNil(t, resp.Data)

			var atts []*structs.Attestation
			require.NoError(t, json.Unmarshal(resp.Data, &atts))
			assert.Equal(t, 1, len(atts))
			assert.Equal(t, "deneb", resp.Version)
			for _, a := range atts {
				assert.Equal(t, "2", a.Data.Slot)
				assert.Equal(t, "4", a.Data.CommitteeIndex)
			}
		})
	})
	t.Run("Post-Electra", func(t *testing.T) {
		cb1 := primitives.NewAttestationCommitteeBits()
		cb1.SetBitAt(1, true)
		cb2 := primitives.NewAttestationCommitteeBits()
		cb2.SetBitAt(2, true)

		config := params.BeaconConfig()
		electraSlot := slots.UnsafeEpochStart(config.ElectraForkEpoch + 1)

		attElectra1 := &ethpbv1alpha1.AttestationElectra{
			AggregationBits: []byte{1, 10},
			Data: &ethpbv1alpha1.AttestationData{
				Slot:            electraSlot,
				CommitteeIndex:  0,
				BeaconBlockRoot: bytesutil.PadTo([]byte("blockroot1"), 32),
				Source: &ethpbv1alpha1.Checkpoint{
					Epoch: 1,
					Root:  bytesutil.PadTo([]byte("sourceroot1"), 32),
				},
				Target: &ethpbv1alpha1.Checkpoint{
					Epoch: 10,
					Root:  bytesutil.PadTo([]byte("targetroot1"), 32),
				},
			},
			CommitteeBits: cb1,
			Signature:     bytesutil.PadTo([]byte("signature1"), 96),
		}
		attElectra2 := &ethpbv1alpha1.AttestationElectra{
			AggregationBits: []byte{1, 10},
			Data: &ethpbv1alpha1.AttestationData{
				Slot:            electraSlot,
				CommitteeIndex:  0,
				BeaconBlockRoot: bytesutil.PadTo([]byte("blockroot2"), 32),
				Source: &ethpbv1alpha1.Checkpoint{
					Epoch: 1,
					Root:  bytesutil.PadTo([]byte("sourceroot2"), 32),
				},
				Target: &ethpbv1alpha1.Checkpoint{
					Epoch: 10,
					Root:  bytesutil.PadTo([]byte("targetroot2"), 32),
				},
			},
			CommitteeBits: cb2,
			Signature:     bytesutil.PadTo([]byte("signature2"), 96),
		}
		attElectra3 := &ethpbv1alpha1.AttestationElectra{
			AggregationBits: bitfield.NewBitlist(8),
			Data: &ethpbv1alpha1.AttestationData{
				Slot:            electraSlot + 1,
				CommitteeIndex:  0,
				BeaconBlockRoot: bytesutil.PadTo([]byte("blockroot3"), 32),
				Source: &ethpbv1alpha1.Checkpoint{
					Epoch: 1,
					Root:  bytesutil.PadTo([]byte("sourceroot3"), 32),
				},
				Target: &ethpbv1alpha1.Checkpoint{
					Epoch: 10,
					Root:  bytesutil.PadTo([]byte("targetroot3"), 32),
				},
			},
			CommitteeBits: cb1,
			Signature:     bytesutil.PadTo([]byte("signature3"), 96),
		}
		attElectra4 := &ethpbv1alpha1.AttestationElectra{
			AggregationBits: bitfield.NewBitlist(8),
			Data: &ethpbv1alpha1.AttestationData{
				Slot:            electraSlot + 1,
				CommitteeIndex:  0,
				BeaconBlockRoot: bytesutil.PadTo([]byte("blockroot4"), 32),
				Source: &ethpbv1alpha1.Checkpoint{
					Epoch: 1,
					Root:  bytesutil.PadTo([]byte("sourceroot4"), 32),
				},
				Target: &ethpbv1alpha1.Checkpoint{
					Epoch: 10,
					Root:  bytesutil.PadTo([]byte("targetroot4"), 32),
				},
			},
			CommitteeBits: cb2,
			Signature:     bytesutil.PadTo([]byte("signature4"), 96),
		}
		bs, err := util.NewBeaconStateElectra()
		require.NoError(t, err)

		params.SetupTestConfigCleanup(t)

		chainService := &blockchainmock.ChainService{State: bs, Slot: &electraSlot}
		s := &Server{
			AttestationsPool: attestations.NewPool(),
			ChainInfoFetcher: chainService,
			TimeFetcher:      chainService,
		}
		// Added one pre electra attestation to ensure it is ignored.
		require.NoError(t, s.AttestationsPool.SaveAggregatedAttestations([]ethpbv1alpha1.Att{attElectra1, attElectra2, att1}))
		require.NoError(t, s.AttestationsPool.SaveUnaggregatedAttestations([]ethpbv1alpha1.Att{attElectra3, attElectra4, att3}))

		t.Run("empty request", func(t *testing.T) {
			url := "http://example.com"
			request := httptest.NewRequest(http.MethodGet, url, nil)
			writer := httptest.NewRecorder()
			writer.Body = &bytes.Buffer{}

			s.ListAttestationsV2(writer, request)
			assert.Equal(t, http.StatusOK, writer.Code)
			resp := &structs.ListAttestationsResponse{}
			require.NoError(t, json.Unmarshal(writer.Body.Bytes(), resp))
			require.NotNil(t, resp)
			require.NotNil(t, resp.Data)

			var atts []*structs.AttestationElectra
			require.NoError(t, json.Unmarshal(resp.Data, &atts))
			assert.Equal(t, 4, len(atts))
			assert.Equal(t, "electra", resp.Version)
		})
		t.Run("slot request", func(t *testing.T) {
			url := fmt.Sprintf("http://example.com?slot=%d", electraSlot)
			request := httptest.NewRequest(http.MethodGet, url, nil)
			writer := httptest.NewRecorder()
			writer.Body = &bytes.Buffer{}

			s.ListAttestationsV2(writer, request)
			assert.Equal(t, http.StatusOK, writer.Code)
			resp := &structs.ListAttestationsResponse{}
			require.NoError(t, json.Unmarshal(writer.Body.Bytes(), resp))
			require.NotNil(t, resp)
			require.NotNil(t, resp.Data)

			var atts []*structs.AttestationElectra
			require.NoError(t, json.Unmarshal(resp.Data, &atts))
			assert.Equal(t, 2, len(atts))
			assert.Equal(t, "electra", resp.Version)
			for _, a := range atts {
				assert.Equal(t, fmt.Sprintf("%d", electraSlot), a.Data.Slot)
			}
		})
		t.Run("index request", func(t *testing.T) {
			url := "http://example.com?committee_index=2"
			request := httptest.NewRequest(http.MethodGet, url, nil)
			writer := httptest.NewRecorder()
			writer.Body = &bytes.Buffer{}

			params.SetupTestConfigCleanup(t)
			config := params.BeaconConfig()
			config.ElectraForkEpoch = 0
			params.OverrideBeaconConfig(config)

			s.ListAttestationsV2(writer, request)
			assert.Equal(t, http.StatusOK, writer.Code)
			resp := &structs.ListAttestationsResponse{}
			require.NoError(t, json.Unmarshal(writer.Body.Bytes(), resp))
			require.NotNil(t, resp)
			require.NotNil(t, resp.Data)

			var atts []*structs.AttestationElectra
			require.NoError(t, json.Unmarshal(resp.Data, &atts))
			assert.Equal(t, 2, len(atts))
			assert.Equal(t, "electra", resp.Version)
			for _, a := range atts {
				assert.Equal(t, "0x0400000000000000", a.CommitteeBits)
			}
		})
		t.Run("both slot + index request", func(t *testing.T) {
			url := fmt.Sprintf("http://example.com?slot=%d&committee_index=2", electraSlot)
			request := httptest.NewRequest(http.MethodGet, url, nil)
			writer := httptest.NewRecorder()
			writer.Body = &bytes.Buffer{}

			s.ListAttestationsV2(writer, request)
			assert.Equal(t, http.StatusOK, writer.Code)
			resp := &structs.ListAttestationsResponse{}
			require.NoError(t, json.Unmarshal(writer.Body.Bytes(), resp))
			require.NotNil(t, resp)
			require.NotNil(t, resp.Data)

			var atts []*structs.AttestationElectra
			require.NoError(t, json.Unmarshal(resp.Data, &atts))
			assert.Equal(t, 1, len(atts))
			assert.Equal(t, "electra", resp.Version)
			for _, a := range atts {
				assert.Equal(t, fmt.Sprintf("%d", electraSlot), a.Data.Slot)
				assert.Equal(t, "0x0400000000000000", a.CommitteeBits)
			}
		})
		t.Run("Post-Fulu", func(t *testing.T) {
			cb1 := primitives.NewAttestationCommitteeBits()
			cb1.SetBitAt(1, true)
			cb2 := primitives.NewAttestationCommitteeBits()
			cb2.SetBitAt(2, true)

			attFulu1 := &ethpbv1alpha1.AttestationElectra{
				AggregationBits: []byte{1, 10},
				Data: &ethpbv1alpha1.AttestationData{
					Slot:            1,
					CommitteeIndex:  0,
					BeaconBlockRoot: bytesutil.PadTo([]byte("blockroot1"), 32),
					Source: &ethpbv1alpha1.Checkpoint{
						Epoch: 1,
						Root:  bytesutil.PadTo([]byte("sourceroot1"), 32),
					},
					Target: &ethpbv1alpha1.Checkpoint{
						Epoch: 10,
						Root:  bytesutil.PadTo([]byte("targetroot1"), 32),
					},
				},
				CommitteeBits: cb1,
				Signature:     bytesutil.PadTo([]byte("signature1"), 96),
			}
			attFulu2 := &ethpbv1alpha1.AttestationElectra{
				AggregationBits: []byte{1, 10},
				Data: &ethpbv1alpha1.AttestationData{
					Slot:            1,
					CommitteeIndex:  0,
					BeaconBlockRoot: bytesutil.PadTo([]byte("blockroot2"), 32),
					Source: &ethpbv1alpha1.Checkpoint{
						Epoch: 1,
						Root:  bytesutil.PadTo([]byte("sourceroot2"), 32),
					},
					Target: &ethpbv1alpha1.Checkpoint{
						Epoch: 10,
						Root:  bytesutil.PadTo([]byte("targetroot2"), 32),
					},
				},
				CommitteeBits: cb2,
				Signature:     bytesutil.PadTo([]byte("signature2"), 96),
			}
			attFulu3 := &ethpbv1alpha1.AttestationElectra{
				AggregationBits: bitfield.NewBitlist(8),
				Data: &ethpbv1alpha1.AttestationData{
					Slot:            2,
					CommitteeIndex:  0,
					BeaconBlockRoot: bytesutil.PadTo([]byte("blockroot3"), 32),
					Source: &ethpbv1alpha1.Checkpoint{
						Epoch: 1,
						Root:  bytesutil.PadTo([]byte("sourceroot3"), 32),
					},
					Target: &ethpbv1alpha1.Checkpoint{
						Epoch: 10,
						Root:  bytesutil.PadTo([]byte("targetroot3"), 32),
					},
				},
				CommitteeBits: cb1,
				Signature:     bytesutil.PadTo([]byte("signature3"), 96),
			}
			attFulu4 := &ethpbv1alpha1.AttestationElectra{
				AggregationBits: bitfield.NewBitlist(8),
				Data: &ethpbv1alpha1.AttestationData{
					Slot:            2,
					CommitteeIndex:  0,
					BeaconBlockRoot: bytesutil.PadTo([]byte("blockroot4"), 32),
					Source: &ethpbv1alpha1.Checkpoint{
						Epoch: 1,
						Root:  bytesutil.PadTo([]byte("sourceroot4"), 32),
					},
					Target: &ethpbv1alpha1.Checkpoint{
						Epoch: 10,
						Root:  bytesutil.PadTo([]byte("targetroot4"), 32),
					},
				},
				CommitteeBits: cb2,
				Signature:     bytesutil.PadTo([]byte("signature4"), 96),
			}
			bs, err := util.NewBeaconStateFulu()
			require.NoError(t, err)

			params.SetupTestConfigCleanup(t)
			config := params.BeaconConfig()
			config.ElectraForkEpoch = 0
			config.FuluForkEpoch = 0
			config.GloasForkEpoch = config.FarFutureEpoch
			params.OverrideBeaconConfig(config)

			chainService := &blockchainmock.ChainService{State: bs}
			s := &Server{
				AttestationsPool: attestations.NewPool(),
				ChainInfoFetcher: chainService,
				TimeFetcher:      chainService,
			}
			// Added one pre electra attestation to ensure it is ignored.
			require.NoError(t, s.AttestationsPool.SaveAggregatedAttestations([]ethpbv1alpha1.Att{attFulu1, attFulu2, att1}))
			require.NoError(t, s.AttestationsPool.SaveUnaggregatedAttestations([]ethpbv1alpha1.Att{attFulu3, attFulu4, att3}))

			t.Run("empty request", func(t *testing.T) {
				url := "http://example.com"
				request := httptest.NewRequest(http.MethodGet, url, nil)
				writer := httptest.NewRecorder()
				writer.Body = &bytes.Buffer{}

				s.ListAttestationsV2(writer, request)
				assert.Equal(t, http.StatusOK, writer.Code)
				resp := &structs.ListAttestationsResponse{}
				require.NoError(t, json.Unmarshal(writer.Body.Bytes(), resp))
				require.NotNil(t, resp)
				require.NotNil(t, resp.Data)

				var atts []*structs.AttestationElectra
				require.NoError(t, json.Unmarshal(resp.Data, &atts))
				assert.Equal(t, 4, len(atts))
				assert.Equal(t, "fulu", resp.Version)
			})
			t.Run("slot request", func(t *testing.T) {
				url := "http://example.com?slot=2"
				request := httptest.NewRequest(http.MethodGet, url, nil)
				writer := httptest.NewRecorder()
				writer.Body = &bytes.Buffer{}

				s.ListAttestationsV2(writer, request)
				assert.Equal(t, http.StatusOK, writer.Code)
				resp := &structs.ListAttestationsResponse{}
				require.NoError(t, json.Unmarshal(writer.Body.Bytes(), resp))
				require.NotNil(t, resp)
				require.NotNil(t, resp.Data)

				var atts []*structs.AttestationElectra
				require.NoError(t, json.Unmarshal(resp.Data, &atts))
				assert.Equal(t, 2, len(atts))
				assert.Equal(t, "fulu", resp.Version)
				for _, a := range atts {
					assert.Equal(t, "2", a.Data.Slot)
				}
			})
			t.Run("index request", func(t *testing.T) {
				url := "http://example.com?committee_index=2"
				request := httptest.NewRequest(http.MethodGet, url, nil)
				writer := httptest.NewRecorder()
				writer.Body = &bytes.Buffer{}

				s.ListAttestationsV2(writer, request)
				assert.Equal(t, http.StatusOK, writer.Code)
				resp := &structs.ListAttestationsResponse{}
				require.NoError(t, json.Unmarshal(writer.Body.Bytes(), resp))
				require.NotNil(t, resp)
				require.NotNil(t, resp.Data)

				var atts []*structs.AttestationElectra
				require.NoError(t, json.Unmarshal(resp.Data, &atts))
				assert.Equal(t, 2, len(atts))
				assert.Equal(t, "fulu", resp.Version)
				for _, a := range atts {
					assert.Equal(t, "0x0400000000000000", a.CommitteeBits)
				}
			})
			t.Run("both slot + index request", func(t *testing.T) {
				url := "http://example.com?slot=2&committee_index=2"
				request := httptest.NewRequest(http.MethodGet, url, nil)
				writer := httptest.NewRecorder()
				writer.Body = &bytes.Buffer{}

				s.ListAttestationsV2(writer, request)
				assert.Equal(t, http.StatusOK, writer.Code)
				resp := &structs.ListAttestationsResponse{}
				require.NoError(t, json.Unmarshal(writer.Body.Bytes(), resp))
				require.NotNil(t, resp)
				require.NotNil(t, resp.Data)

				var atts []*structs.AttestationElectra
				require.NoError(t, json.Unmarshal(resp.Data, &atts))
				assert.Equal(t, 1, len(atts))
				assert.Equal(t, "fulu", resp.Version)
				for _, a := range atts {
					assert.Equal(t, "2", a.Data.Slot)
					assert.Equal(t, "0x0400000000000000", a.CommitteeBits)
				}
			})
		})
	})
	t.Run("Gloas", func(t *testing.T) {
		params.SetupTestConfigCleanup(t)
		config := params.BeaconConfig().Copy()
		config.ElectraForkEpoch = 0
		config.FuluForkEpoch = 0
		config.GloasForkEpoch = 0
		params.OverrideBeaconConfig(config)

		att := util.NewAttestationGloas()
		att.Data.Slot = 1
		att.CommitteeBits = primitives.NewAttestationCommitteeBits()
		att.CommitteeBits.SetBitAt(1, true)

		pool := attestations.NewPool()
		require.NoError(t, pool.SaveAggregatedAttestation(att))
		s := &Server{AttestationsPool: pool}

		request := httptest.NewRequest(http.MethodGet, "http://example.com?slot=1&committee_index=1", nil)
		writer := httptest.NewRecorder()
		s.ListAttestationsV2(writer, request)
		require.Equal(t, http.StatusOK, writer.Code)

		resp := &structs.ListAttestationsResponse{}
		require.NoError(t, json.Unmarshal(writer.Body.Bytes(), resp))
		require.Equal(t, version.String(version.Gloas), resp.Version)

		var got []*structs.AttestationElectra
		require.NoError(t, json.Unmarshal(resp.Data, &got))
		require.Equal(t, 1, len(got))
		assert.DeepEqual(t, structs.AttGloasFromConsensus(att), got[0])
	})
}

func TestSubmitAttestationsV2(t *testing.T) {
	transition.SkipSlotCache.Disable()
	defer transition.SkipSlotCache.Enable()

	params.SetupTestConfigCleanup(t)
	c := params.BeaconConfig().Copy()
	// Required for correct committee size calculation.
	c.SlotsPerEpoch = 1
	params.SetActiveTestCleanup(t, c)

	_, keys, err := util.DeterministicDepositsAndKeys(2)
	require.NoError(t, err)
	validators := []*ethpbv1alpha1.Validator{
		{
			PublicKey: keys[0].PublicKey().Marshal(),
			ExitEpoch: params.BeaconConfig().FarFutureEpoch,
		},
		{
			PublicKey: keys[1].PublicKey().Marshal(),
			ExitEpoch: params.BeaconConfig().FarFutureEpoch,
		},
	}
	bs, err := util.NewBeaconState(func(state *ethpbv1alpha1.BeaconState) error {
		state.Validators = validators
		state.Slot = 1
		state.PreviousJustifiedCheckpoint = &ethpbv1alpha1.Checkpoint{
			Epoch: 0,
			Root:  bytesutil.PadTo([]byte("sourceroot1"), 32),
		}
		return nil
	})
	require.NoError(t, err)
	b := bitfield.NewBitlist(1)
	b.SetBitAt(0, true)
	slot := primitives.Slot(0)
	chainService := &blockchainmock.ChainService{State: bs, Slot: &slot, Genesis: time.Now()}
	s := &Server{
		HeadFetcher:             chainService,
		ChainInfoFetcher:        chainService,
		TimeFetcher:             chainService,
		OptimisticModeFetcher:   chainService,
		SyncChecker:             &mockSync.Sync{IsSyncing: false},
		OperationNotifier:       &blockchainmock.MockOperationNotifier{},
		AttestationStateFetcher: chainService,
	}

	t.Run("pre-electra", func(t *testing.T) {
		t.Run("single", func(t *testing.T) {
			broadcaster := &p2pMock.MockBroadcaster{}
			s.Broadcaster = broadcaster
			s.AttestationsPool = attestations.NewPool()

			var body bytes.Buffer
			_, err := body.WriteString(singleAtt)
			require.NoError(t, err)
			request := httptest.NewRequest(http.MethodPost, "http://example.com", &body)
			request.Header.Set(api.VersionHeader, version.String(version.Phase0))
			writer := httptest.NewRecorder()
			writer.Body = &bytes.Buffer{}

			s.SubmitAttestationsV2(writer, request)

			assert.Equal(t, http.StatusOK, writer.Code)
			assert.Equal(t, true, broadcaster.BroadcastCalled.Load())
			assert.Equal(t, 1, broadcaster.NumAttestations())
			assert.Equal(t, "0x03", hexutil.Encode(broadcaster.BroadcastAttestations[0].GetAggregationBits()))
			assert.Equal(t, "0x8146f4397bfd8fd057ebbcd6a67327bdc7ed5fb650533edcb6377b650dea0b6da64c14ecd60846d5c0a0cd43893d6972092500f82c9d8a955e2b58c5ed3cbe885d84008ace6bd86ba9e23652f58e2ec207cec494c916063257abf285b9b15b15", hexutil.Encode(broadcaster.BroadcastAttestations[0].GetSignature()))
			assert.Equal(t, primitives.Slot(0), broadcaster.BroadcastAttestations[0].GetData().Slot)
			assert.Equal(t, primitives.CommitteeIndex(0), broadcaster.BroadcastAttestations[0].GetData().CommitteeIndex)
			assert.Equal(t, "0xcf8e0d4e9587369b2301d0790347320302cc0943d5a1884560367e8208d920f2", hexutil.Encode(broadcaster.BroadcastAttestations[0].GetData().BeaconBlockRoot))
			assert.Equal(t, "0xcf8e0d4e9587369b2301d0790347320302cc0943d5a1884560367e8208d920f2", hexutil.Encode(broadcaster.BroadcastAttestations[0].GetData().Source.Root))
			assert.Equal(t, primitives.Epoch(0), broadcaster.BroadcastAttestations[0].GetData().Source.Epoch)
			assert.Equal(t, "0xcf8e0d4e9587369b2301d0790347320302cc0943d5a1884560367e8208d920f2", hexutil.Encode(broadcaster.BroadcastAttestations[0].GetData().Target.Root))
			assert.Equal(t, primitives.Epoch(0), broadcaster.BroadcastAttestations[0].GetData().Target.Epoch)
			require.Eventually(t, func() bool {
				return s.AttestationsPool.UnaggregatedAttestationCount() == 1
			}, time.Second, 10*time.Millisecond, "Expected 1 attestation in pool")
		})
		t.Run("multiple", func(t *testing.T) {
			broadcaster := &p2pMock.MockBroadcaster{}
			s.Broadcaster = broadcaster
			s.AttestationsPool = attestations.NewPool()

			var body bytes.Buffer
			_, err := body.WriteString(multipleAtts)
			require.NoError(t, err)
			request := httptest.NewRequest(http.MethodPost, "http://example.com", &body)
			request.Header.Set(api.VersionHeader, version.String(version.Phase0))
			writer := httptest.NewRecorder()
			writer.Body = &bytes.Buffer{}

			s.SubmitAttestationsV2(writer, request)
			assert.Equal(t, http.StatusOK, writer.Code)
			assert.Equal(t, true, broadcaster.BroadcastCalled.Load())
			assert.Equal(t, 2, broadcaster.NumAttestations())
			require.Eventually(t, func() bool {
				return s.AttestationsPool.UnaggregatedAttestationCount() == 2
			}, time.Second, 10*time.Millisecond, "Expected 2 attestations in pool")
		})
		t.Run("phase0 att post electra", func(t *testing.T) {
			params.SetupTestConfigCleanup(t)
			config := params.BeaconConfig()
			config.ElectraForkEpoch = 0
			params.OverrideBeaconConfig(config)

			var body bytes.Buffer
			_, err := body.WriteString(singleAtt)
			require.NoError(t, err)
			request := httptest.NewRequest(http.MethodPost, "http://example.com", &body)
			request.Header.Set(api.VersionHeader, version.String(version.Phase0))
			writer := httptest.NewRecorder()
			writer.Body = &bytes.Buffer{}

			s.SubmitAttestationsV2(writer, request)
			assert.Equal(t, http.StatusBadRequest, writer.Code)
			e := &httputil.DefaultJsonError{}
			require.NoError(t, json.Unmarshal(writer.Body.Bytes(), e))
			assert.Equal(t, http.StatusBadRequest, e.Code)
			assert.ErrorContains(t, "old attestation format", errors.New(e.Message))
		})
		t.Run("electra att before electra", func(t *testing.T) {
			var body bytes.Buffer
			_, err := body.WriteString(singleAttElectra)
			require.NoError(t, err)
			request := httptest.NewRequest(http.MethodPost, "http://example.com", &body)
			request.Header.Set(api.VersionHeader, version.String(version.Electra))
			writer := httptest.NewRecorder()
			writer.Body = &bytes.Buffer{}

			s.SubmitAttestationsV2(writer, request)
			assert.Equal(t, http.StatusBadRequest, writer.Code)
			e := &httputil.DefaultJsonError{}
			require.NoError(t, json.Unmarshal(writer.Body.Bytes(), e))
			assert.Equal(t, http.StatusBadRequest, e.Code)
			assert.ErrorContains(t, "electra attestations have not been enabled", errors.New(e.Message))
		})
		t.Run("no body", func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, "http://example.com", nil)
			request.Header.Set(api.VersionHeader, version.String(version.Phase0))
			writer := httptest.NewRecorder()
			writer.Body = &bytes.Buffer{}

			s.SubmitAttestationsV2(writer, request)
			assert.Equal(t, http.StatusBadRequest, writer.Code)
			e := &httputil.DefaultJsonError{}
			require.NoError(t, json.Unmarshal(writer.Body.Bytes(), e))
			assert.Equal(t, http.StatusBadRequest, e.Code)
			assert.Equal(t, true, strings.Contains(e.Message, "No data submitted"))
		})
		t.Run("empty", func(t *testing.T) {
			var body bytes.Buffer
			_, err := body.WriteString("[]")
			require.NoError(t, err)
			request := httptest.NewRequest(http.MethodPost, "http://example.com", &body)
			request.Header.Set(api.VersionHeader, version.String(version.Phase0))
			writer := httptest.NewRecorder()
			writer.Body = &bytes.Buffer{}

			s.SubmitAttestationsV2(writer, request)
			assert.Equal(t, http.StatusBadRequest, writer.Code)
			e := &httputil.DefaultJsonError{}
			require.NoError(t, json.Unmarshal(writer.Body.Bytes(), e))
			assert.Equal(t, http.StatusBadRequest, e.Code)
			assert.Equal(t, true, strings.Contains(e.Message, "no data submitted"))
		})
		t.Run("invalid", func(t *testing.T) {
			var body bytes.Buffer
			_, err := body.WriteString(invalidAtt)
			require.NoError(t, err)
			request := httptest.NewRequest(http.MethodPost, "http://example.com", &body)
			request.Header.Set(api.VersionHeader, version.String(version.Phase0))
			writer := httptest.NewRecorder()
			writer.Body = &bytes.Buffer{}

			s.SubmitAttestationsV2(writer, request)
			assert.Equal(t, http.StatusBadRequest, writer.Code)
			e := &server.IndexedErrorContainer{}
			require.NoError(t, json.Unmarshal(writer.Body.Bytes(), e))
			assert.Equal(t, http.StatusBadRequest, e.Code)
			require.Equal(t, 1, len(e.Failures))
			assert.Equal(t, true, strings.Contains(e.Failures[0].Message, "Incorrect attestation signature"))
		})
		t.Run("null element keeps failure indices aligned", func(t *testing.T) {
			body := "[null," + strings.TrimPrefix(invalidAtt, "[")
			request := httptest.NewRequest(http.MethodPost, "http://example.com", strings.NewReader(body))
			request.Header.Set(api.VersionHeader, version.String(version.Phase0))
			writer := httptest.NewRecorder()
			writer.Body = &bytes.Buffer{}

			s.SubmitAttestationsV2(writer, request)
			assert.Equal(t, http.StatusBadRequest, writer.Code)
			e := &server.IndexedErrorContainer{}
			require.NoError(t, json.Unmarshal(writer.Body.Bytes(), e))
			require.Equal(t, 2, len(e.Failures))
			assert.Equal(t, 0, e.Failures[0].Index)
			assert.StringContains(t, "null element", e.Failures[0].Message)
			assert.Equal(t, 1, e.Failures[1].Index)
			assert.StringContains(t, "Incorrect attestation signature", e.Failures[1].Message)
		})
	})

	t.Run("post-electra", func(t *testing.T) {
		params.SetupTestConfigCleanup(t)
		config := params.BeaconConfig()
		config.ElectraForkEpoch = 0
		params.OverrideBeaconConfig(config)

		t.Run("single", func(t *testing.T) {
			broadcaster := &p2pMock.MockBroadcaster{}
			s.Broadcaster = broadcaster
			s.AttestationsPool = attestations.NewPool()

			attRoot := hexutil.MustDecode("0xcf8e0d4e9587369b2301d0790347320302cc0943d5a1884560367e8208d920f2")
			data := &ethpbv1alpha1.AttestationData{
				BeaconBlockRoot: attRoot,
				Source:          &ethpbv1alpha1.Checkpoint{Epoch: 0, Root: attRoot},
				Target:          &ethpbv1alpha1.Checkpoint{Epoch: 0, Root: attRoot},
			}
			att := signedSingleAttElectra(t, bs.Fork(), bs.GenesisValidatorsRoot(), keys[1], 1, data)
			reqBody, err := json.Marshal([]*structs.SingleAttestation{att})
			require.NoError(t, err)
			request := httptest.NewRequest(http.MethodPost, "http://example.com", bytes.NewReader(reqBody))
			request.Header.Set(api.VersionHeader, version.String(version.Electra))
			writer := httptest.NewRecorder()
			writer.Body = &bytes.Buffer{}

			s.SubmitAttestationsV2(writer, request)

			assert.Equal(t, http.StatusOK, writer.Code)
			assert.Equal(t, true, broadcaster.BroadcastCalled.Load())
			assert.Equal(t, 1, broadcaster.NumAttestations())
			assert.Equal(t, primitives.ValidatorIndex(1), broadcaster.BroadcastAttestations[0].GetAttestingIndex())
			assert.Equal(t, primitives.Slot(0), broadcaster.BroadcastAttestations[0].GetData().Slot)
			assert.Equal(t, primitives.CommitteeIndex(0), broadcaster.BroadcastAttestations[0].GetData().CommitteeIndex)
			assert.Equal(t, "0xcf8e0d4e9587369b2301d0790347320302cc0943d5a1884560367e8208d920f2", hexutil.Encode(broadcaster.BroadcastAttestations[0].GetData().BeaconBlockRoot))
			assert.Equal(t, "0xcf8e0d4e9587369b2301d0790347320302cc0943d5a1884560367e8208d920f2", hexutil.Encode(broadcaster.BroadcastAttestations[0].GetData().Source.Root))
			assert.Equal(t, primitives.Epoch(0), broadcaster.BroadcastAttestations[0].GetData().Source.Epoch)
			assert.Equal(t, "0xcf8e0d4e9587369b2301d0790347320302cc0943d5a1884560367e8208d920f2", hexutil.Encode(broadcaster.BroadcastAttestations[0].GetData().Target.Root))
			assert.Equal(t, primitives.Epoch(0), broadcaster.BroadcastAttestations[0].GetData().Target.Epoch)
			require.Eventually(t, func() bool {
				return s.AttestationsPool.UnaggregatedAttestationCount() == 1
			}, time.Second, 10*time.Millisecond, "Expected 1 attestation in pool")
		})
		t.Run("ssz", func(t *testing.T) {
			broadcaster := &p2pMock.MockBroadcaster{}
			s.Broadcaster = broadcaster
			s.AttestationsPool = attestations.NewPool()

			blockRoot := hexutil.MustDecode("0xcf8e0d4e9587369b2301d0790347320302cc0943d5a1884560367e8208d920f2")
			sourceRoot := bytesutil.PadTo([]byte("sourceroot1"), 32)
			data0 := &ethpbv1alpha1.AttestationData{
				BeaconBlockRoot: blockRoot,
				Source:          &ethpbv1alpha1.Checkpoint{Epoch: 0, Root: sourceRoot},
				Target:          &ethpbv1alpha1.Checkpoint{Epoch: 0, Root: bytesutil.PadTo([]byte("targetroot1"), 32)},
			}
			data1 := &ethpbv1alpha1.AttestationData{
				BeaconBlockRoot: blockRoot,
				Source:          &ethpbv1alpha1.Checkpoint{Epoch: 0, Root: sourceRoot},
				Target:          &ethpbv1alpha1.Checkpoint{Epoch: 0, Root: bytesutil.PadTo([]byte("targetroot2"), 32)},
			}
			var sszBody []byte
			for _, a := range []*structs.SingleAttestation{
				signedSingleAttElectra(t, bs.Fork(), bs.GenesisValidatorsRoot(), keys[0], 0, data0),
				signedSingleAttElectra(t, bs.Fork(), bs.GenesisValidatorsRoot(), keys[1], 1, data1),
			} {
				att, err := a.ToConsensus()
				require.NoError(t, err)
				b, err := att.MarshalSSZ()
				require.NoError(t, err)
				sszBody = append(sszBody, b...)
			}
			request := httptest.NewRequest(http.MethodPost, "http://example.com", bytes.NewReader(sszBody))
			request.Header.Set(api.VersionHeader, version.String(version.Electra))
			request.Header.Set("Content-Type", api.OctetStreamMediaType)
			writer := httptest.NewRecorder()
			writer.Body = &bytes.Buffer{}

			s.SubmitAttestationsV2(writer, request)
			assert.Equal(t, http.StatusOK, writer.Code)
			assert.Equal(t, true, broadcaster.BroadcastCalled.Load())
			assert.Equal(t, 2, broadcaster.NumAttestations())
			require.Eventually(t, func() bool {
				return s.AttestationsPool.UnaggregatedAttestationCount() == 2
			}, time.Second, 10*time.Millisecond, "Expected 2 attestations in pool")
		})
		t.Run("ssz invalid size", func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, "http://example.com", bytes.NewReader([]byte{0x01, 0x02, 0x03}))
			request.Header.Set(api.VersionHeader, version.String(version.Electra))
			request.Header.Set("Content-Type", api.OctetStreamMediaType)
			writer := httptest.NewRecorder()
			writer.Body = &bytes.Buffer{}

			s.SubmitAttestationsV2(writer, request)
			assert.Equal(t, http.StatusBadRequest, writer.Code)
			assert.Equal(t, true, strings.Contains(writer.Body.String(), "invalid SSZ list size"))
		})

		t.Run("null element keeps failure indices aligned", func(t *testing.T) {
			body := "[null," + strings.TrimPrefix(invalidAttElectra, "[")
			request := httptest.NewRequest(http.MethodPost, "http://example.com", strings.NewReader(body))
			request.Header.Set(api.VersionHeader, version.String(version.Electra))
			writer := httptest.NewRecorder()
			writer.Body = &bytes.Buffer{}

			s.SubmitAttestationsV2(writer, request)
			assert.Equal(t, http.StatusBadRequest, writer.Code)
			e := &server.IndexedErrorContainer{}
			require.NoError(t, json.Unmarshal(writer.Body.Bytes(), e))
			require.Equal(t, 2, len(e.Failures))
			assert.Equal(t, 0, e.Failures[0].Index)
			assert.StringContains(t, "null element", e.Failures[0].Message)
			assert.Equal(t, 1, e.Failures[1].Index)
			assert.StringContains(t, "Incorrect attestation signature", e.Failures[1].Message)
		})
		t.Run("invalid signature not added to pool", func(t *testing.T) {
			broadcaster := &p2pMock.MockBroadcaster{}
			s.Broadcaster = broadcaster
			s.AttestationsPool = attestations.NewPool()

			var body bytes.Buffer
			_, err := body.WriteString(singleAttElectra) // well-formed but invalid signature
			require.NoError(t, err)
			request := httptest.NewRequest(http.MethodPost, "http://example.com", &body)
			request.Header.Set(api.VersionHeader, version.String(version.Electra))
			writer := httptest.NewRecorder()
			writer.Body = &bytes.Buffer{}

			s.SubmitAttestationsV2(writer, request)

			assert.Equal(t, http.StatusOK, writer.Code)
			assert.Equal(t, true, broadcaster.BroadcastCalled.Load())
			// The save path verifies the signature asynchronously; an invalid attestation must never reach the pool.
			time.Sleep(500 * time.Millisecond)
			assert.Equal(t, 0, s.AttestationsPool.UnaggregatedAttestationCount(), "Invalid-signature attestation must not enter the pool")
		})
		t.Run("multiple", func(t *testing.T) {
			broadcaster := &p2pMock.MockBroadcaster{}
			s.Broadcaster = broadcaster
			s.AttestationsPool = attestations.NewPool()

			blockRoot := hexutil.MustDecode("0xcf8e0d4e9587369b2301d0790347320302cc0943d5a1884560367e8208d920f2")
			sourceRoot := bytesutil.PadTo([]byte("sourceroot1"), 32)
			data0 := &ethpbv1alpha1.AttestationData{
				BeaconBlockRoot: blockRoot,
				Source:          &ethpbv1alpha1.Checkpoint{Epoch: 0, Root: sourceRoot},
				Target:          &ethpbv1alpha1.Checkpoint{Epoch: 0, Root: bytesutil.PadTo([]byte("targetroot1"), 32)},
			}
			data1 := &ethpbv1alpha1.AttestationData{
				BeaconBlockRoot: blockRoot,
				Source:          &ethpbv1alpha1.Checkpoint{Epoch: 0, Root: sourceRoot},
				Target:          &ethpbv1alpha1.Checkpoint{Epoch: 0, Root: bytesutil.PadTo([]byte("targetroot2"), 32)},
			}
			atts := []*structs.SingleAttestation{
				signedSingleAttElectra(t, bs.Fork(), bs.GenesisValidatorsRoot(), keys[0], 0, data0),
				signedSingleAttElectra(t, bs.Fork(), bs.GenesisValidatorsRoot(), keys[1], 1, data1),
			}
			reqBody, err := json.Marshal(atts)
			require.NoError(t, err)
			request := httptest.NewRequest(http.MethodPost, "http://example.com", bytes.NewReader(reqBody))
			request.Header.Set(api.VersionHeader, version.String(version.Electra))
			writer := httptest.NewRecorder()
			writer.Body = &bytes.Buffer{}

			s.SubmitAttestationsV2(writer, request)
			assert.Equal(t, http.StatusOK, writer.Code)
			assert.Equal(t, true, broadcaster.BroadcastCalled.Load())
			assert.Equal(t, 2, broadcaster.NumAttestations())
			require.Eventually(t, func() bool {
				return s.AttestationsPool.UnaggregatedAttestationCount() == 2
			}, time.Second, 10*time.Millisecond, "Expected 2 attestations in pool")
		})
		t.Run("no body", func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, "http://example.com", nil)
			request.Header.Set(api.VersionHeader, version.String(version.Electra))
			writer := httptest.NewRecorder()
			writer.Body = &bytes.Buffer{}

			s.SubmitAttestationsV2(writer, request)
			assert.Equal(t, http.StatusBadRequest, writer.Code)
			e := &httputil.DefaultJsonError{}
			require.NoError(t, json.Unmarshal(writer.Body.Bytes(), e))
			assert.Equal(t, http.StatusBadRequest, e.Code)
			assert.Equal(t, true, strings.Contains(e.Message, "No data submitted"))
		})
		t.Run("empty", func(t *testing.T) {
			var body bytes.Buffer
			_, err := body.WriteString("[]")
			require.NoError(t, err)
			request := httptest.NewRequest(http.MethodPost, "http://example.com", &body)
			request.Header.Set(api.VersionHeader, version.String(version.Electra))
			writer := httptest.NewRecorder()
			writer.Body = &bytes.Buffer{}

			s.SubmitAttestationsV2(writer, request)
			assert.Equal(t, http.StatusBadRequest, writer.Code)
			e := &httputil.DefaultJsonError{}
			require.NoError(t, json.Unmarshal(writer.Body.Bytes(), e))
			assert.Equal(t, http.StatusBadRequest, e.Code)
			assert.Equal(t, true, strings.Contains(e.Message, "no data submitted"))
		})
		t.Run("invalid", func(t *testing.T) {
			var body bytes.Buffer
			_, err := body.WriteString(invalidAttElectra)
			require.NoError(t, err)
			request := httptest.NewRequest(http.MethodPost, "http://example.com", &body)
			request.Header.Set(api.VersionHeader, version.String(version.Electra))
			writer := httptest.NewRecorder()
			writer.Body = &bytes.Buffer{}

			s.SubmitAttestationsV2(writer, request)
			assert.Equal(t, http.StatusBadRequest, writer.Code)
			e := &server.IndexedErrorContainer{}
			require.NoError(t, json.Unmarshal(writer.Body.Bytes(), e))
			assert.Equal(t, http.StatusBadRequest, e.Code)
			require.Equal(t, 1, len(e.Failures))
			assert.Equal(t, true, strings.Contains(e.Failures[0].Message, "Incorrect attestation signature"))
		})
	})
	t.Run("post-gloas", func(t *testing.T) {
		params.SetupTestConfigCleanup(t)
		config := params.BeaconConfig().Copy()
		config.ElectraForkEpoch = 0
		config.GloasForkEpoch = 0
		params.OverrideBeaconConfig(config)

		t.Run("rejects committee index >= 2", func(t *testing.T) {
			broadcaster := &p2pMock.MockBroadcaster{}
			s.Broadcaster = broadcaster
			s.AttestationsPool = attestations.NewPool()
			s.ForkchoiceFetcher = chainService

			var body bytes.Buffer
			_, err := body.WriteString(gloasAttIndex2)
			require.NoError(t, err)
			request := httptest.NewRequest(http.MethodPost, "http://example.com", &body)
			request.Header.Set(api.VersionHeader, version.String(version.Electra))
			writer := httptest.NewRecorder()
			writer.Body = &bytes.Buffer{}

			s.SubmitAttestationsV2(writer, request)
			assert.Equal(t, http.StatusBadRequest, writer.Code)
			e := &server.IndexedErrorContainer{}
			require.NoError(t, json.Unmarshal(writer.Body.Bytes(), e))
			require.Equal(t, 1, len(e.Failures))
			assert.Equal(t, true, strings.Contains(e.Failures[0].Message, "Index must be < 2 post-Gloas"))
		})
		t.Run("rejects index 1 for same slot", func(t *testing.T) {
			broadcaster := &p2pMock.MockBroadcaster{}
			s.Broadcaster = broadcaster
			s.AttestationsPool = attestations.NewPool()
			s.ForkchoiceFetcher = &blockchainmock.ChainService{BlockSlot: 0}

			var body bytes.Buffer
			_, err := body.WriteString(gloasAttSameSlotIndex1)
			require.NoError(t, err)
			request := httptest.NewRequest(http.MethodPost, "http://example.com", &body)
			request.Header.Set(api.VersionHeader, version.String(version.Electra))
			writer := httptest.NewRecorder()
			writer.Body = &bytes.Buffer{}

			s.SubmitAttestationsV2(writer, request)
			assert.Equal(t, http.StatusBadRequest, writer.Code)
			e := &server.IndexedErrorContainer{}
			require.NoError(t, json.Unmarshal(writer.Body.Bytes(), e))
			require.Equal(t, 1, len(e.Failures))
			assert.Equal(t, true, strings.Contains(e.Failures[0].Message, "Same slot attestations must use index 0 post-Gloas"))
		})
	})
	t.Run("syncing", func(t *testing.T) {
		chainService := &blockchainmock.ChainService{}
		s := &Server{
			HeadFetcher:           chainService,
			TimeFetcher:           chainService,
			OptimisticModeFetcher: chainService,
			SyncChecker:           &mockSync.Sync{IsSyncing: true},
		}

		var body bytes.Buffer
		_, err := body.WriteString(singleAtt)
		require.NoError(t, err)
		request := httptest.NewRequest(http.MethodPost, "http://example.com", &body)
		request.Header.Set(api.VersionHeader, version.String(version.Phase0))
		writer := httptest.NewRecorder()
		writer.Body = &bytes.Buffer{}

		s.SubmitAttestationsV2(writer, request)
		assert.Equal(t, http.StatusServiceUnavailable, writer.Code)
		assert.Equal(t, true, strings.Contains(writer.Body.String(), "Beacon node is currently syncing"))
	})
}

type recordingHeadValidatorsIndicesFetcher struct {
	*blockchainmock.ChainService
	epochs []primitives.Epoch
}

func (r *recordingHeadValidatorsIndicesFetcher) HeadValidatorsIndices(ctx context.Context, epoch primitives.Epoch) ([]primitives.ValidatorIndex, error) {
	r.epochs = append(r.epochs, epoch)
	return r.ChainService.HeadValidatorsIndices(ctx, epoch)
}

func TestSubmitAttestationsV2_InvalidSlot(t *testing.T) {
	slotsPerEpoch := params.BeaconConfig().SlotsPerEpoch
	currentSlot := 3*slotsPerEpoch + 1
	currentEpoch := slots.ToEpoch(currentSlot)
	// The start time of this slot overflows time.Duration and would wrap around to the past.
	overflowSlot := primitives.Slot(uint64(1<<63-1)/uint64(params.BeaconConfig().SlotDuration()) + 1)

	key, err := bls.RandKey()
	require.NoError(t, err)
	sig := hexutil.Encode(key.Sign([]byte("not checked")).Marshal())
	root := hexutil.Encode(make([]byte, 32))
	attData := func(slot primitives.Slot, target primitives.Epoch) *structs.AttestationData {
		return &structs.AttestationData{
			Slot:            fmt.Sprintf("%d", slot),
			CommitteeIndex:  "0",
			BeaconBlockRoot: root,
			Source:          &structs.Checkpoint{Epoch: "0", Root: root},
			Target:          &structs.Checkpoint{Epoch: fmt.Sprintf("%d", target), Root: root},
		}
	}

	tests := []struct {
		name      string
		slot      primitives.Slot
		target    primitives.Epoch
		wantedErr string
	}{
		{
			name:      "next slot",
			slot:      currentSlot + 1,
			target:    currentEpoch,
			wantedErr: "not within attestation propagation range",
		},
		{
			name:      "future epoch",
			slot:      currentSlot + 10*slotsPerEpoch,
			target:    currentEpoch + 10,
			wantedErr: "not within attestation propagation range",
		},
		{
			name:      "far future epoch",
			slot:      overflowSlot,
			target:    slots.ToEpoch(overflowSlot),
			wantedErr: "not within attestation propagation range",
		},
		{
			name:      "before the previous epoch",
			slot:      slotsPerEpoch,
			target:    1,
			wantedErr: "attestation is too late",
		},
		{
			name:      "not in the target epoch",
			slot:      currentSlot,
			target:    currentEpoch - 1,
			wantedErr: "does not match target epoch",
		},
	}
	for _, v := range []int{version.Phase0, version.Electra} {
		for _, tt := range tests {
			t.Run(version.String(v)+"/"+tt.name, func(t *testing.T) {
				params.SetupTestConfigCleanup(t)
				config := params.BeaconConfig().Copy()
				if v >= version.Electra {
					config.ElectraForkEpoch = 0
				}
				params.OverrideBeaconConfig(config)

				bs, err := util.NewBeaconState(func(state *ethpbv1alpha1.BeaconState) error {
					state.Validators = []*ethpbv1alpha1.Validator{{PublicKey: key.PublicKey().Marshal(), ExitEpoch: params.BeaconConfig().FarFutureEpoch}}
					return nil
				})
				require.NoError(t, err)
				chainService := &blockchainmock.ChainService{
					State:   bs,
					Genesis: time.Now().Add(-time.Duration(currentSlot) * params.BeaconConfig().SlotDuration()),
				}
				headFetcher := &recordingHeadValidatorsIndicesFetcher{ChainService: chainService}
				broadcaster := &p2pMock.MockBroadcaster{}
				s := &Server{
					HeadFetcher:             headFetcher,
					ChainInfoFetcher:        chainService,
					TimeFetcher:             chainService,
					OptimisticModeFetcher:   chainService,
					SyncChecker:             &mockSync.Sync{IsSyncing: false},
					OperationNotifier:       &blockchainmock.MockOperationNotifier{},
					AttestationStateFetcher: chainService,
					AttestationsPool:        attestations.NewPool(),
					Broadcaster:             broadcaster,
				}

				var reqBody []byte
				if v >= version.Electra {
					reqBody, err = json.Marshal([]*structs.SingleAttestation{{CommitteeIndex: "0", AttesterIndex: "0", Data: attData(tt.slot, tt.target), Signature: sig}})
				} else {
					reqBody, err = json.Marshal([]*structs.Attestation{{AggregationBits: "0x03", Data: attData(tt.slot, tt.target), Signature: sig}})
				}
				require.NoError(t, err)
				request := httptest.NewRequest(http.MethodPost, "http://example.com", bytes.NewReader(reqBody))
				request.Header.Set(api.VersionHeader, version.String(v))
				writer := httptest.NewRecorder()
				writer.Body = &bytes.Buffer{}

				s.SubmitAttestationsV2(writer, request)
				assert.Equal(t, http.StatusBadRequest, writer.Code)
				e := &server.IndexedErrorContainer{}
				require.NoError(t, json.Unmarshal(writer.Body.Bytes(), e))
				require.Equal(t, 1, len(e.Failures))
				assert.StringContains(t, "Invalid attestation slot", e.Failures[0].Message)
				assert.StringContains(t, tt.wantedErr, e.Failures[0].Message)
				assert.Equal(t, 0, len(headFetcher.epochs), "active validators must not be computed for an invalid slot")
				assert.Equal(t, false, broadcaster.BroadcastCalled.Load())
			})
		}
	}
}

// signedSingleAttElectra builds a SingleAttestation with a valid BLS signature over data for the given state's fork.
func signedSingleAttElectra(t *testing.T, fork *ethpbv1alpha1.Fork, genesisRoot []byte, key bls.SecretKey, attesterIndex primitives.ValidatorIndex, data *ethpbv1alpha1.AttestationData) *structs.SingleAttestation {
	domain, err := signing.Domain(fork, data.Target.Epoch, params.BeaconConfig().DomainBeaconAttester, genesisRoot)
	require.NoError(t, err)
	root, err := signing.ComputeSigningRoot(data, domain)
	require.NoError(t, err)
	sig := key.Sign(root[:]).Marshal()
	return &structs.SingleAttestation{
		CommitteeIndex: fmt.Sprintf("%d", data.CommitteeIndex),
		AttesterIndex:  fmt.Sprintf("%d", attesterIndex),
		Signature:      hexutil.Encode(sig),
		Data: &structs.AttestationData{
			Slot:            fmt.Sprintf("%d", data.Slot),
			CommitteeIndex:  fmt.Sprintf("%d", data.CommitteeIndex),
			BeaconBlockRoot: hexutil.Encode(data.BeaconBlockRoot),
			Source:          &structs.Checkpoint{Epoch: fmt.Sprintf("%d", data.Source.Epoch), Root: hexutil.Encode(data.Source.Root)},
			Target:          &structs.Checkpoint{Epoch: fmt.Sprintf("%d", data.Target.Epoch), Root: hexutil.Encode(data.Target.Root)},
		},
	}
}

func TestListVoluntaryExits(t *testing.T) {
	exit1 := &ethpbv1alpha1.SignedVoluntaryExit{
		Exit: &ethpbv1alpha1.VoluntaryExit{
			Epoch:          1,
			ValidatorIndex: 1,
		},
		Signature: bytesutil.PadTo([]byte("signature1"), 96),
	}
	exit2 := &ethpbv1alpha1.SignedVoluntaryExit{
		Exit: &ethpbv1alpha1.VoluntaryExit{
			Epoch:          2,
			ValidatorIndex: 2,
		},
		Signature: bytesutil.PadTo([]byte("signature2"), 96),
	}

	s := &Server{
		VoluntaryExitsPool: &mock.PoolMock{Exits: []*ethpbv1alpha1.SignedVoluntaryExit{exit1, exit2}},
	}

	request := httptest.NewRequest(http.MethodGet, "http://example.com", nil)
	writer := httptest.NewRecorder()
	writer.Body = &bytes.Buffer{}

	s.ListVoluntaryExits(writer, request)
	assert.Equal(t, http.StatusOK, writer.Code)
	resp := &structs.ListVoluntaryExitsResponse{}
	require.NoError(t, json.Unmarshal(writer.Body.Bytes(), resp))
	require.NotNil(t, resp)
	require.NotNil(t, resp.Data)
	require.Equal(t, 2, len(resp.Data))
	assert.Equal(t, "0x7369676e6174757265310000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000", resp.Data[0].Signature)
	assert.Equal(t, "1", resp.Data[0].Message.Epoch)
	assert.Equal(t, "1", resp.Data[0].Message.ValidatorIndex)
	assert.Equal(t, "0x7369676e6174757265320000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000", resp.Data[1].Signature)
	assert.Equal(t, "2", resp.Data[1].Message.Epoch)
	assert.Equal(t, "2", resp.Data[1].Message.ValidatorIndex)
}

func TestSubmitVoluntaryExit(t *testing.T) {
	transition.SkipSlotCache.Disable()
	defer transition.SkipSlotCache.Enable()

	t.Run("ok", func(t *testing.T) {
		_, keys, err := util.DeterministicDepositsAndKeys(1)
		require.NoError(t, err)
		validator := &ethpbv1alpha1.Validator{
			ExitEpoch: params.BeaconConfig().FarFutureEpoch,
			PublicKey: keys[0].PublicKey().Marshal(),
		}
		bs, err := util.NewBeaconState(func(state *ethpbv1alpha1.BeaconState) error {
			state.Validators = []*ethpbv1alpha1.Validator{validator}
			// Satisfy activity time required before exiting.
			state.Slot = params.BeaconConfig().SlotsPerEpoch.Mul(uint64(params.BeaconConfig().ShardCommitteePeriod))
			return nil
		})
		require.NoError(t, err)

		broadcaster := &p2pMock.MockBroadcaster{}
		s := &Server{
			ChainInfoFetcher:   &blockchainmock.ChainService{State: bs},
			VoluntaryExitsPool: &mock.PoolMock{},
			Broadcaster:        broadcaster,
			OperationNotifier:  &blockchainmock.MockOperationNotifier{},
		}
		opChannel := make(chan *feed.Event, 1)
		opSub := s.OperationNotifier.OperationFeed().Subscribe(opChannel)
		defer opSub.Unsubscribe()

		var body bytes.Buffer
		_, err = body.WriteString(exit1)
		require.NoError(t, err)
		request := httptest.NewRequest(http.MethodPost, "http://example.com", &body)
		writer := httptest.NewRecorder()
		writer.Body = &bytes.Buffer{}

		s.SubmitVoluntaryExit(writer, request)
		assert.Equal(t, http.StatusOK, writer.Code)
		require.NoError(t, err)
		pendingExits, err := s.VoluntaryExitsPool.PendingExits()
		require.NoError(t, err)
		require.Equal(t, 1, len(pendingExits))
		assert.Equal(t, true, broadcaster.BroadcastCalled.Load())

		require.Equal(t, 1, len(opChannel))
		e := <-opChannel
		require.Equal(t, feed.EventType(operation.ExitReceived), e.Type)
		data, ok := e.Data.(*operation.ExitReceivedData)
		require.Equal(t, true, ok)
		assert.DeepEqual(t, pendingExits[0], data.Exit)
	})
	t.Run("across fork", func(t *testing.T) {
		params.SetupTestConfigCleanup(t)
		config := params.BeaconConfig()
		config.AltairForkEpoch = params.BeaconConfig().ShardCommitteePeriod + 1
		params.OverrideBeaconConfig(config)

		bs, _ := util.DeterministicGenesisState(t, 1)
		// Satisfy activity time required before exiting.
		require.NoError(t, bs.SetSlot(params.BeaconConfig().SlotsPerEpoch.Mul(uint64(params.BeaconConfig().ShardCommitteePeriod))))

		broadcaster := &p2pMock.MockBroadcaster{}
		s := &Server{
			ChainInfoFetcher:   &blockchainmock.ChainService{State: bs},
			VoluntaryExitsPool: &mock.PoolMock{},
			Broadcaster:        broadcaster,
			OperationNotifier:  &blockchainmock.MockOperationNotifier{},
		}

		var body bytes.Buffer
		_, err := body.WriteString(exit2)
		require.NoError(t, err)
		request := httptest.NewRequest(http.MethodPost, "http://example.com", &body)
		writer := httptest.NewRecorder()
		writer.Body = &bytes.Buffer{}

		s.SubmitVoluntaryExit(writer, request)
		assert.Equal(t, http.StatusOK, writer.Code)
		require.NoError(t, err)
		pendingExits, err := s.VoluntaryExitsPool.PendingExits()
		require.NoError(t, err)
		require.Equal(t, 1, len(pendingExits))
		assert.Equal(t, true, broadcaster.BroadcastCalled.Load())
	})
	t.Run("no body", func(t *testing.T) {
		request := httptest.NewRequest(http.MethodPost, "http://example.com", nil)
		writer := httptest.NewRecorder()
		writer.Body = &bytes.Buffer{}

		s := &Server{}
		s.SubmitVoluntaryExit(writer, request)
		assert.Equal(t, http.StatusBadRequest, writer.Code)
		e := &httputil.DefaultJsonError{}
		require.NoError(t, json.Unmarshal(writer.Body.Bytes(), e))
		assert.Equal(t, http.StatusBadRequest, e.Code)
		assert.Equal(t, true, strings.Contains(e.Message, "No data submitted"))
	})
	t.Run("invalid", func(t *testing.T) {
		var body bytes.Buffer
		_, err := body.WriteString(invalidExit1)
		require.NoError(t, err)
		request := httptest.NewRequest(http.MethodPost, "http://example.com", &body)
		writer := httptest.NewRecorder()
		writer.Body = &bytes.Buffer{}

		s := &Server{}
		s.SubmitVoluntaryExit(writer, request)
		assert.Equal(t, http.StatusBadRequest, writer.Code)
		e := &httputil.DefaultJsonError{}
		require.NoError(t, json.Unmarshal(writer.Body.Bytes(), e))
		assert.Equal(t, http.StatusBadRequest, e.Code)
	})
	t.Run("wrong signature", func(t *testing.T) {
		bs, _ := util.DeterministicGenesisState(t, 1)
		s := &Server{ChainInfoFetcher: &blockchainmock.ChainService{State: bs}}

		var body bytes.Buffer
		_, err := body.WriteString(invalidExit2)
		require.NoError(t, err)
		request := httptest.NewRequest(http.MethodPost, "http://example.com", &body)
		writer := httptest.NewRecorder()
		writer.Body = &bytes.Buffer{}

		s.SubmitVoluntaryExit(writer, request)
		assert.Equal(t, http.StatusBadRequest, writer.Code)
		e := &httputil.DefaultJsonError{}
		require.NoError(t, json.Unmarshal(writer.Body.Bytes(), e))
		assert.Equal(t, http.StatusBadRequest, e.Code)
		assert.Equal(t, true, strings.Contains(e.Message, "Invalid exit"))
	})
	t.Run("invalid validator index", func(t *testing.T) {
		_, keys, err := util.DeterministicDepositsAndKeys(1)
		require.NoError(t, err)
		validator := &ethpbv1alpha1.Validator{
			ExitEpoch: params.BeaconConfig().FarFutureEpoch,
			PublicKey: keys[0].PublicKey().Marshal(),
		}
		bs, err := util.NewBeaconState(func(state *ethpbv1alpha1.BeaconState) error {
			state.Validators = []*ethpbv1alpha1.Validator{validator}
			return nil
		})
		require.NoError(t, err)

		s := &Server{ChainInfoFetcher: &blockchainmock.ChainService{State: bs}}

		var body bytes.Buffer
		_, err = body.WriteString(invalidExit3)
		require.NoError(t, err)
		request := httptest.NewRequest(http.MethodPost, "http://example.com", &body)
		writer := httptest.NewRecorder()
		writer.Body = &bytes.Buffer{}

		s.SubmitVoluntaryExit(writer, request)
		assert.Equal(t, http.StatusBadRequest, writer.Code)
		e := &httputil.DefaultJsonError{}
		require.NoError(t, json.Unmarshal(writer.Body.Bytes(), e))
		assert.Equal(t, http.StatusBadRequest, e.Code)
		assert.Equal(t, true, strings.Contains(e.Message, "Could not get validator"))
	})
}

// syncMsgHeadFetcher returns the public key of the requested validator index from the head state.
type syncMsgHeadFetcher struct {
	*blockchainmock.ChainService
}

func (c syncMsgHeadFetcher) HeadValidatorIndexToPublicKey(_ context.Context, idx primitives.ValidatorIndex) ([fieldparams.BLSPubkeyLength]byte, error) {
	v, err := c.State.ValidatorAtIndexReadOnly(idx)
	if err != nil {
		return [fieldparams.BLSPubkeyLength]byte{}, fmt.Errorf("get validator at index %d: %v", idx, err)
	}
	return v.PublicKey(), nil
}

func TestSubmitSyncCommitteeSignatures(t *testing.T) {
	st, keys := util.DeterministicGenesisStateAltair(t, 10)
	domain := bytesutil.PadTo([]byte{0x07}, 32)
	root := bytesutil.PadTo([]byte("root"), 32)

	signedMsg := func(t *testing.T, slot primitives.Slot, idx primitives.ValidatorIndex, sk common.SecretKey) *structs.SyncCommitteeMessage {
		sszRoot := primitives.SSZBytes(root)
		signingRoot, err := signing.ComputeSigningRoot(&sszRoot, domain)
		require.NoError(t, err)
		return &structs.SyncCommitteeMessage{
			Slot:            fmt.Sprintf("%d", slot),
			BeaconBlockRoot: hexutil.Encode(root),
			ValidatorIndex:  fmt.Sprintf("%d", idx),
			Signature:       hexutil.Encode(sk.Sign(signingRoot[:]).Marshal()),
		}
	}
	setup := func(committeeIndices []primitives.CommitteeIndex) (*Server, *p2pMock.MockBroadcaster) {
		broadcaster := &p2pMock.MockBroadcaster{}
		chainService := &blockchainmock.ChainService{
			State: st,
			// Genesis one slot ago makes slot 1 the current slot.
			Genesis:              time.Now().Add(-params.BeaconConfig().SlotDuration()),
			SyncCommitteeIndices: committeeIndices,
			SyncCommitteeDomain:  domain,
		}
		return &Server{
			HeadFetcher:           chainService,
			TimeFetcher:           chainService,
			OptimisticModeFetcher: chainService,
			SyncChecker:           &mockSync.Sync{IsSyncing: false},
			CoreService: &core.Service{
				SyncCommitteePool:  synccommittee.NewStore(),
				P2P:                broadcaster,
				HeadFetcher:        syncMsgHeadFetcher{chainService},
				GenesisTimeFetcher: chainService,
			},
		}, broadcaster
	}
	submit := func(t *testing.T, s *Server, msgs ...*structs.SyncCommitteeMessage) *httptest.ResponseRecorder {
		body, err := json.Marshal(msgs)
		require.NoError(t, err)
		request := httptest.NewRequest(http.MethodPost, "http://example.com", bytes.NewReader(body))
		writer := httptest.NewRecorder()
		writer.Body = &bytes.Buffer{}
		s.SubmitSyncCommitteeSignatures(writer, request)
		return writer
	}

	t.Run("valid", func(t *testing.T) {
		s, broadcaster := setup([]primitives.CommitteeIndex{0})
		writer := submit(t, s, signedMsg(t, 1, 1, keys[1]))
		assert.Equal(t, http.StatusOK, writer.Code)
		msgsInPool, err := s.CoreService.SyncCommitteePool.SyncCommitteeMessages(1)
		require.NoError(t, err)
		require.Equal(t, 1, len(msgsInPool))
		assert.Equal(t, primitives.Slot(1), msgsInPool[0].Slot)
		assert.Equal(t, primitives.ValidatorIndex(1), msgsInPool[0].ValidatorIndex)
		assert.Equal(t, true, broadcaster.BroadcastCalled.Load())
	})
	t.Run("multiple valid", func(t *testing.T) {
		s, broadcaster := setup([]primitives.CommitteeIndex{0})
		writer := submit(t, s, signedMsg(t, 1, 1, keys[1]), signedMsg(t, 1, 2, keys[2]))
		assert.Equal(t, http.StatusOK, writer.Code)
		msgsInPool, err := s.CoreService.SyncCommitteePool.SyncCommitteeMessages(1)
		require.NoError(t, err)
		assert.Equal(t, 2, len(msgsInPool))
		assert.Equal(t, true, broadcaster.BroadcastCalled.Load())
	})
	t.Run("duplicate", func(t *testing.T) {
		s, _ := setup([]primitives.CommitteeIndex{0})
		msg := signedMsg(t, 1, 1, keys[1])
		assert.Equal(t, http.StatusOK, submit(t, s, msg).Code)
		assert.Equal(t, http.StatusOK, submit(t, s, msg).Code)
	})
	t.Run("valid and invalid", func(t *testing.T) {
		s, broadcaster := setup([]primitives.CommitteeIndex{0})
		writer := submit(t, s, signedMsg(t, 1, 0, keys[0]), signedMsg(t, 1, 1, keys[2]))
		assert.Equal(t, http.StatusBadRequest, writer.Code)
		e := &server.IndexedErrorContainer{}
		require.NoError(t, json.Unmarshal(writer.Body.Bytes(), e))
		require.Equal(t, 1, len(e.Failures))
		assert.Equal(t, 1, e.Failures[0].Index)
		msgsInPool, err := s.CoreService.SyncCommitteePool.SyncCommitteeMessages(1)
		require.NoError(t, err)
		require.Equal(t, 1, len(msgsInPool))
		assert.Equal(t, primitives.ValidatorIndex(0), msgsInPool[0].ValidatorIndex)
		assert.Equal(t, true, broadcaster.BroadcastCalled.Load())
	})

	infinitySig := signedMsg(t, 1, 1, keys[1])
	infinitySig.Signature = "0xc0" + strings.Repeat("0", 190)
	invalidCases := []struct {
		name             string
		committeeIndices []primitives.CommitteeIndex
		msg              *structs.SyncCommitteeMessage
		wantErr          string
	}{
		{
			name:             "wrong key signature",
			committeeIndices: []primitives.CommitteeIndex{0},
			msg:              signedMsg(t, 1, 1, keys[2]),
			wantErr:          "invalid sync committee message signature",
		},
		{
			name:             "infinity signature",
			committeeIndices: []primitives.CommitteeIndex{0},
			msg:              infinitySig,
			wantErr:          "invalid sync committee message signature",
		},
		{
			name:             "validator index out of range",
			committeeIndices: []primitives.CommitteeIndex{0},
			msg:              signedMsg(t, 1, 100, keys[1]),
			wantErr:          "could not get validator public key",
		},
		{
			name:             "not in sync committee",
			committeeIndices: nil,
			msg:              signedMsg(t, 1, 1, keys[1]),
			wantErr:          "validator 1 is not in the current sync committee",
		},
		{
			name:             "slot not current",
			committeeIndices: []primitives.CommitteeIndex{0},
			msg:              signedMsg(t, 3, 1, keys[1]),
			wantErr:          "invalid sync committee message slot",
		},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			s, broadcaster := setup(tc.committeeIndices)
			writer := submit(t, s, tc.msg)
			assert.Equal(t, http.StatusBadRequest, writer.Code)
			e := &server.IndexedErrorContainer{}
			require.NoError(t, json.Unmarshal(writer.Body.Bytes(), e))
			assert.Equal(t, http.StatusBadRequest, e.Code)
			require.Equal(t, 1, len(e.Failures))
			assert.Equal(t, 0, e.Failures[0].Index)
			assert.StringContains(t, tc.wantErr, e.Failures[0].Message)
			m, err := tc.msg.ToConsensus()
			require.NoError(t, err)
			msgsInPool, err := s.CoreService.SyncCommitteePool.SyncCommitteeMessages(m.Slot)
			require.NoError(t, err)
			assert.Equal(t, 0, len(msgsInPool))
			assert.Equal(t, false, broadcaster.BroadcastCalled.Load())
		})
	}
	t.Run("invalid", func(t *testing.T) {
		s, broadcaster := setup(nil)
		var body bytes.Buffer
		_, err := body.WriteString(invalidSyncCommitteeMsg)
		require.NoError(t, err)
		request := httptest.NewRequest(http.MethodPost, "http://example.com", &body)
		writer := httptest.NewRecorder()
		writer.Body = &bytes.Buffer{}

		s.SubmitSyncCommitteeSignatures(writer, request)
		assert.Equal(t, http.StatusBadRequest, writer.Code)
		e := &httputil.DefaultJsonError{}
		require.NoError(t, json.Unmarshal(writer.Body.Bytes(), e))
		assert.Equal(t, http.StatusBadRequest, e.Code)
		msgsInPool, err := s.CoreService.SyncCommitteePool.SyncCommitteeMessages(1)
		require.NoError(t, err)
		assert.Equal(t, 0, len(msgsInPool))
		assert.Equal(t, false, broadcaster.BroadcastCalled.Load())
	})
	t.Run("empty", func(t *testing.T) {
		chainService := &blockchainmock.ChainService{State: st}
		s := &Server{
			HeadFetcher:           chainService,
			TimeFetcher:           chainService,
			OptimisticModeFetcher: chainService,
			SyncChecker:           &mockSync.Sync{IsSyncing: false},
		}

		var body bytes.Buffer
		_, err := body.WriteString("[]")
		require.NoError(t, err)
		request := httptest.NewRequest(http.MethodPost, "http://example.com", &body)
		writer := httptest.NewRecorder()
		writer.Body = &bytes.Buffer{}

		s.SubmitSyncCommitteeSignatures(writer, request)
		assert.Equal(t, http.StatusBadRequest, writer.Code)
		e := &httputil.DefaultJsonError{}
		require.NoError(t, json.Unmarshal(writer.Body.Bytes(), e))
		assert.Equal(t, http.StatusBadRequest, e.Code)
		assert.Equal(t, true, strings.Contains(e.Message, "No data submitted"))
	})
	t.Run("no body", func(t *testing.T) {
		chainService := &blockchainmock.ChainService{State: st}
		s := &Server{
			HeadFetcher:           chainService,
			TimeFetcher:           chainService,
			OptimisticModeFetcher: chainService,
			SyncChecker:           &mockSync.Sync{IsSyncing: false},
		}

		request := httptest.NewRequest(http.MethodPost, "http://example.com", nil)
		writer := httptest.NewRecorder()
		writer.Body = &bytes.Buffer{}

		s.SubmitSyncCommitteeSignatures(writer, request)
		assert.Equal(t, http.StatusBadRequest, writer.Code)
		e := &httputil.DefaultJsonError{}
		require.NoError(t, json.Unmarshal(writer.Body.Bytes(), e))
		assert.Equal(t, http.StatusBadRequest, e.Code)
		assert.Equal(t, true, strings.Contains(e.Message, "No data submitted"))
	})
	t.Run("syncing", func(t *testing.T) {
		chainService := &blockchainmock.ChainService{State: st}
		s := &Server{
			HeadFetcher:           chainService,
			TimeFetcher:           chainService,
			OptimisticModeFetcher: chainService,
			SyncChecker:           &mockSync.Sync{IsSyncing: true},
		}

		var body bytes.Buffer
		_, err := body.WriteString(singleSyncCommitteeMsg)
		require.NoError(t, err)
		request := httptest.NewRequest(http.MethodPost, "http://example.com", &body)
		writer := httptest.NewRecorder()
		writer.Body = &bytes.Buffer{}

		s.SubmitSyncCommitteeSignatures(writer, request)
		assert.Equal(t, http.StatusServiceUnavailable, writer.Code)
		assert.Equal(t, true, strings.Contains(writer.Body.String(), "Beacon node is currently syncing"))
	})
}

func TestListBLSToExecutionChanges(t *testing.T) {
	change1 := &ethpbv1alpha1.SignedBLSToExecutionChange{
		Message: &ethpbv1alpha1.BLSToExecutionChange{
			ValidatorIndex:     1,
			FromBlsPubkey:      bytesutil.PadTo([]byte("pubkey1"), 48),
			ToExecutionAddress: bytesutil.PadTo([]byte("address1"), 20),
		},
		Signature: bytesutil.PadTo([]byte("signature1"), 96),
	}
	change2 := &ethpbv1alpha1.SignedBLSToExecutionChange{
		Message: &ethpbv1alpha1.BLSToExecutionChange{
			ValidatorIndex:     2,
			FromBlsPubkey:      bytesutil.PadTo([]byte("pubkey2"), 48),
			ToExecutionAddress: bytesutil.PadTo([]byte("address2"), 20),
		},
		Signature: bytesutil.PadTo([]byte("signature2"), 96),
	}

	s := &Server{
		BLSChangesPool: &blstoexecmock.PoolMock{Changes: []*ethpbv1alpha1.SignedBLSToExecutionChange{change1, change2}},
	}
	request := httptest.NewRequest(http.MethodGet, "http://foo.example/eth/v1/beacon/pool/bls_to_execution_changes", nil)
	writer := httptest.NewRecorder()
	writer.Body = &bytes.Buffer{}

	s.ListBLSToExecutionChanges(writer, request)
	assert.Equal(t, http.StatusOK, writer.Code)

	resp := &structs.BLSToExecutionChangesPoolResponse{}
	require.NoError(t, json.Unmarshal(writer.Body.Bytes(), resp))
	require.Equal(t, 2, len(resp.Data))
	assert.DeepEqual(t, structs.SignedBLSChangeFromConsensus(change1), resp.Data[0])
	assert.DeepEqual(t, structs.SignedBLSChangeFromConsensus(change2), resp.Data[1])
}

func TestSubmitSignedBLSToExecutionChanges_Ok(t *testing.T) {
	transition.SkipSlotCache.Disable()
	defer transition.SkipSlotCache.Enable()

	params.SetupTestConfigCleanup(t)
	c := params.BeaconConfig().Copy()
	// Required for correct committee size calculation.
	c.CapellaForkEpoch = c.BellatrixForkEpoch.Add(2)
	params.OverrideBeaconConfig(c)

	container := &ethpbv1alpha1.BeaconStateCapella{
		Fork: &ethpbv1alpha1.Fork{
			CurrentVersion:  params.BeaconConfig().GenesisForkVersion,
			PreviousVersion: params.BeaconConfig().GenesisForkVersion,
			Epoch:           params.BeaconConfig().CapellaForkEpoch,
		},
	}
	numValidators := 10
	validators := make([]*ethpbv1alpha1.Validator, numValidators)
	blsChanges := make([]*ethpbv1alpha1.BLSToExecutionChange, numValidators)
	container.Balances = make([]uint64, numValidators)
	privKeys := make([]common.SecretKey, numValidators)
	maxEffectiveBalance := params.BeaconConfig().MaxEffectiveBalance
	executionAddress := []byte{0x00, 0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x08, 0x09, 0x0a, 0x0b, 0x0c, 0x0d, 0x0e, 0x0f, 0x10, 0x11, 0x12, 0x13}

	for i := range validators {
		v := &ethpbv1alpha1.Validator{}
		v.EffectiveBalance = maxEffectiveBalance
		v.WithdrawableEpoch = params.BeaconConfig().FarFutureEpoch
		v.WithdrawalCredentials = make([]byte, 32)
		priv, err := bls.RandKey()
		require.NoError(t, err)
		privKeys[i] = priv
		pubkey := priv.PublicKey().Marshal()

		message := &ethpbv1alpha1.BLSToExecutionChange{
			ToExecutionAddress: executionAddress,
			ValidatorIndex:     primitives.ValidatorIndex(i),
			FromBlsPubkey:      pubkey,
		}

		hashFn := ssz.NewHasherFunc(hash.CustomSHA256Hasher())
		digest := hashFn.Hash(pubkey)
		digest[0] = params.BeaconConfig().BLSWithdrawalPrefixByte
		copy(v.WithdrawalCredentials, digest[:])
		validators[i] = v
		blsChanges[i] = message
	}
	container.Validators = validators
	slot, err := slots.EpochStart(params.BeaconConfig().CapellaForkEpoch)
	require.NoError(t, err)
	container.Slot = slot
	st, err := state_native.New(container)
	require.NoError(t, err)

	signedChanges := make([]*structs.SignedBLSToExecutionChange, numValidators)
	for i, message := range blsChanges {
		signature, err := signing.ComputeDomainAndSign(st, prysmtime.CurrentEpoch(st), message, params.BeaconConfig().DomainBLSToExecutionChange, privKeys[i])
		require.NoError(t, err)
		signed := &structs.SignedBLSToExecutionChange{
			Message:   structs.BLSChangeFromConsensus(message),
			Signature: hexutil.Encode(signature),
		}
		signedChanges[i] = signed
	}

	broadcaster := &p2pMock.MockBroadcaster{}
	chainService := &blockchainmock.ChainService{State: st}
	s := &Server{
		HeadFetcher:       chainService,
		ChainInfoFetcher:  chainService,
		AttestationsPool:  attestations.NewPool(),
		Broadcaster:       broadcaster,
		OperationNotifier: &blockchainmock.MockOperationNotifier{},
		BLSChangesPool:    blstoexec.NewPool(),
	}
	jsonBytes, err := json.Marshal(signedChanges)
	require.NoError(t, err)

	request := httptest.NewRequest(http.MethodPost, "http://foo.example/eth/v1/beacon/pool/bls_to_execution_changes", bytes.NewReader(jsonBytes))
	writer := httptest.NewRecorder()
	writer.Body = &bytes.Buffer{}
	s.SubmitBLSToExecutionChanges(writer, request)
	assert.Equal(t, http.StatusOK, writer.Code)
	require.Eventually(t, func() bool {
		return broadcaster.BroadcastCalled.Load() && len(broadcaster.BroadcastMessages) == numValidators
	}, time.Second, 10*time.Millisecond, "Broadcast should be called with all messages")

	poolChanges, err := s.BLSChangesPool.PendingBLSToExecChanges()
	require.Equal(t, len(poolChanges), len(signedChanges))
	require.NoError(t, err)
	for i, v1alphaChange := range poolChanges {
		sc, err := signedChanges[i].ToConsensus()
		require.NoError(t, err)
		require.DeepEqual(t, v1alphaChange, sc)
	}
}

func TestSubmitSignedBLSToExecutionChanges_Bellatrix(t *testing.T) {
	transition.SkipSlotCache.Disable()
	defer transition.SkipSlotCache.Enable()

	params.SetupTestConfigCleanup(t)
	c := params.BeaconConfig().Copy()
	// Required for correct committee size calculation.
	c.CapellaForkEpoch = c.BellatrixForkEpoch.Add(2)
	params.OverrideBeaconConfig(c)

	container := &ethpbv1alpha1.BeaconStateBellatrix{
		Fork: &ethpbv1alpha1.Fork{
			CurrentVersion:  params.BeaconConfig().BellatrixForkVersion,
			PreviousVersion: params.BeaconConfig().AltairForkVersion,
			Epoch:           params.BeaconConfig().BellatrixForkEpoch,
		},
	}
	numValidators := 10
	validators := make([]*ethpbv1alpha1.Validator, numValidators)
	blsChanges := make([]*ethpbv1alpha1.BLSToExecutionChange, numValidators)
	container.Balances = make([]uint64, numValidators)
	privKeys := make([]common.SecretKey, numValidators)
	maxEffectiveBalance := params.BeaconConfig().MaxEffectiveBalance
	executionAddress := []byte{0x00, 0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x08, 0x09, 0x0a, 0x0b, 0x0c, 0x0d, 0x0e, 0x0f, 0x10, 0x11, 0x12, 0x13}

	for i := range validators {
		v := &ethpbv1alpha1.Validator{}
		v.EffectiveBalance = maxEffectiveBalance
		v.WithdrawableEpoch = params.BeaconConfig().FarFutureEpoch
		v.WithdrawalCredentials = make([]byte, 32)
		priv, err := bls.RandKey()
		require.NoError(t, err)
		privKeys[i] = priv
		pubkey := priv.PublicKey().Marshal()

		message := &ethpbv1alpha1.BLSToExecutionChange{
			ToExecutionAddress: executionAddress,
			ValidatorIndex:     primitives.ValidatorIndex(i),
			FromBlsPubkey:      pubkey,
		}

		hashFn := ssz.NewHasherFunc(hash.CustomSHA256Hasher())
		digest := hashFn.Hash(pubkey)
		digest[0] = params.BeaconConfig().BLSWithdrawalPrefixByte
		copy(v.WithdrawalCredentials, digest[:])
		validators[i] = v
		blsChanges[i] = message
	}
	container.Validators = validators
	slot, err := slots.EpochStart(params.BeaconConfig().BellatrixForkEpoch)
	require.NoError(t, err)
	container.Slot = slot
	st, err := state_native.New(container)
	require.NoError(t, err)

	spc := &ethpbv1alpha1.BeaconStateCapella{
		Fork: &ethpbv1alpha1.Fork{
			CurrentVersion:  params.BeaconConfig().GenesisForkVersion,
			PreviousVersion: params.BeaconConfig().GenesisForkVersion,
			Epoch:           params.BeaconConfig().CapellaForkEpoch,
		},
	}
	slot, err = slots.EpochStart(params.BeaconConfig().CapellaForkEpoch)
	require.NoError(t, err)
	spc.Slot = slot

	stc, err := state_native.New(spc)
	require.NoError(t, err)

	signedChanges := make([]*structs.SignedBLSToExecutionChange, numValidators)
	for i, message := range blsChanges {
		signature, err := signing.ComputeDomainAndSign(stc, prysmtime.CurrentEpoch(stc), message, params.BeaconConfig().DomainBLSToExecutionChange, privKeys[i])
		require.NoError(t, err)

		signedChanges[i] = &structs.SignedBLSToExecutionChange{
			Message:   structs.BLSChangeFromConsensus(message),
			Signature: hexutil.Encode(signature),
		}
	}

	broadcaster := &p2pMock.MockBroadcaster{}
	chainService := &blockchainmock.ChainService{State: st}
	s := &Server{
		HeadFetcher:       chainService,
		ChainInfoFetcher:  chainService,
		AttestationsPool:  attestations.NewPool(),
		Broadcaster:       broadcaster,
		OperationNotifier: &blockchainmock.MockOperationNotifier{},
		BLSChangesPool:    blstoexec.NewPool(),
	}

	jsonBytes, err := json.Marshal(signedChanges)
	require.NoError(t, err)

	request := httptest.NewRequest(http.MethodPost, "http://foo.example/eth/v1/beacon/pool/bls_to_execution_changes", bytes.NewReader(jsonBytes))
	writer := httptest.NewRecorder()
	writer.Body = &bytes.Buffer{}

	s.SubmitBLSToExecutionChanges(writer, request)
	assert.Equal(t, http.StatusOK, writer.Code)
	// Check that we didn't broadcast the messages but did in fact fill in
	// the pool
	assert.Equal(t, false, broadcaster.BroadcastCalled.Load())

	poolChanges, err := s.BLSChangesPool.PendingBLSToExecChanges()
	require.Equal(t, len(poolChanges), len(signedChanges))
	require.NoError(t, err)
	for i, v1alphaChange := range poolChanges {
		sc, err := signedChanges[i].ToConsensus()
		require.NoError(t, err)
		require.DeepEqual(t, v1alphaChange, sc)
	}
}

func TestSubmitSignedBLSToExecutionChanges_Failures(t *testing.T) {
	transition.SkipSlotCache.Disable()
	defer transition.SkipSlotCache.Enable()

	params.SetupTestConfigCleanup(t)
	c := params.BeaconConfig().Copy()
	// Required for correct committee size calculation.
	c.CapellaForkEpoch = c.BellatrixForkEpoch.Add(2)
	params.OverrideBeaconConfig(c)

	container := &ethpbv1alpha1.BeaconStateCapella{
		Fork: &ethpbv1alpha1.Fork{
			CurrentVersion:  params.BeaconConfig().GenesisForkVersion,
			PreviousVersion: params.BeaconConfig().GenesisForkVersion,
			Epoch:           params.BeaconConfig().CapellaForkEpoch,
		},
	}
	numValidators := 10
	validators := make([]*ethpbv1alpha1.Validator, numValidators)
	blsChanges := make([]*ethpbv1alpha1.BLSToExecutionChange, numValidators)
	container.Balances = make([]uint64, numValidators)
	privKeys := make([]common.SecretKey, numValidators)
	maxEffectiveBalance := params.BeaconConfig().MaxEffectiveBalance
	executionAddress := []byte{0x00, 0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x08, 0x09, 0x0a, 0x0b, 0x0c, 0x0d, 0x0e, 0x0f, 0x10, 0x11, 0x12, 0x13}

	for i := range validators {
		v := &ethpbv1alpha1.Validator{}
		v.EffectiveBalance = maxEffectiveBalance
		v.WithdrawableEpoch = params.BeaconConfig().FarFutureEpoch
		v.WithdrawalCredentials = make([]byte, 32)
		priv, err := bls.RandKey()
		require.NoError(t, err)
		privKeys[i] = priv
		pubkey := priv.PublicKey().Marshal()

		message := &ethpbv1alpha1.BLSToExecutionChange{
			ToExecutionAddress: executionAddress,
			ValidatorIndex:     primitives.ValidatorIndex(i),
			FromBlsPubkey:      pubkey,
		}

		hashFn := ssz.NewHasherFunc(hash.CustomSHA256Hasher())
		digest := hashFn.Hash(pubkey)
		digest[0] = params.BeaconConfig().BLSWithdrawalPrefixByte
		copy(v.WithdrawalCredentials, digest[:])
		validators[i] = v
		blsChanges[i] = message
	}
	container.Validators = validators
	slot, err := slots.EpochStart(params.BeaconConfig().CapellaForkEpoch)
	require.NoError(t, err)
	container.Slot = slot
	st, err := state_native.New(container)
	require.NoError(t, err)

	signedChanges := make([]*structs.SignedBLSToExecutionChange, numValidators)
	for i, message := range blsChanges {
		signature, err := signing.ComputeDomainAndSign(st, prysmtime.CurrentEpoch(st), message, params.BeaconConfig().DomainBLSToExecutionChange, privKeys[i])
		require.NoError(t, err)
		if i == 1 {
			signature[0] = 0x00
		}
		signedChanges[i] = &structs.SignedBLSToExecutionChange{
			Message:   structs.BLSChangeFromConsensus(message),
			Signature: hexutil.Encode(signature),
		}
	}

	broadcaster := &p2pMock.MockBroadcaster{}
	chainService := &blockchainmock.ChainService{State: st}
	s := &Server{
		HeadFetcher:       chainService,
		ChainInfoFetcher:  chainService,
		AttestationsPool:  attestations.NewPool(),
		Broadcaster:       broadcaster,
		OperationNotifier: &blockchainmock.MockOperationNotifier{},
		BLSChangesPool:    blstoexec.NewPool(),
	}

	jsonBytes, err := json.Marshal(signedChanges)
	require.NoError(t, err)

	request := httptest.NewRequest(http.MethodPost, "http://foo.example/eth/v1/beacon/pool/bls_to_execution_changes", bytes.NewReader(jsonBytes))
	writer := httptest.NewRecorder()
	writer.Body = &bytes.Buffer{}

	s.SubmitBLSToExecutionChanges(writer, request)
	assert.Equal(t, http.StatusBadRequest, writer.Code)
	require.StringContains(t, "One or more messages failed validation", writer.Body.String())
	require.Eventually(t, func() bool {
		return broadcaster.BroadcastCalled.Load() && len(broadcaster.BroadcastMessages)+1 == numValidators
	}, time.Second, 10*time.Millisecond, "Broadcast should be called with expected messages")

	poolChanges, err := s.BLSChangesPool.PendingBLSToExecChanges()
	require.Equal(t, len(poolChanges)+1, len(signedChanges))
	require.NoError(t, err)
	require.DeepEqual(t, structs.SignedBLSChangeFromConsensus(poolChanges[0]), signedChanges[0])

	for i := 2; i < numValidators; i++ {
		require.DeepEqual(t, structs.SignedBLSChangeFromConsensus(poolChanges[i-1]), signedChanges[i])
	}
}

func TestGetAttesterSlashingsV2(t *testing.T) {
	slashing1PreElectra := &ethpbv1alpha1.AttesterSlashing{
		Attestation_1: &ethpbv1alpha1.IndexedAttestation{
			AttestingIndices: []uint64{1, 10},
			Data: &ethpbv1alpha1.AttestationData{
				Slot:            1,
				CommitteeIndex:  1,
				BeaconBlockRoot: bytesutil.PadTo([]byte("blockroot1"), 32),
				Source: &ethpbv1alpha1.Checkpoint{
					Epoch: 1,
					Root:  bytesutil.PadTo([]byte("sourceroot1"), 32),
				},
				Target: &ethpbv1alpha1.Checkpoint{
					Epoch: 10,
					Root:  bytesutil.PadTo([]byte("targetroot1"), 32),
				},
			},
			Signature: bytesutil.PadTo([]byte("signature1"), 96),
		},
		Attestation_2: &ethpbv1alpha1.IndexedAttestation{
			AttestingIndices: []uint64{2, 20},
			Data: &ethpbv1alpha1.AttestationData{
				Slot:            2,
				CommitteeIndex:  2,
				BeaconBlockRoot: bytesutil.PadTo([]byte("blockroot2"), 32),
				Source: &ethpbv1alpha1.Checkpoint{
					Epoch: 2,
					Root:  bytesutil.PadTo([]byte("sourceroot2"), 32),
				},
				Target: &ethpbv1alpha1.Checkpoint{
					Epoch: 20,
					Root:  bytesutil.PadTo([]byte("targetroot2"), 32),
				},
			},
			Signature: bytesutil.PadTo([]byte("signature2"), 96),
		},
	}
	slashing2PreElectra := &ethpbv1alpha1.AttesterSlashing{
		Attestation_1: &ethpbv1alpha1.IndexedAttestation{
			AttestingIndices: []uint64{3, 30},
			Data: &ethpbv1alpha1.AttestationData{
				Slot:            3,
				CommitteeIndex:  3,
				BeaconBlockRoot: bytesutil.PadTo([]byte("blockroot3"), 32),
				Source: &ethpbv1alpha1.Checkpoint{
					Epoch: 3,
					Root:  bytesutil.PadTo([]byte("sourceroot3"), 32),
				},
				Target: &ethpbv1alpha1.Checkpoint{
					Epoch: 30,
					Root:  bytesutil.PadTo([]byte("targetroot3"), 32),
				},
			},
			Signature: bytesutil.PadTo([]byte("signature3"), 96),
		},
		Attestation_2: &ethpbv1alpha1.IndexedAttestation{
			AttestingIndices: []uint64{4, 40},
			Data: &ethpbv1alpha1.AttestationData{
				Slot:            4,
				CommitteeIndex:  4,
				BeaconBlockRoot: bytesutil.PadTo([]byte("blockroot4"), 32),
				Source: &ethpbv1alpha1.Checkpoint{
					Epoch: 4,
					Root:  bytesutil.PadTo([]byte("sourceroot4"), 32),
				},
				Target: &ethpbv1alpha1.Checkpoint{
					Epoch: 40,
					Root:  bytesutil.PadTo([]byte("targetroot4"), 32),
				},
			},
			Signature: bytesutil.PadTo([]byte("signature4"), 96),
		},
	}
	slashingPostElectra := &ethpbv1alpha1.AttesterSlashingElectra{
		Attestation_1: &ethpbv1alpha1.IndexedAttestationElectra{
			AttestingIndices: []uint64{1, 10},
			Data: &ethpbv1alpha1.AttestationData{
				Slot:            1,
				CommitteeIndex:  1,
				BeaconBlockRoot: bytesutil.PadTo([]byte("blockroot1"), 32),
				Source: &ethpbv1alpha1.Checkpoint{
					Epoch: 1,
					Root:  bytesutil.PadTo([]byte("sourceroot1"), 32),
				},
				Target: &ethpbv1alpha1.Checkpoint{
					Epoch: 10,
					Root:  bytesutil.PadTo([]byte("targetroot1"), 32),
				},
			},
			Signature: bytesutil.PadTo([]byte("signature1"), 96),
		},
		Attestation_2: &ethpbv1alpha1.IndexedAttestationElectra{
			AttestingIndices: []uint64{2, 20},
			Data: &ethpbv1alpha1.AttestationData{
				Slot:            2,
				CommitteeIndex:  2,
				BeaconBlockRoot: bytesutil.PadTo([]byte("blockroot2"), 32),
				Source: &ethpbv1alpha1.Checkpoint{
					Epoch: 2,
					Root:  bytesutil.PadTo([]byte("sourceroot2"), 32),
				},
				Target: &ethpbv1alpha1.Checkpoint{
					Epoch: 20,
					Root:  bytesutil.PadTo([]byte("targetroot2"), 32),
				},
			},
			Signature: bytesutil.PadTo([]byte("signature2"), 96),
		},
	}

	t.Run("post-electra-ok-1-pre-slashing", func(t *testing.T) {
		bs, err := util.NewBeaconStateElectra()
		require.NoError(t, err)

		params.SetupTestConfigCleanup(t)
		config := params.BeaconConfig()

		slot := slots.UnsafeEpochStart(config.ElectraForkEpoch + 1)
		chainService := &blockchainmock.ChainService{State: bs, Slot: &slot}
		s := &Server{
			ChainInfoFetcher: chainService,
			TimeFetcher:      chainService,
			SlashingsPool:    &slashingsmock.PoolMock{PendingAttSlashings: []ethpbv1alpha1.AttSlashing{slashingPostElectra, slashing1PreElectra}},
		}

		request := httptest.NewRequest(http.MethodGet, "http://example.com/eth/v2/beacon/pool/attester_slashings", nil)
		writer := httptest.NewRecorder()
		writer.Body = &bytes.Buffer{}

		s.GetAttesterSlashingsV2(writer, request)
		require.Equal(t, http.StatusOK, writer.Code)
		resp := &structs.GetAttesterSlashingsResponse{}
		require.NoError(t, json.Unmarshal(writer.Body.Bytes(), resp))
		require.NotNil(t, resp)
		require.NotNil(t, resp.Data)
		assert.Equal(t, "electra", resp.Version)

		// Unmarshal resp.Data into a slice of slashings
		var slashings []*structs.AttesterSlashingElectra
		require.NoError(t, json.Unmarshal(resp.Data, &slashings))

		ss, err := structs.AttesterSlashingsElectraToConsensus(slashings)
		require.NoError(t, err)

		require.DeepEqual(t, slashingPostElectra, ss[0])
	})

	t.Run("post-electra-ok", func(t *testing.T) {
		bs, err := util.NewBeaconStateElectra()
		require.NoError(t, err)

		params.SetupTestConfigCleanup(t)
		config := params.BeaconConfig()

		slot := slots.UnsafeEpochStart(config.ElectraForkEpoch + 1)
		chainService := &blockchainmock.ChainService{State: bs, Slot: &slot}

		s := &Server{
			ChainInfoFetcher: chainService,
			TimeFetcher:      chainService,
			SlashingsPool:    &slashingsmock.PoolMock{PendingAttSlashings: []ethpbv1alpha1.AttSlashing{slashingPostElectra}},
		}

		request := httptest.NewRequest(http.MethodGet, "http://example.com/eth/v2/beacon/pool/attester_slashings", nil)
		writer := httptest.NewRecorder()
		writer.Body = &bytes.Buffer{}

		s.GetAttesterSlashingsV2(writer, request)
		require.Equal(t, http.StatusOK, writer.Code)
		resp := &structs.GetAttesterSlashingsResponse{}
		require.NoError(t, json.Unmarshal(writer.Body.Bytes(), resp))
		require.NotNil(t, resp)
		require.NotNil(t, resp.Data)
		assert.Equal(t, "electra", resp.Version)

		// Unmarshal resp.Data into a slice of slashings
		var slashings []*structs.AttesterSlashingElectra
		require.NoError(t, json.Unmarshal(resp.Data, &slashings))

		ss, err := structs.AttesterSlashingsElectraToConsensus(slashings)
		require.NoError(t, err)

		require.DeepEqual(t, slashingPostElectra, ss[0])
	})
	t.Run("pre-electra-ok", func(t *testing.T) {
		bs, err := util.NewBeaconState()
		require.NoError(t, err)
		slot := primitives.Slot(0)
		chainService := &blockchainmock.ChainService{State: bs, Slot: &slot}

		s := &Server{
			ChainInfoFetcher: chainService,
			TimeFetcher:      chainService,
			SlashingsPool:    &slashingsmock.PoolMock{PendingAttSlashings: []ethpbv1alpha1.AttSlashing{slashing1PreElectra, slashing2PreElectra}},
		}

		request := httptest.NewRequest(http.MethodGet, "http://example.com/eth/v2/beacon/pool/attester_slashings", nil)
		writer := httptest.NewRecorder()
		writer.Body = &bytes.Buffer{}

		s.GetAttesterSlashingsV2(writer, request)
		require.Equal(t, http.StatusOK, writer.Code)
		resp := &structs.GetAttesterSlashingsResponse{}
		require.NoError(t, json.Unmarshal(writer.Body.Bytes(), resp))
		require.NotNil(t, resp)
		require.NotNil(t, resp.Data)

		var slashings []*structs.AttesterSlashing
		require.NoError(t, json.Unmarshal(resp.Data, &slashings))

		ss, err := structs.AttesterSlashingsToConsensus(slashings)
		require.NoError(t, err)

		require.DeepEqual(t, slashing1PreElectra, ss[0])
		require.DeepEqual(t, slashing2PreElectra, ss[1])
	})
	t.Run("no-slashings", func(t *testing.T) {
		bs, err := util.NewBeaconStateElectra()
		require.NoError(t, err)

		params.SetupTestConfigCleanup(t)
		config := params.BeaconConfig()

		slot := slots.UnsafeEpochStart(config.ElectraForkEpoch + 1)
		chainService := &blockchainmock.ChainService{State: bs, Slot: &slot}
		s := &Server{
			ChainInfoFetcher: chainService,
			TimeFetcher:      chainService,
			SlashingsPool:    &slashingsmock.PoolMock{PendingAttSlashings: []ethpbv1alpha1.AttSlashing{}},
		}

		request := httptest.NewRequest(http.MethodGet, "http://example.com/eth/v2/beacon/pool/attester_slashings", nil)
		writer := httptest.NewRecorder()
		writer.Body = &bytes.Buffer{}

		s.GetAttesterSlashingsV2(writer, request)
		require.Equal(t, http.StatusOK, writer.Code)
		resp := &structs.GetAttesterSlashingsResponse{}
		require.NoError(t, json.Unmarshal(writer.Body.Bytes(), resp))
		require.NotNil(t, resp)
		require.NotNil(t, resp.Data)
		assert.Equal(t, "electra", resp.Version)

		// Unmarshal resp.Data into a slice of slashings
		var slashings []*structs.AttesterSlashingElectra
		require.NoError(t, json.Unmarshal(resp.Data, &slashings))
		require.NotNil(t, slashings)
		require.Equal(t, 0, len(slashings))

		t.Run("Post-Fulu", func(t *testing.T) {
			t.Run("post-fulu-ok", func(t *testing.T) {
				bs, err := util.NewBeaconStateFulu()
				require.NoError(t, err)

				params.SetupTestConfigCleanup(t)
				config := params.BeaconConfig()
				config.ElectraForkEpoch = 0
				config.FuluForkEpoch = 0
				config.GloasForkEpoch = config.FarFutureEpoch
				params.OverrideBeaconConfig(config)

				chainService := &blockchainmock.ChainService{State: bs}

				s := &Server{
					ChainInfoFetcher: chainService,
					TimeFetcher:      chainService,
					SlashingsPool:    &slashingsmock.PoolMock{PendingAttSlashings: []ethpbv1alpha1.AttSlashing{slashingPostElectra}},
				}

				request := httptest.NewRequest(http.MethodGet, "http://example.com/eth/v2/beacon/pool/attester_slashings", nil)
				writer := httptest.NewRecorder()
				writer.Body = &bytes.Buffer{}

				s.GetAttesterSlashingsV2(writer, request)
				require.Equal(t, http.StatusOK, writer.Code)
				resp := &structs.GetAttesterSlashingsResponse{}
				require.NoError(t, json.Unmarshal(writer.Body.Bytes(), resp))
				require.NotNil(t, resp)
				require.NotNil(t, resp.Data)
				assert.Equal(t, "fulu", resp.Version)

				// Unmarshal resp.Data into a slice of slashings
				var slashings []*structs.AttesterSlashingElectra
				require.NoError(t, json.Unmarshal(resp.Data, &slashings))

				ss, err := structs.AttesterSlashingsElectraToConsensus(slashings)
				require.NoError(t, err)

				require.DeepEqual(t, slashingPostElectra, ss[0])
			})
			t.Run("no-slashings", func(t *testing.T) {
				bs, err := util.NewBeaconStateFulu()
				require.NoError(t, err)

				params.SetupTestConfigCleanup(t)
				config := params.BeaconConfig()
				config.ElectraForkEpoch = 0
				config.FuluForkEpoch = 0
				config.GloasForkEpoch = config.FarFutureEpoch
				params.OverrideBeaconConfig(config)

				chainService := &blockchainmock.ChainService{State: bs}
				s := &Server{
					ChainInfoFetcher: chainService,
					TimeFetcher:      chainService,
					SlashingsPool:    &slashingsmock.PoolMock{PendingAttSlashings: []ethpbv1alpha1.AttSlashing{}},
				}

				request := httptest.NewRequest(http.MethodGet, "http://example.com/eth/v2/beacon/pool/attester_slashings", nil)
				writer := httptest.NewRecorder()
				writer.Body = &bytes.Buffer{}

				s.GetAttesterSlashingsV2(writer, request)
				require.Equal(t, http.StatusOK, writer.Code)
				resp := &structs.GetAttesterSlashingsResponse{}
				require.NoError(t, json.Unmarshal(writer.Body.Bytes(), resp))
				require.NotNil(t, resp)
				require.NotNil(t, resp.Data)
				assert.Equal(t, "fulu", resp.Version)

				// Unmarshal resp.Data into a slice of slashings
				var slashings []*structs.AttesterSlashingElectra
				require.NoError(t, json.Unmarshal(resp.Data, &slashings))
				require.NotNil(t, slashings)
				require.Equal(t, 0, len(slashings))
			})
		})
	})
}

func TestGetProposerSlashings(t *testing.T) {
	bs, err := util.NewBeaconState()
	require.NoError(t, err)
	slashing1 := &ethpbv1alpha1.ProposerSlashing{
		Header_1: &ethpbv1alpha1.SignedBeaconBlockHeader{
			Header: &ethpbv1alpha1.BeaconBlockHeader{
				Slot:          1,
				ProposerIndex: 1,
				ParentRoot:    bytesutil.PadTo([]byte("parentroot1"), 32),
				StateRoot:     bytesutil.PadTo([]byte("stateroot1"), 32),
				BodyRoot:      bytesutil.PadTo([]byte("bodyroot1"), 32),
			},
			Signature: bytesutil.PadTo([]byte("signature1"), 96),
		},
		Header_2: &ethpbv1alpha1.SignedBeaconBlockHeader{
			Header: &ethpbv1alpha1.BeaconBlockHeader{
				Slot:          2,
				ProposerIndex: 2,
				ParentRoot:    bytesutil.PadTo([]byte("parentroot2"), 32),
				StateRoot:     bytesutil.PadTo([]byte("stateroot2"), 32),
				BodyRoot:      bytesutil.PadTo([]byte("bodyroot2"), 32),
			},
			Signature: bytesutil.PadTo([]byte("signature2"), 96),
		},
	}
	slashing2 := &ethpbv1alpha1.ProposerSlashing{
		Header_1: &ethpbv1alpha1.SignedBeaconBlockHeader{
			Header: &ethpbv1alpha1.BeaconBlockHeader{
				Slot:          3,
				ProposerIndex: 3,
				ParentRoot:    bytesutil.PadTo([]byte("parentroot3"), 32),
				StateRoot:     bytesutil.PadTo([]byte("stateroot3"), 32),
				BodyRoot:      bytesutil.PadTo([]byte("bodyroot3"), 32),
			},
			Signature: bytesutil.PadTo([]byte("signature3"), 96),
		},
		Header_2: &ethpbv1alpha1.SignedBeaconBlockHeader{
			Header: &ethpbv1alpha1.BeaconBlockHeader{
				Slot:          4,
				ProposerIndex: 4,
				ParentRoot:    bytesutil.PadTo([]byte("parentroot4"), 32),
				StateRoot:     bytesutil.PadTo([]byte("stateroot4"), 32),
				BodyRoot:      bytesutil.PadTo([]byte("bodyroot4"), 32),
			},
			Signature: bytesutil.PadTo([]byte("signature4"), 96),
		},
	}

	s := &Server{
		ChainInfoFetcher: &blockchainmock.ChainService{State: bs},
		SlashingsPool:    &slashingsmock.PoolMock{PendingPropSlashings: []*ethpbv1alpha1.ProposerSlashing{slashing1, slashing2}},
	}

	request := httptest.NewRequest(http.MethodGet, "http://example.com/beacon/pool/attester_slashings", nil)
	writer := httptest.NewRecorder()
	writer.Body = &bytes.Buffer{}

	s.GetProposerSlashings(writer, request)
	require.Equal(t, http.StatusOK, writer.Code)
	resp := &structs.GetProposerSlashingsResponse{}
	require.NoError(t, json.Unmarshal(writer.Body.Bytes(), resp))
	require.NotNil(t, resp)
	require.NotNil(t, resp.Data)
	assert.Equal(t, 2, len(resp.Data))
}

func TestSubmitAttesterSlashingsV2(t *testing.T) {
	ctx := t.Context()

	transition.SkipSlotCache.Disable()
	defer transition.SkipSlotCache.Enable()

	attestationData1 := &ethpbv1alpha1.AttestationData{
		CommitteeIndex:  1,
		BeaconBlockRoot: bytesutil.PadTo([]byte("blockroot1"), 32),
		Source: &ethpbv1alpha1.Checkpoint{
			Epoch: 1,
			Root:  bytesutil.PadTo([]byte("sourceroot1"), 32),
		},
		Target: &ethpbv1alpha1.Checkpoint{
			Epoch: 10,
			Root:  bytesutil.PadTo([]byte("targetroot1"), 32),
		},
	}
	attestationData2 := &ethpbv1alpha1.AttestationData{
		CommitteeIndex:  1,
		BeaconBlockRoot: bytesutil.PadTo([]byte("blockroot2"), 32),
		Source: &ethpbv1alpha1.Checkpoint{
			Epoch: 1,
			Root:  bytesutil.PadTo([]byte("sourceroot2"), 32),
		},
		Target: &ethpbv1alpha1.Checkpoint{
			Epoch: 10,
			Root:  bytesutil.PadTo([]byte("targetroot2"), 32),
		},
	}

	t.Run("ok", func(t *testing.T) {
		attestationData1.Slot = 1
		attestationData2.Slot = 1
		electraSlashing := &ethpbv1alpha1.AttesterSlashingElectra{
			Attestation_1: &ethpbv1alpha1.IndexedAttestationElectra{
				AttestingIndices: []uint64{0},
				Data:             attestationData1,
				Signature:        make([]byte, 96),
			},
			Attestation_2: &ethpbv1alpha1.IndexedAttestationElectra{
				AttestingIndices: []uint64{0},
				Data:             attestationData2,
				Signature:        make([]byte, 96),
			},
		}

		_, keys, err := util.DeterministicDepositsAndKeys(1)
		require.NoError(t, err)
		validator := &ethpbv1alpha1.Validator{
			PublicKey: keys[0].PublicKey().Marshal(),
		}

		ebs, err := util.NewBeaconStateElectra(func(state *ethpbv1alpha1.BeaconStateElectra) error {
			state.Validators = []*ethpbv1alpha1.Validator{validator}
			return nil
		})
		require.NoError(t, err)

		for _, att := range []*ethpbv1alpha1.IndexedAttestationElectra{electraSlashing.Attestation_1, electraSlashing.Attestation_2} {
			sb, err := signing.ComputeDomainAndSign(ebs, att.Data.Target.Epoch, att.Data, params.BeaconConfig().DomainBeaconAttester, keys[0])
			require.NoError(t, err)
			sig, err := bls.SignatureFromBytes(sb)
			require.NoError(t, err)
			att.Signature = sig.Marshal()
		}

		chainmock := &blockchainmock.ChainService{State: ebs}
		broadcaster := &p2pMock.MockBroadcaster{}
		s := &Server{
			ChainInfoFetcher:  chainmock,
			TimeFetcher:       chainmock,
			SlashingsPool:     &slashingsmock.PoolMock{},
			Broadcaster:       broadcaster,
			OperationNotifier: chainmock.OperationNotifier(),
		}

		toSubmit := structs.AttesterSlashingsElectraFromConsensus([]*ethpbv1alpha1.AttesterSlashingElectra{electraSlashing})
		b, err := json.Marshal(toSubmit[0])
		require.NoError(t, err)
		var body bytes.Buffer
		_, err = body.Write(b)
		require.NoError(t, err)
		request := httptest.NewRequest(http.MethodPost, "http://example.com/beacon/pool/attester_electras", &body)
		request.Header.Set(api.VersionHeader, version.String(version.Electra))
		writer := httptest.NewRecorder()
		writer.Body = &bytes.Buffer{}

		s.SubmitAttesterSlashingsV2(writer, request)
		require.Equal(t, http.StatusOK, writer.Code)
		pendingSlashings := s.SlashingsPool.PendingAttesterSlashings(ctx, ebs, true)
		require.Equal(t, 1, len(pendingSlashings))
		require.Equal(t, 1, broadcaster.NumMessages())
		assert.DeepEqual(t, electraSlashing, pendingSlashings[0])
		assert.Equal(t, true, broadcaster.BroadcastCalled.Load())
		_, ok := broadcaster.BroadcastMessages[0].(*ethpbv1alpha1.AttesterSlashingElectra)
		assert.Equal(t, true, ok)
	})
	t.Run("across-fork", func(t *testing.T) {
		attestationData1.Slot = params.BeaconConfig().SlotsPerEpoch
		attestationData2.Slot = params.BeaconConfig().SlotsPerEpoch
		slashing := &ethpbv1alpha1.AttesterSlashingElectra{
			Attestation_1: &ethpbv1alpha1.IndexedAttestationElectra{
				AttestingIndices: []uint64{0},
				Data:             attestationData1,
				Signature:        make([]byte, 96),
			},
			Attestation_2: &ethpbv1alpha1.IndexedAttestationElectra{
				AttestingIndices: []uint64{0},
				Data:             attestationData2,
				Signature:        make([]byte, 96),
			},
		}

		params.SetupTestConfigCleanup(t)
		config := params.BeaconConfig()
		config.AltairForkEpoch = 1
		params.OverrideBeaconConfig(config)

		bs, keys := util.DeterministicGenesisState(t, 1)
		newBs := bs.Copy()
		newBs, err := transition.ProcessSlots(ctx, newBs, params.BeaconConfig().SlotsPerEpoch)
		require.NoError(t, err)

		for _, att := range []*ethpbv1alpha1.IndexedAttestationElectra{slashing.Attestation_1, slashing.Attestation_2} {
			sb, err := signing.ComputeDomainAndSign(newBs, att.Data.Target.Epoch, att.Data, params.BeaconConfig().DomainBeaconAttester, keys[0])
			require.NoError(t, err)
			sig, err := bls.SignatureFromBytes(sb)
			require.NoError(t, err)
			att.Signature = sig.Marshal()
		}

		broadcaster := &p2pMock.MockBroadcaster{}
		chainmock := &blockchainmock.ChainService{State: bs}
		s := &Server{
			ChainInfoFetcher:  chainmock,
			TimeFetcher:       chainmock,
			SlashingsPool:     &slashingsmock.PoolMock{},
			Broadcaster:       broadcaster,
			OperationNotifier: chainmock.OperationNotifier(),
		}

		toSubmit := structs.AttesterSlashingsElectraFromConsensus([]*ethpbv1alpha1.AttesterSlashingElectra{slashing})
		b, err := json.Marshal(toSubmit[0])
		require.NoError(t, err)
		var body bytes.Buffer
		_, err = body.Write(b)
		require.NoError(t, err)
		request := httptest.NewRequest(http.MethodPost, "http://example.com/beacon/pool/attester_slashings", &body)
		request.Header.Set(api.VersionHeader, version.String(version.Electra))
		writer := httptest.NewRecorder()
		writer.Body = &bytes.Buffer{}

		s.SubmitAttesterSlashingsV2(writer, request)
		require.Equal(t, http.StatusOK, writer.Code)
		pendingSlashings := s.SlashingsPool.PendingAttesterSlashings(ctx, bs, true)
		require.Equal(t, 1, len(pendingSlashings))
		assert.DeepEqual(t, slashing, pendingSlashings[0])
		require.Equal(t, 1, broadcaster.NumMessages())
		assert.Equal(t, true, broadcaster.BroadcastCalled.Load())
		_, ok := broadcaster.BroadcastMessages[0].(*ethpbv1alpha1.AttesterSlashingElectra)
		assert.Equal(t, true, ok)
	})
	t.Run("invalid-slashing", func(t *testing.T) {
		bs, err := util.NewBeaconStateElectra()
		require.NoError(t, err)

		broadcaster := &p2pMock.MockBroadcaster{}
		s := &Server{
			ChainInfoFetcher: &blockchainmock.ChainService{State: bs},
			TimeFetcher:      &blockchainmock.ChainService{},
			SlashingsPool:    &slashingsmock.PoolMock{},
			Broadcaster:      broadcaster,
		}

		var body bytes.Buffer
		_, err = body.WriteString(invalidAttesterSlashing)
		require.NoError(t, err)
		request := httptest.NewRequest(http.MethodPost, "http://example.com/beacon/pool/attester_slashings", &body)
		request.Header.Set(api.VersionHeader, version.String(version.Electra))
		writer := httptest.NewRecorder()
		writer.Body = &bytes.Buffer{}

		s.SubmitAttesterSlashingsV2(writer, request)
		require.Equal(t, http.StatusBadRequest, writer.Code)
		e := &httputil.DefaultJsonError{}
		require.NoError(t, json.Unmarshal(writer.Body.Bytes(), e))
		assert.Equal(t, http.StatusBadRequest, e.Code)
		assert.StringContains(t, "Invalid attester slashing", e.Message)
	})

	t.Run("missing-version-header", func(t *testing.T) {
		bs, err := util.NewBeaconStateElectra()
		require.NoError(t, err)

		broadcaster := &p2pMock.MockBroadcaster{}
		s := &Server{
			ChainInfoFetcher: &blockchainmock.ChainService{State: bs},
			TimeFetcher:      &blockchainmock.ChainService{},
			SlashingsPool:    &slashingsmock.PoolMock{},
			Broadcaster:      broadcaster,
		}

		var body bytes.Buffer
		_, err = body.WriteString(invalidAttesterSlashing)
		require.NoError(t, err)
		request := httptest.NewRequest(http.MethodPost, "http://example.com/beacon/pool/attester_slashings", &body)
		// Intentionally do not set api.VersionHeader to verify missing header handling.
		writer := httptest.NewRecorder()
		writer.Body = &bytes.Buffer{}

		s.SubmitAttesterSlashingsV2(writer, request)
		require.Equal(t, http.StatusBadRequest, writer.Code)
		e := &httputil.DefaultJsonError{}
		require.NoError(t, json.Unmarshal(writer.Body.Bytes(), e))
		assert.Equal(t, http.StatusBadRequest, e.Code)
		assert.StringContains(t, api.VersionHeader+" header is required", e.Message)
	})
	t.Run("disabled", func(t *testing.T) {
		resetCfg := features.InitWithReset(&features.Flags{RejectAttesterSlashings: true})
		defer resetCfg()
		params.SetupTestConfigCleanup(t)
		cfg := params.BeaconConfig()
		cfg.AttesterSlashingsDisabledEpoch = 1
		params.OverrideBeaconConfig(cfg)

		for _, tt := range []struct {
			slot primitives.Slot
			want string
		}{
			{slot: params.BeaconConfig().SlotsPerEpoch - 1, want: api.VersionHeader + " header is required"},
			{slot: params.BeaconConfig().SlotsPerEpoch, want: "Attester slashings are disabled"},
		} {
			s := &Server{TimeFetcher: &blockchainmock.ChainService{Slot: &tt.slot}}
			request := httptest.NewRequest(http.MethodPost, "http://example.com/beacon/pool/attester_slashings", &bytes.Buffer{})
			writer := httptest.NewRecorder()
			writer.Body = &bytes.Buffer{}

			s.SubmitAttesterSlashingsV2(writer, request)
			require.Equal(t, http.StatusBadRequest, writer.Code)
			e := &httputil.DefaultJsonError{}
			require.NoError(t, json.Unmarshal(writer.Body.Bytes(), e))
			assert.StringContains(t, tt.want, e.Message)
		}
	})
}

func TestSubmitProposerSlashing_InvalidSlashing(t *testing.T) {
	bs, err := util.NewBeaconState()
	require.NoError(t, err)

	broadcaster := &p2pMock.MockBroadcaster{}
	s := &Server{
		ChainInfoFetcher: &blockchainmock.ChainService{State: bs},
		SlashingsPool:    &slashingsmock.PoolMock{},
		Broadcaster:      broadcaster,
	}

	var body bytes.Buffer
	_, err = body.WriteString(invalidProposerSlashing)
	require.NoError(t, err)
	request := httptest.NewRequest(http.MethodPost, "http://example.com/beacon/pool/proposer_slashings", &body)
	writer := httptest.NewRecorder()
	writer.Body = &bytes.Buffer{}

	s.SubmitProposerSlashing(writer, request)
	require.Equal(t, http.StatusBadRequest, writer.Code)
	e := &httputil.DefaultJsonError{}
	require.NoError(t, json.Unmarshal(writer.Body.Bytes(), e))
	assert.Equal(t, http.StatusBadRequest, e.Code)
	assert.StringContains(t, "Invalid proposer slashing", e.Message)
}

var (
	singleAtt = `[
  {
    "aggregation_bits": "0x03",
    "signature": "0x8146f4397bfd8fd057ebbcd6a67327bdc7ed5fb650533edcb6377b650dea0b6da64c14ecd60846d5c0a0cd43893d6972092500f82c9d8a955e2b58c5ed3cbe885d84008ace6bd86ba9e23652f58e2ec207cec494c916063257abf285b9b15b15",
    "data": {
      "slot": "0",
      "index": "0",
      "beacon_block_root": "0xcf8e0d4e9587369b2301d0790347320302cc0943d5a1884560367e8208d920f2",
      "source": {
        "epoch": "0",
        "root": "0xcf8e0d4e9587369b2301d0790347320302cc0943d5a1884560367e8208d920f2"
      },
      "target": {
        "epoch": "0",
        "root": "0xcf8e0d4e9587369b2301d0790347320302cc0943d5a1884560367e8208d920f2"
      }
    }
  }
]`
	multipleAtts = `[
  {
    "aggregation_bits": "0x03",
    "signature": "0x8146f4397bfd8fd057ebbcd6a67327bdc7ed5fb650533edcb6377b650dea0b6da64c14ecd60846d5c0a0cd43893d6972092500f82c9d8a955e2b58c5ed3cbe885d84008ace6bd86ba9e23652f58e2ec207cec494c916063257abf285b9b15b15",
    "data": {
      "slot": "0",
      "index": "0",
      "beacon_block_root": "0xcf8e0d4e9587369b2301d0790347320302cc0943d5a1884560367e8208d920f2",
      "source": {
        "epoch": "0",
        "root": "0x736f75726365726f6f7431000000000000000000000000000000000000000000"
      },
      "target": {
        "epoch": "0",
        "root": "0x746172676574726f6f7431000000000000000000000000000000000000000000"
      }
    }
  },
  {
    "aggregation_bits": "0x03",
    "signature": "0x8146f4397bfd8fd057ebbcd6a67327bdc7ed5fb650533edcb6377b650dea0b6da64c14ecd60846d5c0a0cd43893d6972092500f82c9d8a955e2b58c5ed3cbe885d84008ace6bd86ba9e23652f58e2ec207cec494c916063257abf285b9b15b15",
    "data": {
      "slot": "0",
      "index": "0",
      "beacon_block_root": "0xcf8e0d4e9587369b2301d0790347320302cc0943d5a1884560367e8208d920f2",
      "source": {
        "epoch": "0",
        "root": "0x736f75726365726f6f7431000000000000000000000000000000000000000000"
      },
      "target": {
        "epoch": "0",
        "root": "0x746172676574726f6f7432000000000000000000000000000000000000000000"
      }
    }
  }
]`
	// signature is invalid
	invalidAtt = `[
  {
    "aggregation_bits": "0x03",
    "signature": "0x000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000",
    "data": {
      "slot": "0",
      "index": "0",
      "beacon_block_root": "0xcf8e0d4e9587369b2301d0790347320302cc0943d5a1884560367e8208d920f2",
      "source": {
        "epoch": "0",
        "root": "0xcf8e0d4e9587369b2301d0790347320302cc0943d5a1884560367e8208d920f2"
      },
      "target": {
        "epoch": "0",
        "root": "0xcf8e0d4e9587369b2301d0790347320302cc0943d5a1884560367e8208d920f2"
      }
    }
  }
]`
	singleAttElectra = `[
  {
    "committee_index": "0",
	"attester_index": "1",
    "signature": "0x8146f4397bfd8fd057ebbcd6a67327bdc7ed5fb650533edcb6377b650dea0b6da64c14ecd60846d5c0a0cd43893d6972092500f82c9d8a955e2b58c5ed3cbe885d84008ace6bd86ba9e23652f58e2ec207cec494c916063257abf285b9b15b15",
    "data": {
      "slot": "0",
      "index": "0",
      "beacon_block_root": "0xcf8e0d4e9587369b2301d0790347320302cc0943d5a1884560367e8208d920f2",
      "source": {
        "epoch": "0",
        "root": "0xcf8e0d4e9587369b2301d0790347320302cc0943d5a1884560367e8208d920f2"
      },
      "target": {
        "epoch": "0",
        "root": "0xcf8e0d4e9587369b2301d0790347320302cc0943d5a1884560367e8208d920f2"
      }
    }
  }
]`
	gloasAttIndex2 = `[
  {
    "committee_index": "0",
	"attester_index": "1",
    "signature": "0x8146f4397bfd8fd057ebbcd6a67327bdc7ed5fb650533edcb6377b650dea0b6da64c14ecd60846d5c0a0cd43893d6972092500f82c9d8a955e2b58c5ed3cbe885d84008ace6bd86ba9e23652f58e2ec207cec494c916063257abf285b9b15b15",
    "data": {
      "slot": "0",
      "index": "2",
      "beacon_block_root": "0xcf8e0d4e9587369b2301d0790347320302cc0943d5a1884560367e8208d920f2",
      "source": {
        "epoch": "0",
        "root": "0xcf8e0d4e9587369b2301d0790347320302cc0943d5a1884560367e8208d920f2"
      },
      "target": {
        "epoch": "0",
        "root": "0xcf8e0d4e9587369b2301d0790347320302cc0943d5a1884560367e8208d920f2"
      }
    }
  }
]`
	gloasAttSameSlotIndex1 = `[
  {
    "committee_index": "0",
	"attester_index": "1",
    "signature": "0x8146f4397bfd8fd057ebbcd6a67327bdc7ed5fb650533edcb6377b650dea0b6da64c14ecd60846d5c0a0cd43893d6972092500f82c9d8a955e2b58c5ed3cbe885d84008ace6bd86ba9e23652f58e2ec207cec494c916063257abf285b9b15b15",
    "data": {
      "slot": "0",
      "index": "1",
      "beacon_block_root": "0xcf8e0d4e9587369b2301d0790347320302cc0943d5a1884560367e8208d920f2",
      "source": {
        "epoch": "0",
        "root": "0xcf8e0d4e9587369b2301d0790347320302cc0943d5a1884560367e8208d920f2"
      },
      "target": {
        "epoch": "0",
        "root": "0xcf8e0d4e9587369b2301d0790347320302cc0943d5a1884560367e8208d920f2"
      }
    }
  }
]`
	invalidAttElectra = `[
  {
    "committee_index": "0",
	"attester_index": "0",
	"signature": "0x000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000",
    "data": {
      "slot": "0",
      "index": "0",
      "beacon_block_root": "0xcf8e0d4e9587369b2301d0790347320302cc0943d5a1884560367e8208d920f2",
      "source": {
        "epoch": "0",
        "root": "0xcf8e0d4e9587369b2301d0790347320302cc0943d5a1884560367e8208d920f2"
      },
      "target": {
        "epoch": "0",
        "root": "0xcf8e0d4e9587369b2301d0790347320302cc0943d5a1884560367e8208d920f2"
      }
    }
  }
]`
	exit1 = `{
  "message": {
    "epoch": "0",
    "validator_index": "0"
  },
  "signature": "0xaf20377dabe56887f72273806ea7f3bab3df464fe0178b2ec9bb83d891bf038671c222e2fa7fc0b3e83a0a86ecf235f6104f8130d9e3177cdf5391953fcebb9676f906f4e366b95cb4d734f48f7fc0f116c643519a58a3bb1f7501a1f64b87d2"
}`
	exit2 = fmt.Sprintf(`{
  "message": {
    "epoch": "%d",
    "validator_index": "0"
  },
  "signature": "0xa430330829331089c4381427217231c32c26ac551de410961002491257b1ef50c3d49a89fc920ac2f12f0a27a95ab9b811e49f04cb08020ff7dbe03bdb479f85614608c4e5d0108052497f4ae0148c0c2ef79c05adeaf74e6c003455f2cc5716"
}`, params.BeaconConfig().ShardCommitteePeriod+1)
	// epoch is invalid
	invalidExit1 = `{
  "message": {
    "epoch": "foo",
    "validator_index": "0"
  },
  "signature": "0xaf20377dabe56887f72273806ea7f3bab3df464fe0178b2ec9bb83d891bf038671c222e2fa7fc0b3e83a0a86ecf235f6104f8130d9e3177cdf5391953fcebb9676f906f4e366b95cb4d734f48f7fc0f116c643519a58a3bb1f7501a1f64b87d2"
}`
	// signature is wrong
	invalidExit2 = `{
  "message": {
    "epoch": "0",
    "validator_index": "0"
  },
  "signature": "0xa430330829331089c4381427217231c32c26ac551de410961002491257b1ef50c3d49a89fc920ac2f12f0a27a95ab9b811e49f04cb08020ff7dbe03bdb479f85614608c4e5d0108052497f4ae0148c0c2ef79c05adeaf74e6c003455f2cc5716"
}`
	// non-existing validator index
	invalidExit3 = `{
  "message": {
    "epoch": "0",
    "validator_index": "99"
  },
  "signature": "0xa430330829331089c4381427217231c32c26ac551de410961002491257b1ef50c3d49a89fc920ac2f12f0a27a95ab9b811e49f04cb08020ff7dbe03bdb479f85614608c4e5d0108052497f4ae0148c0c2ef79c05adeaf74e6c003455f2cc5716"
}`
	singleSyncCommitteeMsg = `[
  {
    "slot": "1",
    "beacon_block_root": "0xbacd20f09da907734434f052bd4c9503aa16bab1960e89ea20610d08d064481c",
    "validator_index": "1",
    "signature": "0xb591bd4ca7d745b6e027879645d7c014fecb8c58631af070f7607acc0c1c948a5102a33267f0e4ba41a85b254b07df91185274375b2e6436e37e81d2fd46cb3751f5a6c86efb7499c1796c0c17e122a54ac067bb0f5ff41f3241659cceb0c21c"
  }
]`
	// signature is invalid
	invalidSyncCommitteeMsg = `[
  {
    "slot": "1",
    "beacon_block_root": "0xcf8e0d4e9587369b2301d0790347320302cc0943d5a1884560367e8208d920f2",
    "validator_index": "1",
    "signature": "foo"
  },
  {
	"slot": "1121",
	"beacon_block_root": "0xcf8e0d4e9587369b2301d0790347320302cc0943d5a1884560367e8208d920f2",
	"validator_index": "1",
	"signature": "0x1b66ac1fb663c9bc59509846d6ec05345bd908eda73e670af888da41af171505cc411d61252fb6cb3fa0017b679f8bb2305b26a285fa2737f175668d0dff91cc1b66ac1fb663c9bc59509846d6ec05345bd908eda73e670af888da41af171505"
  },
  {
	"slot": "1121",
	"beacon_block_root": "0xcf8e0d4e9587369b2301d0790347320302cc0943d5a1884560367e8208d920f2",
	"validator_index": "2",
	"signature": "0x1b66ac1fb663c9bc59509846d6ec05345bd908eda73e670af888da41af171505cc411d61252fb6cb3fa0017b679f8bb2305b26a285fa2737f175668d0dff91cc1b66ac1fb663c9bc59509846d6ec05345bd908eda73e670af888da41af171505"
  }
]`
	// signatures are invalid
	invalidAttesterSlashing = `{
  "attestation_1": {
    "attesting_indices": [
      "1"
    ],
    "signature": "0x1b66ac1fb663c9bc59509846d6ec05345bd908eda73e670af888da41af171505cc411d61252fb6cb3fa0017b679f8bb2305b26a285fa2737f175668d0dff91cc1b66ac1fb663c9bc59509846d6ec05345bd908eda73e670af888da41af171505",
    "data": {
      "slot": "1",
      "index": "1",
      "beacon_block_root": "0xcf8e0d4e9587369b2301d0790347320302cc0943d5a1884560367e8208d920f2",
      "source": {
        "epoch": "1",
        "root": "0xcf8e0d4e9587369b2301d0790347320302cc0943d5a1884560367e8208d920f2"
      },
      "target": {
        "epoch": "1",
        "root": "0xcf8e0d4e9587369b2301d0790347320302cc0943d5a1884560367e8208d920f2"
      }
    }
  },
  "attestation_2": {
    "attesting_indices": [
      "1"
    ],
    "signature": "0x1b66ac1fb663c9bc59509846d6ec05345bd908eda73e670af888da41af171505cc411d61252fb6cb3fa0017b679f8bb2305b26a285fa2737f175668d0dff91cc1b66ac1fb663c9bc59509846d6ec05345bd908eda73e670af888da41af171505",
    "data": {
      "slot": "1",
      "index": "1",
      "beacon_block_root": "0xcf8e0d4e9587369b2301d0790347320302cc0943d5a1884560367e8208d920f2",
      "source": {
        "epoch": "1",
        "root": "0xcf8e0d4e9587369b2301d0790347320302cc0943d5a1884560367e8208d920f2"
      },
      "target": {
        "epoch": "1",
        "root": "0xcf8e0d4e9587369b2301d0790347320302cc0943d5a1884560367e8208d920f2"
      }
    }
  }
}`
	// signatures are invalid
	invalidProposerSlashing = `{
  "signed_header_1": {
    "message": {
      "slot": "1",
      "proposer_index": "1",
      "parent_root": "0xcf8e0d4e9587369b2301d0790347320302cc0943d5a1884560367e8208d920f2",
      "state_root": "0xcf8e0d4e9587369b2301d0790347320302cc0943d5a1884560367e8208d920f2",
      "body_root": "0xcf8e0d4e9587369b2301d0790347320302cc0943d5a1884560367e8208d920f2"
    },
    "signature": "0x1b66ac1fb663c9bc59509846d6ec05345bd908eda73e670af888da41af171505cc411d61252fb6cb3fa0017b679f8bb2305b26a285fa2737f175668d0dff91cc1b66ac1fb663c9bc59509846d6ec05345bd908eda73e670af888da41af171505"
  },
  "signed_header_2": {
    "message": {
      "slot": "1",
      "proposer_index": "1",
      "parent_root": "0xcf8e0d4e9587369b2301d0790347320302cc0943d5a1884560367e8208d920f2",
      "state_root": "0xcf8e0d4e9587369b2301d0790347320302cc0943d5a1884560367e8208d920f2",
      "body_root": "0xcf8e0d4e9587369b2301d0790347320302cc0943d5a1884560367e8208d920f2"
    },
    "signature": "0x1b66ac1fb663c9bc59509846d6ec05345bd908eda73e670af888da41af171505cc411d61252fb6cb3fa0017b679f8bb2305b26a285fa2737f175668d0dff91cc1b66ac1fb663c9bc59509846d6ec05345bd908eda73e670af888da41af171505"
  }
}`
)

func TestSubmitPayloadAttestations(t *testing.T) {
	t.Run("pre-gloas fork returns error", func(t *testing.T) {
		params.SetupTestConfigCleanup(t)
		cfg := params.BeaconConfig().Copy()
		cfg.GloasForkEpoch = 100
		params.OverrideBeaconConfig(cfg)

		slot := primitives.Slot(0)
		chainService := &blockchainmock.ChainService{Slot: &slot}
		s := &Server{
			TimeFetcher: chainService,
		}

		request := httptest.NewRequest(http.MethodPost, "http://example.com", nil)
		writer := httptest.NewRecorder()
		writer.Body = &bytes.Buffer{}

		s.SubmitPayloadAttestations(writer, request)
		assert.Equal(t, http.StatusBadRequest, writer.Code)
		assert.StringContains(t, "Gloas fork", writer.Body.String())
	})
	t.Run("no version header", func(t *testing.T) {
		params.SetupTestConfigCleanup(t)
		cfg := params.BeaconConfig().Copy()
		cfg.GloasForkEpoch = 0
		params.OverrideBeaconConfig(cfg)

		slot := primitives.Slot(0)
		chainService := &blockchainmock.ChainService{Slot: &slot}
		s := &Server{
			SyncChecker:           &mockSync.Sync{IsSyncing: false},
			HeadFetcher:           chainService,
			TimeFetcher:           chainService,
			OptimisticModeFetcher: chainService,
		}

		request := httptest.NewRequest(http.MethodPost, "http://example.com", nil)
		writer := httptest.NewRecorder()
		writer.Body = &bytes.Buffer{}

		s.SubmitPayloadAttestations(writer, request)
		assert.Equal(t, http.StatusBadRequest, writer.Code)
		assert.StringContains(t, "Eth-Consensus-Version", writer.Body.String())
	})
	t.Run("ok", func(t *testing.T) {
		params.SetupTestConfigCleanup(t)
		cfg := params.BeaconConfig().Copy()
		cfg.GloasForkEpoch = 0
		params.OverrideBeaconConfig(cfg)

		slot := primitives.Slot(0)
		st, keys := util.DeterministicGenesisStateGloas(t, 64)
		ptc, err := st.PayloadCommitteeReadOnly(slot)
		require.NoError(t, err)
		require.NotEqual(t, 0, len(ptc))

		data := &ethpbv1alpha1.PayloadAttestationData{
			BeaconBlockRoot:   bytesutil.PadTo([]byte("root"), 32),
			Slot:              slot,
			PayloadPresent:    true,
			BlobDataAvailable: true,
		}
		sig := signPayloadAttestationForTest(t, st, data, keys[ptc[0]])

		chainService := &blockchainmock.ChainService{Slot: &slot, State: st}
		receiver := &recordingPayloadAttestationReceiver{ChainService: chainService}
		broadcaster := &p2pMock.MockBroadcaster{}
		pool := &payloadattestationmock.PoolMock{}
		s := &Server{
			SyncChecker:                &mockSync.Sync{IsSyncing: false},
			HeadFetcher:                chainService,
			TimeFetcher:                chainService,
			OptimisticModeFetcher:      chainService,
			Broadcaster:                broadcaster,
			PayloadAttestationPool:     pool,
			PayloadAttestationReceiver: receiver,
			OperationNotifier:          &blockchainmock.MockOperationNotifier{},
		}

		body := fmt.Sprintf(`[{
			"validator_index": "%d",
			"data": {
				"beacon_block_root": "0x%x",
				"slot": "0",
				"payload_present": true,
				"blob_data_available": true
			},
			"signature": "0x%x"
		}]`, ptc[0], data.BeaconBlockRoot, sig)
		request := httptest.NewRequest(http.MethodPost, "http://example.com", strings.NewReader(body))
		request.Header.Set(api.VersionHeader, "gloas")
		writer := httptest.NewRecorder()
		writer.Body = &bytes.Buffer{}

		s.SubmitPayloadAttestations(writer, request)
		assert.Equal(t, http.StatusOK, writer.Code)
		assert.Equal(t, 1, len(pool.Attestations))
		assert.Equal(t, true, broadcaster.BroadcastCalled.Load())
		assert.Equal(t, true, receiver.received)
	})
	t.Run("invalid signature", func(t *testing.T) {
		params.SetupTestConfigCleanup(t)
		cfg := params.BeaconConfig().Copy()
		cfg.GloasForkEpoch = 0
		params.OverrideBeaconConfig(cfg)

		slot := primitives.Slot(0)
		st, _ := util.DeterministicGenesisStateGloas(t, 64)
		ptc, err := st.PayloadCommitteeReadOnly(slot)
		require.NoError(t, err)
		require.NotEqual(t, 0, len(ptc))

		data := &ethpbv1alpha1.PayloadAttestationData{
			BeaconBlockRoot:   bytesutil.PadTo([]byte("root"), 32),
			Slot:              slot,
			PayloadPresent:    true,
			BlobDataAvailable: true,
		}
		wrongKey, err := bls.RandKey()
		require.NoError(t, err)
		sig := signPayloadAttestationForTest(t, st, data, wrongKey)

		chainService := &blockchainmock.ChainService{Slot: &slot, State: st}
		receiver := &recordingPayloadAttestationReceiver{ChainService: chainService}
		broadcaster := &p2pMock.MockBroadcaster{}
		pool := &payloadattestationmock.PoolMock{}
		notifier := &blockchainmock.MockOperationNotifier{}
		events := make(chan *feed.Event, 1)
		sub := notifier.OperationFeed().Subscribe(events)
		defer sub.Unsubscribe()
		s := &Server{
			SyncChecker:                &mockSync.Sync{IsSyncing: false},
			HeadFetcher:                chainService,
			TimeFetcher:                chainService,
			OptimisticModeFetcher:      chainService,
			Broadcaster:                broadcaster,
			PayloadAttestationPool:     pool,
			PayloadAttestationReceiver: receiver,
			OperationNotifier:          notifier,
		}

		body := fmt.Sprintf(`[{
			"validator_index": "%d",
			"data": {
				"beacon_block_root": "0x%x",
				"slot": "0",
				"payload_present": true,
				"blob_data_available": true
			},
			"signature": "0x%x"
		}]`, ptc[0], data.BeaconBlockRoot, sig)
		request := httptest.NewRequest(http.MethodPost, "http://example.com", strings.NewReader(body))
		request.Header.Set(api.VersionHeader, "gloas")
		writer := httptest.NewRecorder()

		s.SubmitPayloadAttestations(writer, request)
		assert.Equal(t, http.StatusBadRequest, writer.Code)
		assert.StringContains(t, "signature did not verify", writer.Body.String())
		assert.Equal(t, 0, len(pool.Attestations))
		assert.Equal(t, false, broadcaster.BroadcastCalled.Load())
		assert.Equal(t, false, receiver.received)
		assert.Equal(t, 0, len(events))
	})
	t.Run("invalid body", func(t *testing.T) {
		params.SetupTestConfigCleanup(t)
		cfg := params.BeaconConfig().Copy()
		cfg.GloasForkEpoch = 0
		params.OverrideBeaconConfig(cfg)

		slot := primitives.Slot(1)
		chainService := &blockchainmock.ChainService{Slot: &slot}
		s := &Server{
			SyncChecker:           &mockSync.Sync{IsSyncing: false},
			HeadFetcher:           chainService,
			TimeFetcher:           chainService,
			OptimisticModeFetcher: chainService,
		}

		request := httptest.NewRequest(http.MethodPost, "http://example.com", strings.NewReader("invalid"))
		request.Header.Set(api.VersionHeader, "gloas")
		writer := httptest.NewRecorder()
		writer.Body = &bytes.Buffer{}

		s.SubmitPayloadAttestations(writer, request)
		assert.Equal(t, http.StatusBadRequest, writer.Code)
	})
	t.Run("empty body", func(t *testing.T) {
		params.SetupTestConfigCleanup(t)
		cfg := params.BeaconConfig().Copy()
		cfg.GloasForkEpoch = 0
		params.OverrideBeaconConfig(cfg)

		slot := primitives.Slot(1)
		chainService := &blockchainmock.ChainService{Slot: &slot}
		s := &Server{
			SyncChecker:           &mockSync.Sync{IsSyncing: false},
			HeadFetcher:           chainService,
			TimeFetcher:           chainService,
			OptimisticModeFetcher: chainService,
		}

		request := httptest.NewRequest(http.MethodPost, "http://example.com", strings.NewReader(""))
		request.Header.Set(api.VersionHeader, "gloas")
		writer := httptest.NewRecorder()
		writer.Body = &bytes.Buffer{}

		s.SubmitPayloadAttestations(writer, request)
		assert.Equal(t, http.StatusBadRequest, writer.Code)
		assert.StringContains(t, "No data submitted", writer.Body.String())
	})
	t.Run("ssz ok", func(t *testing.T) {
		params.SetupTestConfigCleanup(t)
		cfg := params.BeaconConfig().Copy()
		cfg.GloasForkEpoch = 0
		params.OverrideBeaconConfig(cfg)

		slot := primitives.Slot(0)
		st, keys := util.DeterministicGenesisStateGloas(t, 64)
		ptc, err := st.PayloadCommitteeReadOnly(slot)
		require.NoError(t, err)
		require.NotEqual(t, 0, len(ptc))

		chainService := &blockchainmock.ChainService{Slot: &slot, State: st}
		broadcaster := &p2pMock.MockBroadcaster{}
		pool := &payloadattestationmock.PoolMock{}
		s := &Server{
			SyncChecker:                &mockSync.Sync{IsSyncing: false},
			HeadFetcher:                chainService,
			TimeFetcher:                chainService,
			OptimisticModeFetcher:      chainService,
			Broadcaster:                broadcaster,
			PayloadAttestationPool:     pool,
			PayloadAttestationReceiver: chainService,
			OperationNotifier:          &blockchainmock.MockOperationNotifier{},
		}

		msg := &ethpbv1alpha1.PayloadAttestationMessage{
			ValidatorIndex: ptc[0],
			Data: &ethpbv1alpha1.PayloadAttestationData{
				BeaconBlockRoot:   bytesutil.PadTo([]byte("root"), 32),
				Slot:              0,
				PayloadPresent:    true,
				BlobDataAvailable: true,
			},
		}
		msg.Signature = signPayloadAttestationForTest(t, st, msg.Data, keys[ptc[0]])
		body, err := msg.MarshalSSZ()
		require.NoError(t, err)

		request := httptest.NewRequest(http.MethodPost, "http://example.com", bytes.NewReader(body))
		request.Header.Set(api.VersionHeader, "gloas")
		request.Header.Set("Content-Type", api.OctetStreamMediaType)
		writer := httptest.NewRecorder()
		writer.Body = &bytes.Buffer{}

		s.SubmitPayloadAttestations(writer, request)
		assert.Equal(t, http.StatusOK, writer.Code)
		assert.Equal(t, 1, len(pool.Attestations))
		assert.Equal(t, true, broadcaster.BroadcastCalled.Load())
	})
	t.Run("ssz invalid size", func(t *testing.T) {
		params.SetupTestConfigCleanup(t)
		cfg := params.BeaconConfig().Copy()
		cfg.GloasForkEpoch = 0
		params.OverrideBeaconConfig(cfg)

		slot := primitives.Slot(0)
		chainService := &blockchainmock.ChainService{Slot: &slot}
		s := &Server{
			SyncChecker:           &mockSync.Sync{IsSyncing: false},
			HeadFetcher:           chainService,
			TimeFetcher:           chainService,
			OptimisticModeFetcher: chainService,
		}

		// Body length not a multiple of PayloadAttestationMessage SSZ size (146).
		request := httptest.NewRequest(http.MethodPost, "http://example.com", bytes.NewReader([]byte{0x01, 0x02, 0x03}))
		request.Header.Set(api.VersionHeader, "gloas")
		request.Header.Set("Content-Type", api.OctetStreamMediaType)
		writer := httptest.NewRecorder()
		writer.Body = &bytes.Buffer{}

		s.SubmitPayloadAttestations(writer, request)
		assert.Equal(t, http.StatusBadRequest, writer.Code)
		assert.StringContains(t, "invalid SSZ list size", writer.Body.String())
	})
}

func TestListPayloadAttestations(t *testing.T) {
	t.Run("pre-gloas fork returns error", func(t *testing.T) {
		params.SetupTestConfigCleanup(t)
		cfg := params.BeaconConfig().Copy()
		cfg.GloasForkEpoch = 100
		params.OverrideBeaconConfig(cfg)

		slot := primitives.Slot(0)
		chainService := &blockchainmock.ChainService{Slot: &slot}
		s := &Server{
			TimeFetcher: chainService,
		}

		request := httptest.NewRequest(http.MethodGet, "http://example.com", nil)
		writer := httptest.NewRecorder()
		writer.Body = &bytes.Buffer{}

		s.ListPayloadAttestations(writer, request)
		assert.Equal(t, http.StatusBadRequest, writer.Code)
		assert.StringContains(t, "Gloas fork", writer.Body.String())
	})
	t.Run("empty pool", func(t *testing.T) {
		params.SetupTestConfigCleanup(t)
		cfg := params.BeaconConfig().Copy()
		cfg.GloasForkEpoch = 0
		params.OverrideBeaconConfig(cfg)

		slot := primitives.Slot(0)
		chainService := &blockchainmock.ChainService{Slot: &slot}
		pool := &payloadattestationmock.PoolMock{}
		s := &Server{
			TimeFetcher:            chainService,
			PayloadAttestationPool: pool,
		}

		request := httptest.NewRequest(http.MethodGet, "http://example.com?slot=0", nil)
		writer := httptest.NewRecorder()
		writer.Body = &bytes.Buffer{}

		s.ListPayloadAttestations(writer, request)
		assert.Equal(t, http.StatusOK, writer.Code)

		resp := &structs.GetPoolPayloadAttestationsResponse{}
		require.NoError(t, json.Unmarshal(writer.Body.Bytes(), resp))
		assert.Equal(t, 0, len(resp.Data))

		// Verify data serializes as [] not null.
		var raw map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(writer.Body.Bytes(), &raw))
		assert.Equal(t, "[]", string(raw["data"]))
	})
	t.Run("returns attestations", func(t *testing.T) {
		params.SetupTestConfigCleanup(t)
		cfg := params.BeaconConfig().Copy()
		cfg.GloasForkEpoch = 0
		params.OverrideBeaconConfig(cfg)

		slot := primitives.Slot(1)
		chainService := &blockchainmock.ChainService{Slot: &slot}
		pool := &payloadattestationmock.PoolMock{
			Attestations: []*ethpbv1alpha1.PayloadAttestation{
				{
					Data: &ethpbv1alpha1.PayloadAttestationData{
						BeaconBlockRoot:   bytesutil.PadTo([]byte("root1"), 32),
						Slot:              1,
						PayloadPresent:    true,
						BlobDataAvailable: true,
					},
					Signature: bytesutil.PadTo([]byte("sig1"), 96),
				},
				{
					Data: &ethpbv1alpha1.PayloadAttestationData{
						BeaconBlockRoot:   bytesutil.PadTo([]byte("root2"), 32),
						Slot:              1,
						PayloadPresent:    false,
						BlobDataAvailable: false,
					},
					Signature: bytesutil.PadTo([]byte("sig2"), 96),
				},
			},
		}
		s := &Server{
			TimeFetcher:            chainService,
			PayloadAttestationPool: pool,
		}

		request := httptest.NewRequest(http.MethodGet, "http://example.com?slot=1", nil)
		writer := httptest.NewRecorder()
		writer.Body = &bytes.Buffer{}

		s.ListPayloadAttestations(writer, request)
		assert.Equal(t, http.StatusOK, writer.Code)

		resp := &structs.GetPoolPayloadAttestationsResponse{}
		require.NoError(t, json.Unmarshal(writer.Body.Bytes(), resp))
		assert.Equal(t, 2, len(resp.Data))
		assert.Equal(t, "gloas", resp.Version)
	})
	t.Run("filter by slot", func(t *testing.T) {
		params.SetupTestConfigCleanup(t)
		cfg := params.BeaconConfig().Copy()
		cfg.GloasForkEpoch = 0
		params.OverrideBeaconConfig(cfg)

		slot := primitives.Slot(1)
		chainService := &blockchainmock.ChainService{Slot: &slot}
		pool := &payloadattestationmock.PoolMock{
			Attestations: []*ethpbv1alpha1.PayloadAttestation{
				{
					Data: &ethpbv1alpha1.PayloadAttestationData{
						BeaconBlockRoot:   bytesutil.PadTo([]byte("root1"), 32),
						Slot:              1,
						PayloadPresent:    true,
						BlobDataAvailable: true,
					},
					Signature: bytesutil.PadTo([]byte("sig1"), 96),
				},
			},
		}
		s := &Server{
			TimeFetcher:            chainService,
			PayloadAttestationPool: pool,
		}

		request := httptest.NewRequest(http.MethodGet, "http://example.com?slot=1", nil)
		writer := httptest.NewRecorder()
		writer.Body = &bytes.Buffer{}

		s.ListPayloadAttestations(writer, request)
		assert.Equal(t, http.StatusOK, writer.Code)

		resp := &structs.GetPoolPayloadAttestationsResponse{}
		require.NoError(t, json.Unmarshal(writer.Body.Bytes(), resp))
		assert.Equal(t, 1, len(resp.Data))
		assert.Equal(t, "1", resp.Data[0].Data.Slot)
	})
	t.Run("future slot returns 400", func(t *testing.T) {
		params.SetupTestConfigCleanup(t)
		cfg := params.BeaconConfig().Copy()
		cfg.GloasForkEpoch = 0
		params.OverrideBeaconConfig(cfg)

		slot := primitives.Slot(5)
		chainService := &blockchainmock.ChainService{Slot: &slot}
		s := &Server{
			TimeFetcher:            chainService,
			PayloadAttestationPool: &payloadattestationmock.PoolMock{},
		}

		request := httptest.NewRequest(http.MethodGet, "http://example.com?slot=99", nil)
		writer := httptest.NewRecorder()
		writer.Body = &bytes.Buffer{}

		s.ListPayloadAttestations(writer, request)
		assert.Equal(t, http.StatusBadRequest, writer.Code)
		assert.StringContains(t, "in the future", writer.Body.String())
	})
	t.Run("ssz response", func(t *testing.T) {
		params.SetupTestConfigCleanup(t)
		cfg := params.BeaconConfig().Copy()
		cfg.GloasForkEpoch = 0
		params.OverrideBeaconConfig(cfg)

		slot := primitives.Slot(1)
		chainService := &blockchainmock.ChainService{Slot: &slot}
		att := &ethpbv1alpha1.PayloadAttestation{
			AggregationBits: bitfield.NewBitvector512(),
			Data: &ethpbv1alpha1.PayloadAttestationData{
				BeaconBlockRoot:   bytesutil.PadTo([]byte("root1"), 32),
				Slot:              1,
				PayloadPresent:    true,
				BlobDataAvailable: true,
			},
			Signature: bytesutil.PadTo([]byte("sig1"), 96),
		}
		pool := &payloadattestationmock.PoolMock{
			Attestations: []*ethpbv1alpha1.PayloadAttestation{att},
		}
		s := &Server{
			TimeFetcher:            chainService,
			PayloadAttestationPool: pool,
		}

		request := httptest.NewRequest(http.MethodGet, "http://example.com?slot=1", nil)
		request.Header.Set("Accept", api.OctetStreamMediaType)
		writer := httptest.NewRecorder()
		writer.Body = &bytes.Buffer{}

		s.ListPayloadAttestations(writer, request)
		assert.Equal(t, http.StatusOK, writer.Code)
		assert.Equal(t, "gloas", writer.Header().Get(api.VersionHeader))

		want, err := att.MarshalSSZ()
		require.NoError(t, err)
		assert.DeepEqual(t, want, writer.Body.Bytes())

		// Confirm the body round-trips back to the same attestation.
		got := &ethpbv1alpha1.PayloadAttestation{}
		require.NoError(t, got.UnmarshalSSZ(writer.Body.Bytes()))
		assert.DeepEqual(t, att, got)
	})
}
