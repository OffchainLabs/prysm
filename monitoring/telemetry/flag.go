package telemetry

import (
	"slices"
	"strconv"
	"strings"

	"github.com/pkg/errors"
)

const (
	FlagName                 = "telemetry-events"
	PTCSlotsFlagName         = "telemetry-ptc-slots"
	AttestationSlotsFlagName = "telemetry-attestation-slots"
)

const (
	FamilyPQ            = "pq"
	FamilyCL            = "cl"
	FamilyCLPTC         = "cl-ptc"
	FamilyCLAttestation = "cl-attestation"

	maxSlotsPerEpoch = 64
)

var registeredFamilies = map[string]bool{FamilyPQ: true, FamilyCL: true, FamilyCLPTC: true, FamilyCLAttestation: true}

// pq.validation_batch is left out, this node verifies every aggregate by its own call.
var familyEvents = map[string][]string{
	FamilyPQ: {
		"pq.context",
		"pq.aggregate_received",
		"pq.aggregate_processed",
		"pq.aggregate_publication",
		"pq.operation_admitted",
		"pq.operation_completed",
		"pq.duty_scheduled",
		"pq.duty_completed",
		"pq.aggregate_traffic",
	},
	FamilyCL: {
		"eth.cl.context",
		"eth.cl.object_publication",
		"eth.cl.object_received",
		"eth.cl.object_processed",
		"eth.cl.object_stage",
	},
	FamilyCLPTC: {
		"eth.cl.context",
		"eth.cl.object_publication",
		"eth.cl.object_received",
	},
	FamilyCLAttestation: {
		"eth.cl.context",
		"eth.cl.object_publication",
		"eth.cl.object_received",
		"eth.cl.attestation_subscription",
	},
}

func ParseFamilies(value string) ([]string, error) {
	if value == "" {
		return nil, errors.Errorf("--%s must name at least one event family", FlagName)
	}
	seen := make(map[string]bool)
	var families []string
	for _, item := range strings.Split(value, ",") {
		if item == "" {
			return nil, errors.Errorf("--%s has an empty item in %q", FlagName, value)
		}
		if !registeredFamilies[item] {
			return nil, errors.Errorf("--%s has an unknown event family %q", FlagName, item)
		}
		if !seen[item] {
			seen[item] = true
			families = append(families, item)
		}
	}
	return families, nil
}

// The cli library keeps only the last value of a repeated flag, so the occurrences are counted from the arguments, skipping what a valued flag consumed.
func FlagOccurrences(args []string, flag string, valued func(name string) bool) int {
	count := 0
	for i := 0; i < len(args); i++ {
		if args[i] == "--" {
			break
		}
		name := strings.TrimLeft(args[i], "-")
		if len(name) == len(args[i]) {
			continue
		}
		name, _, inline := strings.Cut(name, "=")
		if name == flag {
			count++
		}
		if !inline && valued(name) {
			i++
		}
	}
	return count
}

// Mirrors parse_slot_sampling of the contract's reference, a profile without its flag measures every slot.
func ParseSlotSampling(flag string, occurrences int, value string, enabled bool, slotsPerEpoch uint64) ([]uint64, error) {
	if occurrences > 1 {
		return nil, errors.Errorf("--%s may be given only once", flag)
	}
	if !enabled {
		if occurrences > 0 {
			return nil, errors.Errorf("--%s needs its profile in --%s", flag, FlagName)
		}
		return nil, nil
	}
	if slotsPerEpoch < 1 || slotsPerEpoch > maxSlotsPerEpoch {
		return nil, errors.Errorf("vote slot sampling supports 1 to %d slots per epoch, the network has %d", maxSlotsPerEpoch, slotsPerEpoch)
	}
	positions := make([]uint64, 0, slotsPerEpoch)
	if occurrences == 0 {
		for i := range slotsPerEpoch {
			positions = append(positions, i)
		}
		return positions, nil
	}
	seen := make(map[uint64]bool)
	for item := range strings.SplitSeq(value, ",") {
		if item == "" || strings.Trim(item, "0123456789") != "" {
			return nil, errors.Errorf("--%s takes decimal slot positions separated by commas, got %q", flag, value)
		}
		digits := strings.TrimLeft(item, "0")
		// Two digits hold every supported position, a longer number is out of range before it can overflow.
		position, err := strconv.ParseUint("0"+digits, 10, 64)
		if len(digits) > 2 || err != nil || position >= slotsPerEpoch {
			return nil, errors.Errorf("--%s has position %s outside 0 to %d", flag, item, slotsPerEpoch-1)
		}
		if seen[position] {
			return nil, errors.Errorf("--%s names position %d more than once", flag, position)
		}
		seen[position] = true
		positions = append(positions, position)
	}
	slices.Sort(positions)
	return positions, nil
}
