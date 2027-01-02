package forkchoice

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/OffchainLabs/methodical-ssz/ssz"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/transition"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	state_native "github.com/OffchainLabs/prysm/v7/beacon-chain/state/state-native"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/verification"
	"github.com/OffchainLabs/prysm/v7/config/features"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/spectest/utils"
	"github.com/OffchainLabs/prysm/v7/testing/util"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/golang/snappy"
)

// These are proposer boost spec tests that assume the clock starts 3 seconds into the slot.
// Example: Tick is 51, which corresponds to 3 seconds into slot 4.
var proposerBoostTests3s = []string{
	"proposer_boost_is_first_block",
	"proposer_boost",
	"is_one_confirmed_fails_with_competing_branch",
}

// proposerBoostTick moves a tick just before the proposer boost deadline earlier in its slot: fork choice
// reads the wall clock, so the block import after the tick can otherwise land past the deadline.
func proposerBoostTick(fork int, tick int64) int64 {
	cfg := params.BeaconConfig()
	if fork >= version.Gloas {
		intoSlot := time.Duration(tick) * time.Second % cfg.SlotDuration()
		if intoSlot < cfg.SlotComponentDuration(cfg.AttestationDueBPSGloas) {
			return tick - int64(intoSlot/time.Second)
		}
		return tick
	}
	if uint64(tick)%cfg.SecondsPerSlot == cfg.SecondsPerSlot/cfg.IntervalsPerSlot-1 {
		return tick - 1
	}
	return tick
}

func init() {
	transition.SkipSlotCache.Disable()
}

// Run executes "forkchoice"  and "sync" test.
func Run(t *testing.T, config string, fork int) {
	runTest(t, config, fork, "fork_choice", false)
	if fork >= version.Bellatrix && fork < version.Gloas {
		runTest(t, config, fork, "sync", false)
	}
}

// RunFastConfirmation executes fast confirmation rule spec tests.
func RunFastConfirmation(t *testing.T, config string, fork int) {
	runTest(t, config, fork, "fast_confirmation", true)
}

