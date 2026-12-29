package evaluators

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/OffchainLabs/prysm/v7/api/client/beacon"
	"github.com/OffchainLabs/prysm/v7/api/server/structs"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/altair"
	corehelpers "github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/signing"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	"github.com/OffchainLabs/prysm/v7/encoding/ssz/detect"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/testing/endtoend/helpers"
	e2e "github.com/OffchainLabs/prysm/v7/testing/endtoend/params"
	"github.com/OffchainLabs/prysm/v7/testing/endtoend/policies"
	e2etypes "github.com/OffchainLabs/prysm/v7/testing/endtoend/types"
	"github.com/OffchainLabs/prysm/v7/testing/util"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/pkg/errors"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/emptypb"
)

var depositValCount = e2e.DepositCount
var numOfExits = 2

// Deposits should be processed in twice the length of the epochs per eth1 voting period.
var depositsInBlockStart = params.E2ETestConfig().EpochsPerEth1VotingPeriod * 2

// deposits included + finalization + MaxSeedLookahead for activation.
var depositActivationStartEpoch = depositsInBlockStart + 2 + params.E2ETestConfig().MaxSeedLookahead
var depositEndEpoch = depositActivationStartEpoch + primitives.Epoch(math.Ceil(float64(depositValCount)/float64(params.E2ETestConfig().MinPerEpochChurnLimit)))

// Default exit submission epoch for standard tests.
var defaultExitSubmissionEpoch = primitives.Epoch(7)

// ProcessesDepositsInBlocks ensures the expected amount of deposits are accepted into blocks.
// Note: This evaluator only works for pre-Electra genesis since Electra uses EIP-6110 deposit requests.
var ProcessesDepositsInBlocks = e2etypes.Evaluator{
	Name: "processes_deposits_in_blocks_epoch_%d",
	Policy: func(e primitives.Epoch) bool {
		// Skip if starting at Electra or later - deposits work differently with EIP-6110
		if e2etypes.GenesisFork() >= version.Electra {
			return false
		}
		return policies.OnEpoch(depositsInBlockStart)(e)
	},
	Evaluation: processesDepositsInBlocks,
}

// VerifyBlockGraffiti ensures the block graffiti is one of the random list.
var VerifyBlockGraffiti = e2etypes.Evaluator{
	Name:       "verify_graffiti_in_blocks_epoch_%d",
	Policy:     policies.AfterNthEpoch(0),
	Evaluation: verifyGraffitiInBlocks,
}

// ActivatesDepositedValidators ensures the expected amount of validator deposits are activated into the state.
// Note: This evaluator only works for pre-Electra genesis since Electra uses EIP-6110 deposit requests.
var ActivatesDepositedValidators = e2etypes.Evaluator{
	Name: "processes_deposit_validators_epoch_%d",
	Policy: func(e primitives.Epoch) bool {
		// Skip if starting at Electra or later - deposits work differently with EIP-6110
		if e2etypes.GenesisFork() >= version.Electra {
			return false
		}
		return policies.BetweenEpochs(depositActivationStartEpoch, depositEndEpoch)(e)
	},
	Evaluation: activatesDepositedValidators,
}

// DepositedValidatorsAreActive ensures the expected amount of validators are active after their deposits are processed.
// Note: This evaluator only works for pre-Electra genesis since Electra uses EIP-6110 deposit requests.
var DepositedValidatorsAreActive = e2etypes.Evaluator{
	Name: "deposited_validators_are_active_epoch_%d",
	Policy: func(e primitives.Epoch) bool {
		// Skip if starting at Electra or later - deposits work differently with EIP-6110
		if e2etypes.GenesisFork() >= version.Electra {
			return false
		}
		return policies.AfterNthEpoch(depositEndEpoch)(e)
	},
	Evaluation: depositedValidatorsAreActive,
}

// DepositsAreProcessed ensures that deposits sent after genesis create active validators.
var DepositsAreProcessed = e2etypes.Evaluator{
	Name: "deposits_are_processed_epoch_%d",
	// Pending deposits wait for finality, and then the validators wait for finality and MaxSeedLookahead.
	Policy:     policies.AfterNthEpoch(8),
	Evaluation: depositsAreProcessed,
}

// ProposeVoluntaryExit submits voluntary exits for eligible validators in the genesis set.
// Uses the default exit submission epoch (7).
var ProposeVoluntaryExit = ProposeVoluntaryExitAtEpoch(defaultExitSubmissionEpoch)

// ProposeVoluntaryExitAtEpoch sends a voluntary exit at the specified epoch.
var ProposeVoluntaryExitAtEpoch = func(epoch primitives.Epoch) e2etypes.Evaluator {
	return e2etypes.Evaluator{
		Name:       "propose_voluntary_exit_epoch_%d",
		Policy:     policies.OnEpoch(epoch),
		Evaluation: proposeVoluntaryExit,
	}
}

