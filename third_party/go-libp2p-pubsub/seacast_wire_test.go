package pubsub

import (
	"slices"
	"strings"
	"testing"

	core "github.com/cskiraly/seacast-go"
	"github.com/libp2p/go-libp2p/core/peer"
)

// TestSeacastWireCodec is the v4 codec's contract: the holding's and the WANT's layouts round
// trip, the WANT is 43 bytes, a reserved bit, a wrong length, hops over the bound and a bitmap
// over the cap are malformed, and an unknown version of either magic is recognised as a pseudo id.
func TestSeacastWireCodec(t *testing.T) {
	root := strings.Repeat("r", haveRootLen)
	var bits haveBits
	bits.Set(0)
	bits.Set(5)
	bits.Set(31)
	h := encodeHaveV2(root, &bits, true, false)
	if len(h) != seacastHaveHeadLen+4 {
		t.Fatalf("holding length %d, want header %d + 4 bitmap bytes", len(h), seacastHaveHeadLen)
	}
	r, ca, co, enc, ok, mal := decodeHaveV2(h)
	if !ok || mal || r != root || !ca || co || len(enc) != 4 || enc[0] != 0b100001 || enc[3] != 0x80 {
		t.Fatalf("holding round trip: ok %v mal %v claimAll %v complete %v enc %x", ok, mal, ca, co, enc)
	}
	if _, _, _, _, ok, _ := decodeHaveV2(encodeHave(root, &bits)); ok {
		t.Fatalf("a v1 holding decoded as v4")
	}
	bad := []byte(h)
	bad[haveHeaderLen] |= 0x80 // a reserved flag bit
	if _, _, _, _, ok, mal := decodeHaveV2(string(bad)); !ok || !mal {
		t.Fatalf("a reserved flag bit not malformed")
	}
	over := h + strings.Repeat("\x01", haveMaxBytes)
	if _, _, _, _, ok, mal := decodeHaveV2(over); !ok || !mal {
		t.Fatalf("a bitmap over the cap not malformed")
	}

	w := encodeWantV2(root, 0x01020304, true, 1)
	if len(w) != seacastWantLen || seacastWantLen != 43 {
		t.Fatalf("WANT length %d, want 43", len(w))
	}
	r, idx, standing, hops, ok, mal := decodeWantV2(w)
	if !ok || mal || r != root || idx != 0x01020304 || !standing || hops != 1 {
		t.Fatalf("WANT round trip: ok %v mal %v root eq %v idx %x standing %v hops %d", ok, mal, r == root, idx, standing, hops)
	}
	if _, _, _, _, ok, _ := decodeWantV2(encodeWant(root, 7)); ok {
		t.Fatalf("a v1 WANT decoded as v4")
	}
	if _, _, _, _, ok, mal := decodeWantV2(w[:len(w)-1]); !ok || !mal {
		t.Fatalf("a short WANT not malformed")
	}
	if _, _, _, _, ok, mal := decodeWantV2(encodeWantV2(root, 1, false, seacastMaxHops+1)); !ok || !mal {
		t.Fatalf("hops over the bound not malformed")
	}
	badW := []byte(w)
	badW[len(w)-2] |= 0x04 // 0x01 standing, 0x02 the probe; 0x04 is reserved
	if _, _, _, _, ok, mal := decodeWantV2(string(badW)); !ok || !mal {
		t.Fatalf("a reserved WANT flag not malformed")
	}
	for _, mid := range []string{haveMagic + "\x09" + root, wantMagic + "\x07" + root, haveMagic + "\x03" + root} { // v3, the claim, is an unknown version
		if !seacastPseudoUnknown(mid) {
			t.Fatalf("an unknown version not recognised as a pseudo id: %q", mid[:5])
		}
	}
	for _, mid := range []string{h, w, encodeHave(root, &bits), encodeWant(root, 1), "an ordinary id"} {
		if seacastPseudoUnknown(mid) {
			t.Fatalf("a known id taken for an unknown version")
		}
	}
	if r, ok := seacastHaveRoot(h); !ok || r != root {
		t.Fatalf("the coalescer's root of a v4 holding")
	}
}

