// Package flags contains all configuration runtime flags for
// the validator service.
package flags

import (
	"fmt"
	"path/filepath"
	"runtime"
	"time"

	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/io/file"
	"github.com/urfave/cli/v2"
)

const (
	// WalletDefaultDirName for accounts.
	WalletDefaultDirName = "prysm-wallet-v2"
	// DefaultHTTPServerHost for the validator client.
	DefaultHTTPServerHost = "127.0.0.1"

	DefaultMaxHealthChecks = 0
)

// perKeyPrecedenceNote closes the usage of every flag that only sets proposer defaults.
const perKeyPrecedenceNote = "Per-key settings from a proposer settings file, URL, or the keymanager API take precedence."

var (
	// DisableAccountMetricsFlag disables the prometheus metrics for validator accounts, default false.
	DisableAccountMetricsFlag = &cli.BoolFlag{
		Name: "disable-account-metrics",
		Usage: `Disables prometheus metrics for validator accounts. Operators with high volumes 
		of validating keys may wish to disable granular prometheus metrics as it increases
		the data cardinality.`,
	}
	// BeaconRPCProviderFlag defines a beacon node RPC endpoint.
	BeaconRPCProviderFlag = &cli.StringFlag{
		Name:    "beacon-rpc-provider",
		Aliases: []string{"beacon-grpc"},
		Usage: `WARNING: The gRPC API will remain the default and fully supported through v8 (expected in 2026) but will be eventually removed in favor of REST API..
		Beacon node RPC provider endpoint.`,
		Value: "127.0.0.1:4000",
	}

	// BeaconRESTApiProviderFlag defines a beacon node REST API endpoint.
	BeaconRESTApiProviderFlag = &cli.StringFlag{
		Name:    "beacon-rest-api-provider",
		Aliases: []string{"beacon-rest"},
		Usage:   "Beacon node REST API provider endpoint. Setting this implicitly enables the beacon REST API (no need for --enable-beacon-rest-api). Use a comma-separated list to connect to several beacon nodes: the validator client listens to the event stream of every node and queries all of them, keeping the best suited response.",
		Value:   "http://127.0.0.1:3500",
	}
	// BeaconRESTApiHeaders defines a list of headers to send with all HTTP requests to the beacon node.
	BeaconRESTApiHeaders = &cli.StringFlag{
		Name: "beacon-rest-api-headers",
		Usage: `Comma-separated list of key value pairs to pass as headers for all HTTP calls to the beacon node. 
		To provide multiple values for the same key, specify the same key for each value. 
		Example: --grpc-headers=key1=value1,key1=value2,key2=value3`,
	}
	// CertFlag defines a flag for the node's TLS certificate.
	CertFlag = &cli.StringFlag{
		Name:  "tls-cert",
		Usage: "Certificate for secure gRPC. Pass this and the tls-key flag in order to use gRPC securely.",
	}
	// EnableRPCFlag enables controlling the validator client via gRPC (without web UI).
	EnableRPCFlag = &cli.BoolFlag{
		Name:  "rpc",
		Usage: "Enables the RPC server for the validator client (without Web UI).",
		Value: false,
	}
	// RPCHost defines the host on which the RPC server should listen.
	RPCHost = &cli.StringFlag{
		Name:  "rpc-host",
		Usage: "Host on which the RPC server should listen.",
		Value: "127.0.0.1",
	}
	// RPCPort defines a validator client RPC port to open.
	RPCPort = &cli.IntFlag{
		Name:  "rpc-port",
		Usage: "RPC port exposed by a validator client.",
		Value: 7000,
	}
	// DisablePenaltyRewardLogFlag defines the ability to not log reward/penalty information during deployment
	DisablePenaltyRewardLogFlag = &cli.BoolFlag{
		Name:  "disable-rewards-penalties-logging",
		Usage: "Disables reward/penalty logging during cluster deployment.",
	}
	// GraffitiFlag defines the graffiti value included in proposed blocks
	GraffitiFlag = &cli.StringFlag{
		Name:  "graffiti",
		Usage: "String to include in proposed blocks.",
	}
	// GRPCRetriesFlag defines the number of times to retry a failed gRPC request.
	GRPCRetriesFlag = &cli.UintFlag{
		Name: "grpc-retries",
		Usage: `WARNING: The gRPC API will remain the default and fully supported through v8 (expected in 2026) but will be eventually removed in favor of REST API..
		Number of attempts to retry gRPC requests.`,
		Value: 5,
	}
	// GRPCRetryDelayFlag defines the interval to retry a failed gRPC request.
	GRPCRetryDelayFlag = &cli.DurationFlag{
		Name: "grpc-retry-delay",
		Usage: `WARNING: The gRPC API will remain the default and fully supported through v8 (expected in 2026) but will be eventually removed in favor of REST API..
		Amount of time between gRPC retry requests.`,
		Value: 1 * time.Second,
	}
	// GRPCHeadersFlag defines a list of headers to send with all gRPC requests.
	GRPCHeadersFlag = &cli.StringFlag{
		Name: "grpc-headers",
		Usage: `WARNING: The gRPC API will remain the default and fully supported through v8 (expected in 2026) but will be eventually removed in favor of REST API..
		Comma separated list of key value pairs to pass as gRPC headers for all gRPC calls.
		Example: --grpc-headers=key=value`,
	}
	// HTTPServerHost specifies a HTTP server host for the validator client.
	HTTPServerHost = &cli.StringFlag{
		Name:    "http-host",
		Usage:   "Host on which the HTTP server runs on.",
		Value:   DefaultHTTPServerHost,
		Aliases: []string{"grpc-gateway-host"},
	}
	// HTTPServerPort enables a HTTP server port to be exposed for the validator client.
	HTTPServerPort = &cli.IntFlag{
		Name:    "http-port",
		Usage:   "Port on which the HTTP server runs on.",
		Value:   7500,
		Aliases: []string{"grpc-gateway-port"},
	}
	// HTTPServerCorsDomain adds accepted cross origin request addresses.
	HTTPServerCorsDomain = &cli.StringFlag{
		Name:    "http-cors-domain",
		Usage:   `Comma separated list of domains from which to accept cross origin requests (browser enforced).`,
		Value:   "http://localhost:7500,http://127.0.0.1:7500,http://0.0.0.0:7500,http://localhost:4242,http://127.0.0.1:4242,http://localhost:4200,http://0.0.0.0:4242,http://127.0.0.1:4200,http://0.0.0.0:4200,http://localhost:3000,http://0.0.0.0:3000,http://127.0.0.1:3000",
		Aliases: []string{"grpc-gateway-corsdomain"},
	}
	// MonitoringPortFlag defines the http port used to serve prometheus metrics.
	MonitoringPortFlag = &cli.IntFlag{
		Name:  "monitoring-port",
		Usage: "Port used to listening and respond metrics for Prometheus.",
		Value: 8081,
	}

	// AuthTokenPathFlag defines the path to the auth token used to secure the validator api.
	AuthTokenPathFlag = &cli.StringFlag{
		Name:    "keymanager-token-file",
		Usage:   "Path to auth token file used for validator apis. Defaults to auth-token in the wallet directory.",
		Aliases: []string{"validator-api-bearer-file"},
	}
	// WalletDirFlag defines the path to a wallet directory for Prysm accounts.
	WalletDirFlag = &cli.StringFlag{
		Name:  "wallet-dir",
		Usage: "Path to a wallet directory on-disk for Prysm validator accounts.",
		Value: filepath.Join(DefaultValidatorDir(), WalletDefaultDirName),
	}
	// AccountPasswordFileFlag is path to a file containing a password for a validator account.
	AccountPasswordFileFlag = &cli.StringFlag{
		Name:  "account-password-file",
		Usage: "Path to a plain-text, .txt file containing a password for a validator account.",
	}
	// WalletPasswordFileFlag is the path to a file containing your wallet password.
	WalletPasswordFileFlag = &cli.StringFlag{
		Name:  "wallet-password-file",
		Usage: "Path to a plain-text, .txt file containing your wallet password.",
	}
	// Mnemonic25thWordFileFlag defines a path to a file containing a "25th" word mnemonic passphrase for advanced users.
	Mnemonic25thWordFileFlag = &cli.StringFlag{
		Name:  "mnemonic-25th-word-file",
		Usage: "(Advanced) Path to a plain-text, `.txt` file containing a 25th word passphrase for your mnemonic for HD wallets.",
	}
	// SkipMnemonic25thWordCheckFlag allows for skipping a check for mnemonic 25th word passphrases for HD wallets.
	SkipMnemonic25thWordCheckFlag = &cli.StringFlag{
		Name:  "skip-mnemonic-25th-word-check",
		Usage: "Allows for skipping the check for a mnemonic 25th word passphrase for HD wallets.",
	}
	// ImportPrivateKeyFileFlag allows for directly importing a private key hex string as an account.
	ImportPrivateKeyFileFlag = &cli.StringFlag{
		Name:  "import-private-key-file",
		Usage: "Path to a plain-text, .txt file containing a hex string representation of a private key to import.",
	}
	// MnemonicFileFlag is used to enter a file to mnemonic phrase for new wallet creation, non-interactively.
	MnemonicFileFlag = &cli.StringFlag{
		Name:  "mnemonic-file",
		Usage: "File to retrieve mnemonic for non-interactively passing a mnemonic phrase into wallet recover.",
	}
	// MnemonicLanguageFlag is used to specify the language of the mnemonic.
	MnemonicLanguageFlag = &cli.StringFlag{
		Name:  "mnemonic-language",
		Usage: "Allows specifying mnemonic language. Supported languages are: english|chinese_traditional|chinese_simplified|czech|french|japanese|korean|italian|spanish.",
	}
	// ShowPrivateKeysFlag for accounts.
	ShowPrivateKeysFlag = &cli.BoolFlag{
		Name:  "show-private-keys",
		Usage: "Displays the private keys for validator accounts.",
		Value: false,
	}
	// ListValidatorIndices for accounts.
	ListValidatorIndices = &cli.BoolFlag{
		Name:  "list-validator-indices",
		Usage: "Lists validator indices.",
		Value: false,
	}
	// NumAccountsFlag defines the amount of accounts to generate for derived wallets.
	NumAccountsFlag = &cli.IntFlag{
		Name:  "num-accounts",
		Usage: "Number of accounts to generate for derived wallets.",
		Value: 1,
	}
	// DeletePublicKeysFlag defines a comma-separated list of hex string public keys
	// for accounts which a user desires to delete from their wallet.
	DeletePublicKeysFlag = &cli.StringFlag{
		Name:  "delete-public-keys",
		Usage: "Comma separated list of public key hex strings to specify which validator accounts to delete.",
		Value: "",
	}
	// BackupPublicKeysFlag defines a comma-separated list of hex string public keys
	// for accounts which a user desires to backup from their wallet.
	BackupPublicKeysFlag = &cli.StringFlag{
		Name:  "backup-public-keys",
		Usage: "Comma separated list of public key hex strings to specify which validator accounts to backup.",
		Value: "",
	}
	// VoluntaryExitPublicKeysFlag defines a comma-separated list of hex string public keys
	// for accounts on which a user wants to perform a voluntary exit.
	VoluntaryExitPublicKeysFlag = &cli.StringFlag{
		Name: "public-keys",
		Usage: "Comma separated list of public key hex strings to specify on which validator accounts to perform " +
			"a voluntary exit.",
		Value: "",
	}
	// ExitAllFlag allows stakers to select all validating keys for exit. This will still require the staker
	// to confirm a userprompt for this action given it is a dangerous one.
	ExitAllFlag = &cli.BoolFlag{
		Name:  "exit-all",
		Usage: "Exits all validators. This will still require the staker to confirm a userprompt for the action.",
	}
	// ForceExitFlag to exit without displaying the confirmation prompt.
	ForceExitFlag = &cli.BoolFlag{
		Name:  "force-exit",
		Usage: "Exits without displaying the confirmation prompt.",
	}
	// VoluntaryExitJSONOutputPathFlag to write voluntary exits as JSON files instead of broadcasting them.
	VoluntaryExitJSONOutputPathFlag = &cli.StringFlag{
		Name: "exit-json-output-dir",
		Usage: "Output directory to write voluntary exits as individual unencrypted JSON " +
			"files. If this flag is provided, voluntary exits will be written to the provided " +
			"directory and will not be broadcasted.",
	}
	// BackupPasswordFileFlag for encrypting accounts a user wishes to back up.
	BackupPasswordFileFlag = &cli.StringFlag{
		Name:  "backup-password-file",
		Usage: "Path to a plain-text, .txt file containing the desired password for your backed up accounts.",
		Value: "",
	}
	// BackupDirFlag defines the path for the zip backup of the wallet will be created.
	BackupDirFlag = &cli.StringFlag{
		Name:  "backup-dir",
		Usage: "Path to a directory where accounts will be backed up into a zip file.",
		Value: DefaultValidatorDir(),
	}
	// SlashingProtectionJSONFileFlag is used to enter the file path of the slashing protection JSON.
	SlashingProtectionJSONFileFlag = &cli.StringFlag{
		Name:  "slashing-protection-json-file",
		Usage: "Path to an EIP-3076 compliant JSON file containing a user's slashing protection history.",
	}
	// KeysDirFlag defines the path for a directory where keystores to be imported at stored.
	KeysDirFlag = &cli.StringFlag{
		Name:  "keys-dir",
		Usage: "Path to a directory where keystores to be imported are stored.",
	}
	// RemoteSignerCertPathFlag defines the path to a client.crt file for a wallet to connect to
	// a secure signer via TLS and gRPC.
	RemoteSignerCertPathFlag = &cli.StringFlag{
		Name:  "remote-signer-crt-path",
		Usage: "/path/to/client.crt for establishing a secure, TLS gRPC connection to a remote signer server.",
		Value: "",
	}
	// RemoteSignerKeyPathFlag defines the path to a client.key file for a wallet to connect to
	// a secure signer via TLS and gRPC.
	RemoteSignerKeyPathFlag = &cli.StringFlag{
		Name:  "remote-signer-key-path",
		Usage: "/path/to/client.key for establishing a secure, TLS gRPC connection to a remote signer server.",
		Value: "",
	}
	// RemoteSignerCACertPathFlag defines the path to a ca.crt file for a wallet to connect to
	// a secure signer via TLS and gRPC.
	RemoteSignerCACertPathFlag = &cli.StringFlag{
		Name:  "remote-signer-ca-crt-path",
		Usage: "/path/to/ca.crt for establishing a secure, TLS gRPC connection to a remote signer server.",
		Value: "",
	}
	// Web3SignerURLFlag defines the URL for a web3signer to connect to.
	// example:--validators-external-signer-url=http://localhost:9000
	// web3signer documentation can be found in Consensys' web3signer project docs
	Web3SignerURLFlag = &cli.StringFlag{
		Name:    "validators-external-signer-url",
		Usage:   "URL for consensys' web3signer software to use with the Prysm validator client.",
		Value:   "",
		Aliases: []string{"remote-signer-url"},
	}
	// Web3SignerPublicValidatorKeysFlag defines a comma-separated list of hex string public keys or external url for web3signer to use for validator signing.
	// example with external url: --validators-external-signer-public-keys= https://web3signer.com/api/v1/eth2/publicKeys
	// example with public key: --validators-external-signer-public-keys=0xa99a...e44c,0xb89b...4a0b
	// web3signer documentation can be found in Consensys' web3signer project docs```
	Web3SignerPublicValidatorKeysFlag = &cli.StringSliceFlag{
		Name:    "validators-external-signer-public-keys",
		Usage:   "Comma separated list of public keys OR an external url endpoint for the validator to retrieve public keys from for usage with web3signer.",
		Aliases: []string{"remote-signer-keys"},
	}

	// Web3SignerKeyFileFlag defines a file for keys to persist to.
	// example:--validators-external-signer-key-file=./path/to/keys.txt
	Web3SignerKeyFileFlag = &cli.StringFlag{
		Name:    "validators-external-signer-key-file",
		Usage:   "A file path used to load remote public validator keys and persist them through restarts.",
		Value:   "",
		Aliases: []string{"remote-signer-keys-file"},
	}
	Web3SignerKeyPollIntervalFlag = &cli.DurationFlag{
		Name: "validators-external-signer-poll-interval",
		Usage: `Interval to poll the external signer public-keys URL for added or removed validators (e.g. 30s, 5m). 
		Zero or negative disables polling. A failed or empty response keeps the current keys, 
		so removing every key from the URL will not stop validating.`,
		Value:   0,
		Aliases: []string{"remote-signer-poll-interval"},
	}

	// KeymanagerKindFlag defines the kind of keymanager desired by a user during wallet creation.
	KeymanagerKindFlag = &cli.StringFlag{
		Name:  "keymanager-kind",
		Usage: "Kind of keymanager, either imported, derived, or remote, specified during wallet creation.",
		Value: "",
	}
	// SkipDepositConfirmationFlag skips the y/n confirmation userprompt for sending a deposit to the deposit contract.
	SkipDepositConfirmationFlag = &cli.BoolFlag{
		Name:  "skip-deposit-confirmation",
		Usage: "Skips the y/n confirmation userprompt for sending a deposit to the deposit contract.",
		Value: false,
	}

	// SlashingProtectionExportDirFlag allows specifying the output directory
	// for a validator's slashing protection history.
	SlashingProtectionExportDirFlag = &cli.StringFlag{
		Name:  "slashing-protection-export-dir",
		Usage: "Allows users to specify the output directory to export their slashing protection EIP-3076 standard JSON File.",
		Value: "",
	}
	// GraffitiFileFlag specifies the file path to load graffiti values.
	GraffitiFileFlag = &cli.StringFlag{
		Name:  "graffiti-file",
		Usage: "Path to a YAML file with graffiti values.",
	}
	// ProposerSettingsFlag defines the path or URL to a file with proposer config.
	ProposerSettingsFlag = &cli.StringFlag{
		Name: "proposer-settings-file",
		Usage: `Sets path to a YAML or JSON file containing validator settings used when proposing blocks such as
		fee recipient and gas limit. File format found in docs.`,
		Value: "",
	}
	// ProposerSettingsURLFlag defines the path or URL to a file with proposer config.
	ProposerSettingsURLFlag = &cli.StringFlag{
		Name: "proposer-settings-url",
		Usage: `Sets URL to a REST endpoint containing validator settings used when proposing blocks such as
		fee recipient and gas limit. File format found in docs`,
		Value: "",
	}
	// SuggestedFeeRecipientFlag defines the address of the fee recipient.
	SuggestedFeeRecipientFlag = &cli.StringFlag{
		Name: "suggested-fee-recipient",
		Usage: `Sets the default address that receives the fees of blocks proposed by all validators. A builder
		integrated through the Builder API may pay a different address as payment for the blocks it builds.
		` + perKeyPrecedenceNote,
		Value: params.BeaconConfig().EthBurnAddressHex,
	}
	// EnableBuilderFlag enables the periodic validator registration API calls that will update the custom builder with validator settings.
	EnableBuilderFlag = &cli.BoolFlag{
		Name: "enable-builder",
		Usage: `Enables builder validator registration APIs for the validator client to update settings
		such as fee recipient and gas limit. This flag is not required if using proposer
		settings config file.`,
		Value:   false,
		Aliases: []string{"enable-validator-registration"},
	}
	// BuilderGasLimitFlag sets the default_config gas limit, read by registrations and Gloas preferences.
	BuilderGasLimitFlag = &cli.StringFlag{
		Name: "suggested-gas-limit",
		Usage: `Sets the default gas limit for all validators: registered with builders before Gloas and signed into
		proposer preferences from Gloas onward, where it overrides the network gas limit schedule. Remove it to follow
		the schedule. ` + perKeyPrecedenceNote,
		Value: fmt.Sprint(params.BeaconConfig().DefaultBuilderGasLimit),
	}
	// BuilderURLsFlag sets the default_config builders list for Gloas bid requests.
	BuilderURLsFlag = &cli.StringSliceFlag{
		Name: "builder-urls",
		Usage: `Comma-separated URLs of Gloas builders to request execution payload bids from, for all validators.
		Auth data agreed with a builder may be appended as a hex fragment (https://builder.example#0x0123); otherwise
		the URL's UTF-8 bytes are used. Before Gloas a non-empty list also enables builder validator registration,
		like --` + EnableBuilderFlag.Name + `; set the gas limit with --` + BuilderGasLimitFlag.Name + `. ` + perKeyPrecedenceNote,
	}
	// BuilderMinBidFlag sets the default_config min_bid for Gloas bids.
	BuilderMinBidFlag = &cli.Uint64Flag{
		Name: "builder-min-bid",
		Usage: `Minimum total payment in Gwei a Gloas builder bid must offer to be considered, for all validators:
		the bid value plus its execution payment up to --builder-max-execution-payment. Only used from Gloas onward.
		` + perKeyPrecedenceNote,
	}
	// BuilderBoostFactorFlag sets the default_config builder_boost_factor for Gloas bids.
	BuilderBoostFactorFlag = &cli.Uint64Flag{
		Name: "builder-boost-factor",
		Usage: `Percentage applied to Gloas builder bid values when comparing them with a locally built payload, for
		all validators. 100 is neutral, below 100 favors the local payload, 0 always uses it. Only used from Gloas onward.
		` + perKeyPrecedenceNote,
		Value: 100,
	}
	// BuilderMaxExecutionPaymentFlag sets the default_config max_execution_payment for Gloas bids.
	BuilderMaxExecutionPaymentFlag = &cli.Uint64Flag{
		Name: "builder-max-execution-payment",
		Usage: `Maximum execution layer payment in Gwei counted toward a Gloas builder bid, for all validators. 0 counts
		only the collateral-backed bid value; payments above that rest on the builder's promise to pay. Only used from Gloas onward.
		` + perKeyPrecedenceNote,
	}
	// ValidatorsRegistrationBatchSizeFlag sets the maximum size for one batch of validator registrations. Use a non-positive value to disable batching.
	ValidatorsRegistrationBatchSizeFlag = &cli.IntFlag{
		Name:  "validators-registration-batch-size",
		Usage: "Sets the maximum size for one batch of validator registrations. Use a non-positive value to disable batching.",
		Value: 200,
	}
	// EnableDistributed enables the usage of prysm validator client in a Distributed Validator Cluster.
	EnableDistributed = &cli.BoolFlag{
		Name:  "distributed",
		Usage: "To enable the use of prysm validator client in Distributed Validator Cluster",
		Value: false,
	}
	// EnableStatelessFlag enables the stateless block production path from Gloas onward: the validator requests
	// the block and execution payload envelope in a single v4 call instead of fetching them in two separate calls.
	EnableStatelessFlag = &cli.BoolFlag{
		Name:  "stateless",
		Usage: "Enables stateless block production from Gloas onward: the validator requests the block and execution payload envelope together and republishes the envelope itself. Works over both the gRPC and REST validator clients. Forced on when several beacon nodes are configured, since only the node that built a block can reveal its payload.",
		Value: false,
	}
	XMSSMnemonicFileFlag = &cli.StringFlag{
		Name:  "xmss-mnemonic-file",
		Usage: "Izar fork only. File holding the mnemonic the leanXMSS and VRF keys of the validators are derived from (ERC-8517).",
	}
	XMSSAccountsFlag = &cli.StringFlag{
		Name:  "xmss-accounts",
		Usage: "Izar fork only. Accounts of the mnemonic to validate with, as first:last, both included.",
	}
	XMSSKeysDirFlag = &cli.StringFlag{
		Name:  "xmss-keys-dir",
		Usage: "Izar fork only. Directory of the ERC-8519 keystores of the validators, each named 0x<XMSS public key>.json. Used in place of --xmss-mnemonic-file, requires --xmss-secrets-dir.",
	}
	XMSSSecretsDirFlag = &cli.StringFlag{
		Name:  "xmss-secrets-dir",
		Usage: "Izar fork only. Directory of the passwords of the keystores of --xmss-keys-dir, each named 0x<XMSS public key>.txt.",
	}
	XMSSLeavesFlag = &cli.StringFlag{
		Name:  "xmss-leaves",
		Usage: "Izar fork only. Leaves the leanXMSS keys of --xmss-mnemonic-file are built over, as 0:last with last one below a power of two, or full. Keystores name their own.",
		Value: "full",
	}
	VRFSlotsFlag = &cli.StringFlag{
		Name:  "vrf-slots",
		Usage: "Izar fork only. Slots the VRF keys of --xmss-mnemonic-file are built over, as first:last or full. Keystores name their own.",
		Value: "full",
	}
	XMSSCacheURLFlag = &cli.StringFlag{
		Name:  "xmss-cache-url",
		Usage: "Izar fork only. Published leanXMSS tree caches of the keys of the network, one ERC-8519 level 13 cache file per ERC-8517 account: an HTTP(S) URL, a file URI or a path. A keystore of --xmss-keys-dir without an .xmsscache file next to it loads its tree from it in place of building it.",
	}
	XMSSAllowPrunedKeysFlag = &cli.BoolFlag{
		Name:  "xmss-allow-pruned-keys",
		Usage: "Izar fork only. Loads ERC-8519 keystores whose keys cover less than the full tree. Only for development networks.",
	}
	InitSigningProtectionFlag = &cli.BoolFlag{
		Name:  "init-signing-protection",
		Usage: "Izar fork only. Before the Izar fork, an empty signing protection record is always created for a validator without one. Once the Izar fork is active, the validator client refuses to start instead, unless this flag is set. Only for new keys: a key that signed before may sign twice at one XMSS leaf.",
	}
	// DisableDutiesPolling disables the polling of duties on dependent root changes.
	DisableDutiesPolling = &cli.BoolFlag{
		Name:  "disable-duties-polling",
		Usage: "Disables polling of duties on dependent root changes.",
		Value: false,
	}

	// MaxHealthChecksFlag sets a maximum amount of times to check for beacon node health before validator client times out and shuts down
	MaxHealthChecksFlag = &cli.IntFlag{
		Name:  "max-health-checks",
		Usage: "Maximum number of consecutive failed health checks before exiting. A health check fails when no connected beacon node is ready. Set to 0 or a negative number for indefinite checks.",
		Value: DefaultMaxHealthChecks,
	}
	// DisableEphemeralLogFile disables the size-capped debug log file.
	DisableEphemeralLogFile = &cli.BoolFlag{
		Name:  "disable-ephemeral-log-file",
		Usage: "Disables the debug log file written to <datadir>/logs. This file is rotated at 250 MB with one backup kept, so it holds at most ~500 MB of the most recent logs.",
		Value: false,
	}
)

// DefaultValidatorDir returns OS-specific default validator directory.
func DefaultValidatorDir() string {
	// Try to place the data folder in the user's home dir
	home := file.HomeDir()
	if home != "" {
		if runtime.GOOS == "darwin" {
			return filepath.Join(home, "Library", "Eth2Validators")
		} else if runtime.GOOS == "windows" {
			return filepath.Join(home, "AppData", "Local", "Eth2Validators")
		} else {
			return filepath.Join(home, ".eth2validators")
		}
	}
	// As we cannot guess a stable location, return empty and handle later
	return ""
}
