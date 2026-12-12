package verification

import (
	"bytes"
	"testing"
	"time"

	ssz "github.com/OffchainLabs/methodical-ssz/ssz"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/signing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/execution/blockhash"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/crypto/bls"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
	"github.com/OffchainLabs/prysm/v7/time/slots"
)

func TestEnvelopeVerifier_VerifySlotAboveFinalized(t *testing.T) {
	root := bytesutil.ToBytes32(bytes.Repeat([]byte{0xAA}, 32))
	blockHash := bytesutil.ToBytes32(bytes.Repeat([]byte{0xBB}, 32))
	env := testSignedExecutionPayloadEnvelope(t, 1, 1, root, blockHash)
	wrapped, err := blocks.WrappedROSignedExecutionPayloadEnvelope(env)
	require.NoError(t, err)

	verifier := &EnvelopeVerifier{results: newResults(RequireEnvelopeSlotAboveFinalized), e: wrapped}
	require.ErrorIs(t, verifier.VerifySlotAboveFinalized(1), ErrEnvelopeSlotBeforeFinalized)

	verifier = &EnvelopeVerifier{results: newResults(RequireEnvelopeSlotAboveFinalized), e: wrapped}
	require.NoError(t, verifier.VerifySlotAboveFinalized(0))
}

func TestEnvelopeVerifier_VerifySlotMatchesBlock(t *testing.T) {
	root := bytesutil.ToBytes32(bytes.Repeat([]byte{0xAA}, 32))
	blockHash := bytesutil.ToBytes32(bytes.Repeat([]byte{0xBB}, 32))
	env := testSignedExecutionPayloadEnvelope(t, 2, 1, root, blockHash)
	wrapped, err := blocks.WrappedROSignedExecutionPayloadEnvelope(env)
	require.NoError(t, err)

	verifier := &EnvelopeVerifier{results: newResults(RequireEnvelopeSlotMatchesBlock), e: wrapped}
	require.ErrorIs(t, verifier.VerifySlotMatchesBlock(3), ErrEnvelopeSlotMismatch)

	verifier = &EnvelopeVerifier{results: newResults(RequireEnvelopeSlotMatchesBlock), e: wrapped}
	require.NoError(t, verifier.VerifySlotMatchesBlock(2))
}

func TestEnvelopeVerifier_VerifyBlockRootSeen(t *testing.T) {
	root := bytesutil.ToBytes32(bytes.Repeat([]byte{0xAA}, 32))
	blockHash := bytesutil.ToBytes32(bytes.Repeat([]byte{0xBB}, 32))
	env := testSignedExecutionPayloadEnvelope(t, 1, 1, root, blockHash)
	wrapped, err := blocks.WrappedROSignedExecutionPayloadEnvelope(env)
	require.NoError(t, err)

	verifier := &EnvelopeVerifier{results: newResults(RequireBlockRootSeen), e: wrapped}
	require.ErrorIs(t, verifier.VerifyBlockRootSeen(func([32]byte) bool { return false }), ErrEnvelopeBlockRootNotSeen)

	verifier = &EnvelopeVerifier{results: newResults(RequireBlockRootSeen), e: wrapped}
	require.NoError(t, verifier.VerifyBlockRootSeen(func([32]byte) bool { return true }))
}

func TestEnvelopeVerifier_VerifyBlockRootValid(t *testing.T) {
	root := bytesutil.ToBytes32(bytes.Repeat([]byte{0xAA}, 32))
	blockHash := bytesutil.ToBytes32(bytes.Repeat([]byte{0xBB}, 32))
	env := testSignedExecutionPayloadEnvelope(t, 1, 1, root, blockHash)
	wrapped, err := blocks.WrappedROSignedExecutionPayloadEnvelope(env)
	require.NoError(t, err)

	verifier := &EnvelopeVerifier{results: newResults(RequireBlockRootValid), e: wrapped}
	require.ErrorIs(t, verifier.VerifyBlockRootValid(func([32]byte) bool { return true }), ErrEnvelopeBlockRootInvalid)

	verifier = &EnvelopeVerifier{results: newResults(RequireBlockRootValid), e: wrapped}
	require.NoError(t, verifier.VerifyBlockRootValid(func([32]byte) bool { return false }))
}

