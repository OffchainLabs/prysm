package decoupled

import (
	"slices"
	"sync"

	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
)

type fgKey struct {
	height, finalityHeight primitives.Height
	target, finalityTarget [32]byte
	timeout                bool
}

// One row per data and signing slot, an XMSS statement needs every signer on the same leaf.
type fgRow struct {
	att  *ethpb.IndexedAttestationDecoupled
	sigs [][]byte
}

// FGPool holds FG rows in first-acceptance order. Nothing drains, a row used on one branch may be needed on another.
type FGPool struct {
	lock   sync.Mutex
	rows   []*fgRow
	byData map[fgKey][]*fgRow
	pruned primitives.Height
}

// NewFGPool returns an empty pool.
func NewFGPool() *FGPool {
	return &FGPool{byData: make(map[fgKey][]*fgRow)}
}

func keyOf(d *ethpb.AttestationDataDecoupled) fgKey {
	return fgKey{
		height:         d.Height,
		finalityHeight: d.FinalityHeight,
		target:         bytesutil.ToBytes32(d.Target),
		finalityTarget: bytesutil.ToBytes32(d.FinalityTarget),
		timeout:        d.Timeout,
	}
}

func (p *FGPool) has(key fgKey, validator primitives.ValidatorIndex) bool {
	for _, r := range p.byData[key] {
		if _, found := slices.BinarySearch(r.att.AttestingIndices, uint64(validator)); found {
			return true
		}
	}
	return false
}

// InsertSingle adds a gossip single to the row of its data and signing slot. One signature per validator and data is kept.
func (p *FGPool) InsertSingle(validator primitives.ValidatorIndex, slot primitives.Slot, data *ethpb.AttestationDataDecoupled, sig []byte) {
	p.lock.Lock()
	defer p.lock.Unlock()
	if data.Height < p.pruned {
		return
	}
	key := keyOf(data)
	if p.has(key, validator) {
		return
	}
	var row *fgRow
	for _, r := range p.byData[key] {
		if r.att.Slot == slot {
			row = r
			break
		}
	}
	if row == nil {
		row = &fgRow{att: &ethpb.IndexedAttestationDecoupled{Data: data.Copy(), Slot: slot}}
		p.byData[key] = append(p.byData[key], row)
		p.rows = append(p.rows, row)
	}
	i, _ := slices.BinarySearch(row.att.AttestingIndices, uint64(validator))
	row.att.AttestingIndices = slices.Insert(row.att.AttestingIndices, i, uint64(validator))
	row.sigs = slices.Insert(row.sigs, i, bytesutil.SafeCopyBytes(sig))
}

// Has reports whether the pool already holds a signature from validator for data.
func (p *FGPool) Has(validator primitives.ValidatorIndex, data *ethpb.AttestationDataDecoupled) bool {
	p.lock.Lock()
	defer p.lock.Unlock()
	return p.has(keyOf(data), validator)
}

// Select returns copies of the rows keep accepts, in first-acceptance order, each with its signatures in index order.
func (p *FGPool) Select(keep func(*ethpb.IndexedAttestationDecoupled) bool) ([]*ethpb.IndexedAttestationDecoupled, [][][]byte) {
	p.lock.Lock()
	defer p.lock.Unlock()
	var atts []*ethpb.IndexedAttestationDecoupled
	var sigs [][][]byte
	for _, r := range p.rows {
		if keep(r.att) {
			atts = append(atts, r.att.Copy())
			sigs = append(sigs, slices.Clone(r.sigs))
		}
	}
	return atts, sigs
}

// Prune drops rows strictly below finalized, they are valid on no allowed branch.
func (p *FGPool) Prune(finalized primitives.Height) {
	p.lock.Lock()
	defer p.lock.Unlock()
	if finalized <= p.pruned {
		return
	}
	p.pruned = finalized
	p.rows = slices.DeleteFunc(p.rows, func(r *fgRow) bool { return r.att.Data.Height < finalized })
	for k := range p.byData {
		if k.height < finalized {
			delete(p.byData, k)
		}
	}
}
