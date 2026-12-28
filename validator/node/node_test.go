package node

import (
	"context"
	"flag"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/OffchainLabs/prysm/v7/api"
	"github.com/OffchainLabs/prysm/v7/api/rest"
	"github.com/OffchainLabs/prysm/v7/cmd"
	"github.com/OffchainLabs/prysm/v7/cmd/validator/flags"
	"github.com/OffchainLabs/prysm/v7/config/features"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/io/file"
	"github.com/OffchainLabs/prysm/v7/testing/assert"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/validator/accounts"
	"github.com/OffchainLabs/prysm/v7/validator/accounts/wallet"
	"github.com/OffchainLabs/prysm/v7/validator/db/filesystem"
	"github.com/OffchainLabs/prysm/v7/validator/db/kv"
	"github.com/OffchainLabs/prysm/v7/validator/keymanager"
	remoteweb3signer "github.com/OffchainLabs/prysm/v7/validator/keymanager/remote-web3signer"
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

// genesisServer returns a beacon node answering the genesis requests with `statuses` in turn, then with the last one forever.
// A 200 status answers `genesisTime`.
func genesisServer(t *testing.T, genesisTime time.Time, statuses ...int) (*httptest.Server, *atomic.Int64) {
	requests := new(atomic.Int64)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/eth/v1/beacon/genesis", r.URL.Path)

		index := min(int(requests.Add(1))-1, len(statuses)-1)
		status := statuses[index]

		w.Header().Set("Content-Type", api.JsonMediaType)
		w.WriteHeader(status)

		if status != http.StatusOK {
			_, err := fmt.Fprintf(w, `{"code":%d,"message":"failure"}`, status)
			require.NoError(t, err)
			return
		}

		_, err := fmt.Fprintf(
			w,
			`{"data":{"genesis_time":"%d","genesis_validators_root":"0x%064x","genesis_fork_version":"0x00000000"}}`,
			genesisTime.Unix(), 0,
		)
		require.NoError(t, err)
	}))
	t.Cleanup(server.Close)

	return server, requests
}

func TestIsPQForkActive(t *testing.T) {
	slotsPerEpoch := params.BeaconConfig().SlotsPerEpoch
	epochDuration := time.Duration(slotsPerEpoch) * params.BeaconConfig().SlotDuration()

	tests := []struct {
		name         string
		forkEpoch    primitives.Epoch
		genesisTime  time.Time
		status       int
		want         bool
		wantRequests int64
	}{
		{name: "fork not scheduled", forkEpoch: params.BeaconConfig().FarFutureEpoch, status: http.StatusOK, want: false},
		{name: "fork at genesis", forkEpoch: 0, status: http.StatusOK, want: true},
		{name: "fork reached", forkEpoch: 2, genesisTime: time.Now().Add(-3 * epochDuration), status: http.StatusOK, want: true, wantRequests: 1},
		{name: "fork not reached", forkEpoch: 2, genesisTime: time.Now().Add(-epochDuration), status: http.StatusOK, want: false, wantRequests: 1},
		{name: "chain not started", forkEpoch: 2, status: http.StatusNotFound, want: false, wantRequests: 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			params.SetupTestConfigCleanup(t)
			cfg := params.BeaconConfig().Copy()
			cfg.PQForkEpoch = tt.forkEpoch
			params.OverrideBeaconConfig(cfg)

			server, requests := genesisServer(t, tt.genesisTime, tt.status)

			app := cli.App{}
			set := flag.NewFlagSet("test", 0)
			set.String(flags.BeaconRESTApiProviderFlag.Name, server.URL, "")
			set.String(flags.BeaconRESTApiHeaders.Name, "", "")
			cliCtx := cli.NewContext(&app, set, nil)

			active, err := isPQForkActive(t.Context(), cliCtx)
			require.NoError(t, err)
			require.Equal(t, tt.want, active)
			require.Equal(t, tt.wantRequests, requests.Load())
		})
	}
}

func TestIsPQForkActiveAt(t *testing.T) {
	genesisTime := time.Unix(1_000_000, 0)
	forkTime := genesisTime.Add(time.Duration(2*params.BeaconConfig().SlotsPerEpoch) * params.BeaconConfig().SlotDuration())

	tests := []struct {
		name string
		now  time.Time
		want bool
	}{
		{name: "before genesis", now: genesisTime.Add(-time.Second), want: false},
		{name: "before the fork", now: forkTime.Add(-time.Second), want: false},
		{name: "at the fork", now: forkTime, want: true},
		{name: "after the fork", now: forkTime.Add(time.Second), want: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			active, err := isPQForkActiveAt(tt.now, genesisTime, 2)
			require.NoError(t, err)
			require.Equal(t, tt.want, active)
		})
	}
}

func TestBeaconGenesisTime(t *testing.T) {
	genesisTime := time.Unix(1_000_000, 0)

	handler := func(t *testing.T, server *httptest.Server) rest.Handler {
		provider, err := rest.NewRestConnectionProvider(server.URL)
		require.NoError(t, err)
		return provider.Handler()
	}

	t.Run("started chain", func(t *testing.T) {
		server, _ := genesisServer(t, genesisTime, http.StatusOK)

		actual, started, err := beaconGenesisTime(t.Context(), handler(t, server), time.Millisecond)
		require.NoError(t, err)
		require.Equal(t, true, started)
		require.Equal(t, genesisTime, actual)
	})

	t.Run("chain not started", func(t *testing.T) {
		server, _ := genesisServer(t, genesisTime, http.StatusNotFound)

		_, started, err := beaconGenesisTime(t.Context(), handler(t, server), time.Millisecond)
		require.NoError(t, err)
		require.Equal(t, false, started)
	})

	t.Run("retries while the beacon node fails", func(t *testing.T) {
		server, requests := genesisServer(t, genesisTime, http.StatusServiceUnavailable, http.StatusServiceUnavailable, http.StatusOK)

		actual, started, err := beaconGenesisTime(t.Context(), handler(t, server), time.Millisecond)
		require.NoError(t, err)
		require.Equal(t, true, started)
		require.Equal(t, genesisTime, actual)
		require.Equal(t, int64(3), requests.Load())
	})

	t.Run("stops when the context is done", func(t *testing.T) {
		server, _ := genesisServer(t, genesisTime, http.StatusServiceUnavailable)

		ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
		defer cancel()

		_, _, err := beaconGenesisTime(ctx, handler(t, server), time.Millisecond)
		require.ErrorContains(t, "wait for the beacon node", err)
	})
}

func TestClearPQDB(t *testing.T) {
	t.Run("forced clear removes the configuration only", func(t *testing.T) {
		dataDir := t.TempDir()
		store := filesystem.NewConfigurationStore(dataDir)
		require.NoError(t, store.SaveGraffitiOrderedIndex(t.Context(), 1))

		signingProtection := filepath.Join(dataDir, "signing-protection")
		require.NoError(t, os.Mkdir(signingProtection, 0o700))

		require.NoError(t, clearPQDB(store, true))

		exists, err := store.HasConfiguration()
		require.NoError(t, err)
		require.Equal(t, false, exists)

		_, err = os.Stat(signingProtection)
		require.NoError(t, err)
	})
}