func TestEnvelopeVerifier_VerifyBuilderValid(t *testing.T) {
	root := bytesutil.ToBytes32(bytes.Repeat([]byte{0xAA}, 32))
	blockHash := bytesutil.ToBytes32(bytes.Repeat([]byte{0xBB}, 32))
	env := testSignedExecutionPayloadEnvelope(t, 1, 1, root, blockHash)
	wrapped, err := blocks.WrappedROSignedExecutionPayloadEnvelope(env)
	require.NoError(t, err)

	badBid := testExecutionPayloadBid(t, 1, 2, blockHash)
	verifier := &EnvelopeVerifier{results: newResults(RequireBuilderValid), e: wrapped}
	require.ErrorIs(t, verifier.VerifyBuilderValid(badBid), ErrIncorrectEnvelopeBuilder)

	okBid := testExecutionPayloadBid(t, 1, 1, blockHash)
	verifier = &EnvelopeVerifier{results: newResults(RequireBuilderValid), e: wrapped}
	require.NoError(t, verifier.VerifyBuilderValid(okBid))
}

func TestEnvelopeVerifier_VerifyPayloadHash(t *testing.T) {
	root := bytesutil.ToBytes32(bytes.Repeat([]byte{0xAA}, 32))
	blockHash := bytesutil.ToBytes32(bytes.Repeat([]byte{0xBB}, 32))
	env := testSignedExecutionPayloadEnvelope(t, 1, 1, root, blockHash)
	wrapped, err := blocks.WrappedROSignedExecutionPayloadEnvelope(env)
	require.NoError(t, err)

	badHash := bytesutil.ToBytes32(bytes.Repeat([]byte{0xCC}, 32))
	badBid := testExecutionPayloadBid(t, 1, 1, badHash)
	verifier := &EnvelopeVerifier{results: newResults(RequirePayloadHashValid), e: wrapped}
	require.ErrorIs(t, verifier.VerifyPayloadHash(badBid), ErrIncorrectEnvelopeBlockHash)

	okBid := testExecutionPayloadBid(t, 1, 1, blockHash)
	verifier = &EnvelopeVerifier{results: newResults(RequirePayloadHashValid), e: wrapped}
	require.NoError(t, verifier.VerifyPayloadHash(okBid))
}

