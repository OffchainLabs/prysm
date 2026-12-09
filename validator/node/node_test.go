package node

import (
	"flag"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/OffchainLabs/prysm/v7/api"
	"github.com/OffchainLabs/prysm/v7/cmd"
	"github.com/OffchainLabs/prysm/v7/cmd/validator/flags"
	"github.com/OffchainLabs/prysm/v7/config/features"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/io/file"
	"github.com/OffchainLabs/prysm/v7/testing/assert"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/validator/accounts"
	"github.com/OffchainLabs/prysm/v7/validator/accounts/wallet"
	"github.com/OffchainLabs/prysm/v7/validator/db/kv"
	"github.com/OffchainLabs/prysm/v7/validator/db/signingprotection"
	"github.com/OffchainLabs/prysm/v7/validator/keymanager"
	remoteweb3signer "github.com/OffchainLabs/prysm/v7/validator/keymanager/remote-web3signer"
	"github.com/OffchainLabs/prysm/v7/validator/pqkeys"
	"github.com/sirupsen/logrus"
	logtest "github.com/sirupsen/logrus/hooks/test"
	"github.com/urfave/cli/v2"
)

// Test that the sharding node can build with default flag values.
func TestNode_Builds(t *testing.T) {
	app := cli.App{}
	set := flag.NewFlagSet("test", 0)
	set.String("datadir", t.TempDir()+"/datadir", "the node data directory")
	dir := t.TempDir() + "/walletpath"
	passwordDir := t.TempDir() + "/password"
	require.NoError(t, os.MkdirAll(passwordDir, os.ModePerm))
	passwordFile := filepath.Join(passwordDir, "password.txt")
	walletPassword := "$$Passw0rdz2$$"
	require.NoError(t, os.WriteFile(
		passwordFile,
		[]byte(walletPassword),
		os.ModePerm,
	))
	set.String("wallet-dir", dir, "path to wallet")
	set.String("wallet-password-file", passwordFile, "path to wallet password")
	set.String("keymanager-kind", "imported", "keymanager kind")
	set.String("verbosity", "debug", "log verbosity")
	set.String("beacon-rpc-provider", "localhost:4000", "beacon node RPC endpoint")
	set.String("beacon-rest-api-provider", "http://localhost:3500", "beacon node REST API endpoint")
	require.NoError(t, set.Set(flags.WalletPasswordFileFlag.Name, passwordFile))
	ctx := cli.NewContext(&app, set, nil)
	opts := []accounts.Option{
		accounts.WithWalletDir(dir),
		accounts.WithKeymanagerType(keymanager.Local),
		accounts.WithWalletPassword(walletPassword),
		accounts.WithSkipMnemonicConfirm(true),
	}
	acc, err := accounts.NewCLIManager(opts...)
	require.NoError(t, err)
	_, err = acc.WalletCreate(ctx.Context)
	require.NoError(t, err)

	valClient, err := NewValidatorClient(ctx)
	require.NoError(t, err, "Failed to create ValidatorClient")
	err = valClient.db.Close()
	require.NoError(t, err)
}

