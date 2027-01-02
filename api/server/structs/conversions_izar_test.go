package structs

import (
	"encoding/json"
	"fmt"
	"testing"

	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	eth "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/ethereum/go-ethereum/common/hexutil"
)

func TestVRFProofToConsensus(t *testing.T) {
	proof := testBlockIzarProto().Body.RandaoReveal

	t.Run("round trip", func(t *testing.T) {
		decoded, err := VRFProofToConsensus(encodeHexSlice(proof))
		require.NoError(t, err)
		require.DeepEqual(t, proof, decoded)
	})

	t.Run("wrong node count", func(t *testing.T) {
		_, err := VRFProofToConsensus(encodeHexSlice(proof)[1:])
		require.ErrorContains(t, "VRF proof of 32 nodes, expected 33", err)
	})

	t.Run("wrong node length", func(t *testing.T) {
		nodes := encodeHexSlice(proof)
		nodes[3] = "0x01"
		_, err := VRFProofToConsensus(nodes)
		require.ErrorContains(t, "[3]", err)
	})
}

func TestBeaconBlockIzar_ToConsensus(t *testing.T) {
	t.Run("round trip", func(t *testing.T) {
		expected := testBlockIzarProto()

		actual, err := BeaconBlockIzarFromConsensus(expected).ToConsensus()
		require.NoError(t, err)
		requireSameRoot(t, expected, actual)
	})

	t.Run("randao reveal encoded as a list of nodes", func(t *testing.T) {
		encoded, err := json.Marshal(BeaconBlockIzarFromConsensus(testBlockIzarProto()).Body)
		require.NoError(t, err)

		var body map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(encoded, &body))

		var randaoReveal []string
		require.NoError(t, json.Unmarshal(body["randao_reveal"], &randaoReveal))
		require.Equal(t, fieldparams.VRFProofNodes, len(randaoReveal))
		require.Equal(t, hexutil.Encode(fillByteSlice(fieldparams.VRFNodeLength, 1)), randaoReveal[1])
	})

	t.Run("nil body", func(t *testing.T) {
		block := BeaconBlockIzarFromConsensus(testBlockIzarProto())
		block.Body = nil
		_, err := block.ToConsensus()
		require.ErrorContains(t, "Body", err)
	})

	t.Run("BLS signed bid", func(t *testing.T) {
		block := BeaconBlockIzarFromConsensus(testBlockIzarProto())
		block.Body.SignedExecutionPayloadBid.Signature = hexutil.Encode(fillByteSlice(fieldparams.BLSSignatureLength, 0x01))
		_, err := block.ToConsensus()
		require.ErrorContains(t, "SignedExecutionPayloadBid.Signature", err)
	})

	t.Run("too many attestations", func(t *testing.T) {
		block := BeaconBlockIzarFromConsensus(testBlockIzarProto())
		attestation := block.Body.Attestations[0]
		block.Body.Attestations = make([]*AttestationIzar, params.BeaconConfig().MaxAttestationsIzar+1)
		for i := range block.Body.Attestations {
			block.Body.Attestations[i] = attestation
		}

		_, err := block.ToConsensus()
		require.ErrorContains(t, "Attestations", err)
	})
}

func TestSignedBeaconBlockIzar_ToConsensus(t *testing.T) {
	expected := &eth.SignedBeaconBlockIzar{Block: testBlockIzarProto(), Signature: testXMSSSignature(0x71)}

	t.Run("round trip", func(t *testing.T) {
		actual, err := SignedBeaconBlockIzarFromConsensus(expected).ToConsensus()
		require.NoError(t, err)
		requireSameRoot(t, expected, actual)
	})

	t.Run("short signature", func(t *testing.T) {
		block := SignedBeaconBlockIzarFromConsensus(expected)
		block.Signature = "0x01"
		_, err := block.ToConsensus()
		require.ErrorContains(t, "Signature", err)
	})

	t.Run("bad message", func(t *testing.T) {
		block := SignedBeaconBlockIzarFromConsensus(expected)
		block.Message.Slot = "x"
		_, err := block.ToConsensus()
		require.ErrorContains(t, "Message.Slot", err)
	})
}

func TestBlockContentsIzar_ToConsensus(t *testing.T) {
	expectedBlock, expectedEnvelope := testBlockIzarProto(), testEnvelopeIzarProto()
	expectedProofs := [][]byte{fillByteSlice(fieldparams.BLSPubkeyLength, 0x72)}
	expectedBlobs := [][]byte{fillByteSlice(fieldparams.BlobSize, 0x73)}

	contents, err := BlockContentsIzarFromConsensus(expectedBlock, expectedEnvelope, expectedProofs, expectedBlobs)
	require.NoError(t, err)

	block, envelope, proofs, blobs, err := contents.ToConsensus()
	require.NoError(t, err)
	requireSameRoot(t, expectedBlock, block)
	requireSameRoot(t, expectedEnvelope, envelope)
	require.DeepEqual(t, expectedProofs, proofs)
	require.DeepEqual(t, expectedBlobs, blobs)
}

func TestSignedExecutionPayloadEnvelopeContentsIzar_ToConsensus(t *testing.T) {
	expected := &eth.SignedExecutionPayloadEnvelopeIzar{Message: testEnvelopeIzarProto(), Signature: testXMSSSignature(0x74)}
	expectedProofs := [][]byte{fillByteSlice(fieldparams.BLSPubkeyLength, 0x75)}

	contents, err := SignedExecutionPayloadEnvelopeContentsIzarFromConsensus(expected, expectedProofs, nil)
	require.NoError(t, err)

	envelope, proofs, blobs, err := contents.ToConsensus()
	require.NoError(t, err)
	requireSameRoot(t, expected, envelope)
	require.DeepEqual(t, expectedProofs, proofs)
	require.Equal(t, 0, len(blobs))
}

