package pubsub

import (
	"strings"
	"testing"
)

// The probe of a claim, marked, and its verdict on the claimant (seacast.md §4.6, R5). These
// fixtures read the package's behaviour through surfaces it had before R5 (the counters, the
// events, the router's handlers and the writer), so each one's distinction from the earlier rule
// shows as a failed assertion, not a missing symbol.

// r5FlaggedWant is the probe's WANT for root's index: the v4 WANT with the probe flag (0x02).
func r5FlaggedWant(root string, index uint32) string {
	b := []byte(encodeWantV2(root, index, false, 0))
	b[len(b)-2] |= 0x02
	return string(b)
}

// TestSeacastR5WireFlag is R5's mark on the wire: the v4 WANT's flags byte carries the probe bit
// beside standing, so a marked WANT is well formed and keeps its cell; a bit beyond the two is
// still malformed (the control). Under the earlier rule the probe bit was reserved: malformed.
func TestSeacastR5WireFlag(t *testing.T) {
	root := strings.Repeat("z", haveRootLen)
	w := r5FlaggedWant(root, 9)
	r, i, standing, hops, ok, malformed := decodeWantV2(w)
	if !ok || malformed || r != root || i != 9 || standing || hops != 0 {
		t.Fatalf("a marked WANT: ok %v malformed %v root ok %v index %d standing %v hops %d; want true, false, true, 9, false, 0",
			ok, malformed, r == root, i, standing, hops)
	}
	if w[len(w)-2]&0x02 == 0 {
		t.Fatal("the probe bit is not in the flags byte")
	}
	bad := []byte(w)
	bad[len(bad)-2] |= 0x04
	if _, _, _, _, ok, malformed := decodeWantV2(string(bad)); !ok || !malformed {
		t.Fatal("a reserved bit beyond standing and the probe is not malformed")
	}
}
