package backfill

import (
	"github.com/OffchainLabs/prysm/v7/beacon-chain/execution/blockhash"
	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	"github.com/pkg/errors"
)

// executionBlockHashGloas derives the execution block hash from the envelope's payload contents.
// Transactions and the block access list are hashed as the bytes the payload carries, so nothing
// depends on go-ethereum decoding them. Equality with bid.block_hash proves the peer served
// the exact payload the bid committed to, without any EL involvement.
func executionBlockHashGloas(p *enginev1.ExecutionPayloadGloas, requests *enginev1.ExecutionRequestsGloas, parentBeaconBlockRoot [32]byte) ([32]byte, error) {
	if p == nil {
		return [32]byte{}, errors.New("nil execution payload")
	}
	payload, err := blocks.WrappedExecutionPayloadGloas(p)
	if err != nil {
		return [32]byte{}, errors.Wrap(err, "wrap execution payload")
	}
	return blockhash.Compute(payload, &parentBeaconBlockRoot, requests)
}