func TestExecutionRequestsIzar_ToConsensus(t *testing.T) {
	t.Run("round trip", func(t *testing.T) {
		expected := testExecutionRequestsIzarProto()

		requests := ExecutionRequestsIzarFromConsensus(expected)
		require.Equal(t, 1, len(requests.LegacyBuilderDeposits))
		require.Equal(t, hexutil.Encode(expected.BuilderDeposits[0].Pubkey), requests.BuilderDeposits[0].Pubkey)
		actual, err := requests.ToConsensus()
		require.NoError(t, err)
		requireSameRoot(t, expected, actual)
	})

	t.Run("nil requests", func(t *testing.T) {
		var requests *ExecutionRequestsIzar
		_, err := requests.ToConsensus()
		require.ErrorContains(t, "ExecutionRequestsIzar", err)
	})

	params.SetupTestConfigCleanup(t)
	limits := params.BeaconConfig().Copy()
	limits.MaxLegacyBuilderDepositRequestsPerPayload = 2
	limits.MaxValidatorDepositRequestsPerPayload = 3
	limits.MaxBuilderDepositRequestsPerPayload = 4
	params.OverrideBeaconConfig(limits)
	for _, tt := range []struct {
		name  string
		grow  func(*ExecutionRequestsIzar)
		limit uint64
	}{
		{
			name:  "too many legacy builder deposits",
			limit: limits.MaxLegacyBuilderDepositRequestsPerPayload,
			grow: func(r *ExecutionRequestsIzar) {
				r.LegacyBuilderDeposits = make([]*BuilderDepositRequest, limits.MaxLegacyBuilderDepositRequestsPerPayload+1)
			},
		},
		{
			name:  "too many validator deposits",
			limit: limits.MaxValidatorDepositRequestsPerPayload,
			grow: func(r *ExecutionRequestsIzar) {
				r.ValidatorDeposits = make([]*ValidatorDepositRequest, limits.MaxValidatorDepositRequestsPerPayload+1)
			},
		},
		{
			name:  "too many builder deposits",
			limit: limits.MaxBuilderDepositRequestsPerPayload,
			grow: func(r *ExecutionRequestsIzar) {
				r.BuilderDeposits = make([]*BuilderDepositRequestIzar, limits.MaxBuilderDepositRequestsPerPayload+1)
			},
		},
		{
			name:  "too many validator registrations",
			limit: limits.MaxValidatorPQRegistrationRequestsPerPayload,
			grow: func(r *ExecutionRequestsIzar) {
				r.ValidatorPQRegistrations = make([]*ValidatorPQRegistrationRequest, limits.MaxValidatorPQRegistrationRequestsPerPayload+1)
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			requests := ExecutionRequestsIzarFromConsensus(testExecutionRequestsIzarProto())
			tt.grow(requests)
			_, err := requests.ToConsensus()
			require.ErrorContains(t, fmt.Sprintf("exceeds max of %d", tt.limit), err)
		})
	}

	for _, tt := range []struct {
		name string
		edit func(*ExecutionRequestsIzar)
		want string
	}{
		{name: "nil validator deposit", edit: func(r *ExecutionRequestsIzar) { r.ValidatorDeposits[0] = nil }, want: "ExecutionRequests.ValidatorDeposits[0]"},
		{name: "BLS validator deposit key", edit: func(r *ExecutionRequestsIzar) {
			r.ValidatorDeposits[0].Pubkey = hexutil.Encode(fillByteSlice(fieldparams.BLSPubkeyLength, 1))
		}, want: "ExecutionRequests.ValidatorDeposits[0].Pubkey"},
		{name: "short VRF root", edit: func(r *ExecutionRequestsIzar) { r.ValidatorDeposits[0].VrfRoot = "0x01" }, want: "VrfRoot"},
		{name: "short validator execution address", edit: func(r *ExecutionRequestsIzar) { r.ValidatorDeposits[0].ExecutionAddress = "0x01" }, want: "ValidatorDeposits[0].ExecutionAddress"},
		{name: "bad max effective balance", edit: func(r *ExecutionRequestsIzar) { r.ValidatorDeposits[0].MaxEffectiveBalance = "x" }, want: "MaxEffectiveBalance"},
		{name: "bad validator deposit amount", edit: func(r *ExecutionRequestsIzar) { r.ValidatorDeposits[0].Amount = "x" }, want: "ValidatorDeposits[0].Amount"},
		{name: "nil builder deposit", edit: func(r *ExecutionRequestsIzar) { r.BuilderDeposits[0] = nil }, want: "ExecutionRequests.BuilderDeposits[0]"},
		{name: "BLS builder deposit key", edit: func(r *ExecutionRequestsIzar) {
			r.BuilderDeposits[0].Pubkey = hexutil.Encode(fillByteSlice(fieldparams.BLSPubkeyLength, 1))
		}, want: "ExecutionRequests.BuilderDeposits[0].Pubkey"},
		{name: "short builder execution address", edit: func(r *ExecutionRequestsIzar) { r.BuilderDeposits[0].ExecutionAddress = "0x01" }, want: "BuilderDeposits[0].ExecutionAddress"},
		{name: "bad builder deposit amount", edit: func(r *ExecutionRequestsIzar) { r.BuilderDeposits[0].Amount = "x" }, want: "BuilderDeposits[0].Amount"},
		{name: "bad legacy builder deposit", edit: func(r *ExecutionRequestsIzar) { r.LegacyBuilderDeposits[0].Amount = "x" }, want: "ExecutionRequests.BuilderDeposits[0]"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			requests := ExecutionRequestsIzarFromConsensus(testExecutionRequestsIzarProto())
			tt.edit(requests)
			_, err := requests.ToConsensus()
			require.ErrorContains(t, tt.want, err)
		})
	}
}