func runTest(t *testing.T, config string, fork int, basePath string, fcr bool) { // nolint:gocognit
	require.NoError(t, utils.SetConfig(t, config))
	resetFeatures := features.InitWithReset(&features.Flags{RejectAttesterSlashings: true})
	defer resetFeatures()
	cfg := params.BeaconConfig()
	params.SetGenesisFork(t, cfg, fork)
	base := cfg.Copy()
	defer params.OverrideBeaconConfig(base)
	testFolders, _ := utils.TestFolders(t, config, version.String(fork), basePath)
	if len(testFolders) == 0 {
		t.Fatalf("No test folders found for %s/%s/%s", config, version.String(fork), basePath)
	}

	for _, folder := range testFolders {
		folderPath := path.Join(basePath, folder.Name(), "pyspec_tests")
		testFolders, testsFolderPath := utils.TestFolders(t, config, version.String(fork), folderPath)
		if len(testFolders) == 0 {
			t.Fatalf("No test folders found for %s/%s/%s", config, version.String(fork), folderPath)
		}
		var skipTests = map[string]string{
			"voting_source_beyond_two_epoch":                            "#4807 backporting issues",
			"justified_update_always_if_better":                         "#4807 backporting issues",
			"justified_update_not_realized_finality":                    "#4807 backporting issues",
			"on_payload_attestation_message_current_slot_and_signature": "signature and current-slot checks live in gossip validation",
			"on_payload_attestation_message_unknown_block_root":         "unknown block root check lives in gossip validation",
			"on_payload_attestation_message_slot_mismatch":              "block slot match check lives in gossip validation",
			"justified_checkpoint_state_effective_balance":              "votes are weighted with the state of the justified block, not with the checkpoint state",
			"get_head_prunes_childless_unviable_full_variant":           "consensus-specs#5509 viable payload variant filtering pending review",
			"head_weak_despite_orbit_equivocations":                     "the weak head check does not count the equivocating validators of the head slot committees",
		}
		for _, folder := range testFolders {
			if reason, ok := skipTests[folder.Name()]; ok {
				t.Logf("Skipping test %s: %s", folder.Name(), reason)
				continue
			}
			t.Run(folder.Name(), func(t *testing.T) {
				params.OverrideBeaconConfig(utils.CaseConfig(t, base, path.Join(testsFolderPath, folder.Name())))
				helpers.ClearCache()
				transition.ClearNextSlotCache()
				preStepsFile, err := util.BazelFileBytes(testsFolderPath, folder.Name(), "steps.yaml")
				require.NoError(t, err)
				var steps []Step
				require.NoError(t, utils.UnmarshalYaml(preStepsFile, &steps))

				preBeaconStateFile, err := util.BazelFileBytes(testsFolderPath, folder.Name(), "anchor_state.ssz_snappy")
				require.NoError(t, err)
				preBeaconStateSSZ, err := snappy.Decode(nil /* dst */, preBeaconStateFile)
				require.NoError(t, err)

				blockFile, err := util.BazelFileBytes(testsFolderPath, folder.Name(), "anchor_block.ssz_snappy")
				require.NoError(t, err)
				blockSSZ, err := snappy.Decode(nil /* dst */, blockFile)
				require.NoError(t, err)

				beaconState, beaconBlock := unmarshalAnchor(t, fork, preBeaconStateSSZ, blockSSZ)

				var builder *Builder
				if fcr {
					builder = NewFCRBuilder(t, beaconState, beaconBlock)
				} else {
					builder = NewBuilder(t, beaconState, beaconBlock)
				}

				for _, step := range steps {
					if step.Tick != nil {
						tick := int64(*step.Tick)
						if slices.Contains(proposerBoostTests3s, folder.Name()) {
							tick = proposerBoostTick(fork, tick)
						}
						builder.Tick(t, tick)
					}
					var beaconBlock interfaces.ReadOnlySignedBeaconBlock
					if step.Block != nil {
						blockFile, err := util.BazelFileBytes(testsFolderPath, folder.Name(), fmt.Sprint(*step.Block, ".ssz_snappy"))
						require.NoError(t, err)
						blockSSZ, err := snappy.Decode(nil /* dst */, blockFile)
						require.NoError(t, err)
						beaconBlock = UnmarshalSignedBlock(t, fork, blockSSZ)
					}
					runBlobStep(t, step, beaconBlock, fork, folder, testsFolderPath, builder)
					if len(step.DataColumns) > 0 {
						runDataColumnStep(t, step, beaconBlock, fork, folder, testsFolderPath, builder)
					}
					if beaconBlock != nil {
						if step.Valid != nil && !*step.Valid {
							builder.InvalidBlock(t, beaconBlock)
						} else {
							builder.ValidBlock(t, beaconBlock)
						}
					}
					runAttesterSlashingStep(t, step, fork, folder, testsFolderPath, builder)
					runAttestationStep(t, step, fork, folder, testsFolderPath, builder)
					if step.PayloadStatus != nil {
						require.NoError(t, builder.SetPayloadStatus(step.PayloadStatus))
					}
					runExecutionPayloadStep(t, step, fork, folder, testsFolderPath, builder)
					runPayloadAttestationStep(t, step, fork, folder, testsFolderPath, builder)
					runPowBlockStep(t, step, folder, testsFolderPath, builder)
					builder.Check(t, step.Check)
				}
			})
		}
	}
}

func runAttesterSlashingStep(t *testing.T, step Step, fork int, folder os.DirEntry, testsFolderPath string, builder *Builder) {
	if step.AttesterSlashing == nil {
		return
	}
	slashingFile, err := util.BazelFileBytes(testsFolderPath, folder.Name(), fmt.Sprint(*step.AttesterSlashing, ".ssz_snappy"))
	require.NoError(t, err)
	slashingSSZ, err := snappy.Decode(nil /* dst */, slashingFile)
	require.NoError(t, err)
	var slashing ethpb.AttSlashing = &ethpb.AttesterSlashing{}
	if fork >= version.Electra {
		slashing = &ethpb.AttesterSlashingElectra{}
	}
	if fork >= version.Izar {
		slashing = &ethpb.AttesterSlashingIzar{}
	}
	require.NoError(t, slashing.UnmarshalSSZ(slashingSSZ), "Failed to unmarshal")
	builder.AttesterSlashing(slashing)
}

func runAttestationStep(t *testing.T, step Step, fork int, folder os.DirEntry, testsFolderPath string, builder *Builder) {
	if step.Attestation == nil {
		return
	}
	attFile, err := util.BazelFileBytes(testsFolderPath, folder.Name(), fmt.Sprint(*step.Attestation, ".ssz_snappy"))
	require.NoError(t, err)
	attSSZ, err := snappy.Decode(nil /* dst */, attFile)
	require.NoError(t, err)
	var att ethpb.Att
	switch {
	case fork >= version.Izar:
		att = &ethpb.AttestationIzar{}
	case fork >= version.Electra:
		att = &ethpb.AttestationElectra{}
	default:
		att = &ethpb.Attestation{}
	}
	require.NoError(t, att.UnmarshalSSZ(attSSZ), "Failed to unmarshal")
	builder.Attestation(t, att)
}

