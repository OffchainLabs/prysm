package rewards

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/OffchainLabs/go-bitfield"
	"github.com/OffchainLabs/prysm/v7/api/server/structs"
	mock "github.com/OffchainLabs/prysm/v7/beacon-chain/blockchain/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/altair"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/signing"
	dbutil "github.com/OffchainLabs/prysm/v7/beacon-chain/db/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/rpc/testutil"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	mockstategen "github.com/OffchainLabs/prysm/v7/beacon-chain/state/stategen/mock"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/crypto/bls"
	"github.com/OffchainLabs/prysm/v7/crypto/bls/blst"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	"github.com/OffchainLabs/prysm/v7/network/httputil"
	eth "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/testing/assert"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
	"github.com/pkg/errors"
)

func BlockRewardTestSetup(t *testing.T, ver int) (state.BeaconState, interfaces.SignedBeaconBlock, error) {
	helpers.ClearCache()
	var sbb interfaces.SignedBeaconBlock
	var st state.BeaconState
	var err error
	switch ver {
	case version.Phase0:
		return nil, nil, errors.New("phase0 not supported")
	case version.Altair:
		st, err = util.NewBeaconStateAltair()
		require.NoError(t, err)
		b := util.HydrateSignedBeaconBlockAltair(util.NewBeaconBlockAltair())
		sbb, err = blocks.NewSignedBeaconBlock(b)
		require.NoError(t, err)
	case version.Bellatrix:
		st, err = util.NewBeaconStateBellatrix()
		require.NoError(t, err)
		b := util.HydrateSignedBeaconBlockBellatrix(util.NewBeaconBlockBellatrix())
		sbb, err = blocks.NewSignedBeaconBlock(b)
		require.NoError(t, err)
	case version.Capella:
		st, err = util.NewBeaconStateCapella()
		require.NoError(t, err)
		b := util.HydrateSignedBeaconBlockCapella(util.NewBeaconBlockCapella())
		sbb, err = blocks.NewSignedBeaconBlock(b)
		require.NoError(t, err)
	case version.Deneb:
		st, err = util.NewBeaconStateDeneb()
		require.NoError(t, err)
		b := util.HydrateSignedBeaconBlockDeneb(util.NewBeaconBlockDeneb())
		sbb, err = blocks.NewSignedBeaconBlock(b)
		require.NoError(t, err)
	case version.Electra:
		st, err = util.NewBeaconStateElectra()
		require.NoError(t, err)
		b := util.HydrateSignedBeaconBlockElectra(util.NewBeaconBlockElectra())
		sbb, err = blocks.NewSignedBeaconBlock(b)
		require.NoError(t, err)
	default:
		return nil, nil, fmt.Errorf("fork %s is not supported", version.String(ver))
	}
	valCount := 64
	require.NoError(t, st.SetSlot(1))
	require.NoError(t, err)
	validators := make([]*eth.Validator, 0, valCount)
	balances := make([]uint64, 0, valCount)
	secretKeys := make([]bls.SecretKey, 0, valCount)
	for range valCount {
		blsKey, err := bls.RandKey()
		require.NoError(t, err)
		secretKeys = append(secretKeys, blsKey)
		validators = append(validators, &eth.Validator{
			PublicKey:         blsKey.PublicKey().Marshal(),
			ExitEpoch:         params.BeaconConfig().FarFutureEpoch,
			WithdrawableEpoch: params.BeaconConfig().FarFutureEpoch,
			EffectiveBalance:  params.BeaconConfig().MaxEffectiveBalance,
		})
		balances = append(balances, params.BeaconConfig().MaxEffectiveBalance)
	}
	require.NoError(t, st.SetValidators(validators))
	require.NoError(t, st.SetBalances(balances))
	require.NoError(t, st.SetCurrentParticipationBits(make([]byte, valCount)))
	syncCommittee, err := altair.NextSyncCommittee(t.Context(), st)
	require.NoError(t, err)
	require.NoError(t, st.SetCurrentSyncCommittee(syncCommittee))
	slot0bRoot := bytesutil.PadTo([]byte("slot0root"), 32)
	bRoots := make([][]byte, fieldparams.BlockRootsLength)
	bRoots[0] = slot0bRoot
	require.NoError(t, st.SetBlockRoots(bRoots))

	sbb.SetSlot(2)

	// we have to set the proposer index to the value that will be randomly chosen (fortunately it's deterministic)
	if ver >= version.Electra {
		sbb.SetProposerIndex(4)
	} else {
		sbb.SetProposerIndex(12)
	}

	var atts []eth.Att
	if ver >= version.Electra {
		cb := primitives.NewAttestationCommitteeBits()
		cb.SetBitAt(0, true)
		atts = []eth.Att{
			&eth.AttestationElectra{
				AggregationBits: bitfield.Bitlist{0b00000111},
				Data:            util.HydrateAttestationData(&eth.AttestationData{}),
				Signature:       make([]byte, fieldparams.BLSSignatureLength),
				CommitteeBits:   cb,
			},
			&eth.AttestationElectra{
				AggregationBits: bitfield.Bitlist{0b00000111},
				Data:            util.HydrateAttestationData(&eth.AttestationData{}),
				Signature:       make([]byte, fieldparams.BLSSignatureLength),
				CommitteeBits:   cb,
			},
		}
	} else {
		atts = []eth.Att{
			&eth.Attestation{
				AggregationBits: bitfield.Bitlist{0b00000111},
				Data:            util.HydrateAttestationData(&eth.AttestationData{}),
				Signature:       make([]byte, fieldparams.BLSSignatureLength),
			},
			&eth.Attestation{
				AggregationBits: bitfield.Bitlist{0b00000111},
				Data:            util.HydrateAttestationData(&eth.AttestationData{}),
				Signature:       make([]byte, fieldparams.BLSSignatureLength),
			},
		}
	}
	require.NoError(t, sbb.SetAttestations(atts))

	attData1 := util.HydrateAttestationData(&eth.AttestationData{BeaconBlockRoot: bytesutil.PadTo([]byte("root1"), 32)})
	attData2 := util.HydrateAttestationData(&eth.AttestationData{BeaconBlockRoot: bytesutil.PadTo([]byte("root2"), 32)})
	domain, err := signing.Domain(st.Fork(), 0, params.BeaconConfig().DomainBeaconAttester, st.GenesisValidatorsRoot())
	require.NoError(t, err)
	sigRoot1, err := signing.ComputeSigningRoot(attData1, domain)
	require.NoError(t, err)
	sigRoot2, err := signing.ComputeSigningRoot(attData2, domain)
	require.NoError(t, err)

	var attSlashing eth.AttSlashing
	if ver >= version.Electra {
		attSlashing = &eth.AttesterSlashingElectra{
			Attestation_1: &eth.IndexedAttestationElectra{
				AttestingIndices: []uint64{0},
				Data:             attData1,
				Signature:        secretKeys[0].Sign(sigRoot1[:]).Marshal(),
			},
			Attestation_2: &eth.IndexedAttestationElectra{
				AttestingIndices: []uint64{0},
				Data:             attData2,
				Signature:        secretKeys[0].Sign(sigRoot2[:]).Marshal(),
			},
		}
	} else {
		attSlashing = &eth.AttesterSlashing{
			Attestation_1: &eth.IndexedAttestation{
				AttestingIndices: []uint64{0},
				Data:             attData1,
				Signature:        secretKeys[0].Sign(sigRoot1[:]).Marshal(),
			},
			Attestation_2: &eth.IndexedAttestation{
				AttestingIndices: []uint64{0},
				Data:             attData2,
				Signature:        secretKeys[0].Sign(sigRoot2[:]).Marshal(),
			},
		}
	}
	require.NoError(t, sbb.SetAttesterSlashings([]eth.AttSlashing{attSlashing}))

	header1 := &eth.BeaconBlockHeader{
		Slot:          0,
		ProposerIndex: 1,
		ParentRoot:    bytesutil.PadTo([]byte("root1"), 32),
		StateRoot:     bytesutil.PadTo([]byte("root1"), 32),
		BodyRoot:      bytesutil.PadTo([]byte("root1"), 32),
	}
	header2 := &eth.BeaconBlockHeader{
		Slot:          0,
		ProposerIndex: 1,
		ParentRoot:    bytesutil.PadTo([]byte("root2"), 32),
		StateRoot:     bytesutil.PadTo([]byte("root2"), 32),
		BodyRoot:      bytesutil.PadTo([]byte("root2"), 32),
	}
	domain, err = signing.Domain(st.Fork(), 0, params.BeaconConfig().DomainBeaconProposer, st.GenesisValidatorsRoot())
	require.NoError(t, err)
	sigRoot1, err = signing.ComputeSigningRoot(header1, domain)
	require.NoError(t, err)
	sigRoot2, err = signing.ComputeSigningRoot(header2, domain)
	require.NoError(t, err)
	sbb.SetProposerSlashings([]*eth.ProposerSlashing{
		{
			Header_1: &eth.SignedBeaconBlockHeader{
				Header:    header1,
				Signature: secretKeys[1].Sign(sigRoot1[:]).Marshal(),
			},
			Header_2: &eth.SignedBeaconBlockHeader{
				Header:    header2,
				Signature: secretKeys[1].Sign(sigRoot2[:]).Marshal(),
			},
		},
	})
	scBits := bitfield.NewBitvector512()
	scBits.SetBitAt(10, true)
	scBits.SetBitAt(100, true)
	domain, err = signing.Domain(st.Fork(), 0, params.BeaconConfig().DomainSyncCommittee, st.GenesisValidatorsRoot())
	require.NoError(t, err)
	sszBytes := primitives.SSZBytes(slot0bRoot)
	r, err := signing.ComputeSigningRoot(&sszBytes, domain)
	require.NoError(t, err)

	// Bits set in sync committee bits determine which validators will be treated as participating in sync committee.
	// These validators have to sign the message.
	var scValIdx1 int
	var scValIdx2 int
	if ver >= version.Electra {
		scValIdx1 = 14
		scValIdx2 = 27
	} else {
		scValIdx1 = 47
		scValIdx2 = 19
	}
	sig1, err := blst.SignatureFromBytes(secretKeys[scValIdx1].Sign(r[:]).Marshal())
	require.NoError(t, err)
	sig2, err := blst.SignatureFromBytes(secretKeys[scValIdx2].Sign(r[:]).Marshal())
	require.NoError(t, err)
	aggSig := bls.AggregateSignatures([]bls.Signature{sig1, sig2}).Marshal()
	err = sbb.SetSyncAggregate(&eth.SyncAggregate{SyncCommitteeBits: scBits, SyncCommitteeSignature: aggSig})
	require.NoError(t, err)

	return st, sbb, nil
}

