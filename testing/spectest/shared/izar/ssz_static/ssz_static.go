package ssz_static

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/OffchainLabs/methodical-ssz/ssz"
	state_native "github.com/OffchainLabs/prysm/v7/beacon-chain/state/state-native"
	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	common "github.com/OffchainLabs/prysm/v7/testing/spectest/shared/common/ssz_static"
)

// RunSSZStaticTests executes "ssz_static" tests.
func RunSSZStaticTests(t *testing.T, config string) {
	common.RunSSZStaticTests(t, config, version.String(version.Izar), unmarshalledSSZ, customHtr)
}

func customHtr(t *testing.T, htrs []common.HTR, object any) []common.HTR {
	switch object.(type) {
	case *ethpb.BeaconStateIzar:
		return append(htrs, func(s any) ([32]byte, error) {
			beaconState, err := state_native.New(s.(*ethpb.BeaconStateIzar))
			require.NoError(t, err)
			roundTrip, ok := beaconState.ToContainer().(*ethpb.BeaconStateIzar)
			require.Equal(t, true, ok)
			want, err := s.(*ethpb.BeaconStateIzar).MarshalSSZ()
			require.NoError(t, err)
			got, err := roundTrip.MarshalSSZ()
			require.NoError(t, err)
			require.DeepEqual(t, want, got)
			return beaconState.HashTreeRoot(context.Background())
		})
	case *ethpb.SignedBeaconBlockIzar:
		return append(htrs, func(s any) ([32]byte, error) {
			signed, err := blocks.NewSignedBeaconBlock(s)
			require.NoError(t, err)
			roundTrip, err := signed.Proto()
			require.NoError(t, err)
			return roundTrip.(*ethpb.SignedBeaconBlockIzar).HashTreeRoot()
		})
	case *ethpb.BeaconBlockIzar:
		return append(htrs, func(s any) ([32]byte, error) {
			block, err := blocks.NewBeaconBlock(s)
			require.NoError(t, err)
			return block.HashTreeRoot()
		})
	case *ethpb.BeaconBlockBodyIzar:
		return append(htrs, func(s any) ([32]byte, error) {
			body, err := blocks.NewBeaconBlockBody(s)
			require.NoError(t, err)
			return body.HashTreeRoot()
		})
	case *ethpb.SignedExecutionPayloadBidIzar:
		return append(htrs, func(s any) ([32]byte, error) {
			bid, err := blocks.WrappedROSignedExecutionPayloadBidIzar(s.(*ethpb.SignedExecutionPayloadBidIzar))
			require.NoError(t, err)
			return bid.HashTreeRoot()
		})
	case *ethpb.ExecutionPayloadEnvelopeIzar:
		return append(htrs, func(s any) ([32]byte, error) {
			envelope, err := blocks.WrappedROExecutionPayloadEnvelope(s)
			require.NoError(t, err)
			return envelope.HashTreeRoot()
		})
	}
	return htrs
}