func TestSingleAttestation_ToConsensusIzar(t *testing.T) {
	expected := &eth.SingleAttestationIzar{
		CommitteeId:   1,
		AttesterIndex: 8,
		Data:          testAttestationDataProto(),
		Signature:     testXMSSSignature(0x77),
	}

	t.Run("round trip", func(t *testing.T) {
		actual, err := SingleAttIzarFromConsensus(expected).ToConsensusIzar()
		require.NoError(t, err)
		requireSameRoot(t, expected, actual)
	})

	t.Run("BLS signature", func(t *testing.T) {
		attestation := SingleAttIzarFromConsensus(expected)
		attestation.Signature = hexutil.Encode(fillByteSlice(fieldparams.BLSSignatureLength, 0x01))
		_, err := attestation.ToConsensusIzar()
		require.ErrorContains(t, "Signature", err)
	})
}

func TestPayloadAttestationMessage_ToConsensusIzar(t *testing.T) {
	expected := &eth.PayloadAttestationMessageIzar{
		ValidatorIndex: 5,
		Data: &eth.PayloadAttestationData{
			BeaconBlockRoot: fillByteSlice(fieldparams.RootLength, 0x78),
			Slot:            6,
			PayloadPresent:  true,
		},
		Signature: testXMSSSignature(0x79),
	}

	actual, err := PayloadAttestationMessageIzarFromConsensus(expected).ToConsensusIzar()
	require.NoError(t, err)
	requireSameRoot(t, expected, actual)
}

func TestSignedProposerPreferences_ToConsensusIzar(t *testing.T) {
	preferences, err := validProposerPreferences().ToConsensus()
	require.NoError(t, err)

	expected := &eth.SignedProposerPreferencesIzar{Message: preferences, Signature: testXMSSSignature(0x7a)}

	t.Run("round trip", func(t *testing.T) {
		actual, err := SignedProposerPreferencesIzarFromConsensus(expected).ToConsensusIzar()
		require.NoError(t, err)
		requireSameRoot(t, expected, actual)
	})

	t.Run("nil message", func(t *testing.T) {
		_, err := (&SignedProposerPreferences{Signature: hexutil.Encode(testXMSSSignature(0x7a))}).ToConsensusIzar()
		require.ErrorContains(t, "Message", err)
	})

	t.Run("bad message", func(t *testing.T) {
		signed := SignedProposerPreferencesIzarFromConsensus(expected)
		signed.Message.ValidatorIndex = "x"
		_, err := signed.ToConsensusIzar()
		require.ErrorContains(t, "Message.ValidatorIndex", err)
	})

	t.Run("BLS signature", func(t *testing.T) {
		signed := SignedProposerPreferencesIzarFromConsensus(expected)
		signed.Signature = hexutil.Encode(fillByteSlice(fieldparams.BLSSignatureLength, 1))
		_, err := signed.ToConsensusIzar()
		require.ErrorContains(t, "Signature", err)
	})
}

func TestValidatorIzar_ToConsensus(t *testing.T) {
	expected := &eth.ValidatorIzar{
		Version:                    []byte{0},
		PublicKey:                  fillByteSlice(fieldparams.XMSSPubkeyLength, 0x7b),
		VrfRoot:                    fillByteSlice(fieldparams.VRFNodeLength, 0x7c),
		ExecutionAddress:           fillByteSlice(fieldparams.FeeRecipientLength, 0x7d),
		MaxEffectiveBalance:        8192_000_000_000,
		EffectiveBalance:           32_000_000_000,
		ActivationEligibilityEpoch: 1,
		ActivationEpoch:            2,
		ExitEpoch:                  3,
		WithdrawableEpoch:          4,
	}

	t.Run("round trip", func(t *testing.T) {
		actual, err := ValidatorIzarFromConsensus(expected).ToConsensus()
		require.NoError(t, err)
		requireSameRoot(t, expected, actual)
	})

	t.Run("BLS public key", func(t *testing.T) {
		validator := ValidatorIzarFromConsensus(expected)
		validator.Pubkey = hexutil.Encode(fillByteSlice(fieldparams.BLSPubkeyLength, 0x01))
		_, err := validator.ToConsensus()
		require.ErrorContains(t, "Pubkey", err)
	})
}

func testXMSSSignature(value byte) []byte {
	return fillByteSlice(fieldparams.XMSSSignatureLength, value)
}

func testAttestationDataProto() *eth.AttestationData {
	return &eth.AttestationData{
		Slot:            10,
		CommitteeIndex:  0,
		BeaconBlockRoot: fillByteSlice(fieldparams.RootLength, 0x01),
		Source:          &eth.Checkpoint{Epoch: 1, Root: fillByteSlice(fieldparams.RootLength, 0x02)},
		Target:          &eth.Checkpoint{Epoch: 2, Root: fillByteSlice(fieldparams.RootLength, 0x03)},
	}
}

func testAttestationIzarProto() *eth.AttestationIzar {
	committeeBits := make([]byte, (params.BeaconConfig().MaxCommitteesPerSlot+7)/8)
	committeeBits[0] = 0x01

	return &eth.AttestationIzar{
		AggregationBits: []byte{0b00001101},
		Data:            testAttestationDataProto(),
		CommitteeBits:   committeeBits,
		Signatures:      [][]byte{testXMSSSignature(0x79), testXMSSSignature(0x7a)},
	}
}