func TestBlockRewards(t *testing.T) {
	db := dbutil.SetupDB(t)
	phase0block, err := blocks.NewSignedBeaconBlock(util.NewBeaconBlock())
	require.NoError(t, err)
	t.Run("phase 0", func(t *testing.T) {
		mockChainService := &mock.ChainService{Optimistic: true}
		s := &Server{
			Blocker: &testutil.MockBlocker{SlotBlockMap: map[primitives.Slot]interfaces.ReadOnlySignedBeaconBlock{
				0: phase0block,
			}},
			OptimisticModeFetcher: mockChainService,
			FinalizationFetcher:   mockChainService,
		}
		url := "http://only.the.slot.number.at.the.end.is.important/0"
		request := httptest.NewRequest("GET", url, nil)
		request.SetPathValue("block_id", "0")
		writer := httptest.NewRecorder()
		writer.Body = &bytes.Buffer{}

		s.BlockRewards(writer, request)
		require.Equal(t, http.StatusBadRequest, writer.Code)
		e := &httputil.DefaultJsonError{}
		require.NoError(t, json.Unmarshal(writer.Body.Bytes(), e))
		require.Equal(t, http.StatusBadRequest, e.Code)
		assert.Equal(t, "Block rewards are not supported for Phase 0 blocks", e.Message)
	})
	t.Run("altair", func(t *testing.T) {
		st, sbb, err := BlockRewardTestSetup(t, version.Altair)
		require.NoError(t, err)

		blkRoot, err := sbb.Block().HashTreeRoot()
		require.NoError(t, err)
		mockChainService := &mock.ChainService{OptimisticRoots: map[[32]byte]bool{blkRoot: true}}
		s := &Server{
			Blocker: &testutil.MockBlocker{SlotBlockMap: map[primitives.Slot]interfaces.ReadOnlySignedBeaconBlock{
				0: phase0block,
				2: sbb,
			}},
			OptimisticModeFetcher: mockChainService,
			FinalizationFetcher:   mockChainService,
			BlockRewardFetcher: &BlockRewardService{
				Replayer: mockstategen.NewReplayerBuilder(mockstategen.WithMockState(st)),
				DB:       db,
			},
		}

		url := "http://only.the.slot.number.at.the.end.is.important/2"
		request := httptest.NewRequest("GET", url, nil)
		request.SetPathValue("block_id", "2")
		writer := httptest.NewRecorder()
		writer.Body = &bytes.Buffer{}

		s.BlockRewards(writer, request)
		require.Equal(t, http.StatusOK, writer.Code)
		resp := &structs.BlockRewardsResponse{}
		require.NoError(t, json.Unmarshal(writer.Body.Bytes(), resp))
		assert.Equal(t, "12", resp.Data.ProposerIndex)
		assert.Equal(t, "125089490", resp.Data.Total)
		assert.Equal(t, "89442", resp.Data.Attestations)
		assert.Equal(t, "48", resp.Data.SyncAggregate)
		assert.Equal(t, "62500000", resp.Data.AttesterSlashings)
		assert.Equal(t, "62500000", resp.Data.ProposerSlashings)
		assert.Equal(t, true, resp.ExecutionOptimistic)
		assert.Equal(t, false, resp.Finalized)
	})
	t.Run("bellatrix", func(t *testing.T) {
		st, sbb, err := BlockRewardTestSetup(t, version.Bellatrix)
		require.NoError(t, err)

		blkRoot, err := sbb.Block().HashTreeRoot()
		require.NoError(t, err)
		mockChainService := &mock.ChainService{OptimisticRoots: map[[32]byte]bool{blkRoot: true}}
		s := &Server{
			Blocker: &testutil.MockBlocker{SlotBlockMap: map[primitives.Slot]interfaces.ReadOnlySignedBeaconBlock{
				0: phase0block,
				2: sbb,
			}},
			OptimisticModeFetcher: mockChainService,
			FinalizationFetcher:   mockChainService,
			BlockRewardFetcher: &BlockRewardService{
				Replayer: mockstategen.NewReplayerBuilder(mockstategen.WithMockState(st)),
				DB:       db,
			},
		}

		url := "http://only.the.slot.number.at.the.end.is.important/2"
		request := httptest.NewRequest("GET", url, nil)
		request.SetPathValue("block_id", "2")
		writer := httptest.NewRecorder()
		writer.Body = &bytes.Buffer{}

		s.BlockRewards(writer, request)
		require.Equal(t, http.StatusOK, writer.Code)
		resp := &structs.BlockRewardsResponse{}
		require.NoError(t, json.Unmarshal(writer.Body.Bytes(), resp))
		assert.Equal(t, "12", resp.Data.ProposerIndex)
		assert.Equal(t, "125089490", resp.Data.Total)
		assert.Equal(t, "89442", resp.Data.Attestations)
		assert.Equal(t, "48", resp.Data.SyncAggregate)
		assert.Equal(t, "62500000", resp.Data.AttesterSlashings)
		assert.Equal(t, "62500000", resp.Data.ProposerSlashings)
		assert.Equal(t, true, resp.ExecutionOptimistic)
		assert.Equal(t, false, resp.Finalized)
	})
	t.Run("capella", func(t *testing.T) {
		st, sbb, err := BlockRewardTestSetup(t, version.Capella)
		require.NoError(t, err)

		blkRoot, err := sbb.Block().HashTreeRoot()
		require.NoError(t, err)
		mockChainService := &mock.ChainService{OptimisticRoots: map[[32]byte]bool{blkRoot: true}}
		s := &Server{
			Blocker: &testutil.MockBlocker{SlotBlockMap: map[primitives.Slot]interfaces.ReadOnlySignedBeaconBlock{
				0: phase0block,
				2: sbb,
			}},
			OptimisticModeFetcher: mockChainService,
			FinalizationFetcher:   mockChainService,
			BlockRewardFetcher: &BlockRewardService{
				Replayer: mockstategen.NewReplayerBuilder(mockstategen.WithMockState(st)),
				DB:       db,
			},
		}

		url := "http://only.the.slot.number.at.the.end.is.important/2"
		request := httptest.NewRequest("GET", url, nil)
		request.SetPathValue("block_id", "2")
		writer := httptest.NewRecorder()
		writer.Body = &bytes.Buffer{}

		s.BlockRewards(writer, request)
		require.Equal(t, http.StatusOK, writer.Code)
		resp := &structs.BlockRewardsResponse{}
		require.NoError(t, json.Unmarshal(writer.Body.Bytes(), resp))
		assert.Equal(t, "12", resp.Data.ProposerIndex)
		assert.Equal(t, "125089490", resp.Data.Total)
		assert.Equal(t, "89442", resp.Data.Attestations)
		assert.Equal(t, "48", resp.Data.SyncAggregate)
		assert.Equal(t, "62500000", resp.Data.AttesterSlashings)
		assert.Equal(t, "62500000", resp.Data.ProposerSlashings)
		assert.Equal(t, true, resp.ExecutionOptimistic)
		assert.Equal(t, false, resp.Finalized)
	})
	t.Run("deneb", func(t *testing.T) {
		st, sbb, err := BlockRewardTestSetup(t, version.Deneb)
		require.NoError(t, err)

		blkRoot, err := sbb.Block().HashTreeRoot()
		require.NoError(t, err)
		mockChainService := &mock.ChainService{OptimisticRoots: map[[32]byte]bool{blkRoot: true}}
		s := &Server{
			Blocker: &testutil.MockBlocker{SlotBlockMap: map[primitives.Slot]interfaces.ReadOnlySignedBeaconBlock{
				0: phase0block,
				2: sbb,
			}},
			OptimisticModeFetcher: mockChainService,
			FinalizationFetcher:   mockChainService,
			BlockRewardFetcher: &BlockRewardService{
				Replayer: mockstategen.NewReplayerBuilder(mockstategen.WithMockState(st)),
				DB:       db,
			},
		}

		url := "http://only.the.slot.number.at.the.end.is.important/2"
		request := httptest.NewRequest("GET", url, nil)
		request.SetPathValue("block_id", "2")
		writer := httptest.NewRecorder()
		writer.Body = &bytes.Buffer{}

		s.BlockRewards(writer, request)
		require.Equal(t, http.StatusOK, writer.Code)
		resp := &structs.BlockRewardsResponse{}
		require.NoError(t, json.Unmarshal(writer.Body.Bytes(), resp))
		assert.Equal(t, "12", resp.Data.ProposerIndex)
		assert.Equal(t, "125089490", resp.Data.Total)
		assert.Equal(t, "89442", resp.Data.Attestations)
		assert.Equal(t, "48", resp.Data.SyncAggregate)
		assert.Equal(t, "62500000", resp.Data.AttesterSlashings)
		assert.Equal(t, "62500000", resp.Data.ProposerSlashings)
		assert.Equal(t, true, resp.ExecutionOptimistic)
		assert.Equal(t, false, resp.Finalized)
	})
	t.Run("electra", func(t *testing.T) {
		st, sbb, err := BlockRewardTestSetup(t, version.Electra)
		require.NoError(t, err)

		blkRoot, err := sbb.Block().HashTreeRoot()
		require.NoError(t, err)
		mockChainService := &mock.ChainService{OptimisticRoots: map[[32]byte]bool{blkRoot: true}}
		s := &Server{
			Blocker: &testutil.MockBlocker{SlotBlockMap: map[primitives.Slot]interfaces.ReadOnlySignedBeaconBlock{
				0: phase0block,
				2: sbb,
			}},
			OptimisticModeFetcher: mockChainService,
			FinalizationFetcher:   mockChainService,
			BlockRewardFetcher: &BlockRewardService{
				Replayer: mockstategen.NewReplayerBuilder(mockstategen.WithMockState(st)),
				DB:       db,
			},
		}

		url := "http://only.the.slot.number.at.the.end.is.important/2"
		request := httptest.NewRequest("GET", url, nil)
		request.SetPathValue("block_id", "2")
		writer := httptest.NewRecorder()
		writer.Body = &bytes.Buffer{}

		s.BlockRewards(writer, request)
		require.Equal(t, http.StatusOK, writer.Code)
		resp := &structs.BlockRewardsResponse{}
		require.NoError(t, json.Unmarshal(writer.Body.Bytes(), resp))
		assert.Equal(t, "4", resp.Data.ProposerIndex)
		assert.Equal(t, "15714490", resp.Data.Total)
		assert.Equal(t, "89442", resp.Data.Attestations)
		assert.Equal(t, "48", resp.Data.SyncAggregate)
		assert.Equal(t, "7812500", resp.Data.AttesterSlashings)
		assert.Equal(t, "7812500", resp.Data.ProposerSlashings)
		assert.Equal(t, true, resp.ExecutionOptimistic)
		assert.Equal(t, false, resp.Finalized)
	})
	t.Run("optimistic checked per block root", func(t *testing.T) {
		st, sbb, err := BlockRewardTestSetup(t, version.Altair)
		require.NoError(t, err)

		blkRoot, err := sbb.Block().HashTreeRoot()
		require.NoError(t, err)
		// Block root is NOT in the optimistic set, so ExecutionOptimistic should be false.
		mockChainService := &mock.ChainService{OptimisticRoots: map[[32]byte]bool{}}
		s := &Server{
			Blocker: &testutil.MockBlocker{SlotBlockMap: map[primitives.Slot]interfaces.ReadOnlySignedBeaconBlock{
				0: phase0block,
				2: sbb,
			}},
			OptimisticModeFetcher: mockChainService,
			FinalizationFetcher:   mockChainService,
			BlockRewardFetcher: &BlockRewardService{
				Replayer: mockstategen.NewReplayerBuilder(mockstategen.WithMockState(st)),
				DB:       db,
			},
		}

		url := "http://only.the.slot.number.at.the.end.is.important/2"
		request := httptest.NewRequest("GET", url, nil)
		request.SetPathValue("block_id", "2")
		writer := httptest.NewRecorder()
		writer.Body = &bytes.Buffer{}

		s.BlockRewards(writer, request)
		require.Equal(t, http.StatusOK, writer.Code)
		resp := &structs.BlockRewardsResponse{}
		require.NoError(t, json.Unmarshal(writer.Body.Bytes(), resp))
		assert.Equal(t, false, resp.ExecutionOptimistic)
		// Verify the correct block root was passed to IsOptimisticForRoot.
		assert.Equal(t, blkRoot, mockChainService.OptimisticCheckRootReceived)
	})
}

