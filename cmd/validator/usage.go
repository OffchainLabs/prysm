// This code was adapted from https://github.com/ethereum/go-ethereum/blob/master/cmd/geth/usage.go
package main

import (
	"io"
	"sort"

	"github.com/OffchainLabs/prysm/v7/cmd"
	"github.com/OffchainLabs/prysm/v7/cmd/validator/flags"
	"github.com/OffchainLabs/prysm/v7/config/features"
	"github.com/OffchainLabs/prysm/v7/runtime/debug"
	"github.com/urfave/cli/v2"
)

var appHelpTemplate = `NAME:
   {{.App.Name}} - {{.App.Usage}}
{{if .App.Version}}
VERSION:
   {{.App.Version}}
{{end -}}
{{if len .App.Authors}}
AUTHOR:
   {{range .App.Authors}}{{ . }}
   {{end -}}
{{end -}}
{{if .App.Commands}}
COMMANDS:
   {{range .App.Commands}}{{join .Names ", "}}{{ "\t" }}{{.Usage}}
   {{end -}}
{{end -}}
{{if .FlagGroups}}
{{range .FlagGroups}}{{.Name}} OPTIONS:
  {{range .Flags}}{{.}}
  {{end}}
{{end -}}
{{end -}}
{{if .App.Copyright }}
COPYRIGHT:
   {{.App.Copyright}}
{{end -}}
`

type flagGroup struct {
	Name  string
	Flags []cli.Flag
}

// deprecatedFlags still work, but are expected to be removed in a future release.
var deprecatedFlags = []cli.Flag{
	features.HoleskyTestnet,
}

var appHelpFlagGroups = []flagGroup{
	{
		Name: "cmd",
		Flags: []cli.Flag{
			cmd.MinimalConfigFlag,
			cmd.E2EConfigFlag,
			cmd.VerbosityFlag,
			cmd.DataDirFlag,
			flags.WalletDirFlag,
			flags.WalletPasswordFileFlag,
			cmd.ClearDB,
			cmd.ForceClearDB,
			cmd.EnableTracingFlag,
			cmd.TracingProcessNameFlag,
			cmd.TracingEndpointFlag,
			cmd.TraceSampleFractionFlag,
			cmd.MonitoringHostFlag,
			flags.MonitoringPortFlag,
			cmd.DisableMonitoringFlag,
			cmd.DisableLogColor,
			cmd.LogFormat,
			cmd.LogFileName,
			cmd.ConfigFileFlag,
			cmd.ChainConfigFileFlag,
			cmd.GrpcMaxCallRecvMsgSizeFlag,
			cmd.AcceptTosFlag,
			cmd.ApiTimeoutFlag,
			flags.DisableEphemeralLogFile,
			cmd.LogVModuleFlag,
		},
	},
	{
		Name: "debug",
		Flags: []cli.Flag{
			debug.PProfFlag,
			debug.PProfAddrFlag,
			debug.PProfPortFlag,
			debug.MemProfileRateFlag,
			debug.BlockProfileRateFlag,
			debug.MutexProfileFractionFlag,
		},
	},
	{
		Name: "rpc",
		Flags: []cli.Flag{
			flags.CertFlag,
			flags.BeaconRPCProviderFlag,
			flags.BeaconRESTApiHeaders,
			flags.EnableRPCFlag,
			flags.RPCHost,
			flags.RPCPort,
			flags.HTTPServerPort,
			flags.HTTPServerHost,
			flags.GRPCRetriesFlag,
			flags.GRPCRetryDelayFlag,
			flags.HTTPServerCorsDomain,
			flags.GRPCHeadersFlag,
			flags.BeaconRESTApiProviderFlag,
		},
	},
	{
		Name: "proposer",
		Flags: []cli.Flag{
			flags.ProposerSettingsFlag,
			flags.ProposerSettingsURLFlag,
			flags.SuggestedFeeRecipientFlag,
			flags.EnableBuilderFlag,
			flags.BuilderGasLimitFlag,
			flags.BuilderURLsFlag,
			flags.BuilderMinBidFlag,
			flags.BuilderBoostFactorFlag,
			flags.BuilderMaxExecutionPaymentFlag,
			flags.ValidatorsRegistrationBatchSizeFlag,
			flags.EnableStatelessFlag,
			flags.XMSSMnemonicFileFlag,
			flags.XMSSAccountsFlag,
			flags.XMSSKeysDirFlag,
			flags.XMSSSecretsDirFlag,
			flags.InitSigningProtectionFlag,
			flags.XMSSLeavesFlag,
			flags.XMSSCacheURLFlag,
			flags.XMSSAllowPrunedKeysFlag,
			flags.VRFSlotsFlag,
			flags.GraffitiFlag,
			flags.GraffitiFileFlag,
		},
	},
	{
		Name: "remote signer",
		Flags: []cli.Flag{
			flags.Web3SignerURLFlag,
			flags.Web3SignerPublicValidatorKeysFlag,
			flags.Web3SignerKeyFileFlag,
			flags.Web3SignerKeyPollIntervalFlag,
		},
	},
	{
		Name: "misc",
		Flags: []cli.Flag{
			flags.DisablePenaltyRewardLogFlag,
			flags.DisableAccountMetricsFlag,
			flags.EnableDistributed,
			flags.AuthTokenPathFlag,
			flags.DisableDutiesPolling,
			flags.MaxHealthChecksFlag,
		},
	},
	{
		Name:  "features",
		Flags: features.WithoutFlags(features.ActiveFlags(features.ValidatorFlags), deprecatedFlags),
	},
	{
		Name:  "deprecated",
		Flags: deprecatedFlags,
	},
}

func init() {
	cli.AppHelpTemplate = appHelpTemplate
	cmd.EnableHelpColors()
	coloredAppHelpTemplate := cli.AppHelpTemplate

	type helpData struct {
		App        any
		FlagGroups []flagGroup
	}

	originalHelpPrinter := cli.HelpPrinter
	cli.HelpPrinter = func(w io.Writer, tmpl string, data any) {
		if tmpl == coloredAppHelpTemplate {
			for _, group := range appHelpFlagGroups {
				sort.Sort(cli.FlagsByName(group.Flags))
			}
			originalHelpPrinter(w, tmpl, helpData{data, appHelpFlagGroups})
		} else {
			originalHelpPrinter(w, tmpl, data)
		}
	}
}
