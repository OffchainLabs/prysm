package segmentauth

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/container/segments"
	"github.com/OffchainLabs/prysm/v7/testing/require"
)

const testSlot = primitives.Slot(4096)

// groupFor segments a message and returns its descriptor, group id and hasher.
func groupFor(t *testing.T, msg []byte) (*segments.Descriptor, []byte, segments.Hasher) {
	t.Helper()
	h, err := segments.HasherByID(segments.HashSHA256)
	require.NoError(t, err)
	d, _, err := segments.Commit(msg, 64, h)
	require.NoError(t, err)
	return d, d.GroupID(h), h
}

func fixedSlot(s primitives.Slot) CurrentSlot { return func() primitives.Slot { return s } }

// TestAuthenticateIsMembership is the whole scheme: a group is authentic when the chain
// committed to it, and the sender asserts nothing.
func TestAuthenticateIsMembership(t *testing.T) {
	d, id, _ := groupFor(t, make([]byte, 500))
	other, otherID, _ := groupFor(t, make([]byte, 700))
	require.Equal(t, false, string(id) == string(otherID))

	committed := func(g []byte) bool { return string(g) == string(id) }

	t.Run("a committed group authenticates", func(t *testing.T) {
		require.NoError(t, New(committed).AuthenticateDescriptor(d, id))
	})

	t.Run("an uncommitted group does not", func(t *testing.T) {
		require.ErrorIs(t, New(committed).AuthenticateDescriptor(other, otherID), ErrNotCommitted)
	})

	t.Run("an empty commitment set admits nothing", func(t *testing.T) {
		err := New(func([]byte) bool { return false }).AuthenticateDescriptor(d, id)
		require.ErrorIs(t, err, ErrNotCommitted)
	})
}

// TestFirstSeenAdmitsTwoGroupsPerSlot covers the interim authority's only guarantee, and the
// property that makes it safe to run at all: the key is our own clock, so a peer cannot
// choose it, flood it, or grow the table.
func TestFirstSeenAdmitsTwoGroupsPerSlot(t *testing.T) {
	d1, id1, _ := groupFor(t, make([]byte, 500))
	d2, id2, _ := groupFor(t, make([]byte, 700))
	d3, id3, _ := groupFor(t, make([]byte, 900))

	t.Run("the first group is admitted and repeats are idempotent", func(t *testing.T) {
		f := NewFirstSeen(fixedSlot(testSlot))
		require.NoError(t, f.AuthenticateDescriptor(d1, id1))
		require.NoError(t, f.AuthenticateDescriptor(d1, id1))
		require.Equal(t, 1, f.Len())
	})

	t.Run("a second group in the same slot is admitted, a third refused", func(t *testing.T) {
		f := NewFirstSeen(fixedSlot(testSlot))
		require.NoError(t, f.AuthenticateDescriptor(d1, id1))
		require.NoError(t, f.AuthenticateDescriptor(d2, id2))
		require.NoError(t, f.AuthenticateDescriptor(d2, id2))
		require.ErrorIs(t, f.AuthenticateDescriptor(d3, id3), ErrFirstSeenConflict)
		require.NoError(t, f.AuthenticateDescriptor(d1, id1), "a refusal must not displace an admitted group")
		require.Equal(t, 1, f.Len())
	})

	t.Run("a peer cannot grow the table however much it sends", func(t *testing.T) {
		// The per-root scheme this replaced took its key from the wire, so a peer opened an
		// entry per root it named. Keyed on our clock, 5000 distinct groups hold one entry.
		f := NewFirstSeen(fixedSlot(testSlot))
		for i := 0; i < 5000; i++ {
			d, id, _ := groupFor(t, []byte{byte(i), byte(i >> 8)})
			_ = f.AuthenticateDescriptor(d, id)
		}
		require.Equal(t, 1, f.Len())
	})

	t.Run("the table stays bounded as slots advance", func(t *testing.T) {
		current := testSlot
		f := NewFirstSeen(func() primitives.Slot { return current })
		for i := 0; i < 50; i++ {
			current = testSlot + primitives.Slot(i)
			d, id, _ := groupFor(t, []byte{byte(i)})
			require.NoError(t, f.AuthenticateDescriptor(d, id))
			require.Equal(t, true, f.Len() <= int(SlotRetention)+1,
				"at most SlotRetention+1 slots should be retained")
		}
	})

	t.Run("a new slot is a fresh decision", func(t *testing.T) {
		current := testSlot
		f := NewFirstSeen(func() primitives.Slot { return current })
		require.NoError(t, f.AuthenticateDescriptor(d1, id1))
		require.NoError(t, f.AuthenticateDescriptor(d2, id2))
		require.ErrorIs(t, f.AuthenticateDescriptor(d3, id3), ErrFirstSeenConflict)
		current = testSlot + 1
		require.NoError(t, f.AuthenticateDescriptor(d3, id3))
	})
}