func TestGetLegacyDatabaseLocation(t *testing.T) {
	dataDir := t.TempDir()
	dataFile := path.Join(dataDir, "dataFile")
	nonExistingDataFile := path.Join(dataDir, "nonExistingDataFile")
	_, err := os.Create(dataFile)
	require.NoError(t, err, "Failed to create data file")

	walletDir := t.TempDir()
	derivedDir := path.Join(walletDir, "derived")
	err = file.MkdirAll(derivedDir)
	require.NoError(t, err, "Failed to create derived dir")

	derivedDbFile := path.Join(derivedDir, kv.ProtectionDbFileName)
	_, err = os.Create(derivedDbFile)
	require.NoError(t, err, "Failed to create derived db file")

	dbFile := path.Join(walletDir, kv.ProtectionDbFileName)
	_, err = os.Create(dbFile)
	require.NoError(t, err, "Failed to create db file")

	nonExistingWalletDir := t.TempDir()

	testCases := []struct {
		name                   string
		isWeb3SignerURLFlagSet bool
		dataDir                string
		dataFile               string
		walletDir              string
		validatorClient        *ValidatorClient
		wallet                 *wallet.Wallet
		expectedDataDir        string
		expectedDataFile       string
	}{
		{
			name:             "dataDir differs from default",
			dataDir:          dataDir,
			dataFile:         dataFile,
			expectedDataDir:  dataDir,
			expectedDataFile: dataFile,
		},
		{
			name:             "dataFile exists",
			dataDir:          cmd.DefaultDataDir(),
			dataFile:         dataFile,
			expectedDataDir:  cmd.DefaultDataDir(),
			expectedDataFile: dataFile,
		},
		{
			name:             "wallet is nil",
			dataDir:          cmd.DefaultDataDir(),
			dataFile:         nonExistingDataFile,
			expectedDataDir:  cmd.DefaultDataDir(),
			expectedDataFile: nonExistingDataFile,
		},
		{
			name:     "web3signer url is not set and legacy data file does not exist",
			dataDir:  cmd.DefaultDataDir(),
			dataFile: nonExistingDataFile,
			wallet: wallet.New(&wallet.Config{
				WalletDir:      nonExistingWalletDir,
				KeymanagerKind: keymanager.Derived,
			}),
			expectedDataDir:  cmd.DefaultDataDir(),
			expectedDataFile: nonExistingDataFile,
		},
		{
			name:     "web3signer url is not set and legacy data file does exist",
			dataDir:  cmd.DefaultDataDir(),
			dataFile: nonExistingDataFile,
			wallet: wallet.New(&wallet.Config{
				WalletDir:      walletDir,
				KeymanagerKind: keymanager.Derived,
			}),
			expectedDataDir:  path.Join(walletDir, "derived"),
			expectedDataFile: path.Join(walletDir, "derived", kv.ProtectionDbFileName),
		},
		{
			name:                   "web3signer url is set and legacy data file does not exist",
			isWeb3SignerURLFlagSet: true,
			dataDir:                cmd.DefaultDataDir(),
			dataFile:               nonExistingDataFile,
			walletDir:              nonExistingWalletDir,
			expectedDataDir:        cmd.DefaultDataDir(),
			expectedDataFile:       nonExistingDataFile,
		},
		{
			name:                   "web3signer url is set and legacy data file does exist",
			isWeb3SignerURLFlagSet: true,
			dataDir:                cmd.DefaultDataDir(),
			dataFile:               nonExistingDataFile,
			walletDir:              walletDir,
			expectedDataDir:        walletDir,
			expectedDataFile:       path.Join(walletDir, kv.ProtectionDbFileName),
		},
	}

	for _, tt := range testCases {
		t.Run(tt.name, func(t *testing.T) {
			validatorClient := &ValidatorClient{wallet: tt.wallet}
			actualDataDir, actualDataFile, err := validatorClient.getLegacyDatabaseLocation(
				tt.isWeb3SignerURLFlagSet,
				tt.dataDir,
				tt.dataFile,
				tt.walletDir,
			)

			require.NoError(t, err, "Failed to get legacy database location")

			assert.Equal(t, tt.expectedDataDir, actualDataDir, "data dir should be equal")
			assert.Equal(t, tt.expectedDataFile, actualDataFile, "data file should be equal")
		})

	}

}

// TestClearDB tests clearing the database
func TestClearDB(t *testing.T) {
	for _, isMinimalDatabase := range []bool{false, true} {
		t.Run(fmt.Sprintf("isMinimalDatabase=%v", isMinimalDatabase), func(t *testing.T) {
			hook := logtest.NewGlobal()
			tmp := filepath.Join(t.TempDir(), "datadirtest")
			require.NoError(t, clearDB(t.Context(), tmp, true, isMinimalDatabase))
			require.LogsContain(t, hook, "Removing database")
		})
	}
}

