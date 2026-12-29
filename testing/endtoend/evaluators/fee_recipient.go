package evaluators

import (
	"context"
	"fmt"

	"github.com/OffchainLabs/prysm/v7/api/client/beacon"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/interop"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/testing/endtoend/components"
	e2e "github.com/OffchainLabs/prysm/v7/testing/endtoend/params"
	"github.com/OffchainLabs/prysm/v7/testing/endtoend/policies"
	"github.com/OffchainLabs/prysm/v7/testing/endtoend/types"
	"github.com/ethereum/go-ethereum"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/ethclient"
	"github.com/ethereum/go-ethereum/rpc"
	"github.com/pkg/errors"
	log "github.com/sirupsen/logrus"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/emptypb"
)

var FeeRecipientIsPresent = types.Evaluator{
	Name:       "fee_recipient_is_present_%d",
	Policy:     policies.AfterNthEpoch(0),
	Evaluation: feeRecipientIsPresent,
}

func lhKeyMap() (map[string]bool, error) {
	if e2e.TestParams.LighthouseBeaconNodeCount == 0 {
		return nil, nil
	}
	pry, lh := e2e.TestParams.BeaconNodeCount, e2e.TestParams.LighthouseBeaconNodeCount
	valPerNode := int(params.BeaconConfig().MinGenesisActiveValidatorCount) / (pry + lh)
	lhOff := valPerNode * pry
	_, keys, err := interop.DeterministicallyGenerateKeys(uint64(lhOff), uint64(valPerNode*lh))
	if err != nil {
		return nil, err
	}

	km := make(map[string]bool)
	for _, k := range keys {
		km[hexutil.Encode(k.Marshal())] = true
	}
	return km, nil
}

func valKeyMap() (map[string]bool, error) {
	nvals := params.BeaconConfig().MinGenesisActiveValidatorCount
	// matches validator start in validator component + validators used for deposits
	_, pubs, err := interop.DeterministicallyGenerateKeys(0, nvals+e2e.DepositCount)
	if err != nil {
		return nil, err
	}
	km := make(map[string]bool)
	for _, k := range pubs {
		km[hexutil.Encode(k.Marshal())] = true
	}
	return km, nil
}