func testIndexedAttestationIzarProto() *eth.IndexedAttestationIzar {
	return &eth.IndexedAttestationIzar{
		AttestingIndices: []uint64{1, 5},
		Data:             testAttestationDataProto(),
		Signatures:       [][]byte{testXMSSSignature(0x0a), testXMSSSignature(0x0b)},
	}
}

func testSignedHeaderIzarProto(value byte) *eth.SignedBeaconBlockHeaderIzar {
	return &eth.SignedBeaconBlockHeaderIzar{
		Header: &eth.BeaconBlockHeader{
			Slot:          3,
			ProposerIndex: 4,
			ParentRoot:    fillByteSlice(fieldparams.RootLength, value),
			StateRoot:     fillByteSlice(fieldparams.RootLength, value),
			BodyRoot:      fillByteSlice(fieldparams.RootLength, value),
		},
		Signature: testXMSSSignature(value),
	}
}

func testExecutionRequestsIzarProto() *enginev1.ExecutionRequestsIzar {
	return &enginev1.ExecutionRequestsIzar{
		Withdrawals: []*enginev1.WithdrawalRequest{{
			SourceAddress:   fillByteSlice(fieldparams.FeeRecipientLength, 0x50),
			ValidatorPubkey: fillByteSlice(fieldparams.BLSPubkeyLength, 0x51),
			Amount:          7,
		}},
		LegacyBuilderDeposits: []*enginev1.BuilderDepositRequest{{
			Pubkey:                fillByteSlice(fieldparams.BLSPubkeyLength, 0x52),
			WithdrawalCredentials: fillByteSlice(fieldparams.RootLength, 0x53),
			Amount:                8,
			Signature:             fillByteSlice(fieldparams.BLSSignatureLength, 0x54),
		}},
		ValidatorPqRegistrations: []*enginev1.ValidatorPQRegistrationRequest{{
			SourceAddress:   fillByteSlice(fieldparams.FeeRecipientLength, 0x55),
			ValidatorPubkey: fillByteSlice(fieldparams.BLSPubkeyLength, 0x56),
			PqData:          fillByteSlice(fieldparams.ValidatorPQDataLength, 0x57),
			SweepThreshold:  []byte{0x02, 0x01},
		}},
		BuilderPqRegistrations: []*enginev1.BuilderPQRegistrationRequest{{
			SourceAddress: fillByteSlice(fieldparams.FeeRecipientLength, 0x58),
			BuilderPubkey: fillByteSlice(fieldparams.BLSPubkeyLength, 0x59),
			PqData:        fillByteSlice(fieldparams.BuilderPQDataLength, 0x5a),
		}},
		ValidatorDeposits: []*enginev1.ValidatorDepositRequest{{
			Pubkey:              fillByteSlice(fieldparams.XMSSPubkeyLength, 0x5b),
			VrfRoot:             fillByteSlice(fieldparams.VRFNodeLength, 0x5c),
			ExecutionAddress:    fillByteSlice(fieldparams.FeeRecipientLength, 0x5d),
			MaxEffectiveBalance: 9,
			Amount:              10,
		}},
		BuilderDeposits: []*enginev1.BuilderDepositRequestIzar{{
			Pubkey:           fillByteSlice(fieldparams.XMSSPubkeyLength, 0x5e),
			ExecutionAddress: fillByteSlice(fieldparams.FeeRecipientLength, 0x5f),
			Amount:           11,
		}},
	}
}

func testEnvelopeIzarProto() *eth.ExecutionPayloadEnvelopeIzar {
	gloas := testEnvelopeProto()

	return &eth.ExecutionPayloadEnvelopeIzar{
		Payload:               gloas.Payload,
		ExecutionRequests:     testExecutionRequestsIzarProto(),
		BuilderIndex:          gloas.BuilderIndex,
		BeaconBlockRoot:       gloas.BeaconBlockRoot,
		ParentBeaconBlockRoot: gloas.ParentBeaconBlockRoot,
	}
}

func testBlockIzarProto() *eth.BeaconBlockIzar {
	randaoReveal := make([][]byte, fieldparams.VRFProofNodes)
	for i := range randaoReveal {
		randaoReveal[i] = fillByteSlice(fieldparams.VRFNodeLength, byte(i))
	}

	return &eth.BeaconBlockIzar{
		Slot:          12,
		ProposerIndex: 3,
		ParentRoot:    fillByteSlice(fieldparams.RootLength, 0x61),
		StateRoot:     fillByteSlice(fieldparams.RootLength, 0x62),
		Body: &eth.BeaconBlockBodyIzar{
			RandaoReveal: randaoReveal,
			Graffiti:     fillByteSlice(fieldparams.RootLength, 0x65),
			ProposerSlashings: []*eth.ProposerSlashingIzar{{
				Header_1: testSignedHeaderIzarProto(0x66),
				Header_2: testSignedHeaderIzarProto(0x67),
			}},
			AttesterSlashings: []*eth.AttesterSlashingIzar{{
				Attestation_1: testIndexedAttestationIzarProto(),
				Attestation_2: testIndexedAttestationIzarProto(),
			}},
			Attestations: []*eth.AttestationIzar{testAttestationIzarProto()},
			SignedExecutionPayloadBid: &eth.SignedExecutionPayloadBidIzar{
				Message: &eth.ExecutionPayloadBid{
					ParentBlockHash:       fillByteSlice(fieldparams.RootLength, 0x68),
					ParentBlockRoot:       fillByteSlice(fieldparams.RootLength, 0x69),
					BlockHash:             fillByteSlice(fieldparams.RootLength, 0x6a),
					PrevRandao:            fillByteSlice(fieldparams.RootLength, 0x6b),
					FeeRecipient:          fillByteSlice(fieldparams.FeeRecipientLength, 0x6c),
					GasLimit:              30_000_000,
					BuilderIndex:          2,
					Slot:                  12,
					BlobKzgCommitments:    [][]byte{},
					ExecutionRequestsRoot: fillByteSlice(fieldparams.RootLength, 0x6d),
				},
				Signature: testXMSSSignature(0x6e),
			},
			ParentExecutionRequests: testExecutionRequestsIzarProto(),
		},
	}
}