// TestWeb3SignerConfig tests the web3 signer config returns the correct values.
func TestWeb3SignerConfig(t *testing.T) {
	existingKeyFile := filepath.Join(t.TempDir(), "keyfile.txt")
	require.NoError(t, file.WriteFile(existingKeyFile, []byte("0x800077e04f8d7496099b3d30ac5430aea64873a45e5bcfe004d2095babcbf55e21138ff0d5691abc29da190aa32755c6\n")))

	type args struct {
		baseURL          string
		publicKeysOrURLs []string
		persistentFile   string
		pollInterval     time.Duration
	}
	tests := []struct {
		name       string
		args       *args
		want       *remoteweb3signer.SetupConfig
		wantErrMsg string
	}{
		{
			name: "happy path with public keys",
			args: &args{
				baseURL: "http://localhost:8545",
				publicKeysOrURLs: []string{"0xa99a76ed7796f7be22d5b7e85deeb7c5677e88e511e0b337618f8c4eb61349b4bf2d153f649f7b53359fe8b94a38e44c," +
					"0xb89bebc699769726a318c8e9971bd3171297c61aea4a6578a7a4f94b547dcba5bac16a89108b6b6a1fe3695d1a874a0b"},
			},
			want: &remoteweb3signer.SetupConfig{
				BaseEndpoint:          "http://localhost:8545",
				GenesisValidatorsRoot: nil,
				PublicKeysURL:         "",
				ProvidedPublicKeys: []string{
					"0xa99a76ed7796f7be22d5b7e85deeb7c5677e88e511e0b337618f8c4eb61349b4bf2d153f649f7b53359fe8b94a38e44c",
					"0xb89bebc699769726a318c8e9971bd3171297c61aea4a6578a7a4f94b547dcba5bac16a89108b6b6a1fe3695d1a874a0b",
				},
			},
		},
		{
			name: "happy path with external url",
			args: &args{
				baseURL:          "http://localhost:8545",
				publicKeysOrURLs: []string{"http://localhost:8545/api/v1/eth2/publicKeys"},
			},
			want: &remoteweb3signer.SetupConfig{
				BaseEndpoint:          "http://localhost:8545",
				GenesisValidatorsRoot: nil,
				PublicKeysURL:         "http://localhost:8545/api/v1/eth2/publicKeys",
				ProvidedPublicKeys:    nil,
			},
		},
		{
			name: "happy path with external url and poll interval",
			args: &args{
				baseURL:          "http://localhost:8545",
				publicKeysOrURLs: []string{"http://localhost:8545/api/v1/eth2/publicKeys"},
				pollInterval:     5 * time.Minute,
			},
			want: &remoteweb3signer.SetupConfig{
				BaseEndpoint:  "http://localhost:8545",
				PublicKeysURL: "http://localhost:8545/api/v1/eth2/publicKeys",
				PollInterval:  5 * time.Minute,
			},
		},
		{
			name: "Bad base URL",
			args: &args{
				baseURL: "0xa99a76ed7796f7be22d5b7e85deeb7c5677e88,",
				publicKeysOrURLs: []string{"0xa99a76ed7796f7be22d5b7e85deeb7c5677e88e511e0b337618f8c4eb61349b4bf2d153f649f7b53359fe8b94a38e44c," +
					"0xb89bebc699769726a318c8e9971bd3171297c61aea4a6578a7a4f94b547dcba5bac16a89108b6b6a1fe3695d1a874a0b"},
			},
			want:       nil,
			wantErrMsg: "web3signer url 0xa99a76ed7796f7be22d5b7e85deeb7c5677e88, is invalid: invalid URL: parse \"0xa99a76ed7796f7be22d5b7e85deeb7c5677e88,\": invalid URI for request",
		},
		{
			name: "Base URL missing scheme or host",
			args: &args{
				baseURL:          "localhost:8545",
				publicKeysOrURLs: []string{"localhost"},
			},
			want:       nil,
			wantErrMsg: "web3signer url localhost:8545 is invalid: missing scheme or host",
		},
		{
			name: "happy path with persistentFile",
			args: &args{
				baseURL:        "http://localhost:8545",
				persistentFile: existingKeyFile,
			},
			want: &remoteweb3signer.SetupConfig{
				BaseEndpoint: "http://localhost:8545",
				KeyFilePath:  existingKeyFile,
			},
		},
		{
			name: "key file does not exist",
			args: &args{
				baseURL:        "http://localhost:8545",
				persistentFile: "/remote/key/file.txt",
			},
			want:       nil,
			wantErrMsg: "no file exists in remote signer key file path /remote/key/file.txt",
		},
		{
			name: "no public keys or key file provided",
			args: &args{
				baseURL: "http://localhost:8545",
			},
			want:       nil,
			wantErrMsg: "no web3signer public keys or key file path provided",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			app := cli.App{}
			set := flag.NewFlagSet(tt.name, 0)
			set.String("validators-external-signer-url", tt.args.baseURL, "baseUrl")
			set.String(flags.Web3SignerKeyFileFlag.Name, "", "")
			c := &cli.StringSliceFlag{
				Name: "validators-external-signer-public-keys",
			}
			err := c.Apply(set)
			require.NoError(t, err)
			require.NoError(t, set.Set(flags.Web3SignerURLFlag.Name, tt.args.baseURL))
			for _, key := range tt.args.publicKeysOrURLs {
				require.NoError(t, set.Set(flags.Web3SignerPublicValidatorKeysFlag.Name, key))
			}
			if tt.args.persistentFile != "" {
				require.NoError(t, set.Set(flags.Web3SignerKeyFileFlag.Name, tt.args.persistentFile))
			}
			set.Duration(flags.Web3SignerKeyPollIntervalFlag.Name, 0, "")
			if tt.args.pollInterval != 0 {
				require.NoError(t, set.Set(flags.Web3SignerKeyPollIntervalFlag.Name, tt.args.pollInterval.String()))
			}
			cliCtx := cli.NewContext(&app, set, nil)
			got, err := Web3SignerConfig(cliCtx)
			if tt.wantErrMsg != "" {
				require.ErrorContains(t, tt.wantErrMsg, err)
				return
			}
			require.DeepEqual(t, tt.want, got)
		})
	}
}

