package gloas

import (
	"bytes"
	"testing"
	"time"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/signing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	state_native "github.com/OffchainLabs/prysm/v7/beacon-chain/state/state-native"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/crypto/bls"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"google.golang.org/protobuf/proto"
)

type payloadFixture struct {
	state       state.BeaconState
	signed      interfaces.ROSignedExecutionPayloadEnvelope
	signedProto *ethpb.SignedExecutionPayloadEnvelope
	envelope    *ethpb.ExecutionPayloadEnvelope
	payload     *enginev1.ExecutionPayloadGloas
	slot        primitives.Slot
}

func buildPayloadFixture(t *testing.T, mutate func(payload *enginev1.ExecutionPayloadGloas, bid *ethpb.ExecutionPayloadBid, envelope *ethpb.ExecutionPayloadEnvelope)) payloadFixture {
	t.Helper()

	cfg := params.BeaconConfig()
	slot := primitives.Slot(5)
	builderIdx := primitives.BuilderIndex(0)

	sk, err := bls.RandKey()
	require.NoError(t, err)
	pk := sk.PublicKey().Marshal()

	randao := bytes.Repeat([]byte{0xAA}, 32)
	parentHash := bytes.Repeat([]byte{0xBB}, 32)
	blockHash := bytes.Repeat([]byte{0xCC}, 32)

	withdrawals := []*enginev1.Withdrawal{
		{Index: 0, ValidatorIndex: 1, Address: bytes.Repeat([]byte{0x01}, 20), Amount: 0},
	}

	payload := &enginev1.ExecutionPayloadGloas{
		ParentHash:    parentHash,
		FeeRecipient:  bytes.Repeat([]byte{0x01}, 20),
		StateRoot:     bytes.Repeat([]byte{0x02}, 32),
		ReceiptsRoot:  bytes.Repeat([]byte{0x03}, 32),
		LogsBloom:     bytes.Repeat([]byte{0x04}, 256),
		PrevRandao:    randao,
		BlockNumber:   1,
		GasLimit:      1,
		GasUsed:       0,
		Timestamp:     100,
		ExtraData:     []byte{},
		BaseFeePerGas: bytes.Repeat([]byte{0x05}, 32),
		BlockHash:     blockHash,
		Transactions:  &enginev1.ProgressiveTransactionList{},
		Withdrawals:   withdrawals,
		BlobGasUsed:   0,
		ExcessBlobGas: 0,
		SlotNumber:    slot,
	}

	emptyRequestsRoot, err := enginev1.EmptyExecutionRequestsHashTreeRoot()
	require.NoError(t, err)
	bid := &ethpb.ExecutionPayloadBid{
		ParentBlockHash:       parentHash,
		ParentBlockRoot:       bytes.Repeat([]byte{0xDD}, 32),
		BlockHash:             blockHash,
		PrevRandao:            randao,
		GasLimit:              1,
		BuilderIndex:          builderIdx,
		Slot:                  slot,
		Value:                 0,
		ExecutionPayment:      0,
		FeeRecipient:          bytes.Repeat([]byte{0xEE}, 20),
		ExecutionRequestsRoot: emptyRequestsRoot[:],
	}

	header := &ethpb.BeaconBlockHeader{
		Slot:       slot,
		ParentRoot: bytes.Repeat([]byte{0x11}, 32),
		StateRoot:  bytes.Repeat([]byte{0x22}, 32),
		BodyRoot:   bytes.Repeat([]byte{0x33}, 32),
	}
	headerRoot, err := header.HashTreeRoot()
	require.NoError(t, err)

	envelope := &ethpb.ExecutionPayloadEnvelope{
		BuilderIndex:          builderIdx,
		BeaconBlockRoot:       headerRoot[:],
		ParentBeaconBlockRoot: header.ParentRoot,
		Payload:               payload,
		ExecutionRequests:     &enginev1.ExecutionRequestsGloas{},
	}

	if mutate != nil {
		mutate(payload, bid, envelope)
	}

	genesisRoot := bytes.Repeat([]byte{0xAB}, 32)
	blockRoots := make([][]byte, cfg.SlotsPerHistoricalRoot)
	stateRoots := make([][]byte, cfg.SlotsPerHistoricalRoot)
	for i := range blockRoots {
		blockRoots[i] = bytes.Repeat([]byte{0x44}, 32)
		stateRoots[i] = bytes.Repeat([]byte{0x55}, 32)
	}
	randaoMixes := make([][]byte, cfg.EpochsPerHistoricalVector)
	for i := range randaoMixes {
		randaoMixes[i] = randao
	}

	withdrawalCreds := make([]byte, 32)
	withdrawalCreds[0] = cfg.ETH1AddressWithdrawalPrefixByte

	eth1Data := &ethpb.Eth1Data{
		DepositRoot:  bytes.Repeat([]byte{0x66}, 32),
		DepositCount: 0,
		BlockHash:    bytes.Repeat([]byte{0x77}, 32),
	}

	vals := []*ethpb.Validator{
		{
			PublicKey:             pk,
			WithdrawalCredentials: withdrawalCreds,
			EffectiveBalance:      cfg.MinActivationBalance + 1_000,
		},
	}
	balances := []uint64{cfg.MinActivationBalance + 1_000}

	payments := make([]*ethpb.BuilderPendingPayment, cfg.SlotsPerEpoch*2)
	for i := range payments {
		payments[i] = &ethpb.BuilderPendingPayment{
			Withdrawal: &ethpb.BuilderPendingWithdrawal{
				FeeRecipient: make([]byte, 20),
			},
		}
	}

	executionPayloadAvailability := make([]byte, cfg.SlotsPerHistoricalRoot/8)

	builders := make([]*ethpb.Builder, builderIdx+1)
	builders[builderIdx] = &ethpb.Builder{
		Pubkey:            pk,
		Version:           []byte{0},
		ExecutionAddress:  bytes.Repeat([]byte{0x09}, 20),
		Balance:           0,
		DepositEpoch:      0,
		WithdrawableEpoch: 0,
	}

	genesisTime := uint64(0)
	slotSeconds := cfg.SecondsPerSlot * uint64(slot)
	if payload.Timestamp > slotSeconds {
		genesisTime = payload.Timestamp - slotSeconds
	}

	container := &ethpb.BeaconStateGloas{
		Slot:                  slot,
		GenesisTime:           genesisTime,
		GenesisValidatorsRoot: genesisRoot,
		Fork: &ethpb.Fork{
			CurrentVersion:  bytes.Repeat([]byte{0x01}, 4),
			PreviousVersion: bytes.Repeat([]byte{0x01}, 4),
			Epoch:           0,
		},
		LatestBlockHeader:            header,
		BlockRoots:                   blockRoots,
		StateRoots:                   stateRoots,
		RandaoMixes:                  randaoMixes,
		Eth1Data:                     eth1Data,
		Validators:                   vals,
		Balances:                     balances,
		LatestBlockHash:              payload.ParentHash,
		LatestExecutionPayloadBid:    bid,
		BuilderPendingPayments:       payments,
		ExecutionPayloadAvailability: executionPayloadAvailability,
		BuilderPendingWithdrawals:    []*ethpb.BuilderPendingWithdrawal{},
		PayloadExpectedWithdrawals:   payload.Withdrawals,
		Builders:                     builders,
	}

	st, err := state_native.New(container)
	require.NoError(t, err)

	epoch := slots.ToEpoch(slot)
	domain, err := signing.Domain(st.Fork(), epoch, cfg.DomainBeaconBuilder, st.GenesisValidatorsRoot())
	require.NoError(t, err)
	signingRoot, err := signing.ComputeSigningRoot(envelope, domain)
	require.NoError(t, err)
	signature := sk.Sign(signingRoot[:]).Marshal()

	signedProto := &ethpb.SignedExecutionPayloadEnvelope{
		Message:   envelope,
		Signature: signature,
	}
	signed, err := blocks.WrappedROSignedExecutionPayloadEnvelope(signedProto)
	require.NoError(t, err)

	return payloadFixture{
		state:       st,
		signed:      signed,
		signedProto: signedProto,
		envelope:    envelope,
		payload:     payload,
		slot:        slot,
	}
}

