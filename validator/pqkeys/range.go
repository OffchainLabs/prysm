package pqkeys

import (
	"fmt"
	"math"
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