func TestEnvelopeVerifier_VerifyExecutionRequestsLimits(t *testing.T) {
	root := bytesutil.ToBytes32(bytes.Repeat([]byte{0xAA}, 32))
	blockHash := bytesutil.ToBytes32(bytes.Repeat([]byte{0xBB}, 32))
	cfg := params.BeaconConfig()

	newVerifier := func(t *testing.T, reqs *enginev1.ExecutionRequestsGloas) *EnvelopeVerifier {
		env := testSignedExecutionPayloadEnvelope(t, 1, 1, root, blockHash)
		env.Message.ExecutionRequests = reqs
		wrapped, err := blocks.WrappedROSignedExecutionPayloadEnvelope(env)
		require.NoError(t, err)
		return &EnvelopeVerifier{results: newResults(RequireExecutionRequestsLimitsValid), e: wrapped}
	}

	t.Run("at limits", func(t *testing.T) {
		reqs := &enginev1.ExecutionRequestsGloas{
			Withdrawals:     make([]*enginev1.WithdrawalRequest, cfg.MaxWithdrawalRequestsPerPayload),
			Consolidations:  make([]*enginev1.ConsolidationRequest, cfg.MaxConsolidationsRequestsPerPayload),
			BuilderDeposits: make([]*enginev1.BuilderDepositRequest, cfg.MaxBuilderDepositRequestsPerPayload),
			BuilderExits:    make([]*enginev1.BuilderExitRequest, cfg.MaxBuilderExitRequestsPerPayload),
		}
		require.NoError(t, newVerifier(t, reqs).VerifyExecutionRequestsLimits())
	})

	cases := []struct {
		name string
		reqs *enginev1.ExecutionRequestsGloas
		want string
	}{
		{
			name: "withdrawal requests over limit",
			reqs: &enginev1.ExecutionRequestsGloas{Withdrawals: make([]*enginev1.WithdrawalRequest, cfg.MaxWithdrawalRequestsPerPayload+1)},
			want: "too many withdrawal requests",
		},
		{
			name: "consolidation requests over limit",
			reqs: &enginev1.ExecutionRequestsGloas{Consolidations: make([]*enginev1.ConsolidationRequest, cfg.MaxConsolidationsRequestsPerPayload+1)},
			want: "too many consolidation requests",
		},
		{
			name: "builder deposit requests over limit",
			reqs: &enginev1.ExecutionRequestsGloas{BuilderDeposits: make([]*enginev1.BuilderDepositRequest, cfg.MaxBuilderDepositRequestsPerPayload+1)},
			want: "too many builder deposit requests",
		},
		{
			name: "builder exit requests over limit",
			reqs: &enginev1.ExecutionRequestsGloas{BuilderExits: make([]*enginev1.BuilderExitRequest, cfg.MaxBuilderExitRequestsPerPayload+1)},
			want: "too many builder exit requests",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			require.ErrorContains(t, tc.want, newVerifier(t, tc.reqs).VerifyExecutionRequestsLimits())
		})
	}

	// SSZ decoding enforces the request list limits on untrusted input, so an
	// oversized envelope never reaches the verifier. The cases above cover the
	// post-decode check for envelopes assembled in process.
	t.Run("rejected at decode", func(t *testing.T) {
		env := testSignedExecutionPayloadEnvelope(t, 1, 1, root, blockHash)
		for range cfg.MaxBuilderDepositRequestsPerPayload + 1 {
			env.Message.ExecutionRequests.BuilderDeposits = append(env.Message.ExecutionRequests.BuilderDeposits, &enginev1.BuilderDepositRequest{
				Pubkey:                make([]byte, 48),
				WithdrawalCredentials: make([]byte, 32),
				Signature:             make([]byte, 96),
			})
		}
		encoded, err := env.MarshalSSZ()
		require.NoError(t, err)
		decoded := &ethpb.SignedExecutionPayloadEnvelope{}
		require.ErrorIs(t, decoded.UnmarshalSSZ(encoded), ssz.ErrListTooBig)
	})
}

func TestEnvelopeVerifier_VerifyWithdrawalsLimit(t *testing.T) {
	root := bytesutil.ToBytes32(bytes.Repeat([]byte{0xAA}, 32))
	blockHash := bytesutil.ToBytes32(bytes.Repeat([]byte{0xBB}, 32))
	limit := params.BeaconConfig().MaxWithdrawalsPerPayload

	newVerifier := func(t *testing.T, withdrawals []*enginev1.Withdrawal) *EnvelopeVerifier {
		env := testSignedExecutionPayloadEnvelope(t, 1, 1, root, blockHash)
		env.Message.Payload.Withdrawals = withdrawals
		wrapped, err := blocks.WrappedROSignedExecutionPayloadEnvelope(env)
		require.NoError(t, err)
		return &EnvelopeVerifier{results: newResults(RequireWithdrawalsLimitValid), e: wrapped}
	}

	t.Run("at limit", func(t *testing.T) {
		require.NoError(t, newVerifier(t, make([]*enginev1.Withdrawal, limit)).VerifyWithdrawalsLimit())
	})

	t.Run("over limit", func(t *testing.T) {
		require.ErrorIs(t, newVerifier(t, make([]*enginev1.Withdrawal, limit+1)).VerifyWithdrawalsLimit(), ErrTooManyWithdrawals)
	})
}