func TestVerifyExecutionPayloadEnvelope_Success(t *testing.T) {
	fixture := buildPayloadFixture(t, nil)
	require.NoError(t, VerifyExecutionPayloadEnvelope(t.Context(), fixture.state, fixture.signed))
}

func TestVerifyExecutionPayloadEnvelopeWithDeferredSig_Success(t *testing.T) {
	fixture := buildPayloadFixture(t, nil)

	sigBatch, err := VerifyExecutionPayloadEnvelopeWithDeferredSig(t.Context(), fixture.state, fixture.signed)
	require.NoError(t, err)
	require.NotNil(t, sigBatch)
	require.Equal(t, 1, len(sigBatch.Signatures))
	require.Equal(t, 1, len(sigBatch.PublicKeys))
	require.Equal(t, 1, len(sigBatch.Messages))
	require.Equal(t, 1, len(sigBatch.Descriptions))
	require.Equal(t, "execution payload envelope signature", sigBatch.Descriptions[0])

	valid, err := sigBatch.Verify()
	require.NoError(t, err)
	require.Equal(t, true, valid)
}

func TestVerifyExecutionPayloadEnvelope_AdvancedCheckpointState(t *testing.T) {
	for _, test := range []struct {
		name    string
		mutate  func(*enginev1.ExecutionPayloadGloas, *ethpb.ExecutionPayloadBid, *ethpb.ExecutionPayloadEnvelope)
		wantErr string
	}{
		{name: "envelope uses latest block slot"},
		{name: "state slot is not the payload slot", mutate: func(payload *enginev1.ExecutionPayloadGloas, _ *ethpb.ExecutionPayloadBid, _ *ethpb.ExecutionPayloadEnvelope) {
			payload.SlotNumber = params.BeaconConfig().SlotsPerEpoch
		}, wantErr: "envelope slot does not match latest block header slot"},
		{name: "state slot timestamp is not the payload timestamp", mutate: func(payload *enginev1.ExecutionPayloadGloas, _ *ethpb.ExecutionPayloadBid, _ *ethpb.ExecutionPayloadEnvelope) {
			payload.Timestamp += uint64(params.BeaconConfig().SlotsPerEpoch-5) * params.BeaconConfig().SecondsPerSlot
		}, wantErr: "payload timestamp does not match expected timestamp"},
	} {
		t.Run(test.name, func(t *testing.T) {
			fixture := buildPayloadFixture(t, test.mutate)
			require.NoError(t, fixture.state.SetSlot(params.BeaconConfig().SlotsPerEpoch))
			require.NoError(t, fixture.state.SetGenesisTime(time.Unix(int64(100-5*params.BeaconConfig().SecondsPerSlot), 0)))
			before := fixture.state.Copy().ToContainer()
			err := VerifyExecutionPayloadEnvelope(t.Context(), fixture.state, fixture.signed)
			if test.wantErr != "" {
				require.ErrorContains(t, test.wantErr, err)
			} else {
				require.NoError(t, err)
			}
			require.DeepEqual(t, before, fixture.state.ToContainer())
			_, err = VerifyExecutionPayloadEnvelopeWithDeferredSig(t.Context(), fixture.state, fixture.signed)
			if test.wantErr != "" {
				require.ErrorContains(t, test.wantErr, err)
			} else {
				require.NoError(t, err)
			}
			require.DeepEqual(t, before, fixture.state.ToContainer())
		})
	}
}