func runExecutionPayloadStep(t *testing.T, step Step, fork int, folder os.DirEntry, testsFolderPath string, builder *Builder) {
	if step.ExecutionPayload == nil {
		return
	}
	envFile, err := util.BazelFileBytes(testsFolderPath, folder.Name(), fmt.Sprint(*step.ExecutionPayload, ".ssz_snappy"))
	require.NoError(t, err)
	envSSZ, err := snappy.Decode(nil /* dst */, envFile)
	require.NoError(t, err)
	expectValid := step.Valid == nil || *step.Valid
	builder.ExecutionPayloadEnvelope(t, UnmarshalSignedEnvelope(t, fork, envSSZ), expectValid)
}

// UnmarshalSignedEnvelope decodes a signed execution payload envelope of the given fork.
func UnmarshalSignedEnvelope(t testing.TB, fork int, envSSZ []byte) interfaces.ROSignedExecutionPayloadEnvelope {
	var signed ssz.Unmarshaler = &ethpb.SignedExecutionPayloadEnvelope{}
	if fork >= version.Heze {
		signed = &ethpb.SignedExecutionPayloadEnvelopeHeze{}
	}
	if fork >= version.Izar {
		signed = &ethpb.SignedExecutionPayloadEnvelopeIzar{}
	}
	require.NoError(t, signed.UnmarshalSSZ(envSSZ), "Failed to unmarshal signed envelope")
	ro, err := blocks.WrappedROSignedExecutionPayloadEnvelope(signed)
	require.NoError(t, err)
	return ro
}

func runPowBlockStep(t *testing.T, step Step, folder os.DirEntry, testsFolderPath string, builder *Builder) {
	if step.PowBlock == nil {
		return
	}
	powBlockFile, err := util.BazelFileBytes(testsFolderPath, folder.Name(), fmt.Sprint(*step.PowBlock, ".ssz_snappy"))
	require.NoError(t, err)
	p, err := snappy.Decode(nil /* dst */, powBlockFile)
	require.NoError(t, err)
	pb := &ethpb.PowBlock{}
	require.NoError(t, pb.UnmarshalSSZ(p), "Failed to unmarshal")
	builder.PoWBlock(pb)
}

// unmarshalState decodes raw into base and builds a beacon state from it.
func unmarshalState[T interface {
	state_native.Container
	UnmarshalSSZ([]byte) error
}](t *testing.T, raw []byte, base T) state.BeaconState {
	require.NoError(t, base.UnmarshalSSZ(raw))
	st, err := state_native.NewUnsafe(base)
	require.NoError(t, err)
	return st
}

func unmarshalAnchor(t *testing.T, fork int, stateSSZ, blockSSZ []byte) (state.BeaconState, interfaces.ReadOnlySignedBeaconBlock) {
	switch fork {
	case version.Phase0:
		return unmarshalState(t, stateSSZ, &ethpb.BeaconState{}), unmarshalPhase0Block(t, blockSSZ)
	case version.Altair:
		return unmarshalState(t, stateSSZ, &ethpb.BeaconStateAltair{}), unmarshalAltairBlock(t, blockSSZ)
	case version.Bellatrix:
		return unmarshalState(t, stateSSZ, &ethpb.BeaconStateBellatrix{}), unmarshalBellatrixBlock(t, blockSSZ)
	case version.Capella:
		return unmarshalState(t, stateSSZ, &ethpb.BeaconStateCapella{}), unmarshalCapellaBlock(t, blockSSZ)
	case version.Deneb:
		return unmarshalState(t, stateSSZ, &ethpb.BeaconStateDeneb{}), unmarshalDenebBlock(t, blockSSZ)
	case version.Electra:
		return unmarshalState(t, stateSSZ, &ethpb.BeaconStateElectra{}), unmarshalElectraBlock(t, blockSSZ)
	case version.Fulu:
		return unmarshalState(t, stateSSZ, &ethpb.BeaconStateFulu{}), unmarshalFuluBlock(t, blockSSZ)
	case version.Gloas:
		return unmarshalState(t, stateSSZ, &ethpb.BeaconStateGloas{}), unmarshalGloasBlock(t, blockSSZ)
	case version.Heze:
		return unmarshalState(t, stateSSZ, &ethpb.BeaconStateHeze{}), unmarshalHezeBlock(t, blockSSZ)
	case version.Izar:
		return unmarshalState(t, stateSSZ, &ethpb.BeaconStateIzar{}), unmarshalIzarBlock(t, blockSSZ)
	default:
		t.Fatalf("unknown fork version: %v", fork)
		return nil, nil
	}
}

