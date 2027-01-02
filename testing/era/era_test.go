package era

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"

	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/golang/snappy"
)

func record(typ [2]byte, data []byte) []byte {
	h := make([]byte, headerSize, headerSize+len(data))
	copy(h, typ[:])
	binary.LittleEndian.PutUint32(h[2:6], uint32(len(data)))
	return append(h, data...)
}

func framed(t testing.TB, b []byte) []byte {
	var buf bytes.Buffer
	w := snappy.NewBufferedWriter(&buf)
	_, err := w.Write(b)
	require.NoError(t, err)
	require.NoError(t, w.Close())
	return buf.Bytes()
}

func slotIndex(start uint64, indexPos int, positions []int) []byte {
	data := make([]byte, 0, 16+8*len(positions))
	data = binary.LittleEndian.AppendUint64(data, start)
	for _, p := range positions {
		var rel int64
		if p >= 0 {
			rel = int64(p - indexPos)
		}
		data = binary.LittleEndian.AppendUint64(data, uint64(rel))
	}
	data = binary.LittleEndian.AppendUint64(data, uint64(len(positions)))
	return record(typeSlotIndex, data)
}

// buildEra returns the bytes of an era file. The file has the blocks of blockAt, keyed by slot, for the slots from
// start to start+count-1. The state is at slot start+count.
func buildEra(t testing.TB, start, count uint64, blockAt map[uint64][]byte, state []byte) []byte {
	out := record(typeVersion, nil)
	positions := make([]int, count)
	for i := range positions {
		positions[i] = -1
		if b, ok := blockAt[start+uint64(i)]; ok {
			positions[i] = len(out)
			out = append(out, record(typeCompressedBlock, framed(t, b))...)
		}
	}
	statePos := len(out)
	out = append(out, record(typeCompressedState, framed(t, state))...)
	out = append(out, slotIndex(start, len(out), positions)...)
	out = append(out, slotIndex(start+count, len(out), []int{statePos})...)
	return out
}

func writeFile(t testing.TB, b []byte) string {
	p := filepath.Join(t.TempDir(), "test.era")
	require.NoError(t, os.WriteFile(p, b, 0o600))
	return p
}

func TestReadEra(t *testing.T) {
	blocks := map[uint64][]byte{16: []byte("block16"), 18: bytes.Repeat([]byte{7}, 100000)}
	f, err := Open(writeFile(t, buildEra(t, 16, 4, blocks, []byte("state20"))))
	require.NoError(t, err)
	defer func() { require.NoError(t, f.Close()) }()

	t.Run("state slot", func(t *testing.T) {
		require.Equal(t, primitives.Slot(20), f.StateSlot())
	})
	t.Run("state", func(t *testing.T) {
		got, err := f.State()
		require.NoError(t, err)
		require.DeepEqual(t, []byte("state20"), got)
	})
	t.Run("block slots", func(t *testing.T) {
		require.DeepEqual(t, []primitives.Slot{16, 18}, f.BlockSlots())
	})
	t.Run("blocks", func(t *testing.T) {
		for slot, want := range blocks {
			got, err := f.Block(primitives.Slot(slot))
			require.NoError(t, err)
			require.DeepEqual(t, want, got)
		}
	})
	t.Run("empty slot", func(t *testing.T) {
		got, err := f.Block(17)
		require.NoError(t, err)
		require.Equal(t, true, got == nil)
	})
	t.Run("slot before index", func(t *testing.T) {
		_, err := f.Block(15)
		require.ErrorIs(t, err, errInvalidFile)
	})
	t.Run("slot after index", func(t *testing.T) {
		_, err := f.Block(20)
		require.ErrorIs(t, err, errInvalidFile)
	})
}

func TestReadEraGenesis(t *testing.T) {
	out := record(typeVersion, nil)
	statePos := len(out)
	out = append(out, record(typeCompressedState, framed(t, []byte("genesis")))...)
	out = append(out, slotIndex(0, len(out), []int{statePos})...)
	f, err := Open(writeFile(t, out))
	require.NoError(t, err)
	defer func() { require.NoError(t, f.Close()) }()
	require.Equal(t, 0, len(f.BlockSlots()))
	st, err := f.State()
	require.NoError(t, err)
	require.DeepEqual(t, []byte("genesis"), st)
}

func TestReadEraEmptySlotAtFileStart(t *testing.T) {
	b := buildEra(t, 8, 2, map[uint64][]byte{8: []byte("b")}, []byte("s"))
	blockIndex := len(b) - 32 - (2*8 + 24)
	binary.LittleEndian.PutUint64(b[blockIndex+headerSize+8+8:], uint64(-int64(blockIndex)))
	f, err := Open(writeFile(t, b))
	require.NoError(t, err)
	defer func() { require.NoError(t, f.Close()) }()
	require.DeepEqual(t, []primitives.Slot{8}, f.BlockSlots())
}