func Test_parseBeaconApiHeaders(t *testing.T) {
	t.Run("ok", func(t *testing.T) {
		h := parseBeaconApiHeaders("key1=value1,key1=value2,key2=value3")
		assert.Equal(t, 2, len(h))
		assert.DeepEqual(t, []string{"value1", "value2"}, h["key1"])
		assert.DeepEqual(t, []string{"value3"}, h["key2"])
	})
	t.Run("ignores malformed", func(t *testing.T) {
		h := parseBeaconApiHeaders("key1=value1,key2value2,key3=,=key4")
		assert.Equal(t, 1, len(h))
		assert.DeepEqual(t, []string{"value1"}, h["key1"])
	})
}

func TestStatelessMode(t *testing.T) {
	const (
		restSingle = "http://host1:3500"
		restMulti  = "http://host1:3500,http://host2:3500"
		grpcSingle = "host1:4000"
		grpcMulti  = "host1:4000,host2:4000"
	)
	enableLog := "Multiple beacon nodes configured"
	overrideLog := "Ignoring"

	tests := []struct {
		name          string
		restEndpoints string
		grpcEndpoints string
		setStateless  string
		wantLogSubstr string
		gloasEpoch    primitives.Epoch
		wantLogLevel  logrus.Level
		restApi       bool
		want          bool
	}{
		{
			name:          "single rest host stays off",
			restApi:       true,
			gloasEpoch:    100,
			restEndpoints: restSingle,
			want:          false,
		},
		{
			name:          "multiple rest hosts force stateless on",
			restApi:       true,
			gloasEpoch:    100,
			restEndpoints: restMulti,
			want:          true,
			wantLogSubstr: enableLog,
			wantLogLevel:  logrus.InfoLevel,
		},
		{
			name:          "rest provider flag alone selects rest",
			restApi:       false,
			gloasEpoch:    100,
			restEndpoints: restMulti,
			want:          true,
			wantLogSubstr: enableLog,
			wantLogLevel:  logrus.InfoLevel,
		},
		{
			name:          "rest selection ignores grpc hosts",
			restApi:       true,
			gloasEpoch:    100,
			restEndpoints: restSingle,
			grpcEndpoints: grpcMulti,
			want:          false,
		},
		{
			name:          "explicit false is overridden with a warning",
			restApi:       true,
			gloasEpoch:    100,
			restEndpoints: restMulti,
			setStateless:  "false",
			want:          true,
			wantLogSubstr: overrideLog,
			wantLogLevel:  logrus.WarnLevel,
		},
		{
			name:          "explicit true stays on",
			restApi:       true,
			gloasEpoch:    100,
			restEndpoints: restSingle,
			setStateless:  "true",
			want:          true,
		},
		{
			name:          "explicit true with multiple hosts stays on silently",
			restApi:       true,
			gloasEpoch:    100,
			restEndpoints: restMulti,
			setStateless:  "true",
			want:          true,
		},
		{
			name:          "gloas not scheduled stays off silently",
			restApi:       true,
			gloasEpoch:    params.BeaconConfig().FarFutureEpoch,
			restEndpoints: restMulti,
			want:          false,
		},
		{
			name:          "multiple grpc hosts force stateless on",
			restApi:       false,
			gloasEpoch:    100,
			grpcEndpoints: grpcMulti,
			want:          true,
			wantLogSubstr: enableLog,
			wantLogLevel:  logrus.InfoLevel,
		},
		{
			name:          "single grpc host stays off",
			restApi:       false,
			gloasEpoch:    100,
			grpcEndpoints: grpcSingle,
			want:          false,
		},
		{
			name:          "trailing comma is not a second host",
			restApi:       true,
			gloasEpoch:    100,
			restEndpoints: restSingle + ",",
			want:          false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			params.SetupTestConfigCleanup(t)
			cfg := params.BeaconConfig().Copy()
			cfg.GloasForkEpoch = tt.gloasEpoch
			params.OverrideBeaconConfig(cfg)

			resetCfg := features.InitWithReset(&features.Flags{EnableBeaconRESTApi: tt.restApi})
			defer resetCfg()

			hook := logtest.NewGlobal()
			app := cli.App{}
			set := flag.NewFlagSet("test", 0)
			set.String(flags.BeaconRESTApiProviderFlag.Name, "", "")
			set.String(flags.BeaconRPCProviderFlag.Name, "", "")
			set.Bool(flags.EnableStatelessFlag.Name, false, "")
			if tt.restEndpoints != "" {
				require.NoError(t, set.Set(flags.BeaconRESTApiProviderFlag.Name, tt.restEndpoints))
			}
			if tt.grpcEndpoints != "" {
				require.NoError(t, set.Set(flags.BeaconRPCProviderFlag.Name, tt.grpcEndpoints))
			}
			if tt.setStateless != "" {
				require.NoError(t, set.Set(flags.EnableStatelessFlag.Name, tt.setStateless))
			}
			cliCtx := cli.NewContext(&app, set, nil)

			assert.Equal(t, tt.want, statelessMode(cliCtx))
			if tt.wantLogSubstr == "" {
				require.LogsDoNotContain(t, hook, enableLog)
				require.LogsDoNotContain(t, hook, overrideLog)
				return
			}
			require.LogsContain(t, hook, tt.wantLogSubstr)
			for _, entry := range hook.AllEntries() {
				if strings.Contains(entry.Message, tt.wantLogSubstr) {
					assert.Equal(t, tt.wantLogLevel, entry.Level)
				}
			}
		})
	}
}