// UnmarshalSignedBlock decodes a signed beacon block of fork.
func UnmarshalSignedBlock(t *testing.T, fork int, blockSSZ []byte) interfaces.ReadOnlySignedBeaconBlock {
	switch fork {
	case version.Phase0:
		return unmarshalSignedPhase0Block(t, blockSSZ)
	case version.Altair:
		return unmarshalSignedAltairBlock(t, blockSSZ)
	case version.Bellatrix:
		return unmarshalSignedBellatrixBlock(t, blockSSZ)
	case version.Capella:
		return unmarshalSignedCapellaBlock(t, blockSSZ)
	case version.Deneb:
		return unmarshalSignedDenebBlock(t, blockSSZ)
	case version.Electra:
		return unmarshalSignedElectraBlock(t, blockSSZ)
	case version.Fulu:
		return unmarshalSignedFuluBlock(t, blockSSZ)
	case version.Gloas:
		return unmarshalSignedGloasBlock(t, blockSSZ)
	case version.Heze:
		return unmarshalSignedHezeBlock(t, blockSSZ)
	case version.Izar:
		return unmarshalSignedIzarBlock(t, blockSSZ)
	default:
		t.Fatalf("unknown fork version: %v", fork)
		return nil
	}
}

func runPayloadAttestationStep(t *testing.T, step Step, fork int, folder os.DirEntry, testsFolderPath string, builder *Builder) {
	if step.PayloadAttestationMessage == nil {
		return
	}
	paFile, err := util.BazelFileBytes(testsFolderPath, folder.Name(), fmt.Sprint(*step.PayloadAttestationMessage, ".ssz_snappy"))
	require.NoError(t, err)
	paSSZ, err := snappy.Decode(nil /* dst */, paFile)
	require.NoError(t, err)
	msg := &ethpb.PayloadAttestationMessage{}
	if fork >= version.Izar {
		izar := &ethpb.PayloadAttestationMessageIzar{}
		require.NoError(t, izar.UnmarshalSSZ(paSSZ), "Failed to unmarshal")
		msg.ValidatorIndex, msg.Data = izar.ValidatorIndex, izar.Data
	} else {
		require.NoError(t, msg.UnmarshalSSZ(paSSZ), "Failed to unmarshal")
	}
	expectValid := step.Valid == nil || *step.Valid
	builder.PayloadAttestationMessage(t, msg, expectValid)
}