func TestEnvelopeVerifier_VerifyTransactionsLimit(t *testing.T) {
	root := bytesutil.ToBytes32(bytes.Repeat([]byte{0xAA}, 32))
	blockHash := bytesutil.ToBytes32(bytes.Repeat([]byte{0xBB}, 32))
	minGas := params.BeaconConfig().MinTransactionGas
	signedBid := util.GenerateTestSignedExecutionPayloadBid(1)
	signedBid.Message.GasLimit = 2 * minGas
	wrappedBid, err := blocks.WrappedROSignedExecutionPayloadBid(signedBid)
	require.NoError(t, err)
	bid := wrappedBid.Bid()
	bidLimit := uint64(2)
	parentGasLimit := 4 * 1024 * minGas
	parentLimit := (parentGasLimit + parentGasLimit/1024 - 1) / minGas
	require.Equal(t, uint64(4099), parentLimit)

	newVerifier := func(t *testing.T, count uint64) *EnvelopeVerifier {
		txs, err := enginev1.NewProgressiveTransactionList(make([][]byte, count))
		require.NoError(t, err)
		env := testSignedExecutionPayloadEnvelope(t, 1, 1, root, blockHash)
		env.Message.Payload.Transactions = txs
		wrapped, err := blocks.WrappedROSignedExecutionPayloadEnvelope(env)
		require.NoError(t, err)
		return &EnvelopeVerifier{results: newResults(RequireTransactionsLimitValid), e: wrapped}
	}

	t.Run("at parent limit", func(t *testing.T) {
		require.NoError(t, newVerifier(t, parentLimit).VerifyTransactionsLimit(bid, parentGasLimit, true))
	})

	t.Run("over parent limit", func(t *testing.T) {
		require.ErrorIs(t, newVerifier(t, parentLimit+1).VerifyTransactionsLimit(bid, parentGasLimit, true), ErrTooManyTransactions)
	})

	t.Run("unknown parent at bid limit", func(t *testing.T) {
		require.NoError(t, newVerifier(t, bidLimit).VerifyTransactionsLimit(bid, 0, false))
	})

	t.Run("unknown parent over bid limit", func(t *testing.T) {
		require.ErrorIs(t, newVerifier(t, bidLimit+1).VerifyTransactionsLimit(bid, 0, false), ErrTooManyTransactions)
	})
}

func TestEnvelopeVerifier_VerifyExecutionBlockHash(t *testing.T) {
	root := bytesutil.ToBytes32(bytes.Repeat([]byte{0xAA}, 32))
	env := testSignedExecutionPayloadEnvelope(t, 1, 1, root, [32]byte{})
	wrapped, err := blocks.WrappedROSignedExecutionPayloadEnvelope(env)
	require.NoError(t, err)
	e, err := wrapped.Envelope()
	require.NoError(t, err)
	payload, err := e.Execution()
	require.NoError(t, err)
	parentRoot := e.ParentBeaconBlockRoot()
	h, err := blockhash.Compute(payload, &parentRoot, e.ExecutionRequests())
	require.NoError(t, err)

	t.Run("match", func(t *testing.T) {
		env.Message.Payload.BlockHash = h[:]
		wrapped, err := blocks.WrappedROSignedExecutionPayloadEnvelope(env)
		require.NoError(t, err)
		v := &EnvelopeVerifier{results: newResults(RequireExecutionBlockHashValid), e: wrapped}
		require.NoError(t, v.VerifyExecutionBlockHash())
	})

	t.Run("mismatch", func(t *testing.T) {
		env.Message.Payload.BlockHash = bytes.Repeat([]byte{0xBB}, 32)
		wrapped, err := blocks.WrappedROSignedExecutionPayloadEnvelope(env)
		require.NoError(t, err)
		v := &EnvelopeVerifier{results: newResults(RequireExecutionBlockHashValid), e: wrapped}
		err = v.VerifyExecutionBlockHash()
		require.ErrorIs(t, err, ErrEnvelopeExecutionBlockHash)
		require.ErrorIs(t, err, blockhash.ErrMismatch)
	})
}