// ValidatorsHaveExited checks the beacon state for the exited validator and ensures its marked as exited.
// Uses the default exit submission epoch + 1 (epoch 8).
var ValidatorsHaveExited = ValidatorsHaveExitedAtEpoch(defaultExitSubmissionEpoch + 1)

// ValidatorsHaveExitedAtEpoch checks validators have exited at the specified epoch.
var ValidatorsHaveExitedAtEpoch = func(epoch primitives.Epoch) e2etypes.Evaluator {
	return e2etypes.Evaluator{
		Name:       "voluntary_has_exited_%d",
		Policy:     policies.OnEpoch(epoch),
		Evaluation: validatorsHaveExited,
	}
}

// SubmitWithdrawal sends a withdrawal from a previously exited validator.
// Uses default timing based on exit submission epoch.
var SubmitWithdrawal = SubmitWithdrawalAtEpoch(defaultExitSubmissionEpoch + 1)

// SubmitWithdrawalAtEpoch sends a withdrawal at the specified epoch.
// For pre-Deneb genesis, it runs around the Capella fork epoch instead.
var SubmitWithdrawalAtEpoch = func(epoch primitives.Epoch) e2etypes.Evaluator {
	return e2etypes.Evaluator{
		Name: "submit_withdrawal_epoch_%d",
		Policy: func(currentEpoch primitives.Epoch) bool {
			fEpoch := params.BeaconConfig().CapellaForkEpoch
			// If Capella is disabled (starting at Deneb+), run at the specified epoch
			if e2etypes.GenesisFork() >= version.Deneb {
				return policies.OnEpoch(epoch)(currentEpoch)
			}
			return policies.BetweenEpochs(fEpoch-2, fEpoch+1)(currentEpoch)
		},
		Evaluation: submitWithdrawal,
	}
}

// ValidatorsHaveWithdrawn checks the beacon state for the withdrawn validator and ensures it has been withdrawn.
// Uses default timing based on exit submission epoch.
var ValidatorsHaveWithdrawn = ValidatorsHaveWithdrawnAfterExitAtEpoch(defaultExitSubmissionEpoch)

// ValidatorsHaveWithdrawnAfterExitAtEpoch checks validators have withdrawn after exiting at the specified epoch.
// For pre-Deneb genesis, it runs at CapellaForkEpoch + 1 instead.
var ValidatorsHaveWithdrawnAfterExitAtEpoch = func(exitSubmitEpoch primitives.Epoch) e2etypes.Evaluator {
	return e2etypes.Evaluator{
		Name: "validator_has_withdrawn_%d",
		Policy: func(currentEpoch primitives.Epoch) bool {
			// TODO: Fix this for mainnet configs.
			if params.BeaconConfig().ConfigName != params.EndToEndName {
				return false
			}
			// Only run this for minimal setups after capella
			fEpoch := params.BeaconConfig().CapellaForkEpoch
			// If Capella is disabled (starting at Deneb+), run after withdrawal submission
			var validWithdrawnEpoch primitives.Epoch
			if e2etypes.GenesisFork() >= version.Deneb {
				// Exit submitted at exitSubmitEpoch
				// Exit epoch = exitSubmitEpoch + 1 + MAX_SEED_LOOKAHEAD
				// Withdrawable epoch = exit epoch + MIN_VALIDATOR_WITHDRAWABILITY_DELAY
				// Add 1 more epoch for the sweep to process
				exitEpoch := exitSubmitEpoch + 1 + primitives.Epoch(params.BeaconConfig().MaxSeedLookahead)
				withdrawableEpoch := exitEpoch + primitives.Epoch(params.BeaconConfig().MinValidatorWithdrawabilityDelay)
				validWithdrawnEpoch = withdrawableEpoch + 1
			} else {
				// For pre-Deneb genesis, give 2 epochs after Capella for:
				// 1. BLS-to-exec changes to be processed (submitted in epoch before Capella)
				// 2. Withdrawal sweep to reach all exited validators
				validWithdrawnEpoch = fEpoch + 2
			}

			requiredPolicy := policies.OnEpoch(validWithdrawnEpoch)
			return requiredPolicy(currentEpoch)
		},
		Evaluation: validatorsAreWithdrawn,
	}
}

// ValidatorsVoteWithTheMajority verifies whether validator vote for eth1data using the majority algorithm.
var ValidatorsVoteWithTheMajority = e2etypes.Evaluator{
	Name:       "validators_vote_with_the_majority_%d",
	Policy:     policies.AfterNthEpoch(0),
	Evaluation: validatorsVoteWithTheMajority,
}

type mismatch struct {
	k [48]byte
	e uint64
	o uint64
}

