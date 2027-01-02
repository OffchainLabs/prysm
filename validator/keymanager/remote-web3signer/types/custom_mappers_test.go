package types_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/OffchainLabs/go-bitfield"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	validatorpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1/validator-client"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/validator/keymanager/remote-web3signer/types"
	"github.com/OffchainLabs/prysm/v7/validator/keymanager/remote-web3signer/types/mock"
	"github.com/ethereum/go-ethereum/common/hexutil"
)

func TestMapAggregateAndProof(t *testing.T) {
	type args struct {
		from *ethpb.AggregateAttestationAndProof
	}
	tests := []struct {
		name    string
		args    args
		want    *types.AggregateAndProof
		wantErr bool
	}{
		{
			name: "HappyPathTest",
			args: args{
				from: &ethpb.AggregateAttestationAndProof{
					AggregatorIndex: 0,
					Aggregate: &ethpb.Attestation{
						AggregationBits: bitfield.Bitlist{0b1101},
						Data: &ethpb.AttestationData{
							BeaconBlockRoot: make([]byte, fieldparams.RootLength),
							Source: &ethpb.Checkpoint{
								Root: make([]byte, fieldparams.RootLength),
							},
							Target: &ethpb.Checkpoint{
								Root: make([]byte, fieldparams.RootLength),
							},
						},
						Signature: make([]byte, 96),
					},
					SelectionProof: make([]byte, fieldparams.BLSSignatureLength),
				},
			},
			want: &types.AggregateAndProof{
				AggregatorIndex: "0",
				Aggregate:       mock.Attestation(),
				SelectionProof:  make([]byte, fieldparams.BLSSignatureLength),
			},
			wantErr: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := types.MapAggregateAndProof(tt.args.from)
			if (err != nil) != tt.wantErr {
				t.Errorf("MapAggregateAndProof() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if !reflect.DeepEqual(got.Aggregate, tt.want.Aggregate) {
				t.Errorf("MapAggregateAndProof() got = %v, want %v", got.Aggregate, tt.want.Aggregate)
			}
		})
	}
}

func TestMapAggregateAndProofElectra(t *testing.T) {
	type args struct {
		from *ethpb.AggregateAttestationAndProofElectra
	}
	tests := []struct {
		name    string
		args    args
		want    *types.AggregateAndProofElectra
		wantErr bool
	}{
		{
			name: "HappyPathTest",
			args: args{
				from: &ethpb.AggregateAttestationAndProofElectra{
					AggregatorIndex: 0,
					Aggregate: &ethpb.AttestationElectra{
						AggregationBits: bitfield.Bitlist{0b1101},
						Data: &ethpb.AttestationData{
							BeaconBlockRoot: make([]byte, fieldparams.RootLength),
							Source: &ethpb.Checkpoint{
								Root: make([]byte, fieldparams.RootLength),
							},
							Target: &ethpb.Checkpoint{
								Root: make([]byte, fieldparams.RootLength),
							},
						},
						Signature: make([]byte, 96),
						CommitteeBits: func() bitfield.Bitvector64 {
							committeeBits := bitfield.NewBitvector64()
							committeeBits.SetBitAt(0, true)
							return committeeBits
						}(),
					},
					SelectionProof: make([]byte, fieldparams.BLSSignatureLength),
				},
			},
			want: &types.AggregateAndProofElectra{
				AggregatorIndex: "0",
				Aggregate:       mock.AttestationElectra(),
				SelectionProof:  make([]byte, fieldparams.BLSSignatureLength),
			},
			wantErr: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := types.MapAggregateAndProofElectra(tt.args.from)
			if (err != nil) != tt.wantErr {
				t.Errorf("MapAggregateAndProof() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if !reflect.DeepEqual(got.Aggregate, tt.want.Aggregate) {
				t.Errorf("MapAggregateAndProof() got = %v, want %v", got.Aggregate, tt.want.Aggregate)
			}
		})
	}
}

