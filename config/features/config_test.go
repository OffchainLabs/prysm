package features

import (
	"flag"
	"testing"
	"time"

	validatorflags "github.com/OffchainLabs/prysm/v7/cmd/validator/flags"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/testing/assert"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/sirupsen/logrus/hooks/test"
	"github.com/urfave/cli/v2"
)

func TestInitFeatureConfig(t *testing.T) {
	defer Init(&Flags{})
	cfg := &Flags{
		EnableDoppelGanger: true,
	}
	Init(cfg)
	c := Get()
	assert.Equal(t, true, c.EnableDoppelGanger)
}

func TestInitWithReset(t *testing.T) {
	defer Init(&Flags{})
	Init(&Flags{
		EnableDoppelGanger: true,
	})
	assert.Equal(t, true, Get().EnableDoppelGanger)

	// Overwrite previously set value (value that didn't come by default).
	resetCfg := InitWithReset(&Flags{
		EnableDoppelGanger: false,
	})
	assert.Equal(t, false, Get().EnableDoppelGanger)

	// Reset must get to previously set configuration (not to default config values).
	resetCfg()
	assert.Equal(t, true, Get().EnableDoppelGanger)
}

func TestConfigureValidator_RESTApiEnabledByEndpoint(t *testing.T) {
	defer Init(&Flags{})
	app := cli.App{}

	// Explicitly setting the REST endpoint implies the REST API is enabled,
	// even without --enable-beacon-rest-api.
	set := flag.NewFlagSet("test", 0)
	set.String(validatorflags.BeaconRESTApiProviderFlag.Name, "", "test")
	require.NoError(t, set.Set(validatorflags.BeaconRESTApiProviderFlag.Name, "http://127.0.0.1:3500"))
	context := cli.NewContext(&app, set, nil)
	require.NoError(t, ConfigureValidator(context))
	assert.Equal(t, true, Get().EnableBeaconRESTApi)

	// Not setting the endpoint or the enable flag leaves REST disabled.
	set = flag.NewFlagSet("test", 0)
	set.String(validatorflags.BeaconRESTApiProviderFlag.Name, "http://127.0.0.1:3500", "test")
	context = cli.NewContext(&app, set, nil)
	require.NoError(t, ConfigureValidator(context))
	assert.Equal(t, false, Get().EnableBeaconRESTApi)
}

func TestConfigureBeaconConfig(t *testing.T) {
	app := cli.App{}
	set := flag.NewFlagSet("test", 0)
	set.Bool(saveInvalidBlockTempFlag.Name, true, "test")
	context := cli.NewContext(&app, set, nil)
	require.NoError(t, ConfigureBeaconChain(context))
	c := Get()
	assert.Equal(t, true, c.SaveInvalidBlock)
}

func TestConfigureBeaconChain_LightClient(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	for _, tt := range []struct {
		name string
		args []string
		want bool
	}{
		{name: "omitted", want: false},
		{name: "bare flag", args: []string{"--enable-light-client"}, want: true},
		{name: "explicit true", args: []string{"--enable-light-client=true"}, want: true},
		{name: "explicit false", args: []string{"--enable-light-client=false"}, want: false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Cleanup(InitWithReset(&Flags{EnableLightClient: true}))
			lightClientFlag := *EnableLightClient
			app := &cli.App{
				Flags:  []cli.Flag{&lightClientFlag},
				Action: ConfigureBeaconChain,
			}
			require.NoError(t, app.Run(append([]string{"beacon-chain"}, tt.args...)))
			require.Equal(t, tt.want, Get().EnableLightClient)
		})
	}
}

func TestConfigureBeaconChain_AggregateIntervals(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	defaults := [3]time.Duration{7 * time.Second, 9500 * time.Millisecond, 11800 * time.Millisecond}
	for _, tt := range []struct {
		name    string
		args    []string
		want    [3]time.Duration
		wantErr string
	}{
		{name: "defaults", want: defaults},
		{
			name: "one flag set",
			args: []string{"--aggregate-first-interval=5s"},
			want: [3]time.Duration{5 * time.Second, defaults[1], defaults[2]},
		},
		{
			name: "all flags set",
			args: []string{"--aggregate-first-interval=5s", "--aggregate-second-interval=9700ms", "--aggregate-third-interval=11s"},
			want: [3]time.Duration{5 * time.Second, 9700 * time.Millisecond, 11 * time.Second},
		},
		{name: "zero", args: []string{"--aggregate-first-interval=0s"}, wantErr: "--aggregate-first-interval must be greater than 0s"},
		{name: "equal", args: []string{"--aggregate-second-interval=7s"}, wantErr: "--aggregate-second-interval must be greater than 7s"},
		{name: "wrong order", args: []string{"--aggregate-first-interval=10s"}, wantErr: "--aggregate-second-interval must be greater than 10s"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Cleanup(InitWithReset(&Flags{}))
			first, second, third := *aggregateFirstInterval, *aggregateSecondInterval, *aggregateThirdInterval
			app := &cli.App{
				Flags:  []cli.Flag{&first, &second, &third},
				Action: ConfigureBeaconChain,
			}
			err := app.Run(append([]string{"beacon-chain"}, tt.args...))
			if tt.wantErr != "" {
				require.ErrorContains(t, tt.wantErr, err)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tt.want, Get().AggregateIntervals)
		})
	}
}

