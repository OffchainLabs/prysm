package verification

import (
	"context"
	"fmt"
	"time"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/gloas"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/signing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/execution/blockhash"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/crypto/bls"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"github.com/pkg/errors"
)

// ExecutionPayloadEnvelopeVerifier defines the methods implemented by the ROSignedExecutionPayloadEnvelope.
type ExecutionPayloadEnvelopeVerifier interface {
	VerifyBlockRootSeen(func([32]byte) bool) error
	VerifyBlockRootValid(func([32]byte) bool) error
	VerifySlotAboveFinalized(primitives.Epoch) error
	VerifySlotMatchesBlock(primitives.Slot) error
	VerifyPayloadMatchesBlock(block interfaces.ReadOnlyBeaconBlock, bid interfaces.ROExecutionPayloadBid, genesisTime time.Time) error
	VerifyBuilderValid(interfaces.ROExecutionPayloadBid) error
	VerifyPayloadHash(interfaces.ROExecutionPayloadBid) error
	VerifyExecutionRequestsRoot(interfaces.ROExecutionPayloadBid) error
	VerifyExecutionRequestsLimits() error
	VerifyWithdrawalsLimit() error
	VerifyTransactionsLimit(bid interfaces.ROExecutionPayloadBid, parentGasLimit uint64, parentKnown bool) error
	VerifyNoEmptyTransactions() error
	VerifyWithdrawalsMatchExpected(st state.ReadOnlyBeaconState) error
	VerifyExecutionBlockHash() error
	VerifySignature(context.Context, state.ReadOnlyBeaconState) error
	VerifySignatureWithPubkey(pubkey [fieldparams.BLSPubkeyLength]byte, genesisValidatorsRoot [32]byte) error
	SatisfyRequirement(Requirement)
}

// NewExecutionPayloadEnvelopeVerifier is a function signature that can be used by code that needs to be
// able to mock Initializer.NewExecutionPayloadEnvelopeVerifier without complex setup.
type NewExecutionPayloadEnvelopeVerifier func(e interfaces.ROSignedExecutionPayloadEnvelope, reqs []Requirement) ExecutionPayloadEnvelopeVerifier

// ExecutionPayloadEnvelopeGossipRequirements defines the list of requirements for gossip
// execution payload envelopes.
var ExecutionPayloadEnvelopeGossipRequirements = []Requirement{
	RequireBlockRootSeen,
	RequireBlockRootValid,
	RequireEnvelopeSlotAboveFinalized,
	RequireEnvelopeSlotMatchesBlock,
	RequirePayloadMatchesBlock,
	RequireBuilderValid,
	RequirePayloadHashValid,
	RequireExecutionRequestsRootValid,
	RequireExecutionRequestsLimitsValid,
	RequireWithdrawalsLimitValid,
	RequireTransactionsLimitValid,
	RequireNoEmptyTransactions,
	RequireWithdrawalsMatchExpected,
	RequireExecutionBlockHashValid,
	RequireBuilderSignatureValid,
}

// GossipExecutionPayloadEnvelopeRequirements is a requirement list for gossip execution payload envelopes.
var GossipExecutionPayloadEnvelopeRequirements = requirementList(ExecutionPayloadEnvelopeGossipRequirements)

var (
	ErrEnvelopeBlockRootNotSeen       = errors.New("block root not seen")
	ErrEnvelopeBlockRootInvalid       = errors.New("block root invalid")
	ErrEnvelopeSlotBeforeFinalized    = errors.New("envelope slot is before finalized checkpoint")
	ErrEnvelopeSlotMismatch           = errors.New("envelope slot does not match block slot")
	ErrEnvelopeBlockMismatch          = errors.New("envelope does not match its block")
	ErrIncorrectEnvelopeBuilder       = errors.New("builder index does not match committed header")
	ErrIncorrectEnvelopeBlockHash     = errors.New("block hash does not match committed header")
	ErrIncorrectExecutionRequestsRoot = errors.New("execution requests root does not match committed bid")
	ErrTooManyWithdrawals             = errors.New("too many withdrawals in payload")
	ErrTooManyTransactions            = errors.New("too many transactions in payload")
	ErrEmptyTransaction               = errors.New("empty transaction in payload")
	ErrUnexpectedWithdrawals          = errors.New("payload withdrawals do not match expected withdrawals")
	ErrEnvelopeExecutionBlockHash     = errors.New("computed execution block hash does not match payload")
)