func TestEnvelopeVerifier_VerifySignature(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.FuluForkEpoch = 0
	cfg.GloasForkEpoch = 1
	params.OverrideBeaconConfig(cfg)

	gloasSlot, err := slots.EpochStart(cfg.GloasForkEpoch)
	require.NoError(t, err)
	root := bytesutil.ToBytes32(bytes.Repeat([]byte{0xAA}, 32))
	blockHash := bytesutil.ToBytes32(bytes.Repeat([]byte{0xBB}, 32))
	gloasFork, err := params.Fork(cfg.GloasForkEpoch)
	require.NoError(t, err)
	require.DeepEqual(t, cfg.GloasForkVersion, gloasFork.CurrentVersion)

	sk, err := bls.RandKey()
	require.NoError(t, err)
	pubkey := sk.PublicKey().Marshal()
	otherKey, err := bls.RandKey()
	require.NoError(t, err)

	verify := func(t *testing.T, st state.BeaconState, builderIdx primitives.BuilderIndex, signer bls.SecretKey) error {
		env := testSignedExecutionPayloadEnvelope(t, gloasSlot, builderIdx, root, blockHash)
		sig := signEnvelope(t, signer, env.Message, gloasFork, st.GenesisValidatorsRoot(), gloasSlot)
		env.Signature = sig[:]
		wrapped, err := blocks.WrappedROSignedExecutionPayloadEnvelope(env)
		require.NoError(t, err)
		verifier := &EnvelopeVerifier{results: newResults(RequireBuilderSignatureValid), e: wrapped}
		return verifier.VerifySignature(t.Context(), st)
	}
	validators := []*ethpb.Validator{{PublicKey: pubkey}}

	t.Run("builder", func(t *testing.T) {
		st := newGloasState(t, gloasSlot, nil, nil, []*ethpb.Builder{{Pubkey: pubkey}})
		require.NoError(t, verify(t, st, 0, sk))
	})
	t.Run("builder wrong key", func(t *testing.T) {
		st := newGloasState(t, gloasSlot, nil, nil, []*ethpb.Builder{{Pubkey: pubkey}})
		require.ErrorIs(t, verify(t, st, 0, otherKey), signing.ErrSigFailedToVerify)
	})
	t.Run("self build", func(t *testing.T) {
		st := newGloasState(t, gloasSlot, validators, []uint64{0}, nil)
		require.NoError(t, verify(t, st, cfg.BuilderIndexSelfBuild, sk))
	})
	t.Run("self build with state from the previous fork", func(t *testing.T) {
		st, err := util.NewBeaconStateFulu(func(s *ethpb.BeaconStateFulu) error {
			s.Slot = gloasSlot - 1
			s.Validators = validators
			s.Balances = []uint64{0}
			s.Fork = &ethpb.Fork{PreviousVersion: cfg.ElectraForkVersion, CurrentVersion: cfg.FuluForkVersion}
			return nil
		})
		require.NoError(t, err)
		require.NoError(t, verify(t, st, cfg.BuilderIndexSelfBuild, sk))
		require.ErrorIs(t, verify(t, st, cfg.BuilderIndexSelfBuild, otherKey), signing.ErrSigFailedToVerify)
	})
}