func TestAttestationRewards(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig()
	cfg.AltairForkEpoch = 1
	params.OverrideBeaconConfig(cfg)
	helpers.ClearCache()

	valCount := 64

	st, err := util.NewBeaconStateCapella()
	require.NoError(t, err)
	require.NoError(t, st.SetSlot(params.BeaconConfig().SlotsPerEpoch*3-1))
	validators := make([]*eth.Validator, 0, valCount)
	balances := make([]uint64, 0, valCount)
	secretKeys := make([]bls.SecretKey, 0, valCount)
	for i := range valCount {
		blsKey, err := bls.RandKey()
		require.NoError(t, err)
		secretKeys = append(secretKeys, blsKey)
		validators = append(validators, &eth.Validator{
			PublicKey:         blsKey.PublicKey().Marshal(),
			ExitEpoch:         params.BeaconConfig().FarFutureEpoch,
			WithdrawableEpoch: params.BeaconConfig().FarFutureEpoch,
			EffectiveBalance:  params.BeaconConfig().MaxEffectiveBalance / 64 * uint64(i+1),
		})
		balances = append(balances, params.BeaconConfig().MaxEffectiveBalance/64*uint64(i+1))
	}
	require.NoError(t, st.SetValidators(validators))
	require.NoError(t, st.SetBalances(balances))
	require.NoError(t, st.SetInactivityScores(make([]uint64, len(validators))))
	participation := make([]byte, len(validators))
	for i := range participation {
		participation[i] = 0b111
	}
	require.NoError(t, st.SetCurrentParticipationBits(participation))
	require.NoError(t, st.SetPreviousParticipationBits(participation))

	blkRoot, err := st.LatestBlockHeader().HashTreeRoot()
	require.NoError(t, err)
	currentSlot := params.BeaconConfig().SlotsPerEpoch * 3
	headRoot := [32]byte{'h'}
	mockChainService := &mock.ChainService{
		Optimistic:      true,
		OptimisticRoots: map[[32]byte]bool{blkRoot: true},
		Slot:            &currentSlot,
		Root:            headRoot[:],
		Ancestors:       map[[32]byte][32]byte{headRoot: blkRoot},
	}
	s := &Server{
		Stater: &testutil.MockStater{StatesBySlot: map[primitives.Slot]state.BeaconState{
			params.BeaconConfig().SlotsPerEpoch*3 - 1: st,
		}},
		TimeFetcher:           mockChainService,
		OptimisticModeFetcher: mockChainService,
		FinalizationFetcher:   mockChainService,
		HeadFetcher:           mockChainService,
		ForkchoiceFetcher:     mockChainService,
	}

	t.Run("ideal rewards", func(t *testing.T) {
		url := "http://only.the.epoch.number.at.the.end.is.important/1"
		request := httptest.NewRequest("POST", url, nil)
		request.SetPathValue("epoch", "1")
		writer := httptest.NewRecorder()
		writer.Body = &bytes.Buffer{}

		s.AttestationRewards(writer, request)
		assert.Equal(t, http.StatusOK, writer.Code)
		resp := &structs.AttestationRewardsResponse{}
		require.NoError(t, json.Unmarshal(writer.Body.Bytes(), resp))
		require.Equal(t, 16, len(resp.Data.IdealRewards))
		sum := uint64(0)
		for _, r := range resp.Data.IdealRewards {
			hr, err := strconv.ParseUint(r.Head, 10, 64)
			require.NoError(t, err)
			sr, err := strconv.ParseUint(r.Source, 10, 64)
			require.NoError(t, err)
			tr, err := strconv.ParseUint(r.Target, 10, 64)
			require.NoError(t, err)
			sum += hr + sr + tr
		}
		assert.Equal(t, uint64(20756849), sum)
	})
	t.Run("filtered vals", func(t *testing.T) {
		url := "http://only.the.epoch.number.at.the.end.is.important/1"
		var body bytes.Buffer
		pubkey := fmt.Sprintf("%#x", secretKeys[10].PublicKey().Marshal())
		valIds, err := json.Marshal([]string{"20", pubkey})
		require.NoError(t, err)
		_, err = body.Write(valIds)
		require.NoError(t, err)
		request := httptest.NewRequest("POST", url, &body)
		request.SetPathValue("epoch", "1")
		writer := httptest.NewRecorder()
		writer.Body = &bytes.Buffer{}

		s.AttestationRewards(writer, request)
		assert.Equal(t, http.StatusOK, writer.Code)
		resp := &structs.AttestationRewardsResponse{}
		require.NoError(t, json.Unmarshal(writer.Body.Bytes(), resp))
		require.Equal(t, 2, len(resp.Data.TotalRewards))
		sum := uint64(0)
		for _, r := range resp.Data.TotalRewards {
			hr, err := strconv.ParseUint(r.Head, 10, 64)
			require.NoError(t, err)
			sr, err := strconv.ParseUint(r.Source, 10, 64)
			require.NoError(t, err)
			tr, err := strconv.ParseUint(r.Target, 10, 64)
			require.NoError(t, err)
			sum += hr + sr + tr
		}
		assert.Equal(t, uint64(794265), sum)
	})
	t.Run("all vals", func(t *testing.T) {
		url := "http://only.the.epoch.number.at.the.end.is.important/1"
		request := httptest.NewRequest("POST", url, nil)
		request.SetPathValue("epoch", "1")
		writer := httptest.NewRecorder()
		writer.Body = &bytes.Buffer{}

		s.AttestationRewards(writer, request)
		assert.Equal(t, http.StatusOK, writer.Code)
		resp := &structs.AttestationRewardsResponse{}
		require.NoError(t, json.Unmarshal(writer.Body.Bytes(), resp))
		require.Equal(t, 64, len(resp.Data.TotalRewards))
		sum := uint64(0)
		for _, r := range resp.Data.TotalRewards {
			hr, err := strconv.ParseUint(r.Head, 10, 64)
			require.NoError(t, err)
			sr, err := strconv.ParseUint(r.Source, 10, 64)
			require.NoError(t, err)
			tr, err := strconv.ParseUint(r.Target, 10, 64)
			require.NoError(t, err)
			sum += hr + sr + tr
		}
		assert.Equal(t, uint64(54221955), sum)
	})
	t.Run("penalty", func(t *testing.T) {
		st := st.Copy()
		validators := st.Validators()
		validators[63].Slashed = true
		require.NoError(t, st.SetValidators(validators))

		s := &Server{
			Stater: &testutil.MockStater{StatesBySlot: map[primitives.Slot]state.BeaconState{
				params.BeaconConfig().SlotsPerEpoch*3 - 1: st,
			}},
			TimeFetcher:           mockChainService,
			OptimisticModeFetcher: mockChainService,
			FinalizationFetcher:   mockChainService,
			HeadFetcher:           mockChainService,
			ForkchoiceFetcher:     mockChainService,
		}

		url := "http://only.the.epoch.number.at.the.end.is.important/1"
		var body bytes.Buffer
		valIds, err := json.Marshal([]string{"63"})
		require.NoError(t, err)
		_, err = body.Write(valIds)
		require.NoError(t, err)
		request := httptest.NewRequest("POST", url, &body)
		request.SetPathValue("epoch", "1")
		writer := httptest.NewRecorder()
		writer.Body = &bytes.Buffer{}

		s.AttestationRewards(writer, request)
		assert.Equal(t, http.StatusOK, writer.Code)
		resp := &structs.AttestationRewardsResponse{}
		require.NoError(t, json.Unmarshal(writer.Body.Bytes(), resp))
		assert.Equal(t, "0", resp.Data.TotalRewards[0].Head)
		assert.Equal(t, "-439299", resp.Data.TotalRewards[0].Source)
		assert.Equal(t, "-815841", resp.Data.TotalRewards[0].Target)
		assert.Equal(t, "0", resp.Data.TotalRewards[0].Inactivity)
	})
	t.Run("inactivity", func(t *testing.T) {
		st := st.Copy()
		validators := st.Validators()
		validators[63].Slashed = true
		require.NoError(t, st.SetValidators(validators))
		inactivityScores, err := st.InactivityScores()
		require.NoError(t, err)
		// process_inactivity_updates adds 4 for the missed target, then removes 16 outside a leak,
		// so the penalty uses a score of 18
		inactivityScores[63] = 30
		require.NoError(t, st.SetInactivityScores(inactivityScores))

		s := &Server{
			Stater: &testutil.MockStater{StatesBySlot: map[primitives.Slot]state.BeaconState{
				params.BeaconConfig().SlotsPerEpoch*3 - 1: st,
			}},
			TimeFetcher:           mockChainService,
			OptimisticModeFetcher: mockChainService,
			FinalizationFetcher:   mockChainService,
			HeadFetcher:           mockChainService,
			ForkchoiceFetcher:     mockChainService,
		}

		url := "http://only.the.epoch.number.at.the.end.is.important/1"
		var body bytes.Buffer
		valIds, err := json.Marshal([]string{"63"})
		require.NoError(t, err)
		_, err = body.Write(valIds)
		require.NoError(t, err)
		request := httptest.NewRequest("POST", url, &body)
		request.SetPathValue("epoch", "1")
		writer := httptest.NewRecorder()
		writer.Body = &bytes.Buffer{}

		s.AttestationRewards(writer, request)
		assert.Equal(t, http.StatusOK, writer.Code)
		resp := &structs.AttestationRewardsResponse{}
		require.NoError(t, json.Unmarshal(writer.Body.Bytes(), resp))
		assert.Equal(t, "-8583", resp.Data.TotalRewards[0].Inactivity)
	})
	t.Run("invalid validator index/pubkey", func(t *testing.T) {
		url := "http://only.the.epoch.number.at.the.end.is.important/1"
		var body bytes.Buffer
		valIds, err := json.Marshal([]string{"10", "foo"})
		require.NoError(t, err)
		_, err = body.Write(valIds)
		require.NoError(t, err)
		request := httptest.NewRequest("POST", url, &body)
		request.SetPathValue("epoch", "1")
		writer := httptest.NewRecorder()
		writer.Body = &bytes.Buffer{}

		s.AttestationRewards(writer, request)
		assert.Equal(t, http.StatusBadRequest, writer.Code)
		e := &httputil.DefaultJsonError{}
		require.NoError(t, json.Unmarshal(writer.Body.Bytes(), e))
		assert.Equal(t, http.StatusBadRequest, e.Code)
		assert.Equal(t, "foo is not a validator index or pubkey", e.Message)
	})
	t.Run("unknown validator pubkey", func(t *testing.T) {
		url := "http://only.the.epoch.number.at.the.end.is.important/1"
		var body bytes.Buffer
		privkey, err := bls.RandKey()
		require.NoError(t, err)
		pubkey := fmt.Sprintf("%#x", privkey.PublicKey().Marshal())
		valIds, err := json.Marshal([]string{"10", pubkey})
		require.NoError(t, err)
		_, err = body.Write(valIds)
		require.NoError(t, err)
		request := httptest.NewRequest("POST", url, &body)
		request.SetPathValue("epoch", "1")
		writer := httptest.NewRecorder()
		writer.Body = &bytes.Buffer{}

		s.AttestationRewards(writer, request)
		assert.Equal(t, http.StatusBadRequest, writer.Code)
		e := &httputil.DefaultJsonError{}
		require.NoError(t, json.Unmarshal(writer.Body.Bytes(), e))
		assert.Equal(t, http.StatusBadRequest, e.Code)
		assert.Equal(t, "No validator index found for pubkey "+pubkey, e.Message)
	})
	t.Run("validator index too large", func(t *testing.T) {
		url := "http://only.the.epoch.number.at.the.end.is.important/1"
		var body bytes.Buffer
		valIds, err := json.Marshal([]string{"10", "999"})
		require.NoError(t, err)
		_, err = body.Write(valIds)
		require.NoError(t, err)
		request := httptest.NewRequest("POST", url, &body)
		request.SetPathValue("epoch", "1")
		writer := httptest.NewRecorder()
		writer.Body = &bytes.Buffer{}

		s.AttestationRewards(writer, request)
		assert.Equal(t, http.StatusBadRequest, writer.Code)
		e := &httputil.DefaultJsonError{}
		require.NoError(t, json.Unmarshal(writer.Body.Bytes(), e))
		assert.Equal(t, http.StatusBadRequest, e.Code)
		assert.Equal(t, "Validator index 999 is too large. Maximum allowed index is 63", e.Message)
	})
	t.Run("phase 0", func(t *testing.T) {
		url := "http://only.the.epoch.number.at.the.end.is.important/0"
		request := httptest.NewRequest("POST", url, nil)
		request.SetPathValue("epoch", "0")
		writer := httptest.NewRecorder()
		writer.Body = &bytes.Buffer{}

		s.AttestationRewards(writer, request)
		assert.Equal(t, http.StatusNotFound, writer.Code)
		e := &httputil.DefaultJsonError{}
		require.NoError(t, json.Unmarshal(writer.Body.Bytes(), e))
		assert.Equal(t, http.StatusNotFound, e.Code)
		assert.Equal(t, "Attestation rewards are not supported for Phase 0", e.Message)
	})
	t.Run("invalid epoch", func(t *testing.T) {
		url := "http://only.the.epoch.number.at.the.end.is.important/foo"
		request := httptest.NewRequest("POST", url, nil)
		request.SetPathValue("epoch", "foo")
		writer := httptest.NewRecorder()
		writer.Body = &bytes.Buffer{}

		s.AttestationRewards(writer, request)
		assert.Equal(t, http.StatusBadRequest, writer.Code)
		e := &httputil.DefaultJsonError{}
		require.NoError(t, json.Unmarshal(writer.Body.Bytes(), e))
		assert.Equal(t, http.StatusBadRequest, e.Code)
		assert.Equal(t, true, strings.Contains(e.Message, "Could not decode epoch"))
	})
	t.Run("previous epoch", func(t *testing.T) {
		url := "http://only.the.epoch.number.at.the.end.is.important/2"
		request := httptest.NewRequest("POST", url, nil)
		request.SetPathValue("epoch", "2")
		writer := httptest.NewRecorder()
		writer.Body = &bytes.Buffer{}

		s.AttestationRewards(writer, request)
		assert.Equal(t, http.StatusNotFound, writer.Code)
		e := &httputil.DefaultJsonError{}
		require.NoError(t, json.Unmarshal(writer.Body.Bytes(), e))
		assert.Equal(t, http.StatusNotFound, e.Code)
		assert.Equal(t, "Attestation rewards are available after two epoch transitions to ensure all attestations have a chance of inclusion", e.Message)
	})
	t.Run("epoch overflow", func(t *testing.T) {
		url := "http://only.the.epoch.number.at.the.end.is.important/" + strconv.FormatUint(math.MaxUint64, 10)
		request := httptest.NewRequest("POST", url, nil)
		request.SetPathValue("epoch", strconv.FormatUint(math.MaxUint64, 10))
		writer := httptest.NewRecorder()
		writer.Body = &bytes.Buffer{}

		s.AttestationRewards(writer, request)
		assert.Equal(t, http.StatusNotFound, writer.Code)
		e := &httputil.DefaultJsonError{}
		require.NoError(t, json.Unmarshal(writer.Body.Bytes(), e))
		assert.Equal(t, http.StatusNotFound, e.Code)
	})
	t.Run("zero state root (state at skipped slot) uses ancestor root", func(t *testing.T) {
		st := st.Copy()
		header := st.LatestBlockHeader()
		header.StateRoot = params.BeaconConfig().ZeroHash[:]
		require.NoError(t, st.SetLatestBlockHeader(header))
		headerRoot, err := header.HashTreeRoot()
		require.NoError(t, err)
		ancestorRoot := [32]byte{'a'}
		require.NotEqual(t, ancestorRoot, headerRoot)

		chain := &mock.ChainService{
			Optimistic:      true,
			OptimisticRoots: map[[32]byte]bool{ancestorRoot: true},
			Slot:            &currentSlot,
			Root:            headRoot[:],
			Ancestors:       map[[32]byte][32]byte{headRoot: ancestorRoot},
		}
		server := &Server{
			Stater: &testutil.MockStater{StatesBySlot: map[primitives.Slot]state.BeaconState{
				params.BeaconConfig().SlotsPerEpoch*3 - 1: st,
			}},
			TimeFetcher:           chain,
			OptimisticModeFetcher: chain,
			FinalizationFetcher:   chain,
			HeadFetcher:           chain,
			ForkchoiceFetcher:     chain,
		}

		url := "http://only.the.epoch.number.at.the.end.is.important/1"
		request := httptest.NewRequest("POST", url, nil)
		request.SetPathValue("epoch", "1")
		writer := httptest.NewRecorder()
		writer.Body = &bytes.Buffer{}

		server.AttestationRewards(writer, request)
		assert.Equal(t, http.StatusOK, writer.Code)
		resp := &structs.AttestationRewardsResponse{}
		require.NoError(t, json.Unmarshal(writer.Body.Bytes(), resp))
		assert.Equal(t, true, resp.ExecutionOptimistic)
		assert.Equal(t, ancestorRoot, chain.OptimisticCheckRootReceived)
	})
	t.Run("node not optimistic skips per-root lookup", func(t *testing.T) {
		chain := &mock.ChainService{
			Optimistic:      false,
			OptimisticRoots: map[[32]byte]bool{blkRoot: true},
			Slot:            &currentSlot,
			Root:            headRoot[:],
			Ancestors:       map[[32]byte][32]byte{headRoot: blkRoot},
		}
		server := &Server{
			Stater: &testutil.MockStater{StatesBySlot: map[primitives.Slot]state.BeaconState{
				params.BeaconConfig().SlotsPerEpoch*3 - 1: st,
			}},
			TimeFetcher:           chain,
			OptimisticModeFetcher: chain,
			FinalizationFetcher:   chain,
			HeadFetcher:           chain,
			ForkchoiceFetcher:     chain,
		}

		url := "http://only.the.epoch.number.at.the.end.is.important/1"
		request := httptest.NewRequest("POST", url, nil)
		request.SetPathValue("epoch", "1")
		writer := httptest.NewRecorder()
		writer.Body = &bytes.Buffer{}

		server.AttestationRewards(writer, request)
		assert.Equal(t, http.StatusOK, writer.Code)
		resp := &structs.AttestationRewardsResponse{}
		require.NoError(t, json.Unmarshal(writer.Body.Bytes(), resp))
		assert.Equal(t, false, resp.ExecutionOptimistic)
		assert.Equal(t, [32]byte{}, chain.OptimisticCheckRootReceived)
	})
	t.Run("optimistic checked per block root", func(t *testing.T) {
		// Block root is NOT in the optimistic set, so ExecutionOptimistic should be false.
		nonOptMock := &mock.ChainService{
			Optimistic:      true,
			OptimisticRoots: map[[32]byte]bool{},
			Slot:            &currentSlot,
			Root:            headRoot[:],
			Ancestors:       map[[32]byte][32]byte{headRoot: blkRoot},
		}
		nonOptServer := &Server{
			Stater: &testutil.MockStater{StatesBySlot: map[primitives.Slot]state.BeaconState{
				params.BeaconConfig().SlotsPerEpoch*3 - 1: st,
			}},
			TimeFetcher:           nonOptMock,
			OptimisticModeFetcher: nonOptMock,
			FinalizationFetcher:   nonOptMock,
			HeadFetcher:           nonOptMock,
			ForkchoiceFetcher:     nonOptMock,
		}

		url := "http://only.the.epoch.number.at.the.end.is.important/1"
		request := httptest.NewRequest("POST", url, nil)
		request.SetPathValue("epoch", "1")
		writer := httptest.NewRecorder()
		writer.Body = &bytes.Buffer{}

		nonOptServer.AttestationRewards(writer, request)
		assert.Equal(t, http.StatusOK, writer.Code)
		resp := &structs.AttestationRewardsResponse{}
		require.NoError(t, json.Unmarshal(writer.Body.Bytes(), resp))
		assert.Equal(t, false, resp.ExecutionOptimistic)
		assert.Equal(t, blkRoot, nonOptMock.OptimisticCheckRootReceived)
	})
}