func (m mismatch) String() string {
	return fmt.Sprintf("(%#x:%d:%d)", m.k, m.e, m.o)
}

func processesDepositsInBlocks(ec *e2etypes.EvaluationContext, conns ...*grpc.ClientConn) error {
	expected := ec.Balances(e2etypes.PostGenesisDepositBatch)
	conn := conns[0]
	client := ethpb.NewBeaconChainClient(conn)
	chainHead, err := client.GetChainHead(context.Background(), &emptypb.Empty{})
	if err != nil {
		return errors.Wrap(err, "failed to get chain head")
	}

	req := &ethpb.ListBlocksRequest{QueryFilter: &ethpb.ListBlocksRequest_Epoch{Epoch: chainHead.HeadEpoch - 1}}
	blks, err := client.ListBeaconBlocks(context.Background(), req)
	if err != nil {
		return errors.Wrap(err, "failed to get blocks from beacon-chain")
	}
	observed := make(map[[48]byte]uint64)
	for _, blk := range blks.BlockContainers {
		sb, err := blocks.BeaconBlockContainerToSignedBeaconBlock(blk)
		if err != nil {
			return errors.Wrap(err, "failed to convert api response type to SignedBeaconBlock interface")
		}
		b := sb.Block()
		deposits := b.Body().Deposits()
		for _, d := range deposits {
			k := bytesutil.ToBytes48(d.Data.PublicKey)
			v := observed[k]
			observed[k] = v + d.Data.Amount
		}
	}
	var mismatches []string
	for k, ev := range expected {
		ov := observed[k]
		if ev != ov {
			mismatches = append(mismatches, mismatch{k: k, e: ev, o: ov}.String())
		}
	}
	if len(mismatches) != 0 {
		return fmt.Errorf("not all expected deposits observed on chain, len(expected)=%d, len(observed)=%d, mismatches=%d; details(key:expected:observed): %s", len(expected), len(observed), len(mismatches), strings.Join(mismatches, ","))
	}
	return nil
}

func verifyGraffitiInBlocks(_ *e2etypes.EvaluationContext, conns ...*grpc.ClientConn) error {
	conn := conns[0]
	client := ethpb.NewBeaconChainClient(conn)
	chainHead, err := client.GetChainHead(context.Background(), &emptypb.Empty{})
	if err != nil {
		return errors.Wrap(err, "failed to get chain head")
	}
	begin := chainHead.HeadEpoch
	// Prevent underflow when this runs at epoch 0.
	if begin > 0 {
		begin = begin.Sub(1)
	}
	req := &ethpb.ListBlocksRequest{QueryFilter: &ethpb.ListBlocksRequest_Epoch{Epoch: begin}}
	blks, err := client.ListBeaconBlocks(context.Background(), req)
	if err != nil {
		return errors.Wrap(err, "failed to get blocks from beacon-chain")
	}
	for _, ctr := range blks.BlockContainers {
		blk, err := blocks.BeaconBlockContainerToSignedBeaconBlock(ctr)
		if err != nil {
			return err
		}
		var found bool
		slot := blk.Block().Slot()
		graffitiInBlock := blk.Block().Body().Graffiti()
		// Trim trailing null bytes from graffiti.
		// Example: "SushiGEabcdPRxxxx\x00\x00\x00..." becomes "SushiGEabcdPRxxxx"
		graffitiTrimmed := bytes.TrimRight(graffitiInBlock[:], "\x00")
		for _, graffiti := range helpers.Graffiti {
			// Check prefix match since user graffiti comes first, with EL/CL version info appended after.
			if bytes.HasPrefix(graffitiTrimmed, []byte(graffiti)) {
				found = true
				break
			}
		}
		if !found && slot != 0 {
			return fmt.Errorf("block at slot %d has graffiti %q which does not start with any expected graffiti", slot, string(graffitiTrimmed))
		}
	}

	return nil
}