func TestEnvelopeVerifier_VerifySignatureWithPubkey(t *testing.T) {
	slot := primitives.Slot(1)
	root := bytesutil.ToBytes32(bytes.Repeat([]byte{0xAA}, 32))
	blockHash := bytesutil.ToBytes32(bytes.Repeat([]byte{0xBB}, 32))
	genesisValidatorsRoot := bytesutil.ToBytes32(bytes.Repeat([]byte{0x11}, 32))
	env := testSignedExecutionPayloadEnvelope(t, slot, 0, root, blockHash)

	sk, err := bls.RandKey()
	require.NoError(t, err)
	pubkey := bytesutil.ToBytes48(sk.PublicKey().Marshal())
	fork, err := params.Fork(slots.ToEpoch(slot))
	require.NoError(t, err)

	sig := signEnvelope(t, sk, env.Message, fork, genesisValidatorsRoot[:], slot)
	env.Signature = sig[:]
	wrapped, err := blocks.WrappedROSignedExecutionPayloadEnvelope(env)
	require.NoError(t, err)
	verifier := &EnvelopeVerifier{results: newResults(RequireBuilderSignatureValid), e: wrapped}
	require.NoError(t, verifier.VerifySignatureWithPubkey(pubkey, genesisValidatorsRoot))

	sk2, err := bls.RandKey()
	require.NoError(t, err)
	verifier = &EnvelopeVerifier{results: newResults(RequireBuilderSignatureValid), e: wrapped}
	require.ErrorIs(t, verifier.VerifySignatureWithPubkey(bytesutil.ToBytes48(sk2.PublicKey().Marshal()), genesisValidatorsRoot), signing.ErrSigFailedToVerify)

	verifier = &EnvelopeVerifier{results: newResults(RequireBuilderSignatureValid), e: wrapped}
	require.ErrorIs(t, verifier.VerifySignatureWithPubkey(pubkey, [32]byte{}), signing.ErrSigFailedToVerify)
}

func testSignedExecutionPayloadEnvelope(t *testing.T, slot primitives.Slot, builderIdx primitives.BuilderIndex, root, blockHash [32]byte) *ethpb.SignedExecutionPayloadEnvelope {
	t.Helper()

	payload := &enginev1.ExecutionPayloadGloas{
		ParentHash:    bytes.Repeat([]byte{0x01}, 32),
		FeeRecipient:  bytes.Repeat([]byte{0x02}, 20),
		StateRoot:     bytes.Repeat([]byte{0x03}, 32),
		ReceiptsRoot:  bytes.Repeat([]byte{0x04}, 32),
		LogsBloom:     bytes.Repeat([]byte{0x05}, 256),
		PrevRandao:    bytes.Repeat([]byte{0x06}, 32),
		BlockNumber:   1,
		GasLimit:      2,
		GasUsed:       3,
		Timestamp:     4,
		BaseFeePerGas: bytes.Repeat([]byte{0x07}, 32),
		BlockHash:     blockHash[:],
		Transactions:  &enginev1.ProgressiveTransactionList{},
		Withdrawals:   []*enginev1.Withdrawal{},
		BlobGasUsed:   0,
		ExcessBlobGas: 0,
		SlotNumber:    slot,
	}

	return &ethpb.SignedExecutionPayloadEnvelope{
		Message: &ethpb.ExecutionPayloadEnvelope{
			Payload: payload,
			ExecutionRequests: &enginev1.ExecutionRequestsGloas{
				Deposits: []*enginev1.DepositRequest{},
			},
			BuilderIndex:          builderIdx,
			BeaconBlockRoot:       root[:],
			ParentBeaconBlockRoot: make([]byte, 32),
		},
		Signature: bytes.Repeat([]byte{0xCC}, 96),
	}
}

func testExecutionPayloadBid(t *testing.T, slot primitives.Slot, builderIdx primitives.BuilderIndex, blockHash [32]byte) interfaces.ROExecutionPayloadBid {
	t.Helper()

	signed := util.GenerateTestSignedExecutionPayloadBid(slot)
	signed.Message.BuilderIndex = builderIdx
	copy(signed.Message.BlockHash, blockHash[:])

	wrapped, err := blocks.WrappedROSignedExecutionPayloadBid(signed)
	require.NoError(t, err)
	return wrapped.Bid()
}