func TestAttestationRewards_MatchEpochProcessing(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig()
	cfg.AltairForkEpoch = 1
	params.OverrideBeaconConfig(cfg)
	helpers.ClearCache()

	valCount := 64
	st, err := util.NewBeaconStateCapella()
	require.NoError(t, err)
	require.NoError(t, st.SetSlot(params.BeaconConfig().SlotsPerEpoch*3-1))
	validators := make([]*eth.Validator, 0, valCount)
	balances := make([]uint64, 0, valCount)
	for range valCount {
		blsKey, err := bls.RandKey()
		require.NoError(t, err)
		validators = append(validators, &eth.Validator{
			PublicKey:         blsKey.PublicKey().Marshal(),
			ExitEpoch:         params.BeaconConfig().FarFutureEpoch,
			WithdrawableEpoch: params.BeaconConfig().FarFutureEpoch,
			EffectiveBalance:  params.BeaconConfig().MaxEffectiveBalance,
		})
		balances = append(balances, params.BeaconConfig().MaxEffectiveBalance)
	}
	require.NoError(t, st.SetValidators(validators))
	require.NoError(t, st.SetBalances(balances))
	// Validator 0 misses every duty and starts the epoch with an inactivity score, which
	// process_inactivity_updates changes before the rewards are computed.
	scores := make([]uint64, valCount)
	scores[0] = 100
	require.NoError(t, st.SetInactivityScores(scores))
	participation := make([]byte, valCount)
	for i := 1; i < valCount; i++ {
		participation[i] = 0b111
	}
	require.NoError(t, st.SetCurrentParticipationBits(participation))
	require.NoError(t, st.SetPreviousParticipationBits(participation))

	blkRoot, err := st.LatestBlockHeader().HashTreeRoot()
	require.NoError(t, err)
	currentSlot := params.BeaconConfig().SlotsPerEpoch * 3
	headRoot := [32]byte{'h'}
	mockChainService := &mock.ChainService{
		Slot:      &currentSlot,
		Root:      headRoot[:],
		Ancestors: map[[32]byte][32]byte{headRoot: blkRoot},
	}
	s := &Server{
		Stater: &testutil.MockStater{StatesBySlot: map[primitives.Slot]state.BeaconState{
			params.BeaconConfig().SlotsPerEpoch*3 - 1: st,
		}},
		TimeFetcher:           mockChainService,
		OptimisticModeFetcher: mockChainService,
		FinalizationFetcher:   mockChainService,
		HeadFetcher:           mockChainService,
		ForkchoiceFetcher:     mockChainService,
	}

	request := httptest.NewRequest("POST", "http://only.the.epoch.number.at.the.end.is.important/1", strings.NewReader(`["0"]`))
	request.SetPathValue("epoch", "1")
	writer := httptest.NewRecorder()
	writer.Body = &bytes.Buffer{}
	s.AttestationRewards(writer, request)
	require.Equal(t, http.StatusOK, writer.Code)
	resp := &structs.AttestationRewardsResponse{}
	require.NoError(t, json.Unmarshal(writer.Body.Bytes(), resp))
	require.Equal(t, 1, len(resp.Data.TotalRewards))
	reward := resp.Data.TotalRewards[0]
	total := int64(0)
	for _, value := range []string{reward.Head, reward.Source, reward.Target, reward.Inactivity} {
		v, err := strconv.ParseInt(value, 10, 64)
		require.NoError(t, err)
		total += v
	}

	// The rewards equal the balance change that epoch processing applies.
	post := st.Copy()
	require.NoError(t, altair.ProcessEpoch(t.Context(), post))
	before, err := st.BalanceAtIndex(0)
	require.NoError(t, err)
	after, err := post.BalanceAtIndex(0)
	require.NoError(t, err)
	assert.Equal(t, int64(after)-int64(before), total)
}

