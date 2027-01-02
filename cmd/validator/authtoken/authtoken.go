// Package authtoken defines commands for managing the validator client API auth token.
package authtoken

import (
	"github.com/OffchainLabs/prysm/v7/cmd"
	"github.com/OffchainLabs/prysm/v7/cmd/validator/flags"
	"github.com/OffchainLabs/prysm/v7/config/features"
	"github.com/OffchainLabs/prysm/v7/runtime/tos"
	"github.com/OffchainLabs/prysm/v7/validator/rpc"
	"github.com/urfave/cli/v2"
)

// Commands for managing the validator client API auth token.
var Commands = &cli.Command{
	Name:        "generate-auth-token",
	Category:    "auth-token",
	Usage:       "Generates an authentication token for the validator client APIs.",
	Description: `Generate an authentication token for the validator client keymanager APIs`,
	Flags: cmd.WrapFlags([]cli.Flag{
		flags.WalletDirFlag,
		flags.AuthTokenPathFlag,
		cmd.AcceptTosFlag,
	}),
	Before: func(cliCtx *cli.Context) error {
		if err := cmd.LoadFlagsFromConfig(cliCtx, cliCtx.Command.Flags); err != nil {
			return err
		}
		return tos.VerifyTosAcceptedOrPrompt(cliCtx)
	},
	Action: func(cliCtx *cli.Context) error {
		if err := features.ConfigureValidator(cliCtx); err != nil {
			return err
		}
		if err := rpc.CreateAuthToken(flags.AuthTokenPath(cliCtx)); err != nil {
			log.WithError(err).Fatal("Could not create auth token")
		}
		return nil
	},
}

// WebCommands makes scripts that still call `validator web generate-auth-token` fail.
var WebCommands = &cli.Command{
	Name:   "web",
	Usage:  "Removed: use `validator generate-auth-token`.",
	Hidden: true,
	Subcommands: []*cli.Command{
		{
			Name:            "generate-auth-token",
			Usage:           "Removed: use `validator generate-auth-token`.",
			Flags:           Commands.Flags,
			SkipFlagParsing: true,
			Action: func(*cli.Context) error {
				log.Fatal("`validator web generate-auth-token` was removed. Use `validator generate-auth-token` instead")
				return nil
			},
		},
	},
}