// unmarshalledSSZ unmarshalls serialized input.
func unmarshalledSSZ(t *testing.T, serializedBytes []byte, folderName string) (any, error) {
	var obj any

	switch folderName {
	case "Attestation":
		obj = &ethpb.AttestationIzar{}
	case "AttestationData":
		obj = &ethpb.AttestationData{}
	case "AttesterSlashing":
		obj = &ethpb.AttesterSlashingIzar{}
	case "AttestingSet":
		obj = &ethpb.AttestingSet{}
	case "BeaconBlock":
		obj = &ethpb.BeaconBlockIzar{}
	case "BeaconBlockBody":
		obj = &ethpb.BeaconBlockBodyIzar{}
	case "BeaconBlockHeader":
		obj = &ethpb.BeaconBlockHeader{}
	case "BeaconState":
		obj = &ethpb.BeaconStateIzar{}
	case "Builder":
		obj = &ethpb.BuilderIzar{}
	case "BuilderDepositRequest":
		obj = &enginev1.BuilderDepositRequestIzar{}
	case "BuilderExitRequest":
		obj = &enginev1.BuilderExitRequest{}
	case "BuilderPQRegistrationRequest":
		obj = &enginev1.BuilderPQRegistrationRequest{}
	case "BuilderPendingPayment":
		obj = &ethpb.BuilderPendingPayment{}
	case "BuilderPendingWithdrawal":
		obj = &ethpb.BuilderPendingWithdrawal{}
	case "Checkpoint":
		obj = &ethpb.Checkpoint{}
	case "ConsolidationRequest":
		obj = &enginev1.ConsolidationRequest{}
	case "DataColumnSidecar":
		obj = &ethpb.DataColumnSidecarGloas{}
	case "DataColumnsByRootIdentifier":
		obj = &ethpb.DataColumnsByRootIdentifier{}
	case "DepositData":
		obj = &ethpb.Deposit_Data{}
	case "DepositMessage":
		obj = &ethpb.DepositMessage{}
	case "DepositRequest":
		obj = &enginev1.DepositRequest{}
	case "ExecutionPayload":
		obj = &enginev1.ExecutionPayloadGloas{}
	case "ExecutionPayloadBid":
		obj = &ethpb.ExecutionPayloadBid{}
	case "ExecutionPayloadEnvelope":
		obj = &ethpb.ExecutionPayloadEnvelopeIzar{}
	case "ExecutionRequests":
		obj = &enginev1.ExecutionRequestsIzar{}
	case "Fork":
		obj = &ethpb.Fork{}
	case "ForkData":
		obj = &ethpb.ForkData{}
	case "HistoricalSummary":
		obj = &ethpb.HistoricalSummary{}
	case "IndexedAttestation":
		obj = &ethpb.IndexedAttestationIzar{}
	case "LegacyBuilderDepositRequest":
		obj = &enginev1.BuilderDepositRequest{}
	case "PartialDataColumnGroupID":
		obj = &ethpb.PartialDataColumnGroupID{}
	case "PartialDataColumnSidecar":
		obj = &ethpb.PartialDataColumnSidecarGloas{}
	case "PayloadAttestationData":
		obj = &ethpb.PayloadAttestationData{}
	case "PayloadAttestationMessage":
		obj = &ethpb.PayloadAttestationMessageIzar{}
	case "PendingConsolidation":
		obj = &ethpb.PendingConsolidation{}
	case "PendingPartialWithdrawal":
		obj = &ethpb.PendingPartialWithdrawal{}
	case "PendingValidatorDeposit":
		obj = &ethpb.PendingValidatorDeposit{}
	case "PowBlock":
		obj = &ethpb.PowBlock{}
	case "ProposerPreferences":
		obj = &ethpb.ProposerPreferences{}
	case "ProposerSlashing":
		obj = &ethpb.ProposerSlashingIzar{}
	case "SignedBeaconBlock":
		obj = &ethpb.SignedBeaconBlockIzar{}
	case "SignedBeaconBlockHeader":
		obj = &ethpb.SignedBeaconBlockHeaderIzar{}
	case "SignedExecutionPayloadBid":
		obj = &ethpb.SignedExecutionPayloadBidIzar{}
	case "SignedExecutionPayloadEnvelope":
		obj = &ethpb.SignedExecutionPayloadEnvelopeIzar{}
	case "SignedProposerPreferences":
		obj = &ethpb.SignedProposerPreferencesIzar{}
	case "SigningData":
		obj = &ethpb.SigningData{}
	case "SingleAttestation":
		obj = &ethpb.SingleAttestationIzar{}
	case "Validator":
		obj = &ethpb.ValidatorIzar{}
	case "ValidatorDepositRequest":
		obj = &enginev1.ValidatorDepositRequest{}
	case "ValidatorPQRegistrationRequest":
		obj = &enginev1.ValidatorPQRegistrationRequest{}
	case "Withdrawal":
		obj = &enginev1.Withdrawal{}
	case "WithdrawalRequest":
		obj = &enginev1.WithdrawalRequest{}
	case "NewPayloadRequest":
		t.Skip("Not a consensus type")
	case "MatrixEntry":
		t.Skip("Unused type")
	case "PartialDataColumnPartsMetadata":
		t.Skip("Not yet implemented")
	case "AggregationBits", "Attestations", "AttesterSlashings", "AttestingIndices", "AttestingSetIndices",
		"BlobKZGCommitments", "BuilderDepositRequests", "BuilderExitRequests", "BuilderPQRegistrationRequests",
		"CellsBitList", "ConsolidationRequests", "DataColumn", "KZGProofs", "LegacyBuilderDepositRequests",
		"ProposerSlashings", "Transactions", "ValidatorDepositRequests", "ValidatorPQRegistrationRequests",
		"WithdrawalRequests", "Withdrawals":
		t.Skip("Standalone list type; its limit is tested on the enclosing containers")
	default:
		return nil, errors.New("type not found")
	}

	var err error
	if o, ok := obj.(ssz.Unmarshaler); ok {
		err = o.UnmarshalSSZ(serializedBytes)
	} else {
		err = fmt.Errorf("selected type %T for folder %s does not implement ssz.Unmarshaler", obj, folderName)
	}

	return obj, err
}