func requireSameRoot(t *testing.T, expected, actual interface{ HashTreeRoot() ([32]byte, error) }) {
	expectedRoot, err := expected.HashTreeRoot()
	require.NoError(t, err)

	actualRoot, err := actual.HashTreeRoot()
	require.NoError(t, err)

	require.Equal(t, expectedRoot, actualRoot)
}

func TestBeaconBlockIzar_ToGeneric(t *testing.T) {
	expected := &eth.SignedBeaconBlockIzar{Block: testBlockIzarProto(), Signature: testXMSSSignature(0x71)}

	signed, err := SignedBeaconBlockIzarFromConsensus(expected).ToGeneric()
	require.NoError(t, err)
	requireSameRoot(t, expected, signed.GetIzar())

	block, err := BeaconBlockIzarFromConsensus(expected.Block).ToGeneric()
	require.NoError(t, err)
	requireSameRoot(t, expected.Block, block.GetIzar())

	var nilSigned *SignedBeaconBlockIzar
	_, err = nilSigned.ToGeneric()
	require.ErrorContains(t, "convert block to consensus", err)
	var nilBlock *BeaconBlockIzar
	_, err = nilBlock.ToGeneric()
	require.ErrorContains(t, "convert block to consensus", err)
}

func TestSignedBeaconBlockMessageJsoner_Izar(t *testing.T) {
	expected := &eth.SignedBeaconBlockIzar{Block: testBlockIzarProto(), Signature: testXMSSSignature(0x71)}
	block, err := blocks.NewSignedBeaconBlock(expected)
	require.NoError(t, err)

	jsoner, err := SignedBeaconBlockMessageJsoner(block)
	require.NoError(t, err)
	require.Equal(t, hexutil.Encode(expected.Signature), jsoner.SigString())

	raw, err := jsoner.MessageRawJson()
	require.NoError(t, err)
	var message BeaconBlockIzar
	require.NoError(t, json.Unmarshal(raw, &message))
	actual, err := message.ToConsensus()
	require.NoError(t, err)
	requireSameRoot(t, expected.Block, actual)
}

func TestExecutionPayloadEnvelopeJSON_Izar(t *testing.T) {
	envelope := testEnvelopeIzarProto()
	signed := &eth.SignedExecutionPayloadEnvelopeIzar{Message: envelope, Signature: testXMSSSignature(0x74)}

	raw, err := ExecutionPayloadEnvelopeJSON(envelope)
	require.NoError(t, err)
	decoded, err := ExecutionPayloadEnvelopeFromJSON(version.Izar, raw)
	require.NoError(t, err)
	izar, ok := decoded.(*eth.ExecutionPayloadEnvelopeIzar)
	require.Equal(t, true, ok)
	requireSameRoot(t, envelope, izar)

	raw, err = SignedExecutionPayloadEnvelopeJSON(signed)
	require.NoError(t, err)
	var signedJSON SignedExecutionPayloadEnvelopeIzar
	require.NoError(t, json.Unmarshal(raw, &signedJSON))
	actual, err := signedJSON.ToConsensus()
	require.NoError(t, err)
	requireSameRoot(t, signed, actual)

	_, err = ExecutionPayloadEnvelopeFromJSON(version.Izar, []byte("{"))
	require.NotNil(t, err)
}

