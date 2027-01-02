package stateutil

import (
	"bytes"
	"encoding/binary"

	"github.com/OffchainLabs/prysm/v7/encoding/ssz"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
)

// Builders keep the padded key in state so the Gloas builder accessors read Izar builders unchanged.
func BuildersFromProtoIzar(builders []*ethpb.BuilderIzar) []*ethpb.Builder {
	out := make([]*ethpb.Builder, len(builders))
	for i, b := range builders {
		if b == nil {
			continue
		}
		pubkey := PadXMSSPubkey(b.Pubkey)
		out[i] = &ethpb.Builder{
			Pubkey:            pubkey[:],
			Version:           b.Version,
			ExecutionAddress:  b.ExecutionAddress,
			Balance:           b.Balance,
			DepositEpoch:      b.DepositEpoch,
			WithdrawableEpoch: b.WithdrawableEpoch,
		}
	}
	return out
}

func BuildersToProtoIzar(builders []*ethpb.Builder) []*ethpb.BuilderIzar {
	out := make([]*ethpb.BuilderIzar, len(builders))
	for i, b := range builders {
		if b == nil {
			continue
		}
		out[i] = &ethpb.BuilderIzar{
			Pubkey:            bytes.Clone(b.Pubkey[XMSSPubkeyPrefixLength:]),
			Version:           bytes.Clone(b.Version),
			ExecutionAddress:  bytes.Clone(b.ExecutionAddress),
			Balance:           b.Balance,
			DepositEpoch:      b.DepositEpoch,
			WithdrawableEpoch: b.WithdrawableEpoch,
		}
	}
	return out
}

func buildersRootIzar(builders []*ethpb.Builder) ([32]byte, error) {
	roots := make([][32]byte, len(builders))
	var view ethpb.BuilderIzar
	for i, b := range builders {
		view.Pubkey = b.Pubkey[XMSSPubkeyPrefixLength:]
		view.Version = b.Version
		view.ExecutionAddress = b.ExecutionAddress
		view.Balance = b.Balance
		view.DepositEpoch = b.DepositEpoch
		view.WithdrawableEpoch = b.WithdrawableEpoch
		root, err := view.HashTreeRoot()
		if err != nil {
			return [32]byte{}, err
		}
		roots[i] = root
	}
	body := ssz.MerkleizeProgressiveChunks(roots)
	var length [32]byte
	binary.LittleEndian.PutUint64(length[:8], uint64(len(builders)))
	return ssz.MixInLength(body, length[:]), nil
}