func runBlobStep(t *testing.T,
	step Step,
	beaconBlock interfaces.ReadOnlySignedBeaconBlock,
	fork int,
	folder os.DirEntry,
	testsFolderPath string,
	builder *Builder,
) {
	blobs := step.Blobs
	proofs := step.Proofs
	if blobs != nil && *blobs != "null" {
		require.NotNil(t, beaconBlock)
		require.Equal(t, true, fork >= version.Deneb)

		block := beaconBlock.Block()
		root, err := block.HashTreeRoot()
		require.NoError(t, err)
		kzgs, err := block.Body().BlobKzgCommitments()
		require.NoError(t, err)

		blobsFile, err := util.BazelFileBytes(testsFolderPath, folder.Name(), fmt.Sprint(*blobs, ".ssz_snappy"))
		require.NoError(t, err)
		blobsSSZ, err := snappy.Decode(nil /* dst */, blobsFile)
		require.NoError(t, err)
		sh, err := beaconBlock.Header()
		require.NoError(t, err)
		requireVerifyExpected := errAssertionForStep(step, verification.ErrBlobInvalid)
		for index := 0; index*fieldparams.BlobLength < len(blobsSSZ); index++ {
			var proof []byte
			if index < len(proofs) {
				proofPTR := proofs[index]
				require.NotNil(t, proofPTR)
				proof, err = hexutil.Decode(*proofPTR)
				require.NoError(t, err)
			}

			blob := [fieldparams.BlobLength]byte{}
			copy(blob[:], blobsSSZ[index*fieldparams.BlobLength:])
			if len(proof) == 0 {
				proof = make([]byte, 48)
			}

			inclusionProof, err := blocks.MerkleProofKZGCommitment(block.Body(), index)
			require.NoError(t, err)
			pb := &ethpb.BlobSidecar{
				Index:                    uint64(index),
				Blob:                     blob[:],
				KzgCommitment:            kzgs[index],
				KzgProof:                 proof,
				SignedBlockHeader:        sh,
				CommitmentInclusionProof: inclusionProof,
			}
			ro, err := blocks.NewROBlobWithRoot(pb, root)
			require.NoError(t, err)
			ini, err := builder.vwait.WaitForInitializer(context.Background())
			require.NoError(t, err)
			bv := ini.NewBlobVerifier(ro, verification.SpectestBlobSidecarRequirements)
			ctx := context.Background()
			if err := bv.BlobIndexInBounds(); err != nil {
				t.Logf("BlobIndexInBounds error: %s", err.Error())
			}
			if err := bv.NotFromFutureSlot(); err != nil {
				t.Logf("NotFromFutureSlot error: %s", err.Error())
			}
			if err := bv.SlotAboveFinalized(); err != nil {
				t.Logf("SlotAboveFinalized error: %s", err.Error())
			}
			if err := bv.SidecarInclusionProven(); err != nil {
				t.Logf("SidecarInclusionProven error: %s", err.Error())
			}
			if err := bv.SidecarKzgProofVerified(); err != nil {
				t.Logf("SidecarKzgProofVerified error: %s", err.Error())
			}
			if err := bv.ValidProposerSignature(ctx); err != nil {
				t.Logf("ValidProposerSignature error: %s", err.Error())
			}
			if err := bv.SidecarParentSlotLower(); err != nil {
				t.Logf("SidecarParentSlotLower error: %s", err.Error())
			}
			if err := bv.SidecarDescendsFromFinalized(); err != nil {
				t.Logf("SidecarDescendsFromFinalized error: %s", err.Error())
			}
			if err := bv.SidecarProposerExpected(ctx); err != nil {
				t.Logf("SidecarProposerExpected error: %s", err.Error())
			}

			vsc, err := bv.VerifiedROBlob()
			requireVerifyExpected(t, err)

			if err == nil {
				require.NoError(t, builder.service.ReceiveBlob(context.Background(), vsc))
			}
		}
	}
}