func TestValidateAggregateIntervals(t *testing.T) {
	for _, tt := range []struct {
		name         string
		args         []string
		slotDuration time.Duration
		wantErr      string
	}{
		{name: "just below the slot", args: []string{"--aggregate-third-interval=11.9s"}, slotDuration: 12 * time.Second},
		{name: "equal to the slot", args: []string{"--aggregate-third-interval=12s"}, slotDuration: 12 * time.Second, wantErr: "must be less than the slot duration 12s, got intervals [7s 9.5s 12s]"},
		{name: "defaults on a short slot", slotDuration: 6 * time.Second},
		{name: "only first set on a short slot", args: []string{"--aggregate-first-interval=5s"}, slotDuration: 6 * time.Second, wantErr: "must be less than the slot duration 6s, got intervals [5s 9.5s 11.8s]"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			params.SetupTestConfigCleanup(t)
			t.Cleanup(InitWithReset(&Flags{}))
			first, second, third := *aggregateFirstInterval, *aggregateSecondInterval, *aggregateThirdInterval
			app := &cli.App{
				Flags:  []cli.Flag{&first, &second, &third},
				Before: ConfigureBeaconChain,
				Action: func(ctx *cli.Context) error {
					cfg := params.BeaconConfig().Copy()
					cfg.SlotDurationMilliseconds = uint64(tt.slotDuration.Milliseconds())
					cfg.SecondsPerSlot = uint64(tt.slotDuration.Seconds())
					params.OverrideBeaconConfig(cfg)
					return ValidateAggregateIntervals(ctx)
				},
			}
			err := app.Run(append([]string{"beacon-chain"}, tt.args...))
			if tt.wantErr != "" {
				require.ErrorContains(t, tt.wantErr, err)
				return
			}
			require.NoError(t, err)
		})
	}
}

func TestConfigureBeaconConfig_ReorgLatePayloads(t *testing.T) {
	app := cli.App{}
	set := flag.NewFlagSet("test", 0)
	context := cli.NewContext(&app, set, nil)
	require.NoError(t, ConfigureBeaconChain(context))
	assert.Equal(t, false, Get().ReorgLatePayloads)
	assert.Equal(t, true, reorgLatePayloads.Hidden)

	set = flag.NewFlagSet("test", 0)
	set.Bool(reorgLatePayloads.Name, true, "test")
	context = cli.NewContext(&app, set, nil)
	require.NoError(t, ConfigureBeaconChain(context))
	assert.Equal(t, true, Get().ReorgLatePayloads)
}

func TestConfigureBeaconConfig_RejectAttesterSlashings(t *testing.T) {
	app := cli.App{}
	set := flag.NewFlagSet("test", 0)
	context := cli.NewContext(&app, set, nil)
	require.NoError(t, ConfigureBeaconChain(context))
	assert.Equal(t, true, Get().RejectAttesterSlashings)
	assert.Equal(t, true, rejectAttesterSlashings.Value)
	assert.Equal(t, true, rejectAttesterSlashings.Hidden)

	set = flag.NewFlagSet("test", 0)
	require.NoError(t, rejectAttesterSlashings.Apply(set))
	context = cli.NewContext(&app, set, nil)
	require.NoError(t, ConfigureBeaconChain(context))
	assert.Equal(t, true, Get().RejectAttesterSlashings)

	require.NoError(t, context.Set(rejectAttesterSlashings.Name, "false"))
	require.NoError(t, ConfigureBeaconChain(context))
	assert.Equal(t, false, Get().RejectAttesterSlashings)

	require.NoError(t, context.Set(rejectAttesterSlashings.Name, "true"))
	require.NoError(t, ConfigureBeaconChain(context))
	assert.Equal(t, true, Get().RejectAttesterSlashings)
}