func TestIzarContainers_DecodeErrors(t *testing.T) {
	bls := hexutil.Encode(fillByteSlice(fieldparams.BLSSignatureLength, 1))
	block := func() *BeaconBlockIzar { return BeaconBlockIzarFromConsensus(testBlockIzarProto()) }

	for _, tt := range []struct {
		name string
		edit func(*BeaconBlockIzar)
		want string
	}{
		{name: "slot", edit: func(b *BeaconBlockIzar) { b.Slot = "x" }, want: "Slot"},
		{name: "proposer index", edit: func(b *BeaconBlockIzar) { b.ProposerIndex = "x" }, want: "ProposerIndex"},
		{name: "parent root", edit: func(b *BeaconBlockIzar) { b.ParentRoot = "0x01" }, want: "ParentRoot"},
		{name: "state root", edit: func(b *BeaconBlockIzar) { b.StateRoot = "0x01" }, want: "StateRoot"},
		{name: "nil bid", edit: func(b *BeaconBlockIzar) { b.Body.SignedExecutionPayloadBid = nil }, want: "Body.SignedExecutionPayloadBid: nil value"},
		{name: "nil bid message", edit: func(b *BeaconBlockIzar) { b.Body.SignedExecutionPayloadBid.Message = nil }, want: "SignedExecutionPayloadBid.Message"},
		{name: "randao reveal", edit: func(b *BeaconBlockIzar) { b.Body.RandaoReveal = b.Body.RandaoReveal[1:] }, want: "RandaoReveal"},
		{name: "graffiti", edit: func(b *BeaconBlockIzar) { b.Body.Graffiti = "0x01" }, want: "Graffiti"},
		{name: "too many proposer slashings", edit: func(b *BeaconBlockIzar) {
			b.Body.ProposerSlashings = make([]*ProposerSlashing, params.BeaconConfig().MaxProposerSlashings+1)
		}, want: "ProposerSlashings"},
		{name: "nil proposer slashing", edit: func(b *BeaconBlockIzar) { b.Body.ProposerSlashings[0] = nil }, want: "ProposerSlashings[0]"},
		{name: "nil first header", edit: func(b *BeaconBlockIzar) { b.Body.ProposerSlashings[0].SignedHeader1 = nil }, want: "ProposerSlashings[0].SignedHeader1"},
		{name: "nil second header", edit: func(b *BeaconBlockIzar) { b.Body.ProposerSlashings[0].SignedHeader2 = nil }, want: "ProposerSlashings[0].SignedHeader2"},
		{name: "nil header message", edit: func(b *BeaconBlockIzar) { b.Body.ProposerSlashings[0].SignedHeader1.Message = nil }, want: "SignedHeader1.Message"},
		{name: "BLS header signature", edit: func(b *BeaconBlockIzar) { b.Body.ProposerSlashings[0].SignedHeader2.Signature = bls }, want: "SignedHeader2.Signature"},
		{name: "too many attester slashings", edit: func(b *BeaconBlockIzar) {
			b.Body.AttesterSlashings = make([]*AttesterSlashingIzar, params.BeaconConfig().MaxAttesterSlashingsElectra+1)
		}, want: "AttesterSlashings"},
		{name: "nil attester slashing", edit: func(b *BeaconBlockIzar) { b.Body.AttesterSlashings[0] = nil }, want: "AttesterSlashings[0]"},
		{name: "nil first attestation", edit: func(b *BeaconBlockIzar) { b.Body.AttesterSlashings[0].Attestation1 = nil }, want: "AttesterSlashings[0].Attestation1"},
		{name: "nil second attestation", edit: func(b *BeaconBlockIzar) { b.Body.AttesterSlashings[0].Attestation2 = nil }, want: "AttesterSlashings[0].Attestation2"},
		{name: "attesting index", edit: func(b *BeaconBlockIzar) { b.Body.AttesterSlashings[0].Attestation1.AttestingIndices[1] = "x" }, want: "Attestation1.AttestingIndices[1]"},
		{name: "nil indexed data", edit: func(b *BeaconBlockIzar) { b.Body.AttesterSlashings[0].Attestation2.Data = nil }, want: "Attestation2.Data"},
		{name: "bad indexed data", edit: func(b *BeaconBlockIzar) { b.Body.AttesterSlashings[0].Attestation2.Data.Slot = "x" }, want: "Attestation2.Data.Slot"},
		{name: "BLS indexed signature", edit: func(b *BeaconBlockIzar) { b.Body.AttesterSlashings[0].Attestation1.Signature[1] = bls }, want: "Attestation1.Signature[1]"},
		{name: "nil attestation", edit: func(b *BeaconBlockIzar) { b.Body.Attestations[0] = nil }, want: "Attestations.[0]"},
		{name: "aggregation bits", edit: func(b *BeaconBlockIzar) { b.Body.Attestations[0].AggregationBits = "x" }, want: "AggregationBits"},
		{name: "nil attestation data", edit: func(b *BeaconBlockIzar) { b.Body.Attestations[0].Data = nil }, want: "Attestations.[0].Data"},
		{name: "bad attestation data", edit: func(b *BeaconBlockIzar) { b.Body.Attestations[0].Data.Slot = "x" }, want: "Attestations.[0].Data.Slot"},
		{name: "bad committee bits", edit: func(b *BeaconBlockIzar) { b.Body.Attestations[0].CommitteeBits = "x" }, want: "CommitteeBits"},
		{name: "short committee bits", edit: func(b *BeaconBlockIzar) { b.Body.Attestations[0].CommitteeBits = "0x01" }, want: "committee bits of 1 bytes, expected 8"},
		{name: "BLS attestation signature", edit: func(b *BeaconBlockIzar) { b.Body.Attestations[0].Signature[0] = bls }, want: "Attestations.[0].Signature[0]"},
		{name: "bad bid message", edit: func(b *BeaconBlockIzar) { b.Body.SignedExecutionPayloadBid.Message.Slot = "x" }, want: "SignedExecutionPayloadBid.Message"},
		{name: "bad parent requests", edit: func(b *BeaconBlockIzar) { b.Body.ParentExecutionRequests.BuilderDeposits[0].Amount = "x" }, want: "ParentExecutionRequests"},
	} {
		t.Run("block "+tt.name, func(t *testing.T) {
			b := block()
			tt.edit(b)
			_, err := b.ToConsensus()
			require.ErrorContains(t, tt.want, err)
		})
	}

	t.Run("block without parent requests", func(t *testing.T) {
		b := block()
		b.Body.ParentExecutionRequests = nil
		decoded, err := b.ToConsensus()
		require.NoError(t, err)
		require.Equal(t, true, decoded.Body.ParentExecutionRequests == nil)
	})

	envelope := func() *SignedExecutionPayloadEnvelopeContentsIzar {
		c, err := SignedExecutionPayloadEnvelopeContentsIzarFromConsensus(
			&eth.SignedExecutionPayloadEnvelopeIzar{Message: testEnvelopeIzarProto(), Signature: testXMSSSignature(0x74)},
			[][]byte{fillByteSlice(fieldparams.BLSPubkeyLength, 0x75)}, [][]byte{fillByteSlice(fieldparams.BlobSize, 0x76)})
		require.NoError(t, err)
		return c
	}
	for _, tt := range []struct {
		name string
		edit func(*SignedExecutionPayloadEnvelopeContentsIzar)
		want string
	}{
		{name: "nil signed envelope", edit: func(c *SignedExecutionPayloadEnvelopeContentsIzar) { c.SignedExecutionPayloadEnvelope = nil }, want: "SignedExecutionPayloadEnvelope"},
		{name: "nil message", edit: func(c *SignedExecutionPayloadEnvelopeContentsIzar) { c.SignedExecutionPayloadEnvelope.Message = nil }, want: "SignedExecutionPayloadEnvelope.Message"},
		{name: "BLS signature", edit: func(c *SignedExecutionPayloadEnvelopeContentsIzar) { c.SignedExecutionPayloadEnvelope.Signature = bls }, want: "SignedExecutionPayloadEnvelope.Signature"},
		{name: "nil payload", edit: func(c *SignedExecutionPayloadEnvelopeContentsIzar) {
			c.SignedExecutionPayloadEnvelope.Message.Payload = nil
		}, want: "Message.Payload"},
		{name: "bad payload", edit: func(c *SignedExecutionPayloadEnvelopeContentsIzar) {
			c.SignedExecutionPayloadEnvelope.Message.Payload.GasLimit = "x"
		}, want: "Message.Payload"},
		{name: "bad requests", edit: func(c *SignedExecutionPayloadEnvelopeContentsIzar) {
			c.SignedExecutionPayloadEnvelope.Message.ExecutionRequests.ValidatorDeposits[0].Amount = "x"
		}, want: "Message.ExecutionRequests"},
		{name: "builder index", edit: func(c *SignedExecutionPayloadEnvelopeContentsIzar) {
			c.SignedExecutionPayloadEnvelope.Message.BuilderIndex = "x"
		}, want: "BuilderIndex"},
		{name: "block root", edit: func(c *SignedExecutionPayloadEnvelopeContentsIzar) {
			c.SignedExecutionPayloadEnvelope.Message.BeaconBlockRoot = "0x01"
		}, want: "Message.BeaconBlockRoot"},
		{name: "parent block root", edit: func(c *SignedExecutionPayloadEnvelopeContentsIzar) {
			c.SignedExecutionPayloadEnvelope.Message.ParentBeaconBlockRoot = "0x01"
		}, want: "ParentBeaconBlockRoot"},
		{name: "short proof", edit: func(c *SignedExecutionPayloadEnvelopeContentsIzar) { c.KzgProofs[0] = "0x01" }, want: "KzgProofs[0]"},
		{name: "short blob", edit: func(c *SignedExecutionPayloadEnvelopeContentsIzar) { c.Blobs[0] = "0x01" }, want: "Blobs[0]"},
	} {
		t.Run("envelope "+tt.name, func(t *testing.T) {
			c := envelope()
			tt.edit(c)
			_, _, _, err := c.ToConsensus()
			require.ErrorContains(t, tt.want, err)
		})
	}

	t.Run("envelope without requests", func(t *testing.T) {
		c := envelope()
		c.SignedExecutionPayloadEnvelope.Message.ExecutionRequests = nil
		decoded, _, blobs, err := c.ToConsensus()
		require.NoError(t, err)
		require.Equal(t, true, decoded.Message.ExecutionRequests == nil)
		require.Equal(t, 1, len(blobs))
	})

	contents := func() *BlockContentsIzar {
		c, err := BlockContentsIzarFromConsensus(testBlockIzarProto(), testEnvelopeIzarProto(),
			[][]byte{fillByteSlice(fieldparams.BLSPubkeyLength, 0x72)}, [][]byte{fillByteSlice(fieldparams.BlobSize, 0x73)})
		require.NoError(t, err)
		return c
	}
	for _, tt := range []struct {
		name string
		edit func(*BlockContentsIzar)
		want string
	}{
		{name: "nil block", edit: func(c *BlockContentsIzar) { c.Block = nil }, want: "Block"},
		{name: "nil envelope", edit: func(c *BlockContentsIzar) { c.ExecutionPayloadEnvelope = nil }, want: "ExecutionPayloadEnvelope"},
		{name: "short proof", edit: func(c *BlockContentsIzar) { c.KzgProofs[0] = "0x01" }, want: "KzgProofs[0]"},
		{name: "short blob", edit: func(c *BlockContentsIzar) { c.Blobs[0] = "0x01" }, want: "Blobs[0]"},
	} {
		t.Run("contents "+tt.name, func(t *testing.T) {
			c := contents()
			tt.edit(c)
			_, _, _, _, err := c.ToConsensus()
			require.ErrorContains(t, tt.want, err)
		})
	}

	t.Run("nil containers", func(t *testing.T) {
		var c *BlockContentsIzar
		_, _, _, _, err := c.ToConsensus()
		require.ErrorIs(t, err, errNilValue)
		var e *SignedExecutionPayloadEnvelopeContentsIzar
		_, _, _, err = e.ToConsensus()
		require.ErrorIs(t, err, errNilValue)
		var s *SignedBeaconBlockIzar
		_, err = s.ToConsensus()
		require.ErrorIs(t, err, errNilValue)
	})
}

