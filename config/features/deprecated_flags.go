package features

import (
	"github.com/urfave/cli/v2"
)

// Deprecated flags list.
const deprecatedUsage = "DEPRECATED. DO NOT USE."

var (
	deprecatedEnableBuilderSSZ = &cli.BoolFlag{
		Name:    "enable-builder-ssz",
		Aliases: []string{"builder-ssz"},
		Usage:   deprecatedUsage,
		Hidden:  true,
	}
	deprecatedPartialDataColumns = &cli.BoolFlag{
		Name:   "partial-data-columns",
		Usage:  deprecatedUsage,
		Hidden: true,
	}
)

var upcomingDeprecation = []cli.Flag{
	enableHistoricalSpaceRepresentation,
}

var deprecatedBeaconFlags = []cli.Flag{
	deprecatedDisableLastEpochTargets,
	deprecatedEnableBuilderSSZ,
	deprecatedPartialDataColumns,
}