func newGloasState(
	t *testing.T,
	slot primitives.Slot,
	validators []*ethpb.Validator,
	balances []uint64,
	builders []*ethpb.Builder,
) state.BeaconState {
	t.Helper()

	genesisRoot := bytes.Repeat([]byte{0x11}, 32)
	st, err := util.NewBeaconStateGloas(func(s *ethpb.BeaconStateGloas) error {
		s.Slot = slot
		s.GenesisValidatorsRoot = genesisRoot
		if validators != nil {
			s.Validators = validators
		}
		if balances != nil {
			s.Balances = balances
		}
		if s.LatestBlockHeader != nil {
			s.LatestBlockHeader.ProposerIndex = 0
		}
		if builders != nil {
			s.Builders = builders
		}
		return nil
	})
	require.NoError(t, err)
	return st
}

func signEnvelope(t *testing.T, sk bls.SecretKey, env *ethpb.ExecutionPayloadEnvelope, fork *ethpb.Fork, genesisRoot []byte, slot primitives.Slot) [96]byte {
	t.Helper()

	epoch := slots.ToEpoch(slot)
	domain, err := signing.Domain(fork, epoch, params.BeaconConfig().DomainBeaconBuilder, genesisRoot)
	require.NoError(t, err)
	root, err := signing.ComputeSigningRoot(env, domain)
	require.NoError(t, err)
	sig := sk.Sign(root[:]).Marshal()
	var out [96]byte
	copy(out[:], sig)
	return out
}

func TestEnvelopeVerifier_VerifyPayloadMatchesBlock(t *testing.T) {
	slot := primitives.Slot(1)
	genesis := time.Unix(100, 0)
	root := bytesutil.ToBytes32(bytes.Repeat([]byte{0xAA}, 32))
	blockHash := bytesutil.ToBytes32(bytes.Repeat([]byte{0xBB}, 32))

	sb := util.NewBeaconBlockGloas()
	sb.Block.Slot = slot
	sb.Block.ParentRoot = bytes.Repeat([]byte{0x11}, 32)
	sb.Block.Body.SignedExecutionPayloadBid = util.GenerateTestSignedExecutionPayloadBid(slot)
	sb.Block.Body.SignedExecutionPayloadBid.Message.ParentBlockHash = bytes.Repeat([]byte{0x01}, 32)
	sb.Block.Body.SignedExecutionPayloadBid.Message.PrevRandao = bytes.Repeat([]byte{0x06}, 32)
	sb.Block.Body.SignedExecutionPayloadBid.Message.GasLimit = 2
	signedBlock, err := blocks.NewSignedBeaconBlock(sb)
	require.NoError(t, err)
	bid, err := signedBlock.Block().Body().ExecutionPayloadBid()
	require.NoError(t, err)

	verify := func(mutate func(*ethpb.ExecutionPayloadEnvelope)) error {
		env := testSignedExecutionPayloadEnvelope(t, slot, 0, root, blockHash)
		env.Message.ParentBeaconBlockRoot = bytes.Repeat([]byte{0x11}, 32)
		env.Message.Payload.Timestamp = uint64(genesis.Unix()) + params.BeaconConfig().SecondsPerSlot
		if mutate != nil {
			mutate(env.Message)
		}
		wrapped, err := blocks.WrappedROSignedExecutionPayloadEnvelope(env)
		require.NoError(t, err)
		verifier := &EnvelopeVerifier{results: newResults(RequirePayloadMatchesBlock), e: wrapped}
		return verifier.VerifyPayloadMatchesBlock(signedBlock.Block(), bid, genesis)
	}

	require.NoError(t, verify(nil))
	require.ErrorIs(t, verify(func(e *ethpb.ExecutionPayloadEnvelope) {
		e.ParentBeaconBlockRoot = make([]byte, 32)
	}), ErrEnvelopeBlockMismatch)
	require.ErrorIs(t, verify(func(e *ethpb.ExecutionPayloadEnvelope) {
		e.Payload.ParentHash = bytes.Repeat([]byte{0x02}, 32)
	}), ErrEnvelopeBlockMismatch)
	require.ErrorIs(t, verify(func(e *ethpb.ExecutionPayloadEnvelope) {
		e.Payload.Timestamp++
	}), ErrEnvelopeBlockMismatch)
}

