package blocks

import (
	"context"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/pq"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
)

// The pq spec genesis header commits to an empty body with a proof field, which this body does not have.
func SetPQGenesisBodyRoot(ctx context.Context, st state.BeaconState) error {
	if st.Version() != version.PQ {
		return nil
	}
	blk, err := NewGenesisBlockForState(ctx, st)
	if err != nil {
		return err
	}
	root, err := blk.Block().Body().HashTreeRoot()
	if err != nil {
		return err
	}
	header := st.LatestBlockHeader()
	header.BodyRoot = root[:]
	return st.SetLatestBlockHeader(header)
}

// The bid mirrors the state so the body root matches the genesis block header.
func pqGenesisBlock(root [fieldparams.RootLength]byte, latestBid *ethpb.ExecutionPayloadBid) *ethpb.SignedBeaconBlockPQ {
	bid := latestBid.Copy()
	if bid == nil {
		bid = &ethpb.ExecutionPayloadBid{
			ParentBlockHash:       make([]byte, 32),
			ParentBlockRoot:       make([]byte, 32),
			BlockHash:             make([]byte, 32),
			PrevRandao:            make([]byte, 32),
			FeeRecipient:          make([]byte, 20),
			BlobKzgCommitments:    make([][]byte, 0),
			ExecutionRequestsRoot: make([]byte, 32),
		}
	}
	return &ethpb.SignedBeaconBlockPQ{
		Block: &ethpb.BeaconBlockPQ{
			ParentRoot: params.BeaconConfig().ZeroHash[:],
			StateRoot:  root[:],
			Body: &ethpb.BeaconBlockBodyPQ{
				RandaoReveal: make([]byte, 1024),
				Eth1Data: &ethpb.Eth1Data{
					DepositRoot: make([]byte, 32),
					BlockHash:   make([]byte, 32),
				},
				Graffiti: make([]byte, 32),
				SignedExecutionPayloadBid: &ethpb.SignedExecutionPayloadBidPQ{
					Message:   bid,
					Signature: make([]byte, pq.XMSSSignatureLength),
				},
				ParentExecutionRequests: &enginev1.ExecutionRequestsPQ{},
			},
		},
		Signature: make([]byte, pq.XMSSSignatureLength),
	}
}