func TestMapAttestation(t *testing.T) {
	type args struct {
		attestation *ethpb.Attestation
	}
	tests := []struct {
		name    string
		args    args
		want    *types.Attestation
		wantErr bool
	}{
		{
			name: "HappyPathTest",
			args: args{
				attestation: &ethpb.Attestation{
					AggregationBits: bitfield.Bitlist{0b1101},
					Data: &ethpb.AttestationData{
						BeaconBlockRoot: make([]byte, fieldparams.RootLength),
						Source: &ethpb.Checkpoint{
							Root: make([]byte, fieldparams.RootLength),
						},
						Target: &ethpb.Checkpoint{
							Root: make([]byte, fieldparams.RootLength),
						},
					},
					Signature: make([]byte, 96),
				},
			},
			want:    mock.Attestation(),
			wantErr: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := types.MapAttestation(tt.args.attestation)
			if (err != nil) != tt.wantErr {
				t.Errorf("MapAttestation() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("MapAttestation() got = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestMapAttestationElectra(t *testing.T) {
	type args struct {
		attestation *ethpb.AttestationElectra
	}
	tests := []struct {
		name    string
		args    args
		want    *types.AttestationElectra
		wantErr bool
	}{
		{
			name: "HappyPathTest",
			args: args{
				attestation: &ethpb.AttestationElectra{
					AggregationBits: bitfield.Bitlist{0b1101},
					Data: &ethpb.AttestationData{
						BeaconBlockRoot: make([]byte, fieldparams.RootLength),
						Source: &ethpb.Checkpoint{
							Root: make([]byte, fieldparams.RootLength),
						},
						Target: &ethpb.Checkpoint{
							Root: make([]byte, fieldparams.RootLength),
						},
					},
					CommitteeBits: func() bitfield.Bitvector64 {
						committeeBits := bitfield.NewBitvector64()
						committeeBits.SetBitAt(0, true)
						return committeeBits
					}(),
					Signature: make([]byte, 96),
				},
			},
			want:    mock.AttestationElectra(),
			wantErr: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := types.MapAttestationElectra(tt.args.attestation)
			if (err != nil) != tt.wantErr {
				t.Errorf("MapAttestation() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("MapAttestation() got = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestMapAttestationData(t *testing.T) {
	type args struct {
		data *ethpb.AttestationData
	}
	tests := []struct {
		name    string
		args    args
		want    *types.AttestationData
		wantErr bool
	}{
		{
			name: "HappyPathTest",
			args: args{
				data: &ethpb.AttestationData{
					BeaconBlockRoot: make([]byte, fieldparams.RootLength),
					Source: &ethpb.Checkpoint{
						Root: make([]byte, fieldparams.RootLength),
					},
					Target: &ethpb.Checkpoint{
						Root: make([]byte, fieldparams.RootLength),
					},
				},
			},
			want:    mock.Attestation().Data,
			wantErr: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := types.MapAttestationData(tt.args.data)
			if (err != nil) != tt.wantErr {
				t.Errorf("MapAttestationData() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("MapAttestationData() got = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestMapAttesterSlashing(t *testing.T) {
	type args struct {
		slashing *ethpb.AttesterSlashing
	}
	tests := []struct {
		name    string
		args    args
		want    *types.AttesterSlashing
		wantErr bool
	}{
		{
			name: "HappyPathTest",
			args: args{
				slashing: &ethpb.AttesterSlashing{
					Attestation_1: &ethpb.IndexedAttestation{
						AttestingIndices: []uint64{0, 1, 2},
						Data: &ethpb.AttestationData{
							BeaconBlockRoot: make([]byte, fieldparams.RootLength),
							Source: &ethpb.Checkpoint{
								Root: make([]byte, fieldparams.RootLength),
							},
							Target: &ethpb.Checkpoint{
								Root: make([]byte, fieldparams.RootLength),
							},
						},
						Signature: make([]byte, fieldparams.BLSSignatureLength),
					},
					Attestation_2: &ethpb.IndexedAttestation{
						AttestingIndices: []uint64{0, 1, 2},
						Data: &ethpb.AttestationData{
							BeaconBlockRoot: make([]byte, fieldparams.RootLength),
							Source: &ethpb.Checkpoint{
								Root: make([]byte, fieldparams.RootLength),
							},
							Target: &ethpb.Checkpoint{
								Root: make([]byte, fieldparams.RootLength),
							},
						},
						Signature: make([]byte, fieldparams.BLSSignatureLength),
					},
				},
			},
			want: &types.AttesterSlashing{
				Attestation1: mock.IndexedAttestation(),
				Attestation2: mock.IndexedAttestation(),
			},
			wantErr: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := types.MapAttesterSlashing(tt.args.slashing)
			if (err != nil) != tt.wantErr {
				t.Errorf("MapAttesterSlashing() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if !reflect.DeepEqual(got.Attestation1, tt.want.Attestation1) {
				t.Errorf("MapAttesterSlashing() got = %v, want %v", got.Attestation1, tt.want.Attestation1)
			}
		})
	}
}

func TestMapBeaconBlockAltair(t *testing.T) {
	type args struct {
		block *ethpb.BeaconBlockAltair
	}
	tests := []struct {
		name    string
		args    args
		want    *types.BeaconBlockAltair
		wantErr bool
	}{
		{
			name: "Happy Path Test",
			args: args{
				block: &ethpb.BeaconBlockAltair{
					Slot:          0,
					ProposerIndex: 0,
					ParentRoot:    make([]byte, fieldparams.RootLength),
					StateRoot:     make([]byte, fieldparams.RootLength),
					Body: &ethpb.BeaconBlockBodyAltair{
						RandaoReveal: make([]byte, 32),
						Eth1Data: &ethpb.Eth1Data{
							DepositRoot:  make([]byte, fieldparams.RootLength),
							DepositCount: 0,
							BlockHash:    make([]byte, 32),
						},
						Graffiti: make([]byte, 32),
						ProposerSlashings: []*ethpb.ProposerSlashing{
							{
								Header_1: &ethpb.SignedBeaconBlockHeader{
									Header: &ethpb.BeaconBlockHeader{
										Slot:          0,
										ProposerIndex: 0,
										ParentRoot:    make([]byte, fieldparams.RootLength),
										StateRoot:     make([]byte, fieldparams.RootLength),
										BodyRoot:      make([]byte, fieldparams.RootLength),
									},
									Signature: make([]byte, fieldparams.BLSSignatureLength),
								},
								Header_2: &ethpb.SignedBeaconBlockHeader{
									Header: &ethpb.BeaconBlockHeader{
										Slot:          0,
										ProposerIndex: 0,
										ParentRoot:    make([]byte, fieldparams.RootLength),
										StateRoot:     make([]byte, fieldparams.RootLength),
										BodyRoot:      make([]byte, fieldparams.RootLength),
									},
									Signature: make([]byte, fieldparams.BLSSignatureLength),
								},
							},
						},
						AttesterSlashings: []*ethpb.AttesterSlashing{
							{
								Attestation_1: &ethpb.IndexedAttestation{
									AttestingIndices: []uint64{0, 1, 2},
									Data: &ethpb.AttestationData{
										BeaconBlockRoot: make([]byte, fieldparams.RootLength),
										Source: &ethpb.Checkpoint{
											Root: make([]byte, fieldparams.RootLength),
										},
										Target: &ethpb.Checkpoint{
											Root: make([]byte, fieldparams.RootLength),
										},
									},
									Signature: make([]byte, fieldparams.BLSSignatureLength),
								},
								Attestation_2: &ethpb.IndexedAttestation{
									AttestingIndices: []uint64{0, 1, 2},
									Data: &ethpb.AttestationData{
										BeaconBlockRoot: make([]byte, fieldparams.RootLength),
										Source: &ethpb.Checkpoint{
											Root: make([]byte, fieldparams.RootLength),
										},
										Target: &ethpb.Checkpoint{
											Root: make([]byte, fieldparams.RootLength),
										},
									},
									Signature: make([]byte, fieldparams.BLSSignatureLength),
								},
							},
						},
						Attestations: []*ethpb.Attestation{
							{
								AggregationBits: bitfield.Bitlist{0b1101},
								Data: &ethpb.AttestationData{
									BeaconBlockRoot: make([]byte, fieldparams.RootLength),
									Source: &ethpb.Checkpoint{
										Root: make([]byte, fieldparams.RootLength),
									},
									Target: &ethpb.Checkpoint{
										Root: make([]byte, fieldparams.RootLength),
									},
								},
								Signature: make([]byte, 96),
							},
						},
						Deposits: []*ethpb.Deposit{
							{
								Proof: [][]byte{[]byte("A")},
								Data: &ethpb.Deposit_Data{
									PublicKey:             make([]byte, fieldparams.BLSPubkeyLength),
									WithdrawalCredentials: make([]byte, 32),
									Amount:                0,
									Signature:             make([]byte, fieldparams.BLSSignatureLength),
								},
							},
						},
						VoluntaryExits: []*ethpb.SignedVoluntaryExit{
							{
								Exit: &ethpb.VoluntaryExit{
									Epoch:          0,
									ValidatorIndex: 0,
								},
								Signature: make([]byte, fieldparams.BLSSignatureLength),
							},
						},
						SyncAggregate: &ethpb.SyncAggregate{
							SyncCommitteeSignature: make([]byte, fieldparams.BLSSignatureLength),
							SyncCommitteeBits:      mock.SyncComitteeBits(),
						},
					},
				},
			},
			want:    mock.BeaconBlockAltair(),
			wantErr: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := types.MapBeaconBlockAltair(tt.args.block)
			if (err != nil) != tt.wantErr {
				t.Errorf("MapBeaconBlockAltair() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if !reflect.DeepEqual(got.Body, tt.want.Body) {
				t.Errorf("MapBeaconBlockAltair() got = %v, want %v", got.Body.SyncAggregate, tt.want.Body.SyncAggregate)
			}
		})
	}
}

func TestMapBeaconBlockBody(t *testing.T) {
	type args struct {
		body *ethpb.BeaconBlockBody
	}
	tests := []struct {
		name    string
		args    args
		want    *types.BeaconBlockBody
		wantErr bool
	}{
		{
			name: "Happy Path Test",
			args: args{
				body: &ethpb.BeaconBlockBody{
					RandaoReveal: make([]byte, 32),
					Eth1Data: &ethpb.Eth1Data{
						DepositRoot:  make([]byte, fieldparams.RootLength),
						DepositCount: 0,
						BlockHash:    make([]byte, 32),
					},
					Graffiti: make([]byte, 32),
					ProposerSlashings: []*ethpb.ProposerSlashing{
						{
							Header_1: &ethpb.SignedBeaconBlockHeader{
								Header: &ethpb.BeaconBlockHeader{
									Slot:          0,
									ProposerIndex: 0,
									ParentRoot:    make([]byte, fieldparams.RootLength),
									StateRoot:     make([]byte, fieldparams.RootLength),
									BodyRoot:      make([]byte, fieldparams.RootLength),
								},
								Signature: make([]byte, fieldparams.BLSSignatureLength),
							},
							Header_2: &ethpb.SignedBeaconBlockHeader{
								Header: &ethpb.BeaconBlockHeader{
									Slot:          0,
									ProposerIndex: 0,
									ParentRoot:    make([]byte, fieldparams.RootLength),
									StateRoot:     make([]byte, fieldparams.RootLength),
									BodyRoot:      make([]byte, fieldparams.RootLength),
								},
								Signature: make([]byte, fieldparams.BLSSignatureLength),
							},
						},
					},
					AttesterSlashings: []*ethpb.AttesterSlashing{
						{
							Attestation_1: &ethpb.IndexedAttestation{
								AttestingIndices: []uint64{0, 1, 2},
								Data: &ethpb.AttestationData{
									BeaconBlockRoot: make([]byte, fieldparams.RootLength),
									Source: &ethpb.Checkpoint{
										Root: make([]byte, fieldparams.RootLength),
									},
									Target: &ethpb.Checkpoint{
										Root: make([]byte, fieldparams.RootLength),
									},
								},
								Signature: make([]byte, fieldparams.BLSSignatureLength),
							},
							Attestation_2: &ethpb.IndexedAttestation{
								AttestingIndices: []uint64{0, 1, 2},
								Data: &ethpb.AttestationData{
									BeaconBlockRoot: make([]byte, fieldparams.RootLength),
									Source: &ethpb.Checkpoint{
										Root: make([]byte, fieldparams.RootLength),
									},
									Target: &ethpb.Checkpoint{
										Root: make([]byte, fieldparams.RootLength),
									},
								},
								Signature: make([]byte, fieldparams.BLSSignatureLength),
							},
						},
					},
					Attestations: []*ethpb.Attestation{
						{
							AggregationBits: bitfield.Bitlist{0b1101},
							Data: &ethpb.AttestationData{
								BeaconBlockRoot: make([]byte, fieldparams.RootLength),
								Source: &ethpb.Checkpoint{
									Root: make([]byte, fieldparams.RootLength),
								},
								Target: &ethpb.Checkpoint{
									Root: make([]byte, fieldparams.RootLength),
								},
							},
							Signature: make([]byte, 96),
						},
					},
					Deposits: []*ethpb.Deposit{
						{
							Proof: [][]byte{[]byte("A")},
							Data: &ethpb.Deposit_Data{
								PublicKey:             make([]byte, fieldparams.BLSPubkeyLength),
								WithdrawalCredentials: make([]byte, 32),
								Amount:                0,
								Signature:             make([]byte, fieldparams.BLSSignatureLength),
							},
						},
					},
					VoluntaryExits: []*ethpb.SignedVoluntaryExit{
						{
							Exit: &ethpb.VoluntaryExit{
								Epoch:          0,
								ValidatorIndex: 0,
							},
							Signature: make([]byte, fieldparams.BLSSignatureLength),
						},
					},
				},
			},
			want:    mock.BeaconBlockBody(),
			wantErr: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := types.MapBeaconBlockBody(tt.args.body)
			if (err != nil) != tt.wantErr {
				t.Errorf("MapBeaconBlockBody() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("MapBeaconBlockBody() got = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestMapContributionAndProof(t *testing.T) {
	type args struct {
		contribution *ethpb.ContributionAndProof
	}
	tests := []struct {
		name    string
		args    args
		want    *types.ContributionAndProof
		wantErr bool
	}{
		{
			name: "Happy Path Test",
			args: args{
				contribution: &ethpb.ContributionAndProof{
					AggregatorIndex: 0,
					Contribution: &ethpb.SyncCommitteeContribution{
						Slot:              0,
						BlockRoot:         make([]byte, fieldparams.RootLength),
						SubcommitteeIndex: 0,
						AggregationBits:   mock.AggregationBits(),
						Signature:         make([]byte, fieldparams.BLSSignatureLength),
					},
					SelectionProof: make([]byte, fieldparams.BLSSignatureLength),
				},
			},
			want: mock.ContributionAndProof(),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := types.MapContributionAndProof(tt.args.contribution)
			if (err != nil) != tt.wantErr {
				t.Errorf("MapContributionAndProof() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("MapContributionAndProof() got = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestMapForkInfo(t *testing.T) {
	type args struct {
		slot                  primitives.Slot
		genesisValidatorsRoot []byte
	}

	tests := []struct {
		name    string
		args    args
		want    *types.ForkInfo
		wantErr bool
	}{
		{
			name: "Happy Path Test",
			args: args{
				slot:                  0,
				genesisValidatorsRoot: make([]byte, fieldparams.RootLength),
			},
			want:    mock.ForkInfo(),
			wantErr: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := types.MapForkInfo(tt.args.slot, tt.args.genesisValidatorsRoot)
			if (err != nil) != tt.wantErr {
				t.Errorf("MapForkInfo() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("MapForkInfo() got = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestMapSyncAggregatorSelectionData(t *testing.T) {
	type args struct {
		data *ethpb.SyncAggregatorSelectionData
	}
	tests := []struct {
		name    string
		args    args
		want    *types.SyncAggregatorSelectionData
		wantErr bool
	}{
		{
			name: "Happy Path Test",
			args: args{
				data: &ethpb.SyncAggregatorSelectionData{
					Slot:              0,
					SubcommitteeIndex: 0,
				},
			},
			want: &types.SyncAggregatorSelectionData{
				Slot:              "0",
				SubcommitteeIndex: "0",
			},
			wantErr: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := types.MapSyncAggregatorSelectionData(tt.args.data)
			if (err != nil) != tt.wantErr {
				t.Errorf("MapSyncAggregatorSelectionData() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("MapSyncAggregatorSelectionData() got = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestMapExecutionPayloadGloas(t *testing.T) {
	baseFee := make([]byte, 32)
	baseFee[0] = 1 // little-endian decimal 1
	tests := []struct {
		name    string
		payload *enginev1.ExecutionPayloadGloas
		want    *types.ExecutionPayloadGloas
		wantErr string
	}{
		{
			name:    "nil payload",
			payload: nil,
			wantErr: "execution payload is nil",
		},
		{
			name: "happy path",
			payload: &enginev1.ExecutionPayloadGloas{
				ParentHash:      make([]byte, fieldparams.RootLength),
				FeeRecipient:    make([]byte, fieldparams.FeeRecipientLength),
				StateRoot:       make([]byte, fieldparams.RootLength),
				ReceiptsRoot:    make([]byte, fieldparams.RootLength),
				LogsBloom:       make([]byte, fieldparams.LogsBloomLength),
				PrevRandao:      make([]byte, fieldparams.RootLength),
				BlockNumber:     42,
				GasLimit:        30_000_000,
				GasUsed:         21_000,
				Timestamp:       1234,
				ExtraData:       []byte{0xab, 0xcd},
				BaseFeePerGas:   baseFee,
				BlockHash:       make([]byte, fieldparams.RootLength),
				Transactions:    txList(t, []byte{0x01, 0x02}, []byte{0x03}),
				Withdrawals:     []*enginev1.Withdrawal{{Index: 7, ValidatorIndex: 9, Address: make([]byte, fieldparams.FeeRecipientLength), Amount: 100}},
				BlobGasUsed:     5,
				ExcessBlobGas:   6,
				BlockAccessList: []byte{0xff},
				SlotNumber:      77,
			},
			want: &types.ExecutionPayloadGloas{
				ParentHash:      make([]byte, fieldparams.RootLength),
				FeeRecipient:    make([]byte, fieldparams.FeeRecipientLength),
				StateRoot:       make([]byte, fieldparams.RootLength),
				ReceiptsRoot:    make([]byte, fieldparams.RootLength),
				LogsBloom:       make([]byte, fieldparams.LogsBloomLength),
				PrevRandao:      make([]byte, fieldparams.RootLength),
				BlockNumber:     "42",
				GasLimit:        "30000000",
				GasUsed:         "21000",
				Timestamp:       "1234",
				ExtraData:       []byte{0xab, 0xcd},
				BaseFeePerGas:   "1",
				BlockHash:       make([]byte, fieldparams.RootLength),
				Transactions:    []hexutil.Bytes{{0x01, 0x02}, {0x03}},
				Withdrawals:     []*types.Withdrawal{{Index: "7", ValidatorIndex: "9", Address: make([]byte, fieldparams.FeeRecipientLength), Amount: "100"}},
				BlobGasUsed:     "5",
				ExcessBlobGas:   "6",
				BlockAccessList: []byte{0xff},
				SlotNumber:      "77",
			},
		},
		{
			name: "nil withdrawal in slice errors",
			payload: &enginev1.ExecutionPayloadGloas{
				BaseFeePerGas: baseFee,
				Withdrawals:   []*enginev1.Withdrawal{nil},
			},
			wantErr: "withdrawal at index 0 is nil",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := types.MapExecutionPayloadGloas(tt.payload)
			if tt.wantErr != "" {
				require.ErrorContains(t, tt.wantErr, err)
				return
			}
			require.NoError(t, err)
			require.DeepEqual(t, tt.want, got)
		})
	}
}

func TestMapExecutionRequestsGloas(t *testing.T) {
	tests := []struct {
		name     string
		requests *enginev1.ExecutionRequestsGloas
		want     *types.ExecutionRequestsGloas
		wantErr  string
	}{
		{
			name:     "nil errors",
			requests: nil,
			wantErr:  "execution requests is nil",
		},
		{
			name:     "empty slices produce empty (non-nil) slices",
			requests: &enginev1.ExecutionRequestsGloas{},
			want: &types.ExecutionRequestsGloas{
				Deposits:        []*types.DepositRequest{},
				Withdrawals:     []*types.WithdrawalRequest{},
				Consolidations:  []*types.ConsolidationRequest{},
				BuilderDeposits: []*types.BuilderDepositRequest{},
				BuilderExits:    []*types.BuilderExitRequest{},
			},
		},
		{
			name: "happy path with each request type",
			requests: &enginev1.ExecutionRequestsGloas{
				Deposits: []*enginev1.DepositRequest{{
					Pubkey:                make([]byte, fieldparams.BLSPubkeyLength),
					WithdrawalCredentials: make([]byte, 32),
					Amount:                32_000_000_000,
					Signature:             make([]byte, fieldparams.BLSSignatureLength),
					Index:                 3,
				}},
				Withdrawals: []*enginev1.WithdrawalRequest{{
					SourceAddress:   make([]byte, fieldparams.FeeRecipientLength),
					ValidatorPubkey: make([]byte, fieldparams.BLSPubkeyLength),
					Amount:          100,
				}},
				Consolidations: []*enginev1.ConsolidationRequest{{
					SourceAddress: make([]byte, fieldparams.FeeRecipientLength),
					SourcePubkey:  make([]byte, fieldparams.BLSPubkeyLength),
					TargetPubkey:  make([]byte, fieldparams.BLSPubkeyLength),
				}},
				BuilderDeposits: []*enginev1.BuilderDepositRequest{{
					Pubkey:                make([]byte, fieldparams.BLSPubkeyLength),
					WithdrawalCredentials: make([]byte, 32),
					Amount:                1_000_000_000,
					Signature:             make([]byte, fieldparams.BLSSignatureLength),
				}},
				BuilderExits: []*enginev1.BuilderExitRequest{{
					SourceAddress: make([]byte, fieldparams.FeeRecipientLength),
					Pubkey:        make([]byte, fieldparams.BLSPubkeyLength),
				}},
			},
			want: &types.ExecutionRequestsGloas{
				Deposits: []*types.DepositRequest{{
					Pubkey:                make([]byte, fieldparams.BLSPubkeyLength),
					WithdrawalCredentials: make([]byte, 32),
					Amount:                "32000000000",
					Signature:             make([]byte, fieldparams.BLSSignatureLength),
					Index:                 "3",
				}},
				Withdrawals: []*types.WithdrawalRequest{{
					SourceAddress:   make([]byte, fieldparams.FeeRecipientLength),
					ValidatorPubkey: make([]byte, fieldparams.BLSPubkeyLength),
					Amount:          "100",
				}},
				Consolidations: []*types.ConsolidationRequest{{
					SourceAddress: make([]byte, fieldparams.FeeRecipientLength),
					SourcePubkey:  make([]byte, fieldparams.BLSPubkeyLength),
					TargetPubkey:  make([]byte, fieldparams.BLSPubkeyLength),
				}},
				BuilderDeposits: []*types.BuilderDepositRequest{{
					Pubkey:                make([]byte, fieldparams.BLSPubkeyLength),
					WithdrawalCredentials: make([]byte, 32),
					Amount:                "1000000000",
					Signature:             make([]byte, fieldparams.BLSSignatureLength),
				}},
				BuilderExits: []*types.BuilderExitRequest{{
					SourceAddress: make([]byte, fieldparams.FeeRecipientLength),
					Pubkey:        make([]byte, fieldparams.BLSPubkeyLength),
				}},
			},
		},
		{
			name:     "nil deposit in slice errors",
			requests: &enginev1.ExecutionRequestsGloas{Deposits: []*enginev1.DepositRequest{nil}},
			wantErr:  "deposit request at index 0 is nil",
		},
		{
			name:     "nil withdrawal in slice errors",
			requests: &enginev1.ExecutionRequestsGloas{Withdrawals: []*enginev1.WithdrawalRequest{nil}},
			wantErr:  "withdrawal request at index 0 is nil",
		},
		{
			name:     "nil consolidation in slice errors",
			requests: &enginev1.ExecutionRequestsGloas{Consolidations: []*enginev1.ConsolidationRequest{nil}},
			wantErr:  "consolidation request at index 0 is nil",
		},
		{
			name:     "nil builder deposit in slice errors",
			requests: &enginev1.ExecutionRequestsGloas{BuilderDeposits: []*enginev1.BuilderDepositRequest{nil}},
			wantErr:  "builder deposit request at index 0 is nil",
		},
		{
			name:     "nil builder exit in slice errors",
			requests: &enginev1.ExecutionRequestsGloas{BuilderExits: []*enginev1.BuilderExitRequest{nil}},
			wantErr:  "builder exit request at index 0 is nil",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := types.MapExecutionRequestsGloas(tt.requests)
			if tt.wantErr != "" {
				require.ErrorContains(t, tt.wantErr, err)
				return
			}
			require.NoError(t, err)
			require.DeepEqual(t, tt.want, got)
		})
	}
}

func TestMapExecutionPayloadEnvelope(t *testing.T) {
	baseFee := make([]byte, 32)
	tests := []struct {
		name     string
		envelope *ethpb.ExecutionPayloadEnvelope
		wantErr  string
	}{
		{
			name:     "nil envelope",
			envelope: nil,
			wantErr:  "execution payload envelope is nil",
		},
		{
			name: "nil payload propagates error",
			envelope: &ethpb.ExecutionPayloadEnvelope{
				ExecutionRequests: &enginev1.ExecutionRequestsGloas{},
			},
			wantErr: "could not map execution payload: execution payload is nil",
		},
		{
			name: "nil execution requests propagates error",
			envelope: &ethpb.ExecutionPayloadEnvelope{
				Payload: &enginev1.ExecutionPayloadGloas{BaseFeePerGas: baseFee},
			},
			wantErr: "could not map execution requests: execution requests is nil",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := types.MapExecutionPayloadEnvelope(tt.envelope)
			require.ErrorContains(t, tt.wantErr, err)
		})
	}

	t.Run("happy path", func(t *testing.T) {
		envelope := mock.ExecutionPayloadEnvelopeProto()
		envelope.BuilderIndex = 5
		envelope.BeaconBlockRoot = make([]byte, fieldparams.RootLength)
		envelope.ParentBeaconBlockRoot = bytesutil.PadTo([]byte{1}, fieldparams.RootLength)
		got, err := types.MapExecutionPayloadEnvelope(envelope)
		require.NoError(t, err)
		require.Equal(t, "5", got.BuilderIndex)
		require.NotNil(t, got.Payload)
		require.NotNil(t, got.ExecutionRequests)
		require.DeepEqual(t, hexutil.Bytes(envelope.ParentBeaconBlockRoot), got.ParentBeaconBlockRoot)
	})
}

func TestMapExecutionPayloadEnvelope_Heze(t *testing.T) {
	gloas := mock.ExecutionPayloadEnvelopeProto()
	gloasJSON, err := types.MapExecutionPayloadEnvelope(gloas)
	require.NoError(t, err)
	enc, err := json.Marshal(gloasJSON)
	require.NoError(t, err)
	require.Equal(t, false, strings.Contains(string(enc), "pq_registrations"))

	heze := &ethpb.ExecutionPayloadEnvelopeHeze{
		Payload:               gloas.Payload,
		ExecutionRequests:     gloas.ExecutionRequests.Heze(),
		BuilderIndex:          gloas.BuilderIndex,
		BeaconBlockRoot:       gloas.BeaconBlockRoot,
		ParentBeaconBlockRoot: gloas.ParentBeaconBlockRoot,
	}
	got, err := types.MapExecutionPayloadEnvelopeHeze(heze)
	require.NoError(t, err)
	enc, err = json.Marshal(got)
	require.NoError(t, err)
	require.Equal(t, true, strings.Contains(string(enc), `"validator_pq_registrations":[]`))
	require.Equal(t, true, strings.Contains(string(enc), `"builder_pq_registrations":[]`))

	heze.ExecutionRequests.ValidatorPqRegistrations = []*enginev1.ValidatorPQRegistrationRequest{{
		SourceAddress:   bytesutil.PadTo([]byte{1}, 20),
		ValidatorPubkey: bytesutil.PadTo([]byte{2}, fieldparams.BLSPubkeyLength),
		PqData:          bytesutil.PadTo([]byte{3}, fieldparams.ValidatorPQDataLength),
		SweepThreshold:  []byte{0x01, 0x02},
	}}
	heze.ExecutionRequests.BuilderPqRegistrations = []*enginev1.BuilderPQRegistrationRequest{{
		SourceAddress: bytesutil.PadTo([]byte{4}, 20),
		BuilderPubkey: bytesutil.PadTo([]byte{5}, fieldparams.BLSPubkeyLength),
		PqData:        bytesutil.PadTo([]byte{6}, fieldparams.BuilderPQDataLength),
	}}
	got, err = types.MapExecutionPayloadEnvelopeHeze(heze)
	require.NoError(t, err)
	require.Equal(t, 1, len(got.ExecutionRequests.ValidatorPQRegistrations))
	v := got.ExecutionRequests.ValidatorPQRegistrations[0]
	require.Equal(t, "513", v.SweepThreshold)
	require.DeepEqual(t, hexutil.Bytes(bytesutil.PadTo([]byte{3}, fieldparams.ValidatorPQDataLength)), v.PQData)
	require.Equal(t, 1, len(got.ExecutionRequests.BuilderPQRegistrations))
	require.DeepEqual(t, hexutil.Bytes(bytesutil.PadTo([]byte{5}, fieldparams.BLSPubkeyLength)), got.ExecutionRequests.BuilderPQRegistrations[0].BuilderPubkey)

	signRequest := &validatorpb.SignRequest{
		SigningRoot: make([]byte, 32),
		Object:      &validatorpb.SignRequest_ExecutionPayloadEnvelopeHeze{ExecutionPayloadEnvelopeHeze: heze},
	}
	mapped, err := types.GetExecutionPayloadEnvelopeSignRequest(version.Heze, signRequest, make([]byte, 32))
	require.NoError(t, err)
	require.Equal(t, "HEZE", mapped.ExecutionPayloadEnvelope.Version)
	_, ok := mapped.ExecutionPayloadEnvelope.Data.(*types.ExecutionPayloadEnvelopeHeze)
	require.Equal(t, true, ok)
	signRequest.Object = &validatorpb.SignRequest_ExecutionPayloadEnvelope{ExecutionPayloadEnvelope: gloas}
	mapped, err = types.GetExecutionPayloadEnvelopeSignRequest(version.Gloas, signRequest, make([]byte, 32))
	require.NoError(t, err)
	_, ok = mapped.ExecutionPayloadEnvelope.Data.(*types.ExecutionPayloadEnvelope)
	require.Equal(t, true, ok)
	_, err = types.GetExecutionPayloadEnvelopeSignRequest(version.Heze, signRequest, make([]byte, 32))
	require.ErrorContains(t, "gloas execution payload envelope at a heze signing slot", err)
	signRequest.Object = &validatorpb.SignRequest_ExecutionPayloadEnvelopeHeze{ExecutionPayloadEnvelopeHeze: heze}
	_, err = types.GetExecutionPayloadEnvelopeSignRequest(version.Gloas, signRequest, make([]byte, 32))
	require.ErrorContains(t, "heze execution payload envelope at a gloas signing slot", err)

	heze.ExecutionRequests.ValidatorPqRegistrations[0].SweepThreshold = []byte{1}
	_, err = types.MapExecutionPayloadEnvelopeHeze(heze)
	require.ErrorContains(t, "sweep threshold of 1 bytes", err)

	heze.ExecutionRequests.ValidatorPqRegistrations = []*enginev1.ValidatorPQRegistrationRequest{nil}
	_, err = types.MapExecutionPayloadEnvelopeHeze(heze)
	require.ErrorContains(t, "validator pq registration request at index 0 is nil", err)

	heze.ExecutionRequests.ValidatorPqRegistrations = nil
	heze.ExecutionRequests.BuilderPqRegistrations = []*enginev1.BuilderPQRegistrationRequest{nil}
	_, err = types.MapExecutionPayloadEnvelopeHeze(heze)
	require.ErrorContains(t, "builder pq registration request at index 0 is nil", err)
}

// txList builds a serialized transaction list from fixture transactions.
func txList(t *testing.T, txs ...[]byte) *enginev1.ProgressiveTransactionList {
	t.Helper()
	l, err := enginev1.NewProgressiveTransactionList(txs)
	require.NoError(t, err)
	return l
}