func TestRejectAttesterSlashings(t *testing.T) {
	tests := []struct {
		name     string
		epoch    primitives.Epoch
		disabled bool
		want     bool
	}{
		{name: "before the epoch", epoch: 9},
		{name: "at the epoch", epoch: 10, want: true},
		{name: "after the epoch", epoch: 11, want: true},
		{name: "at the epoch with the feature disabled", disabled: true, epoch: 10},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetCfg := InitWithReset(&Flags{RejectAttesterSlashings: !tt.disabled})
			defer resetCfg()
			params.SetupTestConfigCleanup(t)
			cfg := params.BeaconConfig().Copy()
			cfg.AttesterSlashingsDisabledEpoch = 10
			params.OverrideBeaconConfig(cfg)

			require.Equal(t, tt.want, RejectAttesterSlashings(tt.epoch))
		})
	}
}

func TestValidateNetworkFlags(t *testing.T) {
	// Define the test cases
	tests := []struct {
		name    string
		args    []string
		wantErr bool
	}{
		{
			name:    "No network flags",
			args:    []string{"command"},
			wantErr: false,
		},
		{
			name:    "One network flag",
			args:    []string{"command", "--sepolia"},
			wantErr: false,
		},
		{
			name:    "Two network flags",
			args:    []string{"command", "--sepolia", "--holesky"},
			wantErr: true,
		},
		{
			name:    "All network flags",
			args:    []string{"command", "--sepolia", "--holesky", "--mainnet"},
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Create a new CLI app with the ValidateNetworkFlags function as the Before action
			app := &cli.App{
				Before: ValidateNetworkFlags,
				Action: func(c *cli.Context) error {
					return nil
				},
				// Set the network flags for the app
				Flags: NetworkFlags,
			}
			err := app.Run(tt.args)
			if (err != nil) != tt.wantErr {
				t.Errorf("ValidateNetworkFlags() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func Test_parseBlacklistedRoots(t *testing.T) {
	strings := []string{"0xf98e27558ac9ba27ab7d0d3b97d5742a4a68b5e3d7f33c520eda14c39df6368c",
		"0x31604da144e1047b250ee87c5049774870e4a140e8eb0087f38ebc4584c2e7",
		"0x4fcf04e7e4075962360a91be0c54c1d3f67237aa2ce07d83b0479971af3f7e78",
	}
	hook := test.NewGlobal()
	resCfg := InitWithReset(&Flags{
		BlacklistedRoots: parseBlacklistedRoots(strings),
	})
	defer resCfg()

	expected := [][32]byte{
		{0xf9, 0x8e, 0x27, 0x55, 0x8a, 0xc9, 0xba, 0x27, 0xab, 0x7d, 0x0d, 0x3b, 0x97, 0xd5, 0x74, 0x2a, 0x4a, 0x68, 0xb5, 0xe3, 0xd7, 0xf3, 0x3c, 0x52, 0x0e, 0xda, 0x14, 0xc3, 0x9d, 0xf6, 0x36, 0x8c},
		{0x4f, 0xcf, 0x04, 0xe7, 0xe4, 0x07, 0x59, 0x62, 0x36, 0x0a, 0x91, 0xbe, 0x0c, 0x54, 0xc1, 0xd3, 0xf6, 0x72, 0x37, 0xaa, 0x2c, 0xe0, 0x7d, 0x83, 0xb0, 0x47, 0x99, 0x71, 0xaf, 0x3f, 0x7e, 0x78},
	}
	require.LogsContain(t, hook, "Failed to parse blacklisted root")
	require.LogsContain(t, hook, strings[1])
	require.Equal(t, len(expected), len(Get().BlacklistedRoots))
	for _, root := range expected {
		require.Equal(t, true, BlacklistedBlock(root))
	}
}

// --enable-archive is meaningless without the state-diff layout, so it turns it on rather than requiring the
// operator to pass both.
func TestConfigureBeaconChain_ArchiveImpliesStateDiff(t *testing.T) {
	resetCfg := InitWithReset(&Flags{})
	defer resetCfg()

	app := cli.App{}
	set := flag.NewFlagSet("test", 0)
	set.Bool(EnableArchive.Name, true, "")
	require.NoError(t, ConfigureBeaconChain(cli.NewContext(&app, set, nil)))

	require.Equal(t, true, Get().EnableArchive)
	require.Equal(t, true, Get().EnableStateDiff)
}

func TestConfigureBeaconChain_StateDiffWithoutArchive(t *testing.T) {
	resetCfg := InitWithReset(&Flags{})
	defer resetCfg()

	app := cli.App{}
	set := flag.NewFlagSet("test", 0)
	set.Bool(EnableStateDiff.Name, true, "")
	require.NoError(t, set.Set(EnableStateDiff.Name, "true"))
	require.NoError(t, ConfigureBeaconChain(cli.NewContext(&app, set, nil)))

	require.Equal(t, false, Get().EnableArchive)
	require.Equal(t, true, Get().EnableStateDiff)
}