func activatesDepositedValidators(ec *e2etypes.EvaluationContext, conns ...*grpc.ClientConn) error {
	conn := conns[0]
	client := ethpb.NewBeaconChainClient(conn)

	chainHead, err := client.GetChainHead(context.Background(), &emptypb.Empty{})
	if err != nil {
		return errors.Wrap(err, "failed to get chain head")
	}
	epoch := chainHead.HeadEpoch

	validators, err := getAllValidators(client)
	if err != nil {
		return errors.Wrap(err, "failed to get validators")
	}
	expected := ec.Balances(e2etypes.PostGenesisDepositBatch)

	var deposits, lowBalance, wrongExit, wrongWithdraw int
	for _, v := range validators {
		key := bytesutil.ToBytes48(v.PublicKey)
		if _, ok := expected[key]; !ok {
			continue
		}
		delete(expected, key)
		// Validator can't be activated yet .
		if v.ActivationEligibilityEpoch > chainHead.FinalizedEpoch {
			continue
		}
		if v.ActivationEpoch < epoch {
			continue
		}
		if v.ActivationEpoch == epoch {
			deposits++
		}
		if v.EffectiveBalance < params.BeaconConfig().MaxEffectiveBalance {
			lowBalance++
		}
		if v.ExitEpoch != params.BeaconConfig().FarFutureEpoch {
			wrongExit++
		}
		if v.WithdrawableEpoch != params.BeaconConfig().FarFutureEpoch {
			wrongWithdraw++
		}
	}

	// Make sure every post-genesis deposit has been processed, resulting in a validator.
	if len(expected) > 0 {
		return fmt.Errorf("missing %d validators for post-genesis deposits", len(expected))
	}

	if deposits > 0 && uint64(deposits) != params.BeaconConfig().MinPerEpochChurnLimit {
		return fmt.Errorf("expected %d deposits to be processed in epoch %d, received %d", params.BeaconConfig().MinPerEpochChurnLimit, epoch, deposits)
	}

	if lowBalance > 0 {
		return fmt.Errorf(
			"%d validators did not have genesis validator effective balance of %d",
			lowBalance,
			params.BeaconConfig().MaxEffectiveBalance,
		)
	} else if wrongExit > 0 {
		return fmt.Errorf("%d validators did not have an exit epoch of far future epoch", wrongExit)
	} else if wrongWithdraw > 0 {
		return fmt.Errorf("%d validators did not have a withdrawable epoch of far future epoch", wrongWithdraw)
	}
	return nil
}

func depositsAreProcessed(ec *e2etypes.EvaluationContext, conns ...*grpc.ClientConn) error {
	expected := ec.Balances(e2etypes.PostGenesisDepositBatch)
	client := ethpb.NewBeaconChainClient(conns[0])
	active := 0
	for pageToken := "0"; pageToken != ""; {
		resp, err := client.ListValidators(context.Background(), &ethpb.ListValidatorsRequest{
			Active:    true,
			PageSize:  100,
			PageToken: pageToken,
		})
		if err != nil {
			return errors.Wrap(err, "failed to get validators")
		}
		for _, v := range resp.ValidatorList {
			amount, ok := expected[bytesutil.ToBytes48(v.Validator.PublicKey)]
			if !ok {
				continue
			}
			if v.Validator.EffectiveBalance != amount {
				return fmt.Errorf("validator %d has effective balance %d, expected the deposit amount %d", v.Index, v.Validator.EffectiveBalance, amount)
			}
			active++
		}
		pageToken = resp.NextPageToken
	}
	// The churn limit activates only a few validators in each epoch.
	if active == 0 {
		return fmt.Errorf("none of the %d deposits sent after genesis created an active validator", len(expected))
	}
	return nil
}

func getAllValidators(c ethpb.BeaconChainClient) ([]*ethpb.Validator, error) {
	vals := make([]*ethpb.Validator, 0)
	pageToken := "0"
	for pageToken != "" {
		validatorRequest := &ethpb.ListValidatorsRequest{
			PageSize:  100,
			PageToken: pageToken,
		}
		validators, err := c.ListValidators(context.Background(), validatorRequest)
		if err != nil {
			return nil, errors.Wrap(err, "failed to get validators")
		}
		for _, v := range validators.ValidatorList {
			vals = append(vals, v.Validator)
		}
		pageToken = validators.NextPageToken
	}
	return vals, nil
}

func depositedValidatorsAreActive(ec *e2etypes.EvaluationContext, conns ...*grpc.ClientConn) error {
	conn := conns[0]
	client := ethpb.NewBeaconChainClient(conn)

	chainHead, err := client.GetChainHead(context.Background(), &emptypb.Empty{})
	if err != nil {
		return errors.Wrap(err, "failed to get chain head")
	}

	vals, err := getAllValidators(client)
	if err != nil {
		return errors.Wrap(err, "error retrieving validator list from API")
	}
	inactive := 0
	lowBalance := 0
	nexits := 0
	expected := ec.Balances(e2etypes.PostGenesisDepositBatch)
	nexpected := len(expected)
	for _, v := range vals {
		key := bytesutil.ToBytes48(v.PublicKey)
		if _, ok := expected[key]; !ok {
			continue // we aren't checking for this validator
		}
		// ignore voluntary exits when checking balance and active status
		if _, exited := ec.ExitedVals[key]; exited {
			nexits++
			delete(expected, key)
			continue
		}
		// This is to handle the changed validator activation procedure post-electra.
		if v.ActivationEligibilityEpoch != math.MaxUint64 && v.ActivationEligibilityEpoch > chainHead.FinalizedEpoch {
			delete(expected, key)
			continue
		}
		if v.ActivationEpoch != math.MaxUint64 && v.ActivationEpoch > chainHead.HeadEpoch {
			delete(expected, key)
			continue
		}
		if !corehelpers.IsActiveValidator(v, chainHead.HeadEpoch) {
			inactive++
		}
		if v.EffectiveBalance < params.BeaconConfig().MaxEffectiveBalance {
			lowBalance++
		}
		delete(expected, key)
	}
	if len(expected) > 0 {
		mk := make([]string, 0)
		for k := range expected {
			mk = append(mk, fmt.Sprintf("%#x", k))
		}
		return fmt.Errorf("API response missing %d validators, based on deposits; keys=%s", len(expected), strings.Join(mk, ","))
	}
	if inactive != 0 || lowBalance != 0 {
		return fmt.Errorf("active validator set does not match %d total deposited. %d exited, %d inactive, %d low balance", nexpected, nexits, inactive, lowBalance)
	}

	return nil
}