func TestValidatePayloadConsistency_Version(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.GloasForkEpoch = 0
	cfg.HezeForkEpoch = 1
	params.OverrideBeaconConfig(cfg)
	params.BeaconConfig().InitializeForkSchedule()

	fixture := buildPayloadFixture(t, nil)
	gloasEnvelope, err := fixture.signed.Envelope()
	require.NoError(t, err)
	hezeEnvelope, err := blocks.WrappedROExecutionPayloadEnvelope(&ethpb.ExecutionPayloadEnvelopeHeze{
		Payload:               fixture.payload,
		ExecutionRequests:     &enginev1.ExecutionRequestsHeze{},
		BuilderIndex:          fixture.envelope.BuilderIndex,
		BeaconBlockRoot:       fixture.envelope.BeaconBlockRoot,
		ParentBeaconBlockRoot: fixture.envelope.ParentBeaconBlockRoot,
	})
	require.NoError(t, err)

	gloasState, ok := fixture.state.ToContainer().(*ethpb.BeaconStateGloas)
	require.Equal(t, true, ok)
	advanced, err := state_native.New(&ethpb.BeaconStateHeze{
		GenesisTime:           gloasState.GenesisTime,
		GenesisValidatorsRoot: gloasState.GenesisValidatorsRoot,
		Slot:                  params.BeaconConfig().SlotsPerEpoch,
		Fork: &ethpb.Fork{
			PreviousVersion: gloasState.Fork.CurrentVersion,
			CurrentVersion:  params.BeaconConfig().HezeForkVersion,
			Epoch:           1,
		},
		LatestBlockHeader:            gloasState.LatestBlockHeader,
		BlockRoots:                   gloasState.BlockRoots,
		StateRoots:                   gloasState.StateRoots,
		RandaoMixes:                  gloasState.RandaoMixes,
		Validators:                   gloasState.Validators,
		Balances:                     gloasState.Balances,
		LatestBlockHash:              gloasState.LatestBlockHash,
		LatestExecutionPayloadBid:    gloasState.LatestExecutionPayloadBid,
		BuilderPendingPayments:       gloasState.BuilderPendingPayments,
		ExecutionPayloadAvailability: gloasState.ExecutionPayloadAvailability,
		BuilderPendingWithdrawals:    gloasState.BuilderPendingWithdrawals,
		PayloadExpectedWithdrawals:   gloasState.PayloadExpectedWithdrawals,
		Builders:                     gloasState.Builders,
	})
	require.NoError(t, err)

	const mismatch = "envelope version does not match block version"
	for _, test := range []struct {
		name     string
		state    state.BeaconState
		envelope interfaces.ROExecutionPayloadEnvelope
		wantErr  string
	}{
		{name: "gloas envelope for a gloas state", state: fixture.state, envelope: gloasEnvelope},
		{name: "heze envelope for a gloas state", state: fixture.state, envelope: hezeEnvelope, wantErr: mismatch},
		{name: "gloas envelope for a state advanced into heze after its gloas block", state: advanced, envelope: gloasEnvelope},
		{name: "heze envelope for a state advanced into heze after its gloas block", state: advanced, envelope: hezeEnvelope, wantErr: mismatch},
	} {
		t.Run(test.name, func(t *testing.T) {
			err := validatePayloadConsistency(t.Context(), test.state, test.envelope)
			if test.wantErr != "" {
				require.ErrorContains(t, test.wantErr, err)
				return
			}
			require.NoError(t, err)
		})
	}

	require.NoError(t, VerifyExecutionPayloadEnvelope(t.Context(), advanced, fixture.signed))
}

