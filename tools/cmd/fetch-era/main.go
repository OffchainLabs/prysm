package main

import (
	"flag"
	"os"

	"github.com/OffchainLabs/prysm/v7/build/externaldata"
	"github.com/sirupsen/logrus"
)

func main() {
	var o externaldata.EraOptions
	flag.StringVar(&o.Era, "era", os.Getenv("ERA"), "start era N, digits only; random when empty (default $ERA)")
	flag.Int64Var(&o.Count, "count", 1, "number K of consecutive eras after the start era, 1 to 16")
	flag.StringVar(&o.Fork, "fork", "any", "fork for a random start: phase0, altair, bellatrix, capella, deneb, electra, fulu or any")
	flag.BoolVar(&o.Boundary, "boundary", false, "pick the start era whose last step crosses into the fork after -fork")
	flag.StringVar(&o.Dir, "dir", "", "directory for the era files (default <module root>/third_party/testdata/era)")
	flag.Parse()
	if flag.NArg() > 0 {
		logrus.Fatalf("Unexpected arguments: %v", flag.Args())
	}

	logrus.Info("Fetching mainnet era files")

	if err := externaldata.FetchEras(o); err != nil {
		logrus.WithError(err).Fatal("Failed to fetch era files")
	}

	logrus.Info("Era files ready")
}