func TestEnvelopeVerifier_VerifyNoEmptyTransactions(t *testing.T) {
	root := bytesutil.ToBytes32(bytes.Repeat([]byte{0xAA}, 32))
	blockHash := bytesutil.ToBytes32(bytes.Repeat([]byte{0xBB}, 32))
	verify := func(txs [][]byte) error {
		env := testSignedExecutionPayloadEnvelope(t, 1, 1, root, blockHash)
		list, err := enginev1.NewProgressiveTransactionList(txs)
		require.NoError(t, err)
		env.Message.Payload.Transactions = list
		wrapped, err := blocks.WrappedROSignedExecutionPayloadEnvelope(env)
		require.NoError(t, err)
		verifier := &EnvelopeVerifier{results: newResults(RequireNoEmptyTransactions), e: wrapped}
		return verifier.VerifyNoEmptyTransactions()
	}

	require.NoError(t, verify(nil))
	require.NoError(t, verify([][]byte{{0x01}, {0x02, 0x03}}))
	require.ErrorIs(t, verify([][]byte{{0x01}, {}}), ErrEmptyTransaction)
	require.ErrorIs(t, verify([][]byte{{}}), ErrEmptyTransaction)
}

func TestEnvelopeVerifier_VerifyWithdrawalsMatchExpected(t *testing.T) {
	root := bytesutil.ToBytes32(bytes.Repeat([]byte{0xAA}, 32))
	blockHash := bytesutil.ToBytes32(bytes.Repeat([]byte{0xBB}, 32))
	expected := []*enginev1.Withdrawal{
		{Index: 7, ValidatorIndex: 3, Address: bytes.Repeat([]byte{0x01}, 20), Amount: 100},
		{Index: 8, ValidatorIndex: 4, Address: bytes.Repeat([]byte{0x02}, 20), Amount: 200},
	}
	st := newGloasState(t, 1, nil, nil, nil)
	require.NoError(t, st.SetPayloadExpectedWithdrawals(expected))

	verify := func(withdrawals []*enginev1.Withdrawal) error {
		env := testSignedExecutionPayloadEnvelope(t, 1, 1, root, blockHash)
		env.Message.Payload.Withdrawals = withdrawals
		wrapped, err := blocks.WrappedROSignedExecutionPayloadEnvelope(env)
		require.NoError(t, err)
		verifier := &EnvelopeVerifier{results: newResults(RequireWithdrawalsMatchExpected), e: wrapped}
		return verifier.VerifyWithdrawalsMatchExpected(st)
	}

	require.NoError(t, verify([]*enginev1.Withdrawal{
		{Index: 7, ValidatorIndex: 3, Address: bytes.Repeat([]byte{0x01}, 20), Amount: 100},
		{Index: 8, ValidatorIndex: 4, Address: bytes.Repeat([]byte{0x02}, 20), Amount: 200},
	}))
	require.ErrorIs(t, verify(expected[:1]), ErrUnexpectedWithdrawals)
	require.ErrorIs(t, verify([]*enginev1.Withdrawal{}), ErrUnexpectedWithdrawals)
	require.ErrorIs(t, verify([]*enginev1.Withdrawal{
		{Index: 7, ValidatorIndex: 3, Address: bytes.Repeat([]byte{0x01}, 20), Amount: 100},
		{Index: 8, ValidatorIndex: 4, Address: bytes.Repeat([]byte{0x02}, 20), Amount: 201},
	}), ErrUnexpectedWithdrawals)
}