func TestVerifyExecutionPayloadEnvelopeSignature(t *testing.T) {
	fixture := buildPayloadFixture(t, nil)

	t.Run("self build", func(t *testing.T) {
		proposerSk, err := bls.RandKey()
		require.NoError(t, err)
		proposerPk := proposerSk.PublicKey().Marshal()

		container, ok := fixture.state.ToContainerUnsafe().(*ethpb.BeaconStateGloas)
		require.Equal(t, true, ok)
		container = container.Copy()
		container.Validators[0].PublicKey = proposerPk
		st, err := state_native.NewUnsafe(container)
		require.NoError(t, err)

		msg := proto.Clone(fixture.signedProto.Message).(*ethpb.ExecutionPayloadEnvelope)
		msg.BuilderIndex = params.BeaconConfig().BuilderIndexSelfBuild

		epoch := slots.ToEpoch(msg.Payload.SlotNumber)
		domain, err := signing.Domain(st.Fork(), epoch, params.BeaconConfig().DomainBeaconBuilder, st.GenesisValidatorsRoot())
		require.NoError(t, err)
		signingRoot, err := signing.ComputeSigningRoot(msg, domain)
		require.NoError(t, err)
		signature := proposerSk.Sign(signingRoot[:]).Marshal()

		signedProto := &ethpb.SignedExecutionPayloadEnvelope{
			Message:   msg,
			Signature: signature,
		}
		signed, err := blocks.WrappedROSignedExecutionPayloadEnvelope(signedProto)
		require.NoError(t, err)

		require.NoError(t, verifyExecutionPayloadEnvelopeSignature(st, signed))
	})

	t.Run("builder", func(t *testing.T) {
		signed, err := blocks.WrappedROSignedExecutionPayloadEnvelope(fixture.signedProto)
		require.NoError(t, err)

		require.NoError(t, verifyExecutionPayloadEnvelopeSignature(fixture.state, signed))
	})

	t.Run("invalid signature", func(t *testing.T) {
		t.Run("self build", func(t *testing.T) {
			proposerSk, err := bls.RandKey()
			require.NoError(t, err)
			proposerPk := proposerSk.PublicKey().Marshal()

			container, ok := fixture.state.ToContainerUnsafe().(*ethpb.BeaconStateGloas)
			require.Equal(t, true, ok)
			container = container.Copy()
			container.Validators[0].PublicKey = proposerPk
			st, err := state_native.NewUnsafe(container)
			require.NoError(t, err)

			msg := proto.Clone(fixture.signedProto.Message).(*ethpb.ExecutionPayloadEnvelope)
			msg.BuilderIndex = params.BeaconConfig().BuilderIndexSelfBuild

			signedProto := &ethpb.SignedExecutionPayloadEnvelope{
				Message:   msg,
				Signature: bytes.Repeat([]byte{0xFF}, 96),
			}
			badSigned, err := blocks.WrappedROSignedExecutionPayloadEnvelope(signedProto)
			require.NoError(t, err)

			err = verifyExecutionPayloadEnvelopeSignature(st, badSigned)
			require.ErrorContains(t, "invalid signature format", err)
		})

		t.Run("builder", func(t *testing.T) {
			signedProto := &ethpb.SignedExecutionPayloadEnvelope{
				Message:   fixture.signedProto.Message,
				Signature: bytes.Repeat([]byte{0xFF}, 96),
			}
			badSigned, err := blocks.WrappedROSignedExecutionPayloadEnvelope(signedProto)
			require.NoError(t, err)

			err = verifyExecutionPayloadEnvelopeSignature(fixture.state, badSigned)
			require.ErrorContains(t, "invalid signature format", err)
		})
	})
}