func TestIzarMessages_DecodeErrors(t *testing.T) {
	att := func() *SingleAttestation {
		return SingleAttIzarFromConsensus(&eth.SingleAttestationIzar{CommitteeId: 1, AttesterIndex: 2, Data: testAttestationDataProto(), Signature: testXMSSSignature(1)})
	}
	for _, tt := range []struct {
		name string
		edit func(*SingleAttestation)
		want string
	}{
		{name: "committee index", edit: func(a *SingleAttestation) { a.CommitteeIndex = "x" }, want: "CommitteeIndex"},
		{name: "attester index", edit: func(a *SingleAttestation) { a.AttesterIndex = "x" }, want: "AttesterIndex"},
		{name: "nil data", edit: func(a *SingleAttestation) { a.Data = nil }, want: "Data"},
		{name: "bad data", edit: func(a *SingleAttestation) { a.Data.Slot = "x" }, want: "Data.Slot"},
	} {
		t.Run("single attestation "+tt.name, func(t *testing.T) {
			a := att()
			tt.edit(a)
			_, err := a.ToConsensusIzar()
			require.ErrorContains(t, tt.want, err)
		})
	}

	ptc := func() *PayloadAttestationMessage {
		return PayloadAttestationMessageIzarFromConsensus(&eth.PayloadAttestationMessageIzar{
			ValidatorIndex: 3,
			Data:           &eth.PayloadAttestationData{BeaconBlockRoot: fillByteSlice(fieldparams.RootLength, 1), Slot: 4, PayloadPresent: true},
			Signature:      testXMSSSignature(2),
		})
	}
	for _, tt := range []struct {
		name string
		edit func(*PayloadAttestationMessage)
		want string
	}{
		{name: "validator index", edit: func(m *PayloadAttestationMessage) { m.ValidatorIndex = "x" }, want: "ValidatorIndex"},
		{name: "nil data", edit: func(m *PayloadAttestationMessage) { m.Data = nil }, want: "Data"},
		{name: "BLS signature", edit: func(m *PayloadAttestationMessage) {
			m.Signature = hexutil.Encode(fillByteSlice(fieldparams.BLSSignatureLength, 1))
		}, want: "Signature"},
	} {
		t.Run("payload attestation "+tt.name, func(t *testing.T) {
			m := ptc()
			tt.edit(m)
			_, err := m.ToConsensusIzar()
			require.ErrorContains(t, tt.want, err)
		})
	}

	t.Run("payload attestation round trip", func(t *testing.T) {
		m, err := ptc().ToConsensusIzar()
		require.NoError(t, err)
		require.Equal(t, primitives.ValidatorIndex(3), m.ValidatorIndex)
		require.Equal(t, primitives.Slot(4), m.Data.Slot)
		require.DeepEqual(t, testXMSSSignature(2), m.Signature)
	})

	t.Run("nil messages", func(t *testing.T) {
		var a *SingleAttestation
		_, err := a.ToConsensusIzar()
		require.ErrorIs(t, err, errNilValue)
		var m *PayloadAttestationMessage
		_, err = m.ToConsensusIzar()
		require.ErrorIs(t, err, errNilValue)
		var p *SignedProposerPreferences
		_, err = p.ToConsensusIzar()
		require.ErrorIs(t, err, errNilValue)
		var v *ValidatorIzar
		_, err = v.ToConsensus()
		require.ErrorIs(t, err, errNilValue)
	})

	validator := func() *ValidatorIzar {
		return ValidatorIzarFromConsensus(&eth.ValidatorIzar{
			Version:          []byte{3},
			PublicKey:        fillByteSlice(fieldparams.XMSSPubkeyLength, 1),
			VrfRoot:          fillByteSlice(fieldparams.VRFNodeLength, 2),
			ExecutionAddress: fillByteSlice(fieldparams.FeeRecipientLength, 3),
		})
	}
	for _, tt := range []struct {
		name string
		edit func(*ValidatorIzar)
		want string
	}{
		{name: "version", edit: func(v *ValidatorIzar) { v.Version = "256" }, want: "Version"},
		{name: "VRF root", edit: func(v *ValidatorIzar) { v.VrfRoot = "0x01" }, want: "VrfRoot"},
		{name: "execution address", edit: func(v *ValidatorIzar) { v.ExecutionAddress = "0x01" }, want: "ExecutionAddress"},
		{name: "max effective balance", edit: func(v *ValidatorIzar) { v.MaxEffectiveBalance = "x" }, want: "MaxEffectiveBalance"},
		{name: "effective balance", edit: func(v *ValidatorIzar) { v.EffectiveBalance = "x" }, want: "could not decode EffectiveBalance"},
		{name: "activation eligibility epoch", edit: func(v *ValidatorIzar) { v.ActivationEligibilityEpoch = "x" }, want: "ActivationEligibilityEpoch"},
		{name: "activation epoch", edit: func(v *ValidatorIzar) { v.ActivationEpoch = "x" }, want: "could not decode ActivationEpoch"},
		{name: "exit epoch", edit: func(v *ValidatorIzar) { v.ExitEpoch = "x" }, want: "ExitEpoch"},
		{name: "withdrawable epoch", edit: func(v *ValidatorIzar) { v.WithdrawableEpoch = "x" }, want: "WithdrawableEpoch"},
	} {
		t.Run("validator "+tt.name, func(t *testing.T) {
			v := validator()
			tt.edit(v)
			_, err := v.ToConsensus()
			require.ErrorContains(t, tt.want, err)
		})
	}
	t.Run("validator version", func(t *testing.T) {
		require.Equal(t, "3", validator().Version)
		require.Equal(t, "0", ValidatorIzarFromConsensus(&eth.ValidatorIzar{}).Version)
	})
}
