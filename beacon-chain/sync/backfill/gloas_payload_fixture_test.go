package backfill

import (
	"bytes"
	"testing"

	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	gethtypes "github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/core/types/bal"
)

// balRLPBytes encodes a block access list the way a builder commits it in a payload.
func balRLPBytes(l bal.BlockAccessList) []byte {
	var buf bytes.Buffer
	if err := l.EncodeRLP(&buf); err != nil {
		panic(err)
	}
	return buf.Bytes()
}

// frameTransaction returns a transaction of the EIP-8141 frame type (0x06), which go-ethereum
// cannot decode. Transactions are opaque to the consensus layer, so the body is arbitrary.
func frameTransaction(t *testing.T) []byte {
	t.Helper()
	tx := append([]byte{0x06}, []byte("frame-transaction-body")...)
	require.NotNil(t, new(gethtypes.Transaction).UnmarshalBinary(tx))
	return tx
}

func testGloasPayload(slot primitives.Slot, blockHash, parentHash []byte) *enginev1.ExecutionPayloadGloas {
	return &enginev1.ExecutionPayloadGloas{
		ParentHash:      parentHash,
		FeeRecipient:    make([]byte, 20),
		StateRoot:       make([]byte, 32),
		ReceiptsRoot:    make([]byte, 32),
		LogsBloom:       make([]byte, 256),
		PrevRandao:      make([]byte, 32),
		BlockNumber:     uint64(slot),
		BaseFeePerGas:   make([]byte, 32),
		BlockHash:       blockHash,
		Transactions:    &enginev1.ProgressiveTransactionList{},
		BlockAccessList: balRLPBytes(bal.BlockAccessList{}),
		SlotNumber:      slot,
	}
}