var _ ExecutionPayloadEnvelopeVerifier = &EnvelopeVerifier{}
var _ NewExecutionPayloadEnvelopeVerifier = NewEnvelopeVerifier

// NewEnvelopeVerifier creates an EnvelopeVerifier without an Initializer;
// envelope verification needs no shared resources.
func NewEnvelopeVerifier(e interfaces.ROSignedExecutionPayloadEnvelope, reqs []Requirement) ExecutionPayloadEnvelopeVerifier {
	return &EnvelopeVerifier{results: newResults(reqs...), e: e}
}

// EnvelopeVerifier is a read-only verifier for execution payload envelopes.
type EnvelopeVerifier struct {
	results *results
	e       interfaces.ROSignedExecutionPayloadEnvelope
}

// VerifyBlockRootSeen verifies if the block root has been seen before.
func (v *EnvelopeVerifier) VerifyBlockRootSeen(blockRootSeen func([32]byte) bool) (err error) {
	defer v.record(RequireBlockRootSeen, &err)
	env, err := v.e.Envelope()
	if err != nil {
		return errors.Wrap(err, "failed to get envelope")
	}
	if blockRootSeen != nil && blockRootSeen(env.BeaconBlockRoot()) {
		return nil
	}
	return fmt.Errorf("%w: root=%#x slot=%d builder=%d", ErrEnvelopeBlockRootNotSeen, env.BeaconBlockRoot(), env.Slot(), env.BuilderIndex())
}

// VerifyBlockRootValid verifies if the block root is valid.
func (v *EnvelopeVerifier) VerifyBlockRootValid(badBlock func([32]byte) bool) (err error) {
	defer v.record(RequireBlockRootValid, &err)
	env, err := v.e.Envelope()
	if err != nil {
		return errors.Wrap(err, "failed to get envelope")
	}
	if badBlock != nil && badBlock(env.BeaconBlockRoot()) {
		return fmt.Errorf("%w: root=%#x slot=%d builder=%d", ErrEnvelopeBlockRootInvalid, env.BeaconBlockRoot(), env.Slot(), env.BuilderIndex())
	}
	return nil
}

// VerifySlotAboveFinalized ensures the envelope slot is not before the latest finalized epoch start.
func (v *EnvelopeVerifier) VerifySlotAboveFinalized(finalizedEpoch primitives.Epoch) (err error) {
	defer v.record(RequireEnvelopeSlotAboveFinalized, &err)
	env, err := v.e.Envelope()
	if err != nil {
		return errors.Wrap(err, "failed to get envelope")
	}
	startSlot, err := slots.EpochStart(finalizedEpoch)
	if err != nil {
		return errors.Wrapf(ErrEnvelopeSlotBeforeFinalized, "error computing epoch start slot for finalized checkpoint (%d) %s", finalizedEpoch, err.Error())
	}
	if env.Slot() < startSlot {
		return fmt.Errorf("%w: slot=%d start=%d", ErrEnvelopeSlotBeforeFinalized, env.Slot(), startSlot)
	}
	return nil
}

// VerifySlotMatchesBlock ensures the envelope slot matches the block slot.
func (v *EnvelopeVerifier) VerifySlotMatchesBlock(blockSlot primitives.Slot) (err error) {
	defer v.record(RequireEnvelopeSlotMatchesBlock, &err)
	env, err := v.e.Envelope()
	if err != nil {
		return errors.Wrap(err, "failed to get envelope")
	}
	if env.Slot() != blockSlot {
		return fmt.Errorf("%w: envelope=%d block=%d", ErrEnvelopeSlotMismatch, env.Slot(), blockSlot)
	}
	return nil
}