func TestRegisterValidatorService_DistributedFlag(t *testing.T) {
	tests := []struct {
		name                string
		enableBeaconRESTApi bool
		wantErrMsg          string
	}{
		{
			name:                "fails when distributed is true but REST API is false",
			enableBeaconRESTApi: false,
			wantErrMsg:          "--distributed requires --enable-beacon-rest-api",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetCfg := features.InitWithReset(&features.Flags{EnableBeaconRESTApi: tt.enableBeaconRESTApi})
			defer resetCfg()

			app := cli.App{}
			set := flag.NewFlagSet("test", 0)
			set.Bool(flags.EnableDistributed.Name, false, "")
			require.NoError(t, set.Set(flags.EnableDistributed.Name, "true"))
			cliCtx := cli.NewContext(&app, set, nil)

			c := &ValidatorClient{}
			err := c.registerValidatorService(cliCtx)

			require.NotNil(t, err)
			require.ErrorContains(t, tt.wantErrMsg, err)
		})
	}
}

func TestAuthTokenPath(t *testing.T) {
	walletDir := t.TempDir()
	tokenFile := filepath.Join(t.TempDir(), "token")
	defaultWalletDir := filepath.Join(flags.DefaultValidatorDir(), flags.WalletDefaultDirName)

	tests := []struct {
		name      string
		walletDir string
		tokenFile string
		want      string
	}{
		{
			name: "no flags",
			want: filepath.Join(defaultWalletDir, api.AuthTokenFileName),
		},
		{
			name:      "wallet dir only",
			walletDir: walletDir,
			want:      filepath.Join(walletDir, api.AuthTokenFileName),
		},
		{
			name:      "token file only",
			tokenFile: tokenFile,
			want:      tokenFile,
		},
		{
			name:      "wallet dir and token file",
			walletDir: walletDir,
			tokenFile: tokenFile,
			want:      tokenFile,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Use the real flag definitions, so their default values apply.
			app := cli.App{}
			set := flag.NewFlagSet("test", 0)
			require.NoError(t, flags.WalletDirFlag.Apply(set))
			require.NoError(t, flags.AuthTokenPathFlag.Apply(set))
			if tt.walletDir != "" {
				require.NoError(t, set.Set(flags.WalletDirFlag.Name, tt.walletDir))
			}
			if tt.tokenFile != "" {
				require.NoError(t, set.Set(flags.AuthTokenPathFlag.Name, tt.tokenFile))
			}
			cliCtx := cli.NewContext(&app, set, nil)

			require.Equal(t, tt.want, authTokenPath(cliCtx))
		})
	}
}