func TestAttestationRewards_IdealRewardsIncludesCompoundingValidatorEffectiveBalance(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig()
	cfg.AltairForkEpoch = 1
	cfg.ElectraForkEpoch = 1
	params.OverrideBeaconConfig(cfg)
	helpers.ClearCache()

	st, err := util.NewBeaconStateElectra()
	require.NoError(t, err)
	require.NoError(t, st.SetSlot(params.BeaconConfig().SlotsPerEpoch*3-1))

	blsKey, err := bls.RandKey()
	require.NoError(t, err)
	withdrawalCredentials := make([]byte, 32)
	withdrawalCredentials[0] = params.BeaconConfig().CompoundingWithdrawalPrefixByte
	validators := []*eth.Validator{
		{
			PublicKey:             blsKey.PublicKey().Marshal(),
			WithdrawalCredentials: withdrawalCredentials,
			ExitEpoch:             params.BeaconConfig().FarFutureEpoch,
			WithdrawableEpoch:     params.BeaconConfig().FarFutureEpoch,
			EffectiveBalance:      params.BeaconConfig().MaxEffectiveBalanceElectra,
		},
	}
	require.NoError(t, st.SetValidators(validators))
	require.NoError(t, st.SetBalances([]uint64{params.BeaconConfig().MaxEffectiveBalanceElectra}))
	require.NoError(t, st.SetInactivityScores(make([]uint64, len(validators))))
	participation := []byte{0b111}
	require.NoError(t, st.SetCurrentParticipationBits(participation))
	require.NoError(t, st.SetPreviousParticipationBits(participation))

	blkRoot, err := st.LatestBlockHeader().HashTreeRoot()
	require.NoError(t, err)
	currentSlot := params.BeaconConfig().SlotsPerEpoch * 3
	headRoot := [32]byte{'h'}
	mockChainService := &mock.ChainService{
		Optimistic:      true,
		OptimisticRoots: map[[32]byte]bool{blkRoot: true},
		Slot:            &currentSlot,
		Root:            headRoot[:],
		Ancestors:       map[[32]byte][32]byte{headRoot: blkRoot},
	}
	s := &Server{
		Stater: &testutil.MockStater{StatesBySlot: map[primitives.Slot]state.BeaconState{
			params.BeaconConfig().SlotsPerEpoch*3 - 1: st,
		}},
		TimeFetcher:           mockChainService,
		OptimisticModeFetcher: mockChainService,
		FinalizationFetcher:   mockChainService,
		HeadFetcher:           mockChainService,
		ForkchoiceFetcher:     mockChainService,
	}

	url := "http://only.the.epoch.number.at.the.end.is.important/1"
	request := httptest.NewRequest("POST", url, nil)
	request.SetPathValue("epoch", "1")
	writer := httptest.NewRecorder()
	writer.Body = &bytes.Buffer{}

	s.AttestationRewards(writer, request)
	require.Equal(t, http.StatusOK, writer.Code)
	resp := &structs.AttestationRewardsResponse{}
	require.NoError(t, json.Unmarshal(writer.Body.Bytes(), resp))

	wantedEffectiveBalance := strconv.FormatUint(params.BeaconConfig().MaxEffectiveBalanceElectra, 10)
	var idealReward *structs.IdealAttestationReward
	for i := range resp.Data.IdealRewards {
		if resp.Data.IdealRewards[i].EffectiveBalance == wantedEffectiveBalance {
			idealReward = &resp.Data.IdealRewards[i]
			break
		}
	}
	require.NotNil(t, idealReward, "ideal_rewards should include a row for a 2048 ETH compounding validator effective balance")
	assert.Equal(t, "20035008", idealReward.Head)
	assert.Equal(t, "20035008", idealReward.Source)
	assert.Equal(t, "37207872", idealReward.Target)
	assert.Equal(t, "0", idealReward.Inactivity)
	assert.NotEqual(t, "0", idealReward.Head)
	assert.NotEqual(t, "0", idealReward.Source)
	assert.NotEqual(t, "0", idealReward.Target)
}

