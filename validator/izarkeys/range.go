package izarkeys

import (
	"fmt"
	"math"
	"math/bits"
	"strconv"
	"strings"
)

// Range is an inclusive range of XMSS leaves, VRF slots or accounts.
type Range struct {
	First uint32
	Last  uint32
}

var FullRange = Range{First: 0, Last: math.MaxUint32}

// ParseRange reads "first:last" or "full", the format of the genesis tool.
func ParseRange(s string) (Range, error) {
	if strings.EqualFold(strings.TrimSpace(s), "full") {
		return FullRange, nil
	}
	first, last, ok := strings.Cut(s, ":")
	if !ok {
		return Range{}, fmt.Errorf("bad range %q, want first:last or full", s)
	}
	lo, err := strconv.ParseUint(strings.TrimSpace(first), 10, 32)
	if err != nil {
		return Range{}, fmt.Errorf("bad range %q: %w", s, err)
	}
	hi, err := strconv.ParseUint(strings.TrimSpace(last), 10, 32)
	if err != nil {
		return Range{}, fmt.Errorf("bad range %q: %w", s, err)
	}
	if hi < lo {
		return Range{}, fmt.Errorf("bad range %q, last is before first", s)
	}
	return Range{First: uint32(lo), Last: uint32(hi)}, nil
}

func (r Range) String() string {
	if r == FullRange {
		return "full"
	}
	return fmt.Sprintf("%d:%d", r.First, r.Last)
}

// lifetimeRange is the range of a tree of log lifetime `b`, indices 0 to 2^b-1.
func lifetimeRange(b uint32) Range {
	return Range{Last: uint32(uint64(1)<<b - 1)} // #nosec G115 -- b is at most 32.
}

// eth-xmss-vrf builds leanXMSS keys over 0 to 2^b-1 only.
func (r Range) logLifetime() (uint32, error) {
	size := uint64(r.Last) + 1
	if r.First != 0 || size&(size-1) != 0 {
		return 0, fmt.Errorf("range %s is not 0 to 2^b-1", r)
	}
	return uint32(bits.TrailingZeros64(size)), nil // #nosec G115 -- At most 32.
}
