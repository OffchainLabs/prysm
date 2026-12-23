// Package era reads beacon chain era files, as defined in
// https://github.com/eth-clients/e2store-format-specs/blob/main/formats/era.md.
// It reads one group (the last group of the file) through seeks, so a file is never loaded into memory at once.
package era

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/golang/snappy"
)

const (
	headerSize = 8

	maxBlockSize = 1 << 26
	maxStateSize = 1 << 30

	maxIndexCount = 1 << 20
)

var (
	typeVersion         = [2]byte{0x65, 0x32}
	typeCompressedBlock = [2]byte{0x01, 0x00}
	typeCompressedState = [2]byte{0x02, 0x00}
	typeSlotIndex       = [2]byte{0x69, 0x32}

	errInvalidFile = errors.New("invalid era file")
	errTooLarge    = errors.New("era entry exceeds size limit")
)

// File is an open era file. It is not safe for concurrent use.
type File struct {
	f    *os.File
	size int64

	stateSlot   primitives.Slot
	stateOffset int64

	blockStartSlot primitives.Slot
	// blockOffsets holds the absolute file offset of the block record for each slot, or 0 for an empty slot.
	blockOffsets []int64
}

// Open opens an era file and reads its slot indices.
func Open(path string) (*File, error) {
	f, err := os.Open(path) // #nosec G304
	if err != nil {
		return nil, fmt.Errorf("open era file: %w", err)
	}
	e := &File{f: f}
	if err := e.readIndices(); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return e, nil
}

// Close closes the file.
func (e *File) Close() error {
	return e.f.Close()
}

// StateSlot returns the slot of the era state, from the state slot index.
func (e *File) StateSlot() primitives.Slot {
	return e.stateSlot
}

// BlockSlots returns the slots that hold a block, in increasing order.
func (e *File) BlockSlots() []primitives.Slot {
	s := make([]primitives.Slot, 0, len(e.blockOffsets))
	for i, off := range e.blockOffsets {
		if off != 0 {
			s = append(s, e.blockStartSlot+primitives.Slot(i))
		}
	}
	return s
}

// Block returns the SSZ bytes of the signed block at the slot. It returns nil and no error for an empty slot.
func (e *File) Block(slot primitives.Slot) ([]byte, error) {
	if slot < e.blockStartSlot || uint64(slot-e.blockStartSlot) >= uint64(len(e.blockOffsets)) {
		return nil, fmt.Errorf("slot %d outside block index: %w", slot, errInvalidFile)
	}
	off := e.blockOffsets[slot-e.blockStartSlot]
	if off == 0 {
		return nil, nil
	}
	b, err := e.readCompressed(off, typeCompressedBlock, maxBlockSize)
	if err != nil {
		return nil, fmt.Errorf("block at slot %d: %w", slot, err)
	}
	return b, nil
}

// State returns the SSZ bytes of the era state.
func (e *File) State() ([]byte, error) {
	b, err := e.readCompressed(e.stateOffset, typeCompressedState, maxStateSize)
	if err != nil {
		return nil, fmt.Errorf("state: %w", err)
	}
	return b, nil
}

func (e *File) readIndices() error {
	st, err := e.f.Stat()
	if err != nil {
		return fmt.Errorf("stat: %w", err)
	}
	e.size = st.Size()

	typ, length, err := e.readHeader(0)
	if err != nil {
		return err
	}
	if typ != typeVersion || length != 0 {
		return fmt.Errorf("missing version record: %w", errInvalidFile)
	}

	stateIndexStart, stateSlot, stateOffsets, err := e.readSlotIndexAt(e.size)
	if err != nil {
		return fmt.Errorf("state index: %w", err)
	}
	if len(stateOffsets) != 1 || stateOffsets[0] == 0 {
		return fmt.Errorf("state index must hold one offset: %w", errInvalidFile)
	}
	e.stateSlot = stateSlot
	e.stateOffset = stateOffsets[0]
	if e.stateOffset >= stateIndexStart {
		return fmt.Errorf("state offset %d after state index: %w", e.stateOffset, errInvalidFile)
	}
	if stateSlot == 0 {
		return nil
	}

	_, blockStart, blockOffsets, err := e.readSlotIndexAt(stateIndexStart)
	if err != nil {
		return fmt.Errorf("block index: %w", err)
	}
	if uint64(blockStart)+uint64(len(blockOffsets)) != uint64(stateSlot) {
		return fmt.Errorf("block index [%d, +%d) does not end at state slot %d: %w", blockStart, len(blockOffsets), stateSlot, errInvalidFile)
	}
	prev := int64(headerSize) - 1
	for i, off := range blockOffsets {
		if off == 0 {
			continue
		}
		if off <= prev || off >= e.stateOffset {
			return fmt.Errorf("block offset %d for slot %d out of order: %w", off, uint64(blockStart)+uint64(i), errInvalidFile)
		}
		prev = off
	}
	e.blockStartSlot = blockStart
	e.blockOffsets = blockOffsets
	return nil
}