// The aggregates' admission, as pq-silver f06eaec1c2 admits groups (host.rs:74-112): the
// first 64 groups of a wall slot are admitted and the 65th is refused (ErrFirstSeenConflict, which
// a validator maps to Ignore: no fault of the sender), and our own group is admitted whatever the
// slot holds (Admit). A group admitted in a slot is found in every retained slot, as Silver's
// slot_of finds it in its ring, so a group admitted in slot s and met again in s+1 is admitted there
// without taking a place, even with all of s+1's places taken. Today's NewFirstSeen looks in the
// current slot only, and refuses it there: the control.
func TestFirstSeenNAdmitsPerSlotAndAcrossSlots(t *testing.T) {
	var ds []*segments.Descriptor
	var ids [][]byte
	for i := range 200 {
		d, id, _ := groupFor(t, []byte{byte(i), byte(i >> 8), 0xA7})
		ds, ids = append(ds, d), append(ids, id)
	}
	auth := func(f *FirstSeenAuthenticator, i int) error { return f.AuthenticateDescriptor(ds[i], ids[i]) }

	t.Run("the 65th new group of a slot is refused, our own 65th admitted", func(t *testing.T) {
		f := NewFirstSeenN(fixedSlot(testSlot), 64)
		for i := range 64 {
			require.NoError(t, auth(f, i), "group %d", i)
		}
		require.ErrorIs(t, auth(f, 64), ErrFirstSeenConflict)
		f.Admit(ids[65])
		require.NoError(t, auth(f, 65), "our own group, admitted beyond the slot's places")
		require.NoError(t, auth(f, 0), "an admitted group again")
		require.ErrorIs(t, auth(f, 64), ErrFirstSeenConflict, "the refused group again")
	})

	t.Run("a group admitted in slot s is admitted in s+1 without a place", func(t *testing.T) {
		current := testSlot
		f := NewFirstSeenN(func() primitives.Slot { return current }, 64)
		require.NoError(t, auth(f, 0))
		current = testSlot + 1
		for i := 1; i <= 64; i++ {
			require.NoError(t, auth(f, i), "group %d", i)
		}
		require.NoError(t, auth(f, 0), "the group of slot s, met again in s+1")
		require.ErrorIs(t, auth(f, 65), ErrFirstSeenConflict)

		current = testSlot
		today := NewFirstSeen(func() primitives.Slot { return current })
		require.NoError(t, today.AuthenticateDescriptor(ds[0], ids[0]))
		current = testSlot + 1
		require.NoError(t, today.AuthenticateDescriptor(ds[1], ids[1]))
		require.NoError(t, today.AuthenticateDescriptor(ds[2], ids[2]))
		require.ErrorIs(t, today.AuthenticateDescriptor(ds[0], ids[0]), ErrFirstSeenConflict,
			"today's NewFirstSeen looks in the current slot only")
	})

	t.Run("a group past the retained slots takes a place again", func(t *testing.T) {
		current := testSlot
		f := NewFirstSeenN(func() primitives.Slot { return current }, 64)
		require.NoError(t, auth(f, 0))
		current = testSlot + SlotRetention
		for i := 1; i <= 64; i++ {
			require.NoError(t, auth(f, i))
		}
		require.NoError(t, auth(f, 0), "slot s is still retained at s+SlotRetention")
		current = testSlot + SlotRetention + 1
		for i := 100; i < 164; i++ {
			require.NoError(t, auth(f, i))
		}
		require.ErrorIs(t, auth(f, 0), ErrFirstSeenConflict, "slot s is no longer retained")
	})

	t.Run("the table stays bounded as slots advance", func(t *testing.T) {
		current := testSlot
		f := NewFirstSeenN(func() primitives.Slot { return current }, 64)
		for s := range 20 {
			current = testSlot + primitives.Slot(s)
			for i := range 100 {
				_ = auth(f, (s*7+i)%len(ds))
			}
			require.Equal(t, true, f.Len() <= int(SlotRetention)+1, "at most SlotRetention+1 slots retained")
		}
	})
}

// TestEndToEndWithReassembler drives the receive path: wire bytes in, authenticated group out,
// original message rebuilt.
func TestEndToEndWithReassembler(t *testing.T) {
	msg := make([]byte, 1000)
	for i := range msg {
		msg[i] = byte(i * 7)
	}
	_, groupID, h := groupFor(t, msg)

	built, err := segments.BuildSegmentMessages(msg, 64, h)
	require.NoError(t, err)
	require.NoError(t, segments.WithContext(built, h, 3, make([]byte, 32)))

	auth := New(func(g []byte) bool { return string(g) == string(groupID) })
	r, err := segments.NewReassembler(segments.ReassemblerConfig{Auth: auth})
	require.NoError(t, err)

	var out []byte
	for _, m := range built {
		pb, err := m.ToProto()
		require.NoError(t, err)
		decoded, hasher, err := segments.FromProto(pb)
		require.NoError(t, err)
		got, err := r.Add(hasher, decoded)
		require.NoError(t, err)
		if got != nil {
			out = got
		}
	}
	require.DeepEqual(t, msg, out)

	t.Run("an uncommitted group is not admitted", func(t *testing.T) {
		r2, err := segments.NewReassembler(segments.ReassemblerConfig{Auth: auth})
		require.NoError(t, err)
		stray, err := segments.BuildSegmentMessages(append(append([]byte{}, msg...), 0xff), 64, h)
		require.NoError(t, err)
		_, err = r2.Add(h, stray[0])
		require.ErrorIs(t, err, segments.ErrUnauthenticatedDescriptor)
	})
}