func TestNewXMSSKeymanager(t *testing.T) {
	// newContext returns a CLI context with --xmss-keys-dir set to `keysDir` and --xmss-secrets-dir to `secretsDir`.
	newContext := func(t *testing.T, keysDir, secretsDir string) *cli.Context {
		set := flag.NewFlagSet("test", 0)
		set.String(flags.XMSSKeysDirFlag.Name, keysDir, "")
		set.String(flags.XMSSSecretsDirFlag.Name, secretsDir, "")

		return cli.NewContext(&cli.App{}, set, nil)
	}

	// setPQForkEpoch sets the PQ fork at `epoch` until the end of the test.
	setPQForkEpoch := func(t *testing.T, epoch primitives.Epoch) {
		params.SetupTestConfigCleanup(t)
		config := params.BeaconConfig().Copy()
		config.PQForkEpoch = epoch
		params.OverrideBeaconConfig(config)
	}

	t.Run("no flag", func(t *testing.T) {
		km, err := newXMSSKeymanager(newContext(t, "", ""))
		require.NoError(t, err)
		require.Equal(t, true, km == nil)
	})

	t.Run("keys directory alone", func(t *testing.T) {
		_, err := newXMSSKeymanager(newContext(t, t.TempDir(), ""))
		require.ErrorContains(t, "must be set together", err)
	})

	t.Run("secrets directory alone", func(t *testing.T) {
		_, err := newXMSSKeymanager(newContext(t, "", t.TempDir()))
		require.ErrorContains(t, "must be set together", err)
	})

	t.Run("with web3signer", func(t *testing.T) {
		set := flag.NewFlagSet("test", 0)
		set.String(flags.XMSSKeysDirFlag.Name, t.TempDir(), "")
		set.String(flags.XMSSSecretsDirFlag.Name, t.TempDir(), "")
		set.String(flags.Web3SignerURLFlag.Name, "", "")
		require.NoError(t, set.Set(flags.Web3SignerURLFlag.Name, "http://localhost:9000"))

		_, err := newXMSSKeymanager(cli.NewContext(&cli.App{}, set, nil))
		require.ErrorContains(t, "cannot be used with --validators-external-signer-url", err)
	})

	t.Run("no PQ fork at genesis", func(t *testing.T) {
		setPQForkEpoch(t, 1)

		_, err := newXMSSKeymanager(newContext(t, t.TempDir(), t.TempDir()))
		require.ErrorContains(t, "requires a PQ fork at genesis", err)
	})

	t.Run("missing keys directory", func(t *testing.T) {
		setPQForkEpoch(t, 0)

		_, err := newXMSSKeymanager(newContext(t, filepath.Join(t.TempDir(), "missing"), t.TempDir()))
		require.ErrorIs(t, err, os.ErrNotExist)
	})

	t.Run("empty keys directory", func(t *testing.T) {
		setPQForkEpoch(t, 0)

		km, err := newXMSSKeymanager(newContext(t, t.TempDir(), t.TempDir()))
		require.NoError(t, err)
		require.Equal(t, 0, len(km.Accounts()))
	})
}