// VerifyPayloadMatchesBlock checks the payload fields fixed by the block and its bid.
// process_execution_payload_bid asserts bid.parent_block_hash == state.latest_block_hash, so no state is needed.
func (v *EnvelopeVerifier) VerifyPayloadMatchesBlock(block interfaces.ReadOnlyBeaconBlock, bid interfaces.ROExecutionPayloadBid, genesisTime time.Time) (err error) {
	defer v.record(RequirePayloadMatchesBlock, &err)
	env, err := v.e.Envelope()
	if err != nil {
		return errors.Wrap(err, "failed to get envelope")
	}
	if err := gloas.ValidatePayloadMatchesBlock(env, block.ParentRoot(), bid, bid.ParentBlockHash(), genesisTime, block.Slot()); err != nil {
		return fmt.Errorf("%w: %w", ErrEnvelopeBlockMismatch, err)
	}
	return nil
}

// VerifyBuilderValid checks that the builder index matches the one in the bid.
func (v *EnvelopeVerifier) VerifyBuilderValid(bid interfaces.ROExecutionPayloadBid) (err error) {
	defer v.record(RequireBuilderValid, &err)
	env, err := v.e.Envelope()
	if err != nil {
		return errors.Wrap(err, "failed to get envelope")
	}
	if bid.BuilderIndex() != env.BuilderIndex() {
		return fmt.Errorf("%w: envelope=%d bid=%d", ErrIncorrectEnvelopeBuilder, env.BuilderIndex(), bid.BuilderIndex())
	}
	return nil
}

// VerifyPayloadHash checks that the payload blockhash matches the one in the bid.
func (v *EnvelopeVerifier) VerifyPayloadHash(bid interfaces.ROExecutionPayloadBid) (err error) {
	defer v.record(RequirePayloadHashValid, &err)
	env, err := v.e.Envelope()
	if err != nil {
		return errors.Wrap(err, "failed to get envelope")
	}
	if env.IsBlinded() {
		return nil
	}
	if bid.BlockHash() != env.BlockHash() {
		return fmt.Errorf("%w: payload=%#x bid=%#x", ErrIncorrectEnvelopeBlockHash, env.BlockHash(), bid.BlockHash())
	}
	return nil
}

// VerifyExecutionRequestsRoot checks that hash_tree_root(envelope.execution_requests) == bid.execution_requests_root.
func (v *EnvelopeVerifier) VerifyExecutionRequestsRoot(bid interfaces.ROExecutionPayloadBid) (err error) {
	defer v.record(RequireExecutionRequestsRootValid, &err)
	env, err := v.e.Envelope()
	if err != nil {
		return errors.Wrap(err, "failed to get envelope")
	}
	requestsRoot, err := env.ExecutionRequests().HashTreeRoot()
	if err != nil {
		return errors.Wrap(err, "could not compute execution requests root")
	}
	bidRoot := bid.ExecutionRequestsRoot()
	if requestsRoot != bidRoot {
		return fmt.Errorf("%w: envelope=%#x bid=%#x", ErrIncorrectExecutionRequestsRoot, requestsRoot, bidRoot)
	}
	return nil
}

// VerifyExecutionRequestsLimits checks that each execution request count is within its per-payload limit.
func (v *EnvelopeVerifier) VerifyExecutionRequestsLimits() (err error) {
	defer v.record(RequireExecutionRequestsLimitsValid, &err)
	env, err := v.e.Envelope()
	if err != nil {
		return errors.Wrap(err, "failed to get envelope")
	}
	return gloas.ValidateExecutionRequestLengths(env.ExecutionRequests())
}

// VerifyWithdrawalsLimit checks that len(payload.withdrawals) <= MAX_WITHDRAWALS_PER_PAYLOAD.
func (v *EnvelopeVerifier) VerifyWithdrawalsLimit() (err error) {
	defer v.record(RequireWithdrawalsLimitValid, &err)
	env, err := v.e.Envelope()
	if err != nil {
		return errors.Wrap(err, "failed to get envelope")
	}
	if env.IsBlinded() {
		return nil
	}
	payload, err := env.Execution()
	if err != nil {
		return errors.Wrap(err, "failed to get execution payload")
	}
	withdrawals, err := payload.Withdrawals()
	if err != nil {
		return errors.Wrap(err, "failed to get withdrawals")
	}
	limit := params.BeaconConfig().MaxWithdrawalsPerPayload
	if uint64(len(withdrawals)) > limit {
		return fmt.Errorf("%w: %d > %d", ErrTooManyWithdrawals, len(withdrawals), limit)
	}
	return nil
}