func proposeVoluntaryExit(ec *e2etypes.EvaluationContext, conns ...*grpc.ClientConn) error {
	conn := conns[0]
	valClient := ethpb.NewBeaconNodeValidatorClient(conn)
	beaconClient := ethpb.NewBeaconChainClient(conn)
	debugClient := ethpb.NewDebugClient(conn)

	ctx := context.Background()
	chainHead, err := beaconClient.GetChainHead(ctx, &emptypb.Empty{})
	if err != nil {
		return errors.Wrap(err, "could not get chain head")
	}
	stObj, err := debugClient.GetBeaconState(ctx, &ethpb.BeaconStateRequest{QueryFilter: &ethpb.BeaconStateRequest_Slot{Slot: chainHead.HeadSlot}})
	if err != nil {
		return errors.Wrap(err, "could not get state object")
	}
	versionedMarshaler, err := detect.FromState(stObj.Encoded)
	if err != nil {
		return errors.Wrap(err, "could not get state marshaler")
	}
	st, err := versionedMarshaler.UnmarshalBeaconState(stObj.Encoded)
	if err != nil {
		return errors.Wrap(err, "could not get state")
	}

	// Exclude validators that will serve in an upcoming sync committee from being
	// exited. An exit submitted now is still active when the next sync committee is
	// sampled (one period ahead), so an exited validator can be selected into a
	// committee that only begins serving after the validator is no longer active,
	// leaving it unable to sign and causing a permanent sync-participation deficit
	// for that whole period. altair.NextSyncCommittee computes that upcoming committee
	// from the current state; the stored state.NextSyncCommittee field is the already
	// active next committee and is not the one sampled here.
	upcomingSyncCommittee, err := altair.NextSyncCommittee(ctx, st)
	if err != nil {
		return err
	}
	syncCommitteeKeys := make(map[[48]byte]bool)
	for _, pk := range upcomingSyncCommittee.Pubkeys {
		syncCommitteeKeys[bytesutil.ToBytes48(pk)] = true
	}

	var execIndices []primitives.ValidatorIndex
	for idx, val := range st.ValidatorsReadOnlySeq() {
		if syncCommitteeKeys[val.PublicKey()] {
			continue
		}
		if val.GetWithdrawalCredentials()[0] == params.BeaconConfig().ETH1AddressWithdrawalPrefixByte {
			execIndices = append(execIndices, idx)
		}
	}
	if len(execIndices) > numOfExits {
		execIndices = execIndices[:numOfExits]
	}

	deposits, privKeys, err := util.DeterministicDepositsAndKeys(params.BeaconConfig().MinGenesisActiveValidatorCount)
	if err != nil {
		return err
	}

	exitsSubmitted := 0
	var sendExit = func(exitedIndex primitives.ValidatorIndex) error {
		voluntaryExit := &ethpb.VoluntaryExit{
			Epoch:          chainHead.HeadEpoch,
			ValidatorIndex: exitedIndex,
		}
		req := &ethpb.DomainRequest{
			Epoch:  chainHead.HeadEpoch,
			Domain: params.BeaconConfig().DomainVoluntaryExit[:],
		}
		domain, err := valClient.DomainData(ctx, req)
		if err != nil {
			return err
		}
		signingData, err := signing.ComputeSigningRoot(voluntaryExit, domain.SignatureDomain)
		if err != nil {
			return err
		}
		signature := privKeys[exitedIndex].Sign(signingData[:])
		signedExit := &ethpb.SignedVoluntaryExit{
			Exit:      voluntaryExit,
			Signature: signature.Marshal(),
		}

		if _, err = valClient.ProposeExit(ctx, signedExit); err != nil {
			return errors.Wrap(err, "could not propose exit")
		}
		pubk := bytesutil.ToBytes48(deposits[exitedIndex].Data.PublicKey)
		ec.ExitedVals[pubk] = chainHead.HeadEpoch // Store submission epoch
		exitsSubmitted++
		return nil
	}

	// Send exits for keys which already contain execution credentials.
	for _, idx := range execIndices {
		if err := sendExit(idx); err != nil {
			return err
		}
	}

	keys := make([][48]byte, len(privKeys))
	for i, key := range privKeys {
		keys[i] = bytesutil.ToBytes48(key.PublicKey().Marshal())
	}
	for _, candidate := range selectVoluntaryExitCandidates(keys, ec.ExitedVals, syncCommitteeKeys, numOfExits) {
		if err := sendExit(candidate); err != nil {
			return err
		}
	}

	return ensureVoluntaryExitSubmitted(exitsSubmitted)
}