func TestCheckSigningProtectionRecords(t *testing.T) {
	pubkey1 := [fieldparams.XMSSPubkeyLength]byte{1}
	pubkey2 := [fieldparams.XMSSPubkeyLength]byte{2}
	km := pqkeys.NewKeymanager([]pqkeys.Account{pqkeys.NewAccount(pubkey1, [32]byte{}), pqkeys.NewAccount(pubkey2, [32]byte{})})

	// newContext returns a CLI context with --init-signing-protection set to `initSigningProtection`.
	newContext := func(initSigningProtection bool) *cli.Context {
		set := flag.NewFlagSet("test", 0)
		set.Bool(flags.InitSigningProtectionFlag.Name, initSigningProtection, "")

		return cli.NewContext(&cli.App{}, set, nil)
	}

	t.Run("not in the PQ fork", func(t *testing.T) {
		require.NoError(t, checkSigningProtectionRecords(newContext(false), t.TempDir(), nil))
	})

	t.Run("all records", func(t *testing.T) {
		databasePath := t.TempDir()
		store, err := signingprotection.NewStore(databasePath, [32]byte{})
		require.NoError(t, err)
		for _, pubkey := range [][fieldparams.XMSSPubkeyLength]byte{pubkey1, pubkey2} {
			_, err := store.Initialize(pubkey)
			require.NoError(t, err)
		}

		require.NoError(t, checkSigningProtectionRecords(newContext(false), databasePath, km))
	})

	t.Run("missing record", func(t *testing.T) {
		databasePath := t.TempDir()
		store, err := signingprotection.NewStore(databasePath, [32]byte{})
		require.NoError(t, err)
		_, err = store.Initialize(pubkey1)
		require.NoError(t, err)

		err = checkSigningProtectionRecords(newContext(false), databasePath, km)
		require.ErrorContains(t, "1 of 2 validators have no signing protection record", err)
		require.ErrorContains(t, fmt.Sprintf("%#x", pubkey2), err)
		require.ErrorContains(t, "--init-signing-protection", err)
	})

	// newKeymanager returns a keymanager of `count` XMSS keys.
	newKeymanager := func(count int) *pqkeys.Keymanager {
		accounts := make([]pqkeys.Account, 0, count)
		for i := range count {
			accounts = append(accounts, pqkeys.NewAccount([fieldparams.XMSSPubkeyLength]byte{byte(i + 1)}, [32]byte{}))
		}

		return pqkeys.NewKeymanager(accounts)
	}

	t.Run("all missing records listed", func(t *testing.T) {
		err := checkSigningProtectionRecords(newContext(false), t.TempDir(), newKeymanager(5))
		require.ErrorContains(t, fmt.Sprintf("%#x):", [fieldparams.XMSSPubkeyLength]byte{5}), err)
	})

	t.Run("more missing records than listed", func(t *testing.T) {
		err := checkSigningProtectionRecords(newContext(false), t.TempDir(), newKeymanager(6))
		require.ErrorContains(t, "6 of 6 validators have no signing protection record", err)
		require.ErrorContains(t, fmt.Sprintf("%#x, ...):", [fieldparams.XMSSPubkeyLength]byte{5}), err)
	})

	t.Run("missing records with the flag", func(t *testing.T) {
		require.NoError(t, checkSigningProtectionRecords(newContext(true), t.TempDir(), km))
	})
}