func TestValidatePayloadMatchesBlock(t *testing.T) {
	genesis := time.Unix(1000, 0)
	blockSlot := primitives.Slot(3)
	parentRoot := [32]byte{0x11}
	latestBlockHash := [32]byte{0x22}
	prevRandao := [32]byte{0x33}
	gasLimit := uint64(30_000_000)
	timestamp := uint64(genesis.Unix()) + uint64(blockSlot)*params.BeaconConfig().SecondsPerSlot

	for _, test := range []struct {
		name    string
		mutate  func(*ethpb.ExecutionPayloadEnvelope)
		wantErr string
	}{
		{name: "match"},
		{name: "parent beacon block root", mutate: func(e *ethpb.ExecutionPayloadEnvelope) {
			e.ParentBeaconBlockRoot = bytes.Repeat([]byte{0x99}, 32)
		}, wantErr: "envelope parent beacon block root does not match block parent root"},
		{name: "prev randao", mutate: func(e *ethpb.ExecutionPayloadEnvelope) {
			e.Payload.PrevRandao = bytes.Repeat([]byte{0x99}, 32)
		}, wantErr: "payload prev randao does not match committed bid prev randao"},
		{name: "gas limit", mutate: func(e *ethpb.ExecutionPayloadEnvelope) {
			e.Payload.GasLimit++
		}, wantErr: "committed bid gas limit does not match payload gas limit"},
		{name: "parent hash", mutate: func(e *ethpb.ExecutionPayloadEnvelope) {
			e.Payload.ParentHash = bytes.Repeat([]byte{0x99}, 32)
		}, wantErr: "payload parent hash does not match latest block hash"},
		{name: "timestamp", mutate: func(e *ethpb.ExecutionPayloadEnvelope) {
			e.Payload.Timestamp++
		}, wantErr: "payload timestamp does not match expected timestamp"},
	} {
		t.Run(test.name, func(t *testing.T) {
			e := &ethpb.ExecutionPayloadEnvelope{
				Payload: &enginev1.ExecutionPayloadGloas{
					ParentHash:    latestBlockHash[:],
					FeeRecipient:  make([]byte, 20),
					StateRoot:     make([]byte, 32),
					ReceiptsRoot:  make([]byte, 32),
					LogsBloom:     make([]byte, 256),
					PrevRandao:    prevRandao[:],
					GasLimit:      gasLimit,
					Timestamp:     timestamp,
					BaseFeePerGas: make([]byte, 32),
					BlockHash:     make([]byte, 32),
					Transactions:  &enginev1.ProgressiveTransactionList{},
					SlotNumber:    blockSlot,
				},
				ExecutionRequests:     &enginev1.ExecutionRequestsGloas{},
				BeaconBlockRoot:       make([]byte, 32),
				ParentBeaconBlockRoot: parentRoot[:],
			}
			if test.mutate != nil {
				test.mutate(e)
			}
			envelope, err := blocks.WrappedROExecutionPayloadEnvelope(e)
			require.NoError(t, err)
			bid, err := blocks.WrappedROExecutionPayloadBid(&ethpb.ExecutionPayloadBid{
				ParentBlockHash:       make([]byte, 32),
				ParentBlockRoot:       make([]byte, 32),
				BlockHash:             make([]byte, 32),
				PrevRandao:            prevRandao[:],
				FeeRecipient:          make([]byte, 20),
				GasLimit:              gasLimit,
				ExecutionRequestsRoot: make([]byte, 32),
			})
			require.NoError(t, err)

			err = ValidatePayloadMatchesBlock(envelope, parentRoot, bid, latestBlockHash, genesis, blockSlot)
			if test.wantErr == "" {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, test.wantErr, err)
			}
		})
	}
}