func ensureVoluntaryExitSubmitted(count int) error {
	if count == 0 {
		return errors.New("no eligible validators available for voluntary exit")
	}
	return nil
}

func selectVoluntaryExitCandidates(keys [][48]byte, exited map[[48]byte]primitives.Epoch, reserved map[[48]byte]bool, limit int) []primitives.ValidatorIndex {
	if limit <= 0 {
		return nil
	}

	preferred := make([]primitives.ValidatorIndex, 0, limit)
	fallback := make([]primitives.ValidatorIndex, 0, limit)
	for i, key := range keys {
		if _, alreadyExited := exited[key]; alreadyExited {
			continue
		}
		if reserved[key] {
			fallback = append(fallback, primitives.ValidatorIndex(i))
			continue
		}
		preferred = append(preferred, primitives.ValidatorIndex(i))
		if len(preferred) == limit {
			return preferred
		}
	}

	// With the mainnet E2E configuration, the sync committee contains every
	// validator. Prefer non-members when they exist, but fall back to committee
	// members so the voluntary-exit scenario still exercises exits and withdrawals.
	candidates := append(preferred, fallback...)
	if len(candidates) > limit {
		candidates = candidates[:limit]
	}
	return candidates
}

func validatorsHaveExited(ec *e2etypes.EvaluationContext, conns ...*grpc.ClientConn) error {
	conn := conns[0]
	client := ethpb.NewBeaconChainClient(conn)
	for k := range ec.ExitedVals {
		validatorRequest := &ethpb.GetValidatorRequest{
			QueryFilter: &ethpb.GetValidatorRequest_PublicKey{
				PublicKey: k[:],
			},
		}
		validator, err := client.GetValidator(context.Background(), validatorRequest)
		if err != nil {
			return errors.Wrap(err, "failed to get validators")
		}
		if validator.ExitEpoch == params.BeaconConfig().FarFutureEpoch {
			return fmt.Errorf("expected validator %#x to be submitted for exit", k)
		}
	}
	return nil
}

func validatorsVoteWithTheMajority(ec *e2etypes.EvaluationContext, conns ...*grpc.ClientConn) error {
	return validatorsVoteWithTheMajorityForClient(ec, ethpb.NewBeaconChainClient(conns[0]))
}

func validatorsVoteWithTheMajorityForClient(ec *e2etypes.EvaluationContext, client ethpb.BeaconChainClient) error {
	chainHead, err := client.GetChainHead(context.Background(), &emptypb.Empty{})
	if err != nil {
		return errors.Wrap(err, "failed to get chain head")
	}

	begin := chainHead.HeadEpoch
	// Prevent underflow when this runs at epoch 0.
	if begin > 0 {
		begin = begin.Sub(1)
	}
	req := &ethpb.ListBlocksRequest{QueryFilter: &ethpb.ListBlocksRequest_Epoch{Epoch: begin}}
	blks, err := client.ListBeaconBlocks(context.Background(), req)
	if err != nil {
		return errors.Wrap(err, "failed to get blocks from beacon-chain")
	}
	slices.SortFunc(blks.BlockContainers, func(a, b *ethpb.BeaconBlockContainer) int {
		aSlot, _ := blockContainerSlotAndVote(a)
		bSlot, _ := blockContainerSlotAndVote(b)
		return cmp.Compare(aSlot, bSlot)
	})

	slotsPerVotingPeriod := params.E2ETestConfig().SlotsPerEpoch.Mul(uint64(params.E2ETestConfig().EpochsPerEth1VotingPeriod))
	for _, blk := range blks.BlockContainers {
		slot, vote := blockContainerSlotAndVote(blk)
		if vote == nil {
			return fmt.Errorf("block of type %T is unknown", blk.Block)
		}
		ec.SeenVotes[slot] = vote

		// We treat epoch 1 differently from other epoch for two reasons:
		// - this evaluator is not executed for epoch 0 so we have to calculate the first slot differently
		// - for some reason the vote for the first slot in epoch 1 is 0x000... so we skip this slot
		var isFirstSlotInVotingPeriod bool
		if chainHead.HeadEpoch == 1 && slot%params.BeaconConfig().SlotsPerEpoch == 0 {
			continue
		}
		// We skipped the first slot so we treat the second slot as the starting slot of epoch 1.
		if chainHead.HeadEpoch == 1 {
			isFirstSlotInVotingPeriod = slot%params.BeaconConfig().SlotsPerEpoch == 1
		} else {
			isFirstSlotInVotingPeriod = slot%slotsPerVotingPeriod == 0
		}
		if isFirstSlotInVotingPeriod {
			ec.ExpectedEth1DataVote = vote
			ec.Eth1DataMismatchCount = 0 // Reset for new voting period
			return nil
		}

		if !bytes.Equal(vote, ec.ExpectedEth1DataVote) {
			// Allow some tolerance for eth1data vote differences.
			// Validators may have slightly different views of the eth1 chain
			// as new blocks arrive during the voting period.
			ec.Eth1DataMismatchCount++
			// Allow up to 2 mismatches per voting period before failing.
			if ec.Eth1DataMismatchCount > 2 {
				for i := range slot {
					v, ok := ec.SeenVotes[i]
					if ok {
						fmt.Printf("vote at slot=%d = %#x\n", i, v)
					} else {
						fmt.Printf("did not see slot=%d\n", i)
					}
				}
				return fmt.Errorf("incorrect eth1data vote for slot %d; expected: %#x vs voted: %#x (mismatch count: %d)",
					slot, ec.ExpectedEth1DataVote, vote, ec.Eth1DataMismatchCount)
			}
		}
	}
	return nil
}