func (v *EnvelopeVerifier) VerifyTransactionsLimit(bid interfaces.ROExecutionPayloadBid, parentGasLimit uint64, parentKnown bool) (err error) {
	defer v.record(RequireTransactionsLimitValid, &err)
	env, err := v.e.Envelope()
	if err != nil {
		return errors.Wrap(err, "failed to get envelope")
	}
	if env.IsBlinded() {
		return nil
	}
	payload, err := env.Execution()
	if err != nil {
		return errors.Wrap(err, "failed to get execution payload")
	}
	p, ok := payload.Proto().(*enginev1.ExecutionPayloadGloas)
	if !ok {
		return errors.New("unexpected execution payload type")
	}
	count := uint64(p.Transactions.Len())
	maxGasLimit := bid.GasLimit()
	if parentKnown {
		maxGasLimit = parentGasLimit + max(parentGasLimit/1024, 1) - 1
	}
	limit := maxGasLimit / params.BeaconConfig().MinTransactionGas
	if count > limit {
		return fmt.Errorf("%w: %d > %d", ErrTooManyTransactions, count, limit)
	}
	return nil
}

// VerifyNoEmptyTransactions checks that the payload contains no empty transaction.
func (v *EnvelopeVerifier) VerifyNoEmptyTransactions() (err error) {
	defer v.record(RequireNoEmptyTransactions, &err)
	env, err := v.e.Envelope()
	if err != nil {
		return errors.Wrap(err, "failed to get envelope")
	}
	if env.IsBlinded() {
		return nil
	}
	payload, err := env.Execution()
	if err != nil {
		return errors.Wrap(err, "failed to get execution payload")
	}
	txs, err := payload.Transactions()
	if err != nil {
		return errors.Wrap(err, "failed to get transactions")
	}
	for i, tx := range txs {
		if len(tx) == 0 {
			return fmt.Errorf("%w: index %d", ErrEmptyTransaction, i)
		}
	}
	return nil
}

// VerifyWithdrawalsMatchExpected checks the payload withdrawals against payload_expected_withdrawals of st.
func (v *EnvelopeVerifier) VerifyWithdrawalsMatchExpected(st state.ReadOnlyBeaconState) (err error) {
	defer v.record(RequireWithdrawalsMatchExpected, &err)
	env, err := v.e.Envelope()
	if err != nil {
		return errors.Wrap(err, "failed to get envelope")
	}
	if env.IsBlinded() {
		return nil
	}
	payload, err := env.Execution()
	if err != nil {
		return errors.Wrap(err, "failed to get execution payload")
	}
	withdrawals, err := payload.Withdrawals()
	if err != nil {
		return errors.Wrap(err, "failed to get withdrawals")
	}
	ok, err := st.WithdrawalsMatchPayloadExpected(withdrawals)
	if err != nil {
		return errors.Wrap(err, "could not compare withdrawals")
	}
	if !ok {
		return ErrUnexpectedWithdrawals
	}
	return nil
}

// VerifyExecutionBlockHash checks that the payload block hash matches the one computed from the payload contents.
func (v *EnvelopeVerifier) VerifyExecutionBlockHash() (err error) {
	defer v.record(RequireExecutionBlockHashValid, &err)
	env, err := v.e.Envelope()
	if err != nil {
		return errors.Wrap(err, "failed to get envelope")
	}
	if env.IsBlinded() {
		return nil
	}
	payload, err := env.Execution()
	if err != nil {
		return errors.Wrap(err, "failed to get execution payload")
	}
	root := env.ParentBeaconBlockRoot()
	if err := blockhash.Verify(payload, &root, env.ExecutionRequests()); err != nil {
		return fmt.Errorf("%w: %w", ErrEnvelopeExecutionBlockHash, err)
	}
	return nil
}

// VerifySignature verifies the signature of the execution payload envelope.
func (v *EnvelopeVerifier) VerifySignature(ctx context.Context, st state.ReadOnlyBeaconState) (err error) {
	defer v.record(RequireBuilderSignatureValid, &err)

	err = validatePayloadEnvelopeSignature(ctx, st, v.e)
	if err != nil {
		env, envErr := v.e.Envelope()
		if envErr != nil {
			return errors.Wrap(err, "failed to get envelope for signature validation")
		}
		return errors.Wrapf(err, "signature validation failed: root=%#x slot=%d builder=%d", env.BeaconBlockRoot(), env.Slot(), env.BuilderIndex())
	}
	return nil
}

