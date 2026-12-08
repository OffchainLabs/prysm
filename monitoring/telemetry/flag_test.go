package telemetry

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/testing/require"
)

func TestParseFamilies_VoteProfiles(t *testing.T) {
	families, err := ParseFamilies("cl,cl-ptc,cl-attestation,cl-ptc")
	require.NoError(t, err)
	require.DeepEqual(t, []string{FamilyCL, FamilyCLPTC, FamilyCLAttestation}, families)
	_, err = ParseFamilies("cl-votes")
	require.ErrorContains(t, "unknown event family", err)
}

func TestFlagOccurrences(t *testing.T) {
	valued := func(name string) bool { return name != "verbose" }
	args := []string{"--telemetry-events=cl-ptc", "--telemetry-ptc-slots", "6,10", "-telemetry-ptc-slots=1", "--", "--telemetry-ptc-slots=2"}
	require.Equal(t, 1, FlagOccurrences(args, FlagName, valued))
	require.Equal(t, 2, FlagOccurrences(args, PTCSlotsFlagName, valued))
	require.Equal(t, 0, FlagOccurrences(args, AttestationSlotsFlagName, valued))
	// A flag name that another flag took as its value is not an occurrence.
	require.Equal(t, 0, FlagOccurrences([]string{"--jwt-id", "--telemetry-ptc-slots"}, PTCSlotsFlagName, valued))
	require.Equal(t, 1, FlagOccurrences([]string{"--verbose", "--telemetry-ptc-slots", "1"}, PTCSlotsFlagName, valued))
}

func TestParseSlotSampling(t *testing.T) {
	all := func(n uint64) []uint64 {
		positions := make([]uint64, n)
		for i := range positions {
			positions[i] = uint64(i)
		}
		return positions
	}
	tests := []struct {
		name          string
		occurrences   int
		value         string
		enabled       bool
		slotsPerEpoch uint64
		want          []uint64
		err           string
	}{
		{name: "profile off, no flag", slotsPerEpoch: 32},
		{name: "flag without its profile", occurrences: 1, value: "4", slotsPerEpoch: 32, err: "needs its profile"},
		{name: "repeated flag", occurrences: 2, value: "4", enabled: true, slotsPerEpoch: 32, err: "only once"},
		{name: "repeated flag without its profile", occurrences: 2, value: "4", slotsPerEpoch: 32, err: "only once"},
		{name: "every slot by default", enabled: true, slotsPerEpoch: 32, want: all(32)},
		{name: "every slot of a short epoch", enabled: true, slotsPerEpoch: 8, want: all(8)},
		{name: "longest epoch", enabled: true, slotsPerEpoch: 64, want: all(64)},
		{name: "epoch too long", enabled: true, slotsPerEpoch: 65, err: "1 to 64 slots"},
		{name: "empty epoch", enabled: true, slotsPerEpoch: 0, err: "1 to 64 slots"},
		{name: "sorted on the way out", occurrences: 1, value: "24,4,16,8", enabled: true, slotsPerEpoch: 32, want: []uint64{4, 8, 16, 24}},
		{name: "leading zeros", occurrences: 1, value: "007,0,00", enabled: true, slotsPerEpoch: 32, err: "more than once"},
		{name: "leading zeros kept apart", occurrences: 1, value: "007,00", enabled: true, slotsPerEpoch: 32, want: []uint64{0, 7}},
		{name: "last position", occurrences: 1, value: "63", enabled: true, slotsPerEpoch: 64, want: []uint64{63}},
		{name: "empty value", occurrences: 1, enabled: true, slotsPerEpoch: 32, err: "decimal slot positions"},
		{name: "empty item", occurrences: 1, value: "4,,8", enabled: true, slotsPerEpoch: 32, err: "decimal slot positions"},
		{name: "trailing comma", occurrences: 1, value: "4,", enabled: true, slotsPerEpoch: 32, err: "decimal slot positions"},
		{name: "whitespace", occurrences: 1, value: "4, 8", enabled: true, slotsPerEpoch: 32, err: "decimal slot positions"},
		{name: "sign", occurrences: 1, value: "+4", enabled: true, slotsPerEpoch: 32, err: "decimal slot positions"},
		{name: "negative", occurrences: 1, value: "-1", enabled: true, slotsPerEpoch: 32, err: "decimal slot positions"},
		{name: "not a number", occurrences: 1, value: "4,x", enabled: true, slotsPerEpoch: 32, err: "decimal slot positions"},
		{name: "non ASCII digit", occurrences: 1, value: "٤", enabled: true, slotsPerEpoch: 32, err: "decimal slot positions"},
		{name: "duplicate", occurrences: 1, value: "4,8,4", enabled: true, slotsPerEpoch: 32, err: "more than once"},
		{name: "duplicate behind zeros", occurrences: 1, value: "4,04", enabled: true, slotsPerEpoch: 32, err: "more than once"},
		{name: "epoch length", occurrences: 1, value: "32", enabled: true, slotsPerEpoch: 32, err: "outside 0 to 31"},
		{name: "position of a longer epoch", occurrences: 1, value: "8", enabled: true, slotsPerEpoch: 8, err: "outside 0 to 7"},
		{name: "overflowing number", occurrences: 1, value: "18446744073709551616", enabled: true, slotsPerEpoch: 32, err: "outside 0 to 31"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseSlotSampling(PTCSlotsFlagName, tt.occurrences, tt.value, tt.enabled, tt.slotsPerEpoch)
			if tt.err != "" {
				require.ErrorContains(t, tt.err, err)
				return
			}
			require.NoError(t, err)
			require.DeepEqual(t, tt.want, got)
		})
	}
}