// readSlotIndexAt reads the SlotIndex record that ends at end. It returns the record start, the starting slot,
// and the absolute offsets (0 for an empty slot).
func (e *File) readSlotIndexAt(end int64) (int64, primitives.Slot, []int64, error) {
	if end < 2*headerSize+16 {
		return 0, 0, nil, fmt.Errorf("no room for slot index: %w", errInvalidFile)
	}
	var buf [8]byte
	if _, err := e.f.ReadAt(buf[:], end-8); err != nil {
		return 0, 0, nil, fmt.Errorf("read slot index count: %w", err)
	}
	count := leInt(buf[:])
	if count <= 0 || count > maxIndexCount {
		return 0, 0, nil, fmt.Errorf("slot index count %d: %w", count, errInvalidFile)
	}
	recordLen := count*8 + 24
	start := end - recordLen
	if start < headerSize {
		return 0, 0, nil, fmt.Errorf("slot index of %d entries does not fit: %w", count, errInvalidFile)
	}
	typ, length, err := e.readHeader(start)
	if err != nil {
		return 0, 0, nil, err
	}
	if typ != typeSlotIndex || length != recordLen-headerSize {
		return 0, 0, nil, fmt.Errorf("record at %d is not a slot index of %d entries: %w", start, count, errInvalidFile)
	}
	data := make([]byte, recordLen-headerSize)
	if _, err := e.f.ReadAt(data, start+headerSize); err != nil {
		return 0, 0, nil, fmt.Errorf("read slot index: %w", err)
	}
	startSlot := binary.LittleEndian.Uint64(data[:8])
	if startSlot > uint64(1)<<62 {
		return 0, 0, nil, fmt.Errorf("slot index start slot %d: %w", startSlot, errInvalidFile)
	}
	offsets := make([]int64, count)
	for i := range offsets {
		rel := leInt(data[8+8*i : 16+8*i])
		if rel == 0 {
			continue
		}
		abs := start + rel
		// Nimbus writes an empty slot as an offset to the start of the file instead of 0.
		if abs == 0 {
			continue
		}
		if rel >= 0 || abs < headerSize {
			return 0, 0, nil, fmt.Errorf("slot index offset %d out of range: %w", rel, errInvalidFile)
		}
		offsets[i] = abs
	}
	return start, primitives.Slot(startSlot), offsets, nil
}

func (e *File) readHeader(off int64) ([2]byte, int64, error) {
	if off < 0 || off > e.size-headerSize {
		return [2]byte{}, 0, fmt.Errorf("header at %d out of range: %w", off, errInvalidFile)
	}
	var h [headerSize]byte
	if _, err := e.f.ReadAt(h[:], off); err != nil {
		return [2]byte{}, 0, fmt.Errorf("read header at %d: %w", off, err)
	}
	if h[6] != 0 || h[7] != 0 {
		return [2]byte{}, 0, fmt.Errorf("record at %d has a nonzero reserved field: %w", off, errInvalidFile)
	}
	length := leInt(h[2:6])
	if length > e.size-off-headerSize {
		return [2]byte{}, 0, fmt.Errorf("record at %d of length %d runs past end of file: %w", off, length, errInvalidFile)
	}
	return [2]byte{h[0], h[1]}, length, nil
}

func (e *File) readCompressed(off int64, want [2]byte, limit int64) ([]byte, error) {
	typ, length, err := e.readHeader(off)
	if err != nil {
		return nil, err
	}
	if typ != want {
		return nil, fmt.Errorf("record at %d has type %#x, want %#x: %w", off, typ, want, errInvalidFile)
	}
	r := snappy.NewReader(io.NewSectionReader(e.f, off+headerSize, length))
	out, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, fmt.Errorf("decompress record at %d: %w", off, err)
	}
	if int64(len(out)) > limit {
		return nil, fmt.Errorf("record at %d: %w", off, errTooLarge)
	}
	return out, nil
}

// leInt decodes little-endian bytes. Eight bytes decode as a two's complement integer.
func leInt(b []byte) int64 {
	var v int64
	for i := len(b) - 1; i >= 0; i-- {
		v = v<<8 | int64(b[i])
	}
	return v
}