func TestSyncCommitteeRewards(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig()
	cfg.AltairForkEpoch = 1
	params.OverrideBeaconConfig(cfg)
	helpers.ClearCache()

	const valCount = 1024
	// we have to set the proposer index to the value that will be randomly chosen (fortunately it's deterministic)
	const proposerIndex = 84

	st, err := util.NewBeaconStateCapella()
	require.NoError(t, err)
	require.NoError(t, st.SetSlot(params.BeaconConfig().SlotsPerEpoch-1))
	validators := make([]*eth.Validator, 0, valCount)
	secretKeys := make([]bls.SecretKey, 0, valCount)
	for range valCount {
		blsKey, err := bls.RandKey()
		require.NoError(t, err)
		secretKeys = append(secretKeys, blsKey)
		validators = append(validators, &eth.Validator{
			PublicKey:         blsKey.PublicKey().Marshal(),
			ExitEpoch:         params.BeaconConfig().FarFutureEpoch,
			WithdrawableEpoch: params.BeaconConfig().FarFutureEpoch,
			EffectiveBalance:  params.BeaconConfig().MaxEffectiveBalance,
		})
	}
	require.NoError(t, st.SetValidators(validators))
	require.NoError(t, st.SetInactivityScores(make([]uint64, len(validators))))
	syncCommitteePubkeys := make([][]byte, fieldparams.SyncCommitteeLength)
	for i := range fieldparams.SyncCommitteeLength {
		syncCommitteePubkeys[i] = secretKeys[i].PublicKey().Marshal()
	}
	aggPubkey, err := bls.AggregatePublicKeys(syncCommitteePubkeys)
	require.NoError(t, err)
	require.NoError(t, st.SetCurrentSyncCommittee(&eth.SyncCommittee{
		Pubkeys:         syncCommitteePubkeys,
		AggregatePubkey: aggPubkey.Marshal(),
	}))

	b := util.HydrateSignedBeaconBlockCapella(util.NewBeaconBlockCapella())
	b.Block.Slot = 32
	b.Block.ProposerIndex = proposerIndex
	scBits := bitfield.NewBitvector512()
	// last 10 sync committee members didn't perform their duty
	for i := range uint64(fieldparams.SyncCommitteeLength - 10) {
		scBits.SetBitAt(i, true)
	}
	domain, err := signing.Domain(st.Fork(), 0, params.BeaconConfig().DomainSyncCommittee, st.GenesisValidatorsRoot())
	require.NoError(t, err)
	sszBytes := primitives.SSZBytes("")
	r, err := signing.ComputeSigningRoot(&sszBytes, domain)
	require.NoError(t, err)
	// Bits set in sync committee bits determine which validators will be treated as participating in sync committee.
	// These validators have to sign the message.
	sigs := make([]bls.Signature, fieldparams.SyncCommitteeLength-10)
	for i := range sigs {
		sigs[i], err = blst.SignatureFromBytes(secretKeys[i].Sign(r[:]).Marshal())
		require.NoError(t, err)
	}
	aggSig := bls.AggregateSignatures(sigs).Marshal()
	b.Block.Body.SyncAggregate = &eth.SyncAggregate{SyncCommitteeBits: scBits, SyncCommitteeSignature: aggSig}
	sbb, err := blocks.NewSignedBeaconBlock(b)
	require.NoError(t, err)
	phase0block, err := blocks.NewSignedBeaconBlock(util.NewBeaconBlock())
	require.NoError(t, err)

	blkRoot, err := sbb.Block().HashTreeRoot()
	require.NoError(t, err)
	currentSlot := params.BeaconConfig().SlotsPerEpoch
	mockChainService := &mock.ChainService{OptimisticRoots: map[[32]byte]bool{blkRoot: true}, Slot: &currentSlot}
	db := dbutil.SetupDB(t)
	s := &Server{
		Blocker: &testutil.MockBlocker{SlotBlockMap: map[primitives.Slot]interfaces.ReadOnlySignedBeaconBlock{
			0:  phase0block,
			32: sbb,
		}},
		OptimisticModeFetcher: mockChainService,
		FinalizationFetcher:   mockChainService,
		BlockRewardFetcher: &BlockRewardService{
			Replayer: mockstategen.NewReplayerBuilder(mockstategen.WithMockState(st)),
			DB:       db},
	}

	t.Run("ok - filtered vals", func(t *testing.T) {
		balances := make([]uint64, 0, valCount)
		for range valCount {
			balances = append(balances, params.BeaconConfig().MaxEffectiveBalance)
		}
		require.NoError(t, st.SetBalances(balances))

		url := "http://only.the.slot.number.at.the.end.is.important/32"
		var body bytes.Buffer
		pubkey := fmt.Sprintf("%#x", secretKeys[10].PublicKey().Marshal())
		valIds, err := json.Marshal([]string{"20", pubkey})
		require.NoError(t, err)
		_, err = body.Write(valIds)
		require.NoError(t, err)
		request := httptest.NewRequest("POST", url, &body)
		request.SetPathValue("block_id", "32")
		writer := httptest.NewRecorder()
		writer.Body = &bytes.Buffer{}

		s.SyncCommitteeRewards(writer, request)
		assert.Equal(t, http.StatusOK, writer.Code)
		resp := &structs.SyncCommitteeRewardsResponse{}
		require.NoError(t, json.Unmarshal(writer.Body.Bytes(), resp))
		require.Equal(t, 2, len(resp.Data))
		sum := uint64(0)
		for _, scReward := range resp.Data {
			r, err := strconv.ParseUint(scReward.Reward, 10, 64)
			require.NoError(t, err)
			sum += r
		}
		assert.Equal(t, uint64(1396), sum)
		assert.Equal(t, true, resp.ExecutionOptimistic)
		assert.Equal(t, false, resp.Finalized)
	})
	t.Run("ok - all vals", func(t *testing.T) {
		balances := make([]uint64, 0, valCount)
		for range valCount {
			balances = append(balances, params.BeaconConfig().MaxEffectiveBalance)
		}
		require.NoError(t, st.SetBalances(balances))

		url := "http://only.the.slot.number.at.the.end.is.important/32"
		request := httptest.NewRequest("POST", url, nil)
		request.SetPathValue("block_id", "32")
		writer := httptest.NewRecorder()
		writer.Body = &bytes.Buffer{}

		s.SyncCommitteeRewards(writer, request)
		assert.Equal(t, http.StatusOK, writer.Code)
		resp := &structs.SyncCommitteeRewardsResponse{}
		require.NoError(t, json.Unmarshal(writer.Body.Bytes(), resp))
		require.Equal(t, 512, len(resp.Data))
		sum := 0
		for _, scReward := range resp.Data {
			r, err := strconv.Atoi(scReward.Reward)
			require.NoError(t, err)
			sum += r
		}
		assert.Equal(t, 343416, sum)
	})
	t.Run("ok - validator outside sync committee is ignored", func(t *testing.T) {
		balances := make([]uint64, 0, valCount)
		for range valCount {
			balances = append(balances, params.BeaconConfig().MaxEffectiveBalance)
		}
		require.NoError(t, st.SetBalances(balances))

		url := "http://only.the.slot.number.at.the.end.is.important/32"
		var body bytes.Buffer
		pubkey := fmt.Sprintf("%#x", secretKeys[10].PublicKey().Marshal())
		valIds, err := json.Marshal([]string{"20", "999", pubkey})
		require.NoError(t, err)
		_, err = body.Write(valIds)
		require.NoError(t, err)
		request := httptest.NewRequest("POST", url, &body)
		request.SetPathValue("block_id", "32")
		writer := httptest.NewRecorder()
		writer.Body = &bytes.Buffer{}

		s.SyncCommitteeRewards(writer, request)
		assert.Equal(t, http.StatusOK, writer.Code)
		resp := &structs.SyncCommitteeRewardsResponse{}
		require.NoError(t, json.Unmarshal(writer.Body.Bytes(), resp))
		require.Equal(t, 2, len(resp.Data))
		sum := 0
		for _, scReward := range resp.Data {
			r, err := strconv.Atoi(scReward.Reward)
			require.NoError(t, err)
			sum += r
		}
		assert.Equal(t, 1396, sum)
	})
	t.Run("ok - proposer reward is deducted", func(t *testing.T) {
		balances := make([]uint64, 0, valCount)
		for range valCount {
			balances = append(balances, params.BeaconConfig().MaxEffectiveBalance)
		}
		require.NoError(t, st.SetBalances(balances))

		url := "http://only.the.slot.number.at.the.end.is.important/32"
		var body bytes.Buffer
		pubkey := fmt.Sprintf("%#x", secretKeys[10].PublicKey().Marshal())
		valIds, err := json.Marshal([]string{"20", "84", pubkey})
		require.NoError(t, err)
		_, err = body.Write(valIds)
		require.NoError(t, err)
		request := httptest.NewRequest("POST", url, &body)
		request.SetPathValue("block_id", "32")
		writer := httptest.NewRecorder()
		writer.Body = &bytes.Buffer{}

		s.SyncCommitteeRewards(writer, request)
		assert.Equal(t, http.StatusOK, writer.Code)
		resp := &structs.SyncCommitteeRewardsResponse{}
		require.NoError(t, json.Unmarshal(writer.Body.Bytes(), resp))
		require.Equal(t, 3, len(resp.Data))
		sum := 0
		for _, scReward := range resp.Data {
			r, err := strconv.Atoi(scReward.Reward)
			require.NoError(t, err)
			sum += r
		}
		assert.Equal(t, 2094, sum)
	})
	t.Run("invalid validator index/pubkey", func(t *testing.T) {
		balances := make([]uint64, 0, valCount)
		for range valCount {
			balances = append(balances, params.BeaconConfig().MaxEffectiveBalance)
		}
		require.NoError(t, st.SetBalances(balances))

		url := "http://only.the.slot.number.at.the.end.is.important/32"
		var body bytes.Buffer
		valIds, err := json.Marshal([]string{"10", "foo"})
		require.NoError(t, err)
		_, err = body.Write(valIds)
		require.NoError(t, err)
		request := httptest.NewRequest("POST", url, &body)
		request.SetPathValue("block_id", "32")
		writer := httptest.NewRecorder()
		writer.Body = &bytes.Buffer{}

		s.SyncCommitteeRewards(writer, request)
		assert.Equal(t, http.StatusBadRequest, writer.Code)
		e := &httputil.DefaultJsonError{}
		require.NoError(t, json.Unmarshal(writer.Body.Bytes(), e))
		assert.Equal(t, http.StatusBadRequest, e.Code)
		assert.Equal(t, "foo is not a validator index or pubkey", e.Message)
	})
	t.Run("unknown validator pubkey", func(t *testing.T) {
		balances := make([]uint64, 0, valCount)
		for range valCount {
			balances = append(balances, params.BeaconConfig().MaxEffectiveBalance)
		}
		require.NoError(t, st.SetBalances(balances))

		url := "http://only.the.slot.number.at.the.end.is.important/32"
		var body bytes.Buffer
		privkey, err := bls.RandKey()
		require.NoError(t, err)
		pubkey := fmt.Sprintf("%#x", privkey.PublicKey().Marshal())
		valIds, err := json.Marshal([]string{"10", pubkey})
		require.NoError(t, err)
		_, err = body.Write(valIds)
		require.NoError(t, err)
		request := httptest.NewRequest("POST", url, &body)
		request.SetPathValue("block_id", "32")
		writer := httptest.NewRecorder()
		writer.Body = &bytes.Buffer{}

		s.SyncCommitteeRewards(writer, request)
		assert.Equal(t, http.StatusBadRequest, writer.Code)
		e := &httputil.DefaultJsonError{}
		require.NoError(t, json.Unmarshal(writer.Body.Bytes(), e))
		assert.Equal(t, http.StatusBadRequest, e.Code)
		assert.Equal(t, "No validator index found for pubkey "+pubkey, e.Message)
	})
	t.Run("validator index too large", func(t *testing.T) {
		balances := make([]uint64, 0, valCount)
		for range valCount {
			balances = append(balances, params.BeaconConfig().MaxEffectiveBalance)
		}
		require.NoError(t, st.SetBalances(balances))

		url := "http://only.the.slot.number.at.the.end.is.important/32"
		var body bytes.Buffer
		valIds, err := json.Marshal([]string{"10", "9999"})
		require.NoError(t, err)
		_, err = body.Write(valIds)
		require.NoError(t, err)
		request := httptest.NewRequest("POST", url, &body)
		request.SetPathValue("block_id", "32")
		writer := httptest.NewRecorder()
		writer.Body = &bytes.Buffer{}

		s.SyncCommitteeRewards(writer, request)
		assert.Equal(t, http.StatusBadRequest, writer.Code)
		e := &httputil.DefaultJsonError{}
		require.NoError(t, json.Unmarshal(writer.Body.Bytes(), e))
		assert.Equal(t, http.StatusBadRequest, e.Code)
		assert.Equal(t, "Validator index 9999 is too large. Maximum allowed index is 1023", e.Message)
	})
	t.Run("phase 0", func(t *testing.T) {
		balances := make([]uint64, 0, valCount)
		for range valCount {
			balances = append(balances, params.BeaconConfig().MaxEffectiveBalance)
		}
		require.NoError(t, st.SetBalances(balances))

		url := "http://only.the.slot.number.at.the.end.is.important/0"
		request := httptest.NewRequest("POST", url, nil)
		request.SetPathValue("block_id", "0")
		writer := httptest.NewRecorder()
		writer.Body = &bytes.Buffer{}

		s.SyncCommitteeRewards(writer, request)
		assert.Equal(t, http.StatusBadRequest, writer.Code)
		e := &httputil.DefaultJsonError{}
		require.NoError(t, json.Unmarshal(writer.Body.Bytes(), e))
		assert.Equal(t, http.StatusBadRequest, e.Code)
		assert.Equal(t, "Sync committee rewards are not supported for Phase 0", e.Message)
	})
	t.Run("optimistic checked per block root", func(t *testing.T) {
		balances := make([]uint64, 0, valCount)
		for range valCount {
			balances = append(balances, params.BeaconConfig().MaxEffectiveBalance)
		}
		require.NoError(t, st.SetBalances(balances))

		// Use a mock where the block root is NOT optimistic.
		nonOptMock := &mock.ChainService{OptimisticRoots: map[[32]byte]bool{}, Slot: &currentSlot}
		nonOptServer := &Server{
			Blocker: &testutil.MockBlocker{SlotBlockMap: map[primitives.Slot]interfaces.ReadOnlySignedBeaconBlock{
				0:  phase0block,
				32: sbb,
			}},
			OptimisticModeFetcher: nonOptMock,
			FinalizationFetcher:   nonOptMock,
			BlockRewardFetcher: &BlockRewardService{
				Replayer: mockstategen.NewReplayerBuilder(mockstategen.WithMockState(st)),
				DB:       db,
			},
		}

		url := "http://only.the.slot.number.at.the.end.is.important/32"
		request := httptest.NewRequest("POST", url, nil)
		request.SetPathValue("block_id", "32")
		writer := httptest.NewRecorder()
		writer.Body = &bytes.Buffer{}

		nonOptServer.SyncCommitteeRewards(writer, request)
		assert.Equal(t, http.StatusOK, writer.Code)
		resp := &structs.SyncCommitteeRewardsResponse{}
		require.NoError(t, json.Unmarshal(writer.Body.Bytes(), resp))
		assert.Equal(t, false, resp.ExecutionOptimistic)
		assert.Equal(t, blkRoot, nonOptMock.OptimisticCheckRootReceived)
	})
}