// VerifySignatureWithPubkey verifies the envelope signature against the given pubkey, with the
// domain computed from the fork schedule at the envelope's epoch.
func (v *EnvelopeVerifier) VerifySignatureWithPubkey(pubkey [fieldparams.BLSPubkeyLength]byte, genesisValidatorsRoot [32]byte) (err error) {
	defer v.record(RequireBuilderSignatureValid, &err)

	env, err := v.e.Envelope()
	if err != nil {
		return errors.Wrap(err, "failed to get envelope")
	}
	epoch := slots.ToEpoch(env.Slot())
	fork, err := params.Fork(epoch)
	if err != nil {
		return errors.Wrap(err, "failed to get fork")
	}
	err = verifyPayloadEnvelopeSignature(v.e, pubkey[:], fork, epoch, genesisValidatorsRoot[:])
	if err != nil {
		return errors.Wrapf(err, "signature validation failed: root=%#x slot=%d builder=%d", env.BeaconBlockRoot(), env.Slot(), env.BuilderIndex())
	}
	return nil
}

// SatisfyRequirement allows the caller to manually mark a requirement as satisfied.
func (v *EnvelopeVerifier) SatisfyRequirement(req Requirement) {
	v.record(req, nil)
}

// record records the result of a requirement verification.
func (v *EnvelopeVerifier) record(req Requirement, err *error) {
	if err == nil || *err == nil {
		v.results.record(req, nil)
		return
	}

	v.results.record(req, *err)
}

// validatePayloadEnvelopeSignature verifies the signature of a signed execution payload envelope
func validatePayloadEnvelopeSignature(ctx context.Context, st state.ReadOnlyBeaconState, e interfaces.ROSignedExecutionPayloadEnvelope) error {
	env, err := e.Envelope()
	if err != nil {
		return errors.Wrap(err, "failed to get envelope")
	}
	var pubkey []byte
	if env.BuilderIndex() == params.BeaconConfig().BuilderIndexSelfBuild {
		proposerIdx, err := helpers.BeaconProposerIndexAtSlot(ctx, st, env.Slot())
		if err != nil {
			return errors.Wrap(err, "failed to get proposer index at slot")
		}
		val, err := st.ValidatorAtIndex(proposerIdx)
		if err != nil {
			return errors.Wrap(err, "failed to get proposer validator")
		}
		pubkey = val.PublicKey
	} else {
		builderPubkey, err := st.BuilderPubkey(env.BuilderIndex())
		if err != nil {
			return errors.Wrap(err, "failed to get builder pubkey")
		}
		pubkey = builderPubkey[:]
	}
	epoch := slots.ToEpoch(env.Slot())
	fork, err := params.Fork(epoch)
	if err != nil {
		return errors.Wrap(err, "failed to get fork")
	}
	return verifyPayloadEnvelopeSignature(e, pubkey, fork, epoch, st.GenesisValidatorsRoot())
}

func verifyPayloadEnvelopeSignature(e interfaces.ROSignedExecutionPayloadEnvelope, pubkey []byte, fork *ethpb.Fork, epoch primitives.Epoch, genesisValidatorsRoot []byte) error {
	pub, err := bls.PublicKeyFromBytes(pubkey)
	if err != nil {
		return errors.Wrap(err, "invalid public key")
	}
	s := e.Signature()
	sig, err := bls.SignatureFromBytes(s[:])
	if err != nil {
		return errors.Wrap(err, "invalid signature format")
	}
	domain, err := signing.Domain(fork, epoch, params.BeaconConfig().DomainBeaconBuilder, genesisValidatorsRoot)
	if err != nil {
		return errors.Wrap(err, "failed to compute signing domain")
	}
	root, err := e.SigningRoot(domain)
	if err != nil {
		return errors.Wrap(err, "failed to compute signing root")
	}
	if !sig.Verify(pub, root[:]) {
		return signing.ErrSigFailedToVerify
	}
	return nil
}