func TestReadEraInvalid(t *testing.T) {
	good := buildEra(t, 8, 2, map[uint64][]byte{8: []byte("b"), 9: []byte("c")}, []byte("s"))
	stateIndex := len(good) - 32
	blockIndex := stateIndex - (2*8 + 24)
	mutate := func(f func(b []byte) []byte) []byte {
		return f(bytes.Clone(good))
	}
	putU64 := func(b []byte, at int, v uint64) []byte {
		binary.LittleEndian.PutUint64(b[at:], v)
		return b
	}
	cases := map[string][]byte{
		"empty":            {},
		"no version":       mutate(func(b []byte) []byte { b[0] = 0; return b }),
		"truncated":        good[:len(good)-1],
		"huge count":       mutate(func(b []byte) []byte { return putU64(b, len(b)-8, 1<<40) }),
		"count over limit": buildEra(t, 8, maxIndexCount+1, nil, []byte("s")),
		"zero count":       mutate(func(b []byte) []byte { return putU64(b, len(b)-8, 0) }),
		"state offset 0":   mutate(func(b []byte) []byte { return putU64(b, stateIndex+headerSize+8, 0) }),
		"state offset pos": mutate(func(b []byte) []byte { return putU64(b, stateIndex+headerSize+8, 8) }),
		"state offset far": mutate(func(b []byte) []byte { return putU64(b, stateIndex+headerSize+8, uint64(1)<<63) }),
		"block offset pos": mutate(func(b []byte) []byte { return putU64(b, blockIndex+headerSize+8, 3) }),
		"blocks reversed": mutate(func(b []byte) []byte {
			o := b[blockIndex+16 : blockIndex+24]
			p := bytes.Clone(b[blockIndex+24 : blockIndex+32])
			copy(b[blockIndex+24:], o)
			copy(b[blockIndex+16:], p)
			return b
		}),
		"block start slot":   mutate(func(b []byte) []byte { return putU64(b, blockIndex+headerSize, 7) }),
		"state index type":   mutate(func(b []byte) []byte { b[stateIndex] = 0x70; return b }),
		"block index count":  mutate(func(b []byte) []byte { return putU64(b, stateIndex-8, 3) }),
		"count wraps length": mutate(func(b []byte) []byte { return putU64(b, len(b)-8, 1<<61+1) }),
		"index length":       mutate(func(b []byte) []byte { b[stateIndex+2] = 16; return b }),
		"huge start slot": mutate(func(b []byte) []byte {
			putU64(b, blockIndex+headerSize, 1<<62+1)
			return putU64(b, stateIndex+headerSize, 1<<62+3)
		}),
		"block after state": func() []byte {
			out := record(typeVersion, nil)
			statePos := len(out)
			out = append(out, record(typeCompressedState, framed(t, []byte("s")))...)
			blockPos := len(out)
			out = append(out, record(typeCompressedBlock, framed(t, []byte("b")))...)
			out = append(out, slotIndex(8, len(out), []int{blockPos, -1})...)
			return append(out, slotIndex(10, len(out), []int{statePos})...)
		}(),
		"two state offsets": func() []byte {
			b := buildEra(t, 8, 2, map[uint64][]byte{8: []byte("b")}, []byte("s"))
			statePos := len(record(typeVersion, nil)) + len(record(typeCompressedBlock, framed(t, []byte("b"))))
			b = b[:len(b)-32]
			return append(b, slotIndex(10, len(b), []int{statePos, statePos})...)
		}(),
	}
	for name, b := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := Open(writeFile(t, b))
			require.ErrorIs(t, err, errInvalidFile)
		})
	}
}

func TestReadEraBadRecords(t *testing.T) {
	good := buildEra(t, 8, 2, map[uint64][]byte{8: []byte("b")}, []byte("s"))
	t.Run("record length past end", func(t *testing.T) {
		b := bytes.Clone(good)
		b[8+2] = 0xff
		b[8+3] = 0xff
		f, err := Open(writeFile(t, b))
		require.NoError(t, err)
		defer func() { require.NoError(t, f.Close()) }()
		_, err = f.Block(8)
		require.ErrorIs(t, err, errInvalidFile)
	})
	t.Run("nonzero reserved field", func(t *testing.T) {
		b := bytes.Clone(good)
		b[8+6] = 1
		f, err := Open(writeFile(t, b))
		require.NoError(t, err)
		defer func() { require.NoError(t, f.Close()) }()
		_, err = f.Block(8)
		require.ErrorIs(t, err, errInvalidFile)
	})
	t.Run("wrong record type", func(t *testing.T) {
		b := bytes.Clone(good)
		b[8] = 0x02
		f, err := Open(writeFile(t, b))
		require.NoError(t, err)
		defer func() { require.NoError(t, f.Close()) }()
		_, err = f.Block(8)
		require.ErrorIs(t, err, errInvalidFile)
	})
	t.Run("bad snappy", func(t *testing.T) {
		b := bytes.Clone(good)
		b[8+headerSize] ^= 0xff
		f, err := Open(writeFile(t, b))
		require.NoError(t, err)
		defer func() { require.NoError(t, f.Close()) }()
		_, err = f.Block(8)
		require.NotNil(t, err)
	})
}

func TestReadEraTooLarge(t *testing.T) {
	big := make([]byte, 1<<20)
	f, err := Open(writeFile(t, buildEra(t, 8, 1, map[uint64][]byte{8: big}, []byte("s"))))
	require.NoError(t, err)
	defer func() { require.NoError(t, f.Close()) }()
	_, err = f.readCompressed(f.blockOffsets[0], typeCompressedBlock, 1<<20-1)
	require.ErrorIs(t, err, errTooLarge)
	b, err := f.readCompressed(f.blockOffsets[0], typeCompressedBlock, 1<<20)
	require.NoError(t, err)
	require.Equal(t, 1<<20, len(b))
}

func FuzzOpen(f *testing.F) {
	f.Add(buildEra(f, 8, 2, map[uint64][]byte{8: []byte("b"), 9: []byte("c")}, []byte("s")))
	f.Fuzz(func(t *testing.T, b []byte) {
		e, err := Open(writeFile(t, b))
		if err != nil {
			return
		}
		defer func() { _ = e.Close() }()
		for _, s := range e.BlockSlots() {
			_, _ = e.Block(s)
		}
		_, _ = e.State()
	})
}