func runDataColumnStep(t *testing.T,
	step Step,
	beaconBlock interfaces.ReadOnlySignedBeaconBlock,
	fork int,
	folder os.DirEntry,
	testsFolderPath string,
	builder *Builder,
) {
	columnFiles := step.DataColumns

	require.NotNil(t, beaconBlock)
	require.Equal(t, true, fork >= version.Fulu)

	block := beaconBlock.Block()
	kzgs, err := block.Body().BlobKzgCommitments()
	require.NoError(t, err)
	sh, err := beaconBlock.Header()
	require.NoError(t, err)
	// Use the same error that the verification system returns for data columns
	errDataColumnsInvalid := errors.New("data columns failed verification")
	requireVerifyExpected := errAssertionForStep(step, errDataColumnsInvalid)

	var allColumns []blocks.RODataColumn

	for columnIndex, columnFile := range columnFiles {
		if columnFile == nil || *columnFile == "null" {
			continue
		}

		dataColumnFile, err := util.BazelFileBytes(testsFolderPath, folder.Name(), fmt.Sprint(*columnFile, ".ssz_snappy"))
		require.NoError(t, err)
		dataColumnSSZ, err := snappy.Decode(nil /* dst */, dataColumnFile)
		require.NoError(t, err)

		var pb *ethpb.DataColumnSidecar

		if step.Valid != nil && !*step.Valid {
			pb = &ethpb.DataColumnSidecar{}
			if err := pb.UnmarshalSSZ(dataColumnSSZ); err != nil {
				pb = &ethpb.DataColumnSidecar{
					Index:             uint64(columnIndex),
					Column:            [][]byte{},
					KzgCommitments:    kzgs,
					KzgProofs:         make([][]byte, 0),
					SignedBlockHeader: sh,
				}
			}
		} else {
			numCells := len(kzgs)
			column := make([][]byte, numCells)
			for cellIndex := range numCells {
				cell := make([]byte, 2048)
				cellStart := cellIndex * 2048
				cellEnd := cellStart + 2048
				if cellEnd <= len(dataColumnSSZ) {
					copy(cell, dataColumnSSZ[cellStart:cellEnd])
				}
				column[cellIndex] = cell
			}

			inclusionProof, err := blocks.MerkleProofKZGCommitments(block.Body())
			require.NoError(t, err)

			pb = &ethpb.DataColumnSidecar{
				Index:                        uint64(columnIndex),
				Column:                       column,
				KzgCommitments:               kzgs,
				SignedBlockHeader:            sh,
				KzgCommitmentsInclusionProof: inclusionProof,
			}
		}

		ro, err := blocks.NewRODataColumn(pb)
		require.NoError(t, err)
		allColumns = append(allColumns, ro)
	}

	if len(allColumns) > 0 {
		ini, err := builder.vwait.WaitForInitializer(context.Background())
		require.NoError(t, err)
		// Use different verification requirements based on whether this is a valid or invalid test case
		var forkchoiceReqs []verification.Requirement
		if step.Valid != nil && !*step.Valid {
			forkchoiceReqs = verification.SpectestDataColumnSidecarRequirements
		} else {
			forkchoiceReqs = []verification.Requirement{
				verification.RequireNotFromFutureSlot,
				verification.RequireSlotAboveFinalized,
				verification.RequireValidProposerSignature,
				verification.RequireSidecarParentSlotLower,
				verification.RequireSidecarDescendsFromFinalized,
				verification.RequireSidecarInclusionProven,
				verification.RequireSidecarProposerExpected,
			}
		}
		dv := ini.NewDataColumnsVerifier(allColumns, forkchoiceReqs)
		ctx := t.Context()

		if step.Valid != nil && !*step.Valid {
			if err := dv.ValidFields(); err != nil {
				t.Logf("ValidFields error: %s", err.Error())
			}
		}

		if err := dv.NotFromFutureSlot(); err != nil {
			t.Logf("NotFromFutureSlot error: %s", err.Error())
		}
		if err := dv.SlotAboveFinalized(); err != nil {
			t.Logf("SlotAboveFinalized error: %s", err.Error())
		}
		if err := dv.SidecarInclusionProven(); err != nil {
			t.Logf("SidecarInclusionProven error: %s", err.Error())
		}
		if err := dv.ValidProposerSignature(ctx); err != nil {
			t.Logf("ValidProposerSignature error: %s", err.Error())
		}
		if err := dv.SidecarParentSlotLower(); err != nil {
			t.Logf("SidecarParentSlotLower error: %s", err.Error())
		}
		if err := dv.SidecarDescendsFromFinalized(); err != nil {
			t.Logf("SidecarDescendsFromFinalized error: %s", err.Error())
		}
		if err := dv.SidecarProposerExpected(ctx); err != nil {
			t.Logf("SidecarProposerExpected error: %s", err.Error())
		}

		vdc, err := dv.VerifiedRODataColumns()
		requireVerifyExpected(t, err)

		if err == nil {
			for _, column := range vdc {
				require.NoError(t, builder.service.ReceiveDataColumn(column))
			}
		}
	}
}

func errAssertionForStep(step Step, expect error) func(t *testing.T, err error) {
	if !*step.Valid {
		return func(t *testing.T, err error) {
			if expect.Error() == "data columns failed verification" {
				require.NotNil(t, err)
				require.Equal(t, true, strings.Contains(err.Error(), expect.Error()))
			} else {
				require.ErrorIs(t, err, expect)
			}
		}
	}
	return func(t *testing.T, err error) {
		if err != nil {
			require.ErrorIs(t, err, verification.ErrBlobInvalid)
			var me verification.VerificationMultiError
			ok := errors.As(err, &me)
			require.Equal(t, true, ok)
			fails := me.Failures()
			// we haven't performed any verification, so all the results should be this type
			fmsg := make([]string, 0, len(fails))
			for k, v := range fails {
				fmsg = append(fmsg, fmt.Sprintf("%s - %s", v.Error(), k.String()))
			}
			t.Fatal(strings.Join(fmsg, ";"))
		}
	}
}

// ----------------------------------------------------------------------------
// Phase 0
// ----------------------------------------------------------------------------

