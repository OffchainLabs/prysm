package blocks

import (
	"github.com/OffchainLabs/methodical-ssz/ssz"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
)

// OmissionClaimsRoot returns hash_tree_root(OmissionClaims(claims)), the root of a List[OmissionClaim, MAX_OMISSION_CLAIMS].
// https://github.com/ethereum/consensus-specs/blob/master/specs/heze/beacon-chain.md#new-omissionclaims
func OmissionClaimsRoot(claims []*enginev1.OmissionClaim) ([32]byte, error) {
	if len(claims) > fieldparams.MaxOmissionClaims {
		return [32]byte{}, ssz.ErrListTooBig
	}
	hh := ssz.NewHasher()
	indx := hh.Index()
	for _, claim := range claims {
		if err := claim.HashTreeRootWith(hh); err != nil {
			return [32]byte{}, err
		}
	}
	hh.MerkleizeWithMixin(indx, uint64(len(claims)), fieldparams.MaxOmissionClaims)
	return hh.HashRoot()
}