// TestWantIndexLittleEndian is the WANT's index on the wire, from the spec's layouts built by hand:
// the v4 WANT is "WANT" ‖ 0x04 ‖ the group (32) ‖ the index (4) ‖ flags (1) ‖ hops (1), and "The
// index is a little-endian uint32" (seacast-bindings.md, the extra fields); the v1 WANT is
// seacast-lite.md §2's WantIndex, "WANT" ‖ 0x01 ‖ the group ‖ the index, whose "index [is] a uint32 in
// little-endian byte order". Both encoders write it so, and both decoders read it back; each of the
// four is checked on its own.
func TestWantIndexLittleEndian(t *testing.T) {
	root := strings.Repeat("r", haveRootLen)
	index := []byte{0x04, 0x03, 0x02, 0x01}                        // 0x01020304, least significant byte first
	v4 := "WANT" + "\x04" + root + string(index) + "\x01" + "\x02" // standing, two hops
	v1 := "WANT" + "\x01" + root + string(index)

	if got := encodeWantV2(root, 0x01020304, true, 2); got != v4 {
		t.Errorf("v4 WANT encoded\n got %x\nwant %x", got, v4)
	}
	if r, idx, standing, hops, ok, mal := decodeWantV2(v4); !ok || mal || r != root || idx != 0x01020304 || !standing || hops != 2 {
		t.Errorf("v4 WANT decoded: ok %v mal %v root eq %v idx %#x standing %v hops %d", ok, mal, r == root, idx, standing, hops)
	}
	if got := encodeWant(root, 0x01020304); got != v1 {
		t.Errorf("v1 WANT encoded\n got %x\nwant %x", got, v1)
	}
	if r, idx, ok := decodeWant(v1); !ok || r != root || idx != 0x01020304 {
		t.Errorf("v1 WANT decoded: ok %v root eq %v idx %#x", ok, r == root, idx)
	}
}

// TestSeacastWireCore is the codec between today's strings and the core's messages: a payload
// group's root is GroupId(0, root, 0); a holding of either version and an offer read as the core's
// messages and, written back, give the strings today's encoders write; a v4 WANT with each flag and
// with hops, and a v1 WANT, read as the core's WANT with their fields; what the binding ignores reads
// as malformed; an ordinary id is no message.
func TestSeacastWireCore(t *testing.T) {
	root := strings.Repeat("k", haveRootLen)
	g, ok := seacastGroupID(root)
	if !ok || string(g) != "\x00"+root+"\x00\x00" {
		t.Fatalf("the payload's GroupId(0, root, 0): %q", g)
	}
	if back, ok := seacastRootOf(g); !ok || back != root {
		t.Fatalf("the root back from the GroupID")
	}
	var key [32]byte
	if _, ok := seacastRootOf(core.NewGroupID(core.TypeColumn, key, 3)); ok {
		t.Fatalf("a column's group mapped: the strings for cell groups are open (bindings §4)")
	}
	var bits haveBits
	bits.Set(0)
	bits.Set(5)
	bits.Set(17)

	// Holdings, version 4, every flag pair: read, then written back byte for byte.
	for _, f := range []struct{ claimAll, complete bool }{{false, false}, {true, false}, {false, true}, {true, true}} {
		mid := encodeHaveV2(root, &bits, f.claimAll, f.complete)
		h, ok, mal := seacastHaveOf(mid, false)
		if !ok || mal || h.Group != g || h.Offer || h.ClaimAll != f.claimAll || h.Complete != f.complete ||
			!slices.Equal(h.Bits.Indices(), []uint32{0, 5, 17}) {
			t.Fatalf("v4 holding %+v read as %+v (ok %v, malformed %v)", f, h, ok, mal)
		}
		if back, ok := seacastHaveID(h); !ok || back != mid {
			t.Fatalf("v4 holding %+v written back as %q, want %q", f, back, mid)
		}
	}
	// A holding of version 1 reads as a holding without flags; the codec writes holdings as
	// version 4 (seacastEncodeHave on the path's roots), so it comes back as that.
	v1 := encodeHave(root, &bits)
	h, ok, mal := seacastHaveOf(v1, false)
	if !ok || mal || h.Offer || h.ClaimAll || h.Complete || !slices.Equal(h.Bits.Indices(), []uint32{0, 5, 17}) {
		t.Fatalf("v1 holding read as %+v", h)
	}
	if back, _ := seacastHaveID(h); back != encodeHaveV2(root, &bits, false, false) {
		t.Fatalf("v1 holding not written back as v4 without flags")
	}
	// An offer: version 1 in an IHAVE, both ways.
	o, ok, mal := seacastHaveOf(v1, true)
	if !ok || mal || !o.Offer || o.Group != g {
		t.Fatalf("v1 offer read as %+v", o)
	}
	if back, ok := seacastHaveID(o); !ok || back != v1 {
		t.Fatalf("offer written back as %q, want today's v1", back)
	}
	if _, ok := seacastHaveID(core.Have{Group: g, Bits: core.Bits{1}, Offer: true, ClaimAll: true}); ok {
		t.Fatalf("an offer with a holding's flag written")
	}
	// What the binding ignores: a v4 holding in an IHAVE, a reserved flag bit, an unknown version.
	badFlag := []byte(encodeHaveV2(root, &bits, false, false))
	badFlag[haveHeaderLen] |= 0x04
	for _, c := range []struct {
		mid   string
		offer bool
	}{{encodeHaveV2(root, &bits, true, false), true}, {string(badFlag), false}, {haveMagic + "\x03" + root, false}} {
		if _, ok, mal := seacastHaveOf(c.mid, c.offer); !ok || !mal {
			t.Fatalf("an entry the binding ignores read as a message: %q (offer %v)", c.mid[:5], c.offer)
		}
	}
	if _, ok, _ := seacastHaveOf(encodeHave(root, &bits)+strings.Repeat("\xff", haveMaxBytes), false); ok {
		t.Fatalf("a v1 holding over the cap read as a HAVE, not as the opaque id the binding reads")
	}
	if _, ok, _ := seacastHaveOf("an ordinary id", false); ok {
		t.Fatalf("an ordinary id read as a HAVE")
	}
	if _, ok, _ := seacastHaveOf(wantMagic+"\x07"+root, false); ok {
		t.Fatalf("a WANT of an unknown version read as a HAVE")
	}

	// WANTs, version 4: each flag, and hops.
	for _, c := range []struct {
		mid             string
		standing, probe bool
		hops            uint8
	}{
		{encodeWantV2(root, 9, false, 0), false, false, 0},
		{encodeWantV2(root, 9, true, 0), true, false, 0},
		{encodeWantV2(root, 9, true, 2), true, false, 2},
		{encodeWantV2Probe(root, 9), false, true, 0},
	} {
		w, ok, mal := seacastWantOf(c.mid)
		if !ok || mal || w.Group != g || !slices.Equal(w.Bits.Indices(), []uint32{9}) ||
			w.Standing != c.standing || w.Probe != c.probe || w.Hops != c.hops {
			t.Fatalf("v4 WANT (standing %v, probe %v, hops %d) read as %+v", c.standing, c.probe, c.hops, w)
		}
	}
	// Version 1, the plain ask by index, reads as a WANT without fields.
	if w, ok, mal := seacastWantOf(encodeWant(root, 7)); !ok || mal || w.Standing || w.Probe || w.Hops != 0 ||
		!slices.Equal(w.Bits.Indices(), []uint32{7}) {
		t.Fatalf("v1 WANT read as %+v", w)
	}
	badW := []byte(encodeWantV2(root, 1, false, 0))
	badW[len(badW)-2] |= 0x04
	for _, mid := range []string{string(badW), encodeWantV2(root, 1, false, seacastMaxHops+1), wantMagic + "\x07" + root,
		encodeWantV2(root, core.MaxHaveBytes*8, false, 0), encodeWant(root, 1<<31)} {
		if _, ok, mal := seacastWantOf(mid); !ok || !mal {
			t.Fatalf("a WANT the binding ignores read as a message: %x", mid)
		}
	}
	if _, ok, _ := seacastWantOf(encodeWant(root, 7) + "x"); ok {
		t.Fatalf("a v1 WANT of the wrong length read as a WANT, not as the opaque id the binding reads")
	}
	if _, ok, _ := seacastWantOf(haveMagic + "\x09" + root); ok {
		t.Fatalf("a HAVE of an unknown version read as a WANT")
	}
}