func unmarshalPhase0Block(t *testing.T, raw []byte) interfaces.ReadOnlySignedBeaconBlock {
	base := &ethpb.BeaconBlock{}
	require.NoError(t, base.UnmarshalSSZ(raw))
	blk, err := blocks.NewSignedBeaconBlock(&ethpb.SignedBeaconBlock{Block: base, Signature: make([]byte, fieldparams.BLSSignatureLength)})
	require.NoError(t, err)
	return blk
}

func unmarshalSignedPhase0Block(t *testing.T, raw []byte) interfaces.ReadOnlySignedBeaconBlock {
	base := &ethpb.SignedBeaconBlock{}
	require.NoError(t, base.UnmarshalSSZ(raw))
	blk, err := blocks.NewSignedBeaconBlock(base)
	require.NoError(t, err)
	return blk
}

// ----------------------------------------------------------------------------
// Altair
// ----------------------------------------------------------------------------

func unmarshalAltairBlock(t *testing.T, raw []byte) interfaces.ReadOnlySignedBeaconBlock {
	base := &ethpb.BeaconBlockAltair{}
	require.NoError(t, base.UnmarshalSSZ(raw))
	blk, err := blocks.NewSignedBeaconBlock(&ethpb.SignedBeaconBlockAltair{Block: base, Signature: make([]byte, fieldparams.BLSSignatureLength)})
	require.NoError(t, err)
	return blk
}

func unmarshalSignedAltairBlock(t *testing.T, raw []byte) interfaces.ReadOnlySignedBeaconBlock {
	base := &ethpb.SignedBeaconBlockAltair{}
	require.NoError(t, base.UnmarshalSSZ(raw))
	blk, err := blocks.NewSignedBeaconBlock(base)
	require.NoError(t, err)
	return blk
}

// ----------------------------------------------------------------------------
// Bellatrix
// ----------------------------------------------------------------------------

func unmarshalBellatrixBlock(t *testing.T, raw []byte) interfaces.ReadOnlySignedBeaconBlock {
	base := &ethpb.BeaconBlockBellatrix{}
	require.NoError(t, base.UnmarshalSSZ(raw))
	blk, err := blocks.NewSignedBeaconBlock(&ethpb.SignedBeaconBlockBellatrix{Block: base, Signature: make([]byte, fieldparams.BLSSignatureLength)})
	require.NoError(t, err)
	return blk
}

func unmarshalSignedBellatrixBlock(t *testing.T, raw []byte) interfaces.ReadOnlySignedBeaconBlock {
	base := &ethpb.SignedBeaconBlockBellatrix{}
	require.NoError(t, base.UnmarshalSSZ(raw))
	blk, err := blocks.NewSignedBeaconBlock(base)
	require.NoError(t, err)
	return blk
}

// ----------------------------------------------------------------------------
// Capella
// ----------------------------------------------------------------------------

func unmarshalCapellaBlock(t *testing.T, raw []byte) interfaces.ReadOnlySignedBeaconBlock {
	base := &ethpb.BeaconBlockCapella{}
	require.NoError(t, base.UnmarshalSSZ(raw))
	blk, err := blocks.NewSignedBeaconBlock(&ethpb.SignedBeaconBlockCapella{Block: base, Signature: make([]byte, fieldparams.BLSSignatureLength)})
	require.NoError(t, err)
	return blk
}

func unmarshalSignedCapellaBlock(t *testing.T, raw []byte) interfaces.ReadOnlySignedBeaconBlock {
	base := &ethpb.SignedBeaconBlockCapella{}
	require.NoError(t, base.UnmarshalSSZ(raw))
	blk, err := blocks.NewSignedBeaconBlock(base)
	require.NoError(t, err)
	return blk
}

// ----------------------------------------------------------------------------
// Deneb
// ----------------------------------------------------------------------------

func unmarshalDenebBlock(t *testing.T, raw []byte) interfaces.SignedBeaconBlock {
	base := &ethpb.BeaconBlockDeneb{}
	require.NoError(t, base.UnmarshalSSZ(raw))
	blk, err := blocks.NewSignedBeaconBlock(&ethpb.SignedBeaconBlockDeneb{Block: base, Signature: make([]byte, fieldparams.BLSSignatureLength)})
	require.NoError(t, err)
	return blk
}

func unmarshalSignedDenebBlock(t *testing.T, raw []byte) interfaces.SignedBeaconBlock {
	base := &ethpb.SignedBeaconBlockDeneb{}
	require.NoError(t, base.UnmarshalSSZ(raw))
	blk, err := blocks.NewSignedBeaconBlock(base)
	require.NoError(t, err)
	return blk
}

