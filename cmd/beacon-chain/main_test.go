package main

import (
	"flag"
	runtimeDebug "runtime/debug"
	"testing"

	"github.com/OffchainLabs/prysm/v7/cmd/beacon-chain/flags"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/urfave/cli/v2"
)

func TestApplyGCPercent(t *testing.T) {
	const initial = 123 // Neither the default of the flag nor a value set by a case.

	for _, tt := range []struct {
		name string
		args []string
		gogc string
		want int
	}{
		{name: "default", want: 50},
		{name: "explicit flag", args: []string{"--gc-percent=80"}, want: 80},
		{name: "GOGC wins over the default", gogc: "100", want: initial},
		{name: "explicit flag wins over GOGC", args: []string{"--gc-percent=80"}, gogc: "100", want: 80},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv(gogcEnv, tt.gogc)
			previous := runtimeDebug.SetGCPercent(initial)
			defer runtimeDebug.SetGCPercent(previous)

			set := flag.NewFlagSet("test", flag.ContinueOnError)
			require.NoError(t, flags.SetGCPercent.Apply(set))
			require.NoError(t, set.Parse(tt.args))
			applyGCPercent(cli.NewContext(&cli.App{}, set, nil))

			require.Equal(t, tt.want, runtimeDebug.SetGCPercent(initial))
		})
	}
}