// TestSeacastHoldingPaddingTrimmed: a v1 holding padded with trailing zero bytes is kept as its
// bits alone. The peer's entry and the writer's copy of it grow no further than its
// highest index, as for the same holding unpadded.
func TestSeacastHoldingPaddingTrimmed(t *testing.T) {
	root1 := strings.Repeat("a", haveRootLen)
	p := peer.ID("p")
	gs := testHaveRouter()
	gs.have.cancel = true // a writer with the HAVE rules: the queue haveQueue sets up
	q := newRpcQueue(8)
	gs.p = &PubSub{peers: map[peer.ID]*rpcQueue{p: q}}
	var b3 haveBits
	b3.Set(3)
	pad := strings.Repeat("\x00", 1000)
	if !gs.haveAbsorb(p, encodeHave(root1, &b3)+pad) {
		t.Fatal("a padded holding was not handled")
	}
	for _, root := range []string{root1} {
		e := gs.have.peers.Of(p, seacastGID(root))
		if e == nil || len(e.Bits) != 1 || !slices.Equal(e.Bits.Indices(), []uint32{3}) {
			if e == nil {
				t.Fatalf("no entry of %q for the peer", root[:1])
			}
			t.Fatalf("the peer's entry of %q: indices %v in %d bytes; want index 3 in one byte", root[:1], e.Bits.Indices(), len(e.Bits))
		}
		q.queueMu.Lock()
		theirs := q.have.theirs[root]
		q.queueMu.Unlock()
		if theirs == nil || len(*theirs) != 1 || !theirs.Has(3) {
			if theirs == nil {
				t.Fatalf("no writer's copy of %q", root[:1])
			}
			t.Fatalf("the writer's copy of %q: indices %v in %d bytes; want index 3 in one byte", root[:1], theirs.Indices(), len(*theirs))
		}
	}
}