// ----------------------------------------------------------------------------
// Electra
// ----------------------------------------------------------------------------

func unmarshalElectraBlock(t *testing.T, raw []byte) interfaces.SignedBeaconBlock {
	base := &ethpb.BeaconBlockElectra{}
	require.NoError(t, base.UnmarshalSSZ(raw))
	blk, err := blocks.NewSignedBeaconBlock(&ethpb.SignedBeaconBlockElectra{Block: base, Signature: make([]byte, fieldparams.BLSSignatureLength)})
	require.NoError(t, err)
	return blk
}

func unmarshalSignedElectraBlock(t *testing.T, raw []byte) interfaces.SignedBeaconBlock {
	base := &ethpb.SignedBeaconBlockElectra{}
	require.NoError(t, base.UnmarshalSSZ(raw))
	blk, err := blocks.NewSignedBeaconBlock(base)
	require.NoError(t, err)
	return blk
}

// ----------------------------------------------------------------------------
// Fulu
// ----------------------------------------------------------------------------

func unmarshalFuluBlock(t *testing.T, raw []byte) interfaces.SignedBeaconBlock {
	base := &ethpb.BeaconBlockElectra{}
	require.NoError(t, base.UnmarshalSSZ(raw))
	blk, err := blocks.NewSignedBeaconBlock(&ethpb.SignedBeaconBlockFulu{Block: base, Signature: make([]byte, fieldparams.BLSSignatureLength)})
	require.NoError(t, err)
	return blk
}

func unmarshalSignedFuluBlock(t *testing.T, raw []byte) interfaces.SignedBeaconBlock {
	base := &ethpb.SignedBeaconBlockFulu{}
	require.NoError(t, base.UnmarshalSSZ(raw))
	blk, err := blocks.NewSignedBeaconBlock(base)
	require.NoError(t, err)
	return blk
}

// ----------------------------------------------------------------------------
// Gloas
// ----------------------------------------------------------------------------

func unmarshalGloasBlock(t *testing.T, raw []byte) interfaces.SignedBeaconBlock {
	base := &ethpb.BeaconBlockGloas{}
	require.NoError(t, base.UnmarshalSSZ(raw))
	blk, err := blocks.NewSignedBeaconBlock(&ethpb.SignedBeaconBlockGloas{Block: base, Signature: make([]byte, fieldparams.BLSSignatureLength)})
	require.NoError(t, err)
	return blk
}

func unmarshalSignedGloasBlock(t *testing.T, raw []byte) interfaces.SignedBeaconBlock {
	base := &ethpb.SignedBeaconBlockGloas{}
	require.NoError(t, base.UnmarshalSSZ(raw))
	blk, err := blocks.NewSignedBeaconBlock(base)
	require.NoError(t, err)
	return blk
}

func unmarshalHezeBlock(t *testing.T, raw []byte) interfaces.SignedBeaconBlock {
	base := &ethpb.BeaconBlockHeze{}
	require.NoError(t, base.UnmarshalSSZ(raw))
	blk, err := blocks.NewSignedBeaconBlock(&ethpb.SignedBeaconBlockHeze{Block: base, Signature: make([]byte, fieldparams.BLSSignatureLength)})
	require.NoError(t, err)
	return blk
}

func unmarshalSignedHezeBlock(t *testing.T, raw []byte) interfaces.SignedBeaconBlock {
	base := &ethpb.SignedBeaconBlockHeze{}
	require.NoError(t, base.UnmarshalSSZ(raw))
	blk, err := blocks.NewSignedBeaconBlock(base)
	require.NoError(t, err)
	return blk
}

func unmarshalIzarBlock(t *testing.T, raw []byte) interfaces.SignedBeaconBlock {
	base := &ethpb.BeaconBlockIzar{}
	require.NoError(t, base.UnmarshalSSZ(raw))
	blk, err := blocks.NewSignedBeaconBlock(&ethpb.SignedBeaconBlockIzar{Block: base, Signature: make([]byte, fieldparams.XMSSSignatureLength)})
	require.NoError(t, err)
	return blk
}

func unmarshalSignedIzarBlock(t *testing.T, raw []byte) interfaces.SignedBeaconBlock {
	base := &ethpb.SignedBeaconBlockIzar{}
	require.NoError(t, base.UnmarshalSSZ(raw))
	blk, err := blocks.NewSignedBeaconBlock(base)
	require.NoError(t, err)
	return blk
}