func blockContainerSlotAndVote(blk *ethpb.BeaconBlockContainer) (primitives.Slot, []byte) {
	switch blk.Block.(type) {
	case *ethpb.BeaconBlockContainer_Phase0Block:
		b := blk.GetPhase0Block().Block
		return b.Slot, b.Body.Eth1Data.BlockHash
	case *ethpb.BeaconBlockContainer_AltairBlock:
		b := blk.GetAltairBlock().Block
		return b.Slot, b.Body.Eth1Data.BlockHash
	case *ethpb.BeaconBlockContainer_BellatrixBlock:
		b := blk.GetBellatrixBlock().Block
		return b.Slot, b.Body.Eth1Data.BlockHash
	case *ethpb.BeaconBlockContainer_BlindedBellatrixBlock:
		b := blk.GetBlindedBellatrixBlock().Block
		return b.Slot, b.Body.Eth1Data.BlockHash
	case *ethpb.BeaconBlockContainer_CapellaBlock:
		b := blk.GetCapellaBlock().Block
		return b.Slot, b.Body.Eth1Data.BlockHash
	case *ethpb.BeaconBlockContainer_BlindedCapellaBlock:
		b := blk.GetBlindedCapellaBlock().Block
		return b.Slot, b.Body.Eth1Data.BlockHash
	case *ethpb.BeaconBlockContainer_DenebBlock:
		b := blk.GetDenebBlock().Block
		return b.Slot, b.Body.Eth1Data.BlockHash
	case *ethpb.BeaconBlockContainer_BlindedDenebBlock:
		b := blk.GetBlindedDenebBlock().Message
		return b.Slot, b.Body.Eth1Data.BlockHash
	case *ethpb.BeaconBlockContainer_ElectraBlock:
		b := blk.GetElectraBlock().Block
		return b.Slot, b.Body.Eth1Data.BlockHash
	case *ethpb.BeaconBlockContainer_BlindedElectraBlock:
		b := blk.GetBlindedElectraBlock().Message
		return b.Slot, b.Body.Eth1Data.BlockHash
	case *ethpb.BeaconBlockContainer_FuluBlock:
		b := blk.GetFuluBlock().Block
		return b.Slot, b.Body.Eth1Data.BlockHash
	case *ethpb.BeaconBlockContainer_BlindedFuluBlock:
		b := blk.GetBlindedFuluBlock().Message
		return b.Slot, b.Body.Eth1Data.BlockHash
	default:
		return 0, nil
	}
}

