package telemetry

import (
	"strings"

	"github.com/pkg/errors"
)

const FlagName = "telemetry-events"

const (
	FamilyPQ = "pq"
	FamilyCL = "cl"
)

var registeredFamilies = map[string]bool{FamilyPQ: true, FamilyCL: true}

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

// The cli library keeps only the last value of a repeated flag, so the occurrences are counted from the arguments.
func FlagOccurrences(args []string) int {
	count := 0
	for _, arg := range args {
		if arg == "--" {
			break
		}
		name := strings.TrimLeft(arg, "-")
		if len(name) == len(arg) {
			continue
		}
		name, _, _ = strings.Cut(name, "=")
		if name == FlagName {
			count++
		}
	}
	return count
}