func feeRecipientIsPresent(_ *types.EvaluationContext, conns ...*grpc.ClientConn) error {
	conn := conns[0]
	client := ethpb.NewBeaconChainClient(conn)
	chainHead, err := client.GetChainHead(context.Background(), &emptypb.Empty{})
	if err != nil {
		return errors.Wrap(err, "failed to get chain head")
	}
	epoch := chainHead.HeadEpoch
	if epoch > 0 {
		epoch--
	}

	beaconAPIClient, err := beacon.NewClient(fmt.Sprintf("http://localhost:%d", e2e.TestParams.Ports.PrysmBeaconNodeHTTPPort))
	if err != nil {
		return fmt.Errorf("create beacon API client: %w", err)
	}

	blks, err := getBlocksForEpoch(context.Background(), beaconAPIClient, epoch)
	if err != nil {
		return errors.Wrap(err, "failed to get blocks")
	}

	rpcclient, err := rpc.DialHTTP(fmt.Sprintf("http://127.0.0.1:%d", e2e.TestParams.Ports.Eth1RPCPort))
	if err != nil {
		return err
	}
	defer rpcclient.Close()

	valkeys, err := valKeyMap()
	if err != nil {
		return err
	}
	lhkeys, err := lhKeyMap()
	if err != nil {
		return err
	}

	for _, blk := range blks {
		b := blk.Block()
		if b.Slot() == 0 {
			continue
		}
		p, err := payloadInfoFromBlock(b)
		if err != nil {
			return errors.Wrapf(err, "failed to get payload at slot %d", b.Slot())
		}
		fr := p.feeRecipient
		if fr == common.HexToAddress(params.BeaconConfig().EthBurnAddressHex) {
			log.WithField("proposerIndex", b.ProposerIndex()).WithField("slot", b.Slot()).Error("Fee recipient eval bug")
			return errors.New("fee recipient is not set")
		}

		gvr := &ethpb.GetValidatorRequest{
			QueryFilter: &ethpb.GetValidatorRequest_Index{
				Index: b.ProposerIndex(),
			},
		}
		validator, err := client.GetValidator(context.Background(), gvr)
		if err != nil {
			return errors.Wrap(err, "failed to get validators")
		}
		pk := hexutil.Encode(validator.GetPublicKey())

		if _, ok := lhkeys[pk]; ok {
			// Don't check lighthouse keys.
			continue
		}

		// In e2e we generate deterministic keys by validator index, and then use a slice of their public key bytes
		// as the fee recipient, so that this will also be deterministic, so this test can statelessly verify it.
		// These should be the only keys we see.
		// Otherwise, something has changed in e2e and this test needs to be updated.
		_, knownKey := valkeys[pk]
		if !knownKey {
			log.WithField("pubkey", pk).
				WithField("slot", b.Slot()).
				WithField("proposerIndex", b.ProposerIndex()).
				WithField("feeRecipient", fr.Hex()).
				Warn("Unknown key observed, not a deterministically generated key")
			return errors.New("unknown key observed, not a deterministically generated key")
		}

		if components.FeeRecipientFromPubkey(pk) != fr.Hex() {
			return fmt.Errorf("publickey %s, fee recipient %s does not match the proposer settings fee recipient %s",
				pk, fr.Hex(), components.FeeRecipientFromPubkey(pk))
		}

		err = checkRecipientBalance(rpcclient, p.blockHash, p.parentHash, fr)
		if blk.Version() >= version.Gloas && errors.Is(err, ethereum.NotFound) {
			// The payload was not delivered. PayloadsArePresent limits how often this can happen.
			continue
		}
		if err != nil {
			return fmt.Errorf("check fee recipient balance at slot %d: %w", b.Slot(), err)
		}
	}

	return nil
}

type payloadInfo struct {
	feeRecipient          common.Address
	blockHash, parentHash common.Hash
}

// payloadInfoFromBlock reads the payload from the block body, or from the bid since Gloas.
func payloadInfoFromBlock(b interfaces.ReadOnlyBeaconBlock) (payloadInfo, error) {
	if b.Version() >= version.Gloas {
		bid, err := b.Body().ExecutionPayloadBid()
		if err != nil {
			return payloadInfo{}, fmt.Errorf("get bid: %w", err)
		}

		return payloadInfo{feeRecipient: bid.FeeRecipient(), blockHash: bid.BlockHash(), parentHash: bid.ParentBlockHash()}, nil
	}

	payload, err := b.Body().Execution()
	if err != nil {
		return payloadInfo{}, fmt.Errorf("get payload: %w", err)
	}

	return payloadInfo{
		feeRecipient: common.BytesToAddress(payload.FeeRecipient()),
		blockHash:    common.BytesToHash(payload.BlockHash()),
		parentHash:   common.BytesToHash(payload.ParentHash()),
	}, nil
}

func checkRecipientBalance(c *rpc.Client, block, parent common.Hash, account common.Address) error {
	web3 := ethclient.NewClient(c)
	ctx := context.Background()
	b, err := web3.BlockByHash(ctx, block)
	if err != nil {
		return err
	}

	bal, err := web3.BalanceAt(ctx, account, b.Number())
	if err != nil {
		return err
	}
	pBlock, err := web3.BlockByHash(ctx, parent)
	if err != nil {
		return err
	}
	pBal, err := web3.BalanceAt(ctx, account, pBlock.Number())
	if err != nil {
		return err
	}
	if b.GasUsed() > 0 && bal.Cmp(pBal) <= 0 {
		return errors.Errorf("account balance didn't change after applying fee recipient for account: %s", account.Hex())
	}

	return nil
}