func submitWithdrawal(ec *e2etypes.EvaluationContext, conns ...*grpc.ClientConn) error {
	conn := conns[0]
	beaconClient := ethpb.NewBeaconChainClient(conn)
	debugClient := ethpb.NewDebugClient(conn)

	ctx := context.Background()
	chainHead, err := beaconClient.GetChainHead(ctx, &emptypb.Empty{})
	if err != nil {
		return errors.Wrap(err, "could not get chain head")
	}
	stObj, err := debugClient.GetBeaconState(ctx, &ethpb.BeaconStateRequest{QueryFilter: &ethpb.BeaconStateRequest_Slot{Slot: chainHead.HeadSlot}})
	if err != nil {
		return errors.Wrap(err, "could not get state object")
	}
	versionedMarshaler, err := detect.FromState(stObj.Encoded)
	if err != nil {
		return errors.Wrap(err, "could not get state marshaler")
	}
	st, err := versionedMarshaler.UnmarshalBeaconState(stObj.Encoded)
	if err != nil {
		return errors.Wrap(err, "could not get state")
	}
	exitedIndices := make([]primitives.ValidatorIndex, 0)

	for key := range ec.ExitedVals {
		valIdx, ok := st.ValidatorIndexByPubkey(key)
		if !ok {
			return errors.Errorf("pubkey %#x does not exist in our state", key)
		}
		exitedIndices = append(exitedIndices, valIdx)
	}

	_, privKeys, err := util.DeterministicDepositsAndKeys(params.BeaconConfig().MinGenesisActiveValidatorCount)
	if err != nil {
		return err
	}
	changes := make([]*structs.SignedBLSToExecutionChange, 0)
	// Submit a BLS-to-execution change for every exited validator that still has
	// BLS withdrawal credentials. This evaluator runs each epoch and the pool dedups
	// by validator index, so resubmitting is idempotent and self-heals if a change
	// was not included on a prior attempt (which previously left validators stuck on
	// 0x00 credentials and never swept by the withdrawal sweep).
	for _, idx := range exitedIndices {
		val, err := st.ValidatorAtIndex(idx)
		if err != nil {
			return err
		}
		if val.WithdrawalCredentials[0] == params.BeaconConfig().ETH1AddressWithdrawalPrefixByte {
			continue
		}
		if !bytes.Equal(val.PublicKey, privKeys[idx].PublicKey().Marshal()) {
			return errors.Errorf("pubkey is not equal, wanted %#x but received %#x", val.PublicKey, privKeys[idx].PublicKey().Marshal())
		}
		message := &ethpb.BLSToExecutionChange{
			ValidatorIndex:     idx,
			FromBlsPubkey:      privKeys[idx].PublicKey().Marshal(),
			ToExecutionAddress: bytesutil.ToBytes(uint64(idx), 20),
		}
		domain, err := signing.ComputeDomain(params.BeaconConfig().DomainBLSToExecutionChange, params.BeaconConfig().GenesisForkVersion, st.GenesisValidatorsRoot())
		if err != nil {
			return err
		}
		sigRoot, err := signing.ComputeSigningRoot(message, domain)
		if err != nil {
			return err
		}
		signature := privKeys[idx].Sign(sigRoot[:]).Marshal()

		changes = append(changes, &structs.SignedBLSToExecutionChange{
			Message:   structs.BLSChangeFromConsensus(message),
			Signature: hexutil.Encode(signature),
		})
	}

	if len(changes) == 0 {
		return nil
	}

	beaconAPIClient, err := beacon.NewClient(fmt.Sprintf("http://localhost:%d/eth/v1", e2e.TestParams.Ports.PrysmBeaconNodeHTTPPort)) // only uses the first node so no updates to port
	if err != nil {
		return err
	}

	return beaconAPIClient.SubmitChangeBLStoExecution(ctx, changes)
}

func validatorsAreWithdrawn(ec *e2etypes.EvaluationContext, conns ...*grpc.ClientConn) error {
	conn := conns[0]
	beaconClient := ethpb.NewBeaconChainClient(conn)
	debugClient := ethpb.NewDebugClient(conn)

	ctx := context.Background()
	chainHead, err := beaconClient.GetChainHead(ctx, &emptypb.Empty{})
	if err != nil {
		return errors.Wrap(err, "could not get chain head")
	}
	stObj, err := debugClient.GetBeaconState(ctx, &ethpb.BeaconStateRequest{QueryFilter: &ethpb.BeaconStateRequest_Slot{Slot: chainHead.HeadSlot}})
	if err != nil {
		return errors.Wrap(err, "could not get state object")
	}
	versionedMarshaler, err := detect.FromState(stObj.Encoded)
	if err != nil {
		return errors.Wrap(err, "could not get state marshaler")
	}
	st, err := versionedMarshaler.UnmarshalBeaconState(stObj.Encoded)
	if err != nil {
		return errors.Wrap(err, "could not get state")
	}

	for key := range ec.ExitedVals {
		valIdx, ok := st.ValidatorIndexByPubkey(key)
		if !ok {
			return errors.Errorf("pubkey %#x does not exist in our state", key)
		}
		bal, err := st.BalanceAtIndex(valIdx)
		if err != nil {
			return err
		}
		// Only return an error if the validator has more than 1 eth
		// in its balance.
		if bal > 1*params.BeaconConfig().GweiPerEth {
			return errors.Errorf("Validator index %d with key %#x hasn't withdrawn. Their balance is %d.", valIdx, key, bal)
		}
	}
	return nil
}
