package rpc

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/OffchainLabs/prysm/v7/cmd/validator/flags"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/config/proposer"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/consensus-types/validator"
	"github.com/OffchainLabs/prysm/v7/crypto/bls"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	"github.com/OffchainLabs/prysm/v7/io/file"
	eth "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/assert"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	validatormock "github.com/OffchainLabs/prysm/v7/testing/validator-mock"
	"github.com/OffchainLabs/prysm/v7/validator/accounts"
	"github.com/OffchainLabs/prysm/v7/validator/accounts/iface"
	"github.com/OffchainLabs/prysm/v7/validator/client"
	dbCommon "github.com/OffchainLabs/prysm/v7/validator/db/common"
	"github.com/OffchainLabs/prysm/v7/validator/db/filesystem"
	DBIface "github.com/OffchainLabs/prysm/v7/validator/db/iface"
	"github.com/OffchainLabs/prysm/v7/validator/db/kv"
	dbtest "github.com/OffchainLabs/prysm/v7/validator/db/testing"
	"github.com/OffchainLabs/prysm/v7/validator/keymanager"
	"github.com/OffchainLabs/prysm/v7/validator/keymanager/derived"
	remoteweb3signer "github.com/OffchainLabs/prysm/v7/validator/keymanager/remote-web3signer"
	"github.com/OffchainLabs/prysm/v7/validator/slashing-protection-history/format"
	mocks "github.com/OffchainLabs/prysm/v7/validator/testing"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/google/uuid"
	keystorev4 "github.com/wealdtech/go-eth2-wallet-encryptor-keystorev4"
	"go.uber.org/mock/gomock"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const strongPass = "29384283xasjasd32%%&*@*#*"

var defaultWalletPath = filepath.Join(flags.DefaultValidatorDir(), flags.WalletDefaultDirName)

func createRandomKeystore(t testing.TB, password string) *keymanager.Keystore {
	encryptor := keystorev4.New()
	id, err := uuid.NewRandom()
	require.NoError(t, err)
	validatingKey, err := bls.RandKey()
	require.NoError(t, err)
	pubKey := validatingKey.PublicKey().Marshal()
	cryptoFields, err := encryptor.Encrypt(validatingKey.Marshal(), password)
	require.NoError(t, err)
	return &keymanager.Keystore{
		Crypto:      cryptoFields,
		Pubkey:      fmt.Sprintf("%x", pubKey),
		ID:          id.String(),
		Version:     encryptor.Version(),
		Description: encryptor.Name(),
	}
}

func TestServer_ListKeystores(t *testing.T) {
	ctx := t.Context()
	t.Run("wallet not ready", func(t *testing.T) {
		vs := validatormock.NewMockValidatorService(gomock.NewController(t))
		vs.EXPECT().RemoteSignerConfig().Return(nil).AnyTimes()
		s := Server{
			validatorService: vs,
		}
		req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/eth/v1/keystores"), nil)
		w := httptest.NewRecorder()
		w.Body = &bytes.Buffer{}
		s.ListKeystores(w, req)
		require.NotEqual(t, http.StatusOK, w.Code)
		require.StringContains(t, "Prysm Wallet not initialized. Please create a new wallet.", w.Body.String())
	})

	localWalletDir := setupWalletDir(t)
	defaultWalletPath = localWalletDir
	opts := []accounts.Option{
		accounts.WithWalletDir(defaultWalletPath),
		accounts.WithKeymanagerType(keymanager.Derived),
		accounts.WithWalletPassword(strongPass),
		accounts.WithSkipMnemonicConfirm(true),
	}
	acc, err := accounts.NewCLIManager(opts...)
	require.NoError(t, err)
	w, err := acc.WalletCreate(ctx)
	require.NoError(t, err)
	km, err := w.InitializeKeymanager(ctx, iface.InitKeymanagerConfig{ListenForChanges: false})
	require.NoError(t, err)
	vs := validatormock.NewMockValidatorService(gomock.NewController(t))
	vs.EXPECT().RemoteSignerConfig().Return(nil).AnyTimes()
	vs.EXPECT().Keymanager().Return(km, nil).AnyTimes()
	s := &Server{
		walletInitialized: true,
		wallet:            w,
		validatorService:  vs,
	}
	numAccounts := 50
	dr, ok := km.(*derived.Keymanager)
	require.Equal(t, true, ok)
	err = dr.RecoverAccountsFromMnemonic(ctx, mocks.TestMnemonic, derived.DefaultMnemonicLanguage, "", numAccounts)
	require.NoError(t, err)
	expectedKeys, err := dr.FetchValidatingPublicKeys(ctx)
	require.NoError(t, err)

	t.Run("returns proper data with existing keystores", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/eth/v1/keystores"), nil)
		wr := httptest.NewRecorder()
		wr.Body = &bytes.Buffer{}
		s.ListKeystores(wr, req)
		require.Equal(t, http.StatusOK, wr.Code)
		resp := &ListKeystoresResponse{}
		require.NoError(t, json.Unmarshal(wr.Body.Bytes(), resp))
		require.Equal(t, numAccounts, len(resp.Data))
		for i := range numAccounts {
			require.DeepEqual(t, hexutil.Encode(expectedKeys[i][:]), resp.Data[i].ValidatingPubkey)
			require.Equal(
				t,
				fmt.Sprintf(derived.ValidatingKeyDerivationPathTemplate, i),
				resp.Data[i].DerivationPath,
			)
		}
	})
	t.Run("calling list remote while using a local wallet returns empty", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/eth/v1/remotekeys"), nil)
		wr := httptest.NewRecorder()
		wr.Body = &bytes.Buffer{}
		s.ListRemoteKeys(wr, req)
		require.Equal(t, http.StatusOK, wr.Code)
		resp := &ListRemoteKeysResponse{}
		require.NoError(t, json.Unmarshal(wr.Body.Bytes(), resp))
		require.Equal(t, 0, len(resp.Data))
	})
}

func TestServer_ImportKeystores(t *testing.T) {
	ctx := t.Context()
	localWalletDir := setupWalletDir(t)
	defaultWalletPath = localWalletDir
	opts := []accounts.Option{
		accounts.WithWalletDir(defaultWalletPath),
		accounts.WithKeymanagerType(keymanager.Derived),
		accounts.WithWalletPassword(strongPass),
		accounts.WithSkipMnemonicConfirm(true),
	}
	acc, err := accounts.NewCLIManager(opts...)
	require.NoError(t, err)
	w, err := acc.WalletCreate(ctx)
	require.NoError(t, err)
	km, err := w.InitializeKeymanager(ctx, iface.InitKeymanagerConfig{ListenForChanges: false})
	require.NoError(t, err)
	vs := validatormock.NewMockValidatorService(gomock.NewController(t))
	vs.EXPECT().RemoteSignerConfig().Return(nil).AnyTimes()
	vs.EXPECT().Keymanager().Return(km, nil).AnyTimes()
	s := &Server{
		walletInitialized: true,
		wallet:            w,
		validatorService:  vs,
	}
	t.Run("200 response even if faulty keystore in request", func(t *testing.T) {
		request := &ImportKeystoresRequest{
			Keystores: []string{"hi"},
			Passwords: []string{"hi"},
		}

		var buf bytes.Buffer
		err = json.NewEncoder(&buf).Encode(request)
		require.NoError(t, err)

		req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/eth/v1/keystores"), &buf)
		wr := httptest.NewRecorder()
		wr.Body = &bytes.Buffer{}
		s.ImportKeystores(wr, req)
		require.Equal(t, http.StatusOK, wr.Code)
		resp := &ImportKeystoresResponse{}
		require.NoError(t, json.Unmarshal(wr.Body.Bytes(), resp))
		require.Equal(t, 1, len(resp.Data))
		require.Equal(t, keymanager.StatusError, resp.Data[0].Status)
	})
	t.Run("200 response even if  no passwords in request", func(t *testing.T) {
		request := &ImportKeystoresRequest{
			Keystores: []string{"hi"},
			Passwords: []string{},
		}

		var buf bytes.Buffer
		err = json.NewEncoder(&buf).Encode(request)
		require.NoError(t, err)

		req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/eth/v1/keystores"), &buf)
		wr := httptest.NewRecorder()
		wr.Body = &bytes.Buffer{}
		s.ImportKeystores(wr, req)
		require.Equal(t, http.StatusOK, wr.Code)
		resp := &ImportKeystoresResponse{}
		require.NoError(t, json.Unmarshal(wr.Body.Bytes(), resp))
		require.Equal(t, 1, len(resp.Data))
		require.Equal(t, keymanager.StatusError, resp.Data[0].Status)
	})
	t.Run("200 response even if  keystores more than passwords in request", func(t *testing.T) {
		request := &ImportKeystoresRequest{
			Keystores: []string{"hi", "hi"},
			Passwords: []string{"hi"},
		}

		var buf bytes.Buffer
		err = json.NewEncoder(&buf).Encode(request)
		require.NoError(t, err)

		req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/eth/v1/keystores"), &buf)
		wr := httptest.NewRecorder()
		wr.Body = &bytes.Buffer{}
		s.ImportKeystores(wr, req)
		require.Equal(t, http.StatusOK, wr.Code)
		resp := &ImportKeystoresResponse{}
		require.NoError(t, json.Unmarshal(wr.Body.Bytes(), resp))
		require.Equal(t, 2, len(resp.Data))
		require.Equal(t, fmt.Sprintf("%v", keymanager.StatusError), strings.ToLower(string(resp.Data[0].Status))) // make sure it's lower case
	})
	t.Run("200 response even if number of passwords does not match number of keystores", func(t *testing.T) {
		request := &ImportKeystoresRequest{
			Keystores: []string{"hi"},
			Passwords: []string{"hi", "hi"},
		}

		var buf bytes.Buffer
		err = json.NewEncoder(&buf).Encode(request)
		require.NoError(t, err)

		req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/eth/v1/keystores"), &buf)
		wr := httptest.NewRecorder()
		wr.Body = &bytes.Buffer{}
		s.ImportKeystores(wr, req)
		require.Equal(t, http.StatusOK, wr.Code)
		resp := &ImportKeystoresResponse{}
		require.NoError(t, json.Unmarshal(wr.Body.Bytes(), resp))
		require.Equal(t, 1, len(resp.Data))
		require.Equal(t, keymanager.StatusError, resp.Data[0].Status)
	})
	t.Run("200 response even if faulty slashing protection data", func(t *testing.T) {
		numKeystores := 5
		password := "12345678"
		encodedKeystores := make([]string, numKeystores)
		passwords := make([]string, numKeystores)
		for i := range numKeystores {
			enc, err := json.Marshal(createRandomKeystore(t, password))
			encodedKeystores[i] = string(enc)
			require.NoError(t, err)
			passwords[i] = password
		}

		request := &ImportKeystoresRequest{
			Keystores:          encodedKeystores,
			Passwords:          passwords,
			SlashingProtection: "foobar",
		}

		var buf bytes.Buffer
		err = json.NewEncoder(&buf).Encode(request)
		require.NoError(t, err)

		req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/eth/v1/keystores"), &buf)
		wr := httptest.NewRecorder()
		wr.Body = &bytes.Buffer{}
		s.ImportKeystores(wr, req)
		require.Equal(t, http.StatusOK, wr.Code)
		resp := &ImportKeystoresResponse{}
		require.NoError(t, json.Unmarshal(wr.Body.Bytes(), resp))
		require.Equal(t, numKeystores, len(resp.Data))
		for _, st := range resp.Data {
			require.Equal(t, keymanager.StatusError, st.Status)
		}
	})

	for _, isSlashingProtectionMinimal := range []bool{false, true} {
		t.Run(fmt.Sprintf("returns proper statuses for keystores in request/isSlashingProtectionMininal:%v", isSlashingProtectionMinimal), func(t *testing.T) {
			numKeystores := 5
			password := "12345678"
			keystores := make([]*keymanager.Keystore, numKeystores)
			passwords := make([]string, numKeystores)
			publicKeys := make([][fieldparams.BLSPubkeyLength]byte, numKeystores)
			for i := range numKeystores {
				keystores[i] = createRandomKeystore(t, password)
				pubKey, err := hexutil.Decode("0x" + keystores[i].Pubkey)
				require.NoError(t, err)
				publicKeys[i] = bytesutil.ToBytes48(pubKey)
				passwords[i] = password
			}

			// Create a validator database.
			var validatorDB DBIface.ValidatorDB
			if isSlashingProtectionMinimal {
				validatorDB, err = filesystem.NewStore(defaultWalletPath, &filesystem.Config{
					PubKeys: publicKeys,
				})
			} else {
				validatorDB, err = kv.NewKVStore(ctx, defaultWalletPath, &kv.Config{
					PubKeys: publicKeys,
				})
			}
			require.NoError(t, err)
			s.db = validatorDB

			// Have to close it after import is done otherwise it complains db is not open.
			defer func() {
				require.NoError(t, validatorDB.Close())
			}()
			encodedKeystores := make([]string, numKeystores)
			for i := range numKeystores {
				enc, err := json.Marshal(keystores[i])
				require.NoError(t, err)
				encodedKeystores[i] = string(enc)
			}

			// Generate mock slashing history.
			attestingHistory := make([][]*dbCommon.AttestationRecord, 0)
			proposalHistory := make([]dbCommon.ProposalHistoryForPubkey, len(publicKeys))
			for i := range publicKeys {
				proposalHistory[i].Proposals = make([]dbCommon.Proposal, 0)
			}
			mockJSON, err := mocks.MockSlashingProtectionJSON(publicKeys, attestingHistory, proposalHistory)
			require.NoError(t, err)

			// JSON encode the protection JSON and save it.
			encodedSlashingProtection, err := json.Marshal(mockJSON)
			require.NoError(t, err)

			request := &ImportKeystoresRequest{
				Keystores:          encodedKeystores,
				Passwords:          passwords,
				SlashingProtection: string(encodedSlashingProtection),
			}

			var buf bytes.Buffer
			err = json.NewEncoder(&buf).Encode(request)
			require.NoError(t, err)

			req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/eth/v1/keystores"), &buf)
			wr := httptest.NewRecorder()
			wr.Body = &bytes.Buffer{}
			s.ImportKeystores(wr, req)
			require.Equal(t, http.StatusOK, wr.Code)
			resp := &ImportKeystoresResponse{}
			require.NoError(t, json.Unmarshal(wr.Body.Bytes(), resp))
			require.Equal(t, numKeystores, len(resp.Data))
			for _, st := range resp.Data {
				require.Equal(t, keymanager.StatusImported, st.Status)
			}
		})
	}
}

func TestServer_ImportKeystores_WrongKeymanagerKind(t *testing.T) {
	ctx := t.Context()
	root := make([]byte, fieldparams.RootLength)
	root[0] = 1
	config := &remoteweb3signer.SetupConfig{
		BaseEndpoint:          "http://example.com",
		GenesisValidatorsRoot: root,
		ProvidedPublicKeys:    []string{"0xa2b5aaad9c6efefe7bb9b1243a043404f3362937cfb6b31833929833173f476630ea2cfeb0d9ddf15f97ca8685948820"},
	}
	km, err := remoteweb3signer.NewKeymanager(ctx, config)
	require.NoError(t, err)
	vs := validatormock.NewMockValidatorService(gomock.NewController(t))
	vs.EXPECT().Keymanager().Return(km, nil).AnyTimes()
	vs.EXPECT().RemoteSignerConfig().Return(config).AnyTimes()
	s := &Server{
		walletInitialized: true,
		validatorService:  vs,
	}

	request := &ImportKeystoresRequest{
		Keystores: []string{"hi"},
		Passwords: []string{"hi"},
	}

	var buf bytes.Buffer
	err = json.NewEncoder(&buf).Encode(request)
	require.NoError(t, err)

	req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/eth/v1/keystores"), &buf)
	wr := httptest.NewRecorder()
	wr.Body = &bytes.Buffer{}
	s.ImportKeystores(wr, req)
	require.Equal(t, http.StatusOK, wr.Code)
	resp := &ImportKeystoresResponse{}
	require.NoError(t, json.Unmarshal(wr.Body.Bytes(), resp))
	require.Equal(t, 1, len(resp.Data))
	require.Equal(t, keymanager.StatusError, resp.Data[0].Status)
	require.Equal(t, "Keymanager kind *remote_web3signer.Keymanager cannot import local keys", resp.Data[0].Message)
}

func TestServer_DeleteKeystores(t *testing.T) {
	for _, isSlashingProtectionMinimal := range []bool{false, true} {
		ctx := t.Context()
		srv := setupServerWithWallet(t)

		// We recover 3 accounts from a test mnemonic.
		numAccounts := 3
		km, er := srv.validatorService.Keymanager()
		require.NoError(t, er)
		dr, ok := km.(*derived.Keymanager)
		require.Equal(t, true, ok)
		err := dr.RecoverAccountsFromMnemonic(ctx, mocks.TestMnemonic, derived.DefaultMnemonicLanguage, "", numAccounts)
		require.NoError(t, err)
		publicKeys, err := dr.FetchValidatingPublicKeys(ctx)
		require.NoError(t, err)

		// Create a validator database.
		var validatorDB DBIface.ValidatorDB
		if isSlashingProtectionMinimal {
			validatorDB, err = filesystem.NewStore(defaultWalletPath, &filesystem.Config{
				PubKeys: publicKeys,
			})
		} else {
			validatorDB, err = kv.NewKVStore(ctx, defaultWalletPath, &kv.Config{
				PubKeys: publicKeys,
			})
		}
		require.NoError(t, err)
		srv.db = validatorDB

		// Have to close it after import is done otherwise it complains db is not open.
		defer func() {
			require.NoError(t, validatorDB.Close())
		}()

		// Generate mock slashing history.
		attestingHistory := make([][]*dbCommon.AttestationRecord, 0)
		proposalHistory := make([]dbCommon.ProposalHistoryForPubkey, len(publicKeys))
		for i := range publicKeys {
			proposalHistory[i].Proposals = make([]dbCommon.Proposal, 0)
		}
		mockJSON, err := mocks.MockSlashingProtectionJSON(publicKeys, attestingHistory, proposalHistory)
		require.NoError(t, err)

		// JSON encode the protection JSON and import it into the validator DB.
		encoded, err := json.Marshal(mockJSON)
		require.NoError(t, err)
		require.NoError(t, srv.db.ImportStandardProtectionJSON(ctx, bytes.NewBuffer(encoded)))
		t.Run(fmt.Sprintf("no slashing protection response if no keys in request even if we have a history in DB/mininalSlaghinProtection:%v", isSlashingProtectionMinimal), func(t *testing.T) {
			request := &DeleteKeystoresRequest{
				Pubkeys: nil,
			}

			var buf bytes.Buffer
			err = json.NewEncoder(&buf).Encode(request)
			require.NoError(t, err)
			req := httptest.NewRequest(http.MethodDelete, fmt.Sprintf("/eth/v1/keystores"), &buf)
			wr := httptest.NewRecorder()
			wr.Body = &bytes.Buffer{}
			srv.DeleteKeystores(wr, req)
			require.Equal(t, http.StatusOK, wr.Code)
			resp := &DeleteKeystoresResponse{}
			require.NoError(t, json.Unmarshal(wr.Body.Bytes(), resp))
			require.Equal(t, "", resp.SlashingProtection)
		})

		// For ease of test setup, we'll give each public key a string identifier.
		publicKeysWithId := map[string][fieldparams.BLSPubkeyLength]byte{
			"a": publicKeys[0],
			"b": publicKeys[1],
			"c": publicKeys[2],
		}

		type keyCase struct {
			id                 string
			wantProtectionData bool
		}
		tests := []struct {
			keys         []*keyCase
			wantStatuses []keymanager.KeyStatusType
		}{
			{
				keys: []*keyCase{
					{id: "a", wantProtectionData: true},
					{id: "a", wantProtectionData: true},
					{id: "d"},
					{id: "c", wantProtectionData: true},
				},
				wantStatuses: []keymanager.KeyStatusType{
					keymanager.StatusDeleted,
					keymanager.StatusNotActive,
					keymanager.StatusNotFound,
					keymanager.StatusDeleted,
				},
			},
			{
				keys: []*keyCase{
					{id: "a", wantProtectionData: true},
					{id: "c", wantProtectionData: true},
				},
				wantStatuses: []keymanager.KeyStatusType{
					keymanager.StatusNotActive,
					keymanager.StatusNotActive,
				},
			},
			{
				keys: []*keyCase{
					{id: "x"},
				},
				wantStatuses: []keymanager.KeyStatusType{
					keymanager.StatusNotFound,
				},
			},
		}
		for _, tc := range tests {
			keys := make([]string, len(tc.keys))
			for i := 0; i < len(tc.keys); i++ {
				pk := publicKeysWithId[tc.keys[i].id]
				keys[i] = hexutil.Encode(pk[:])
			}
			request := &DeleteKeystoresRequest{
				Pubkeys: keys,
			}

			var buf bytes.Buffer
			err = json.NewEncoder(&buf).Encode(request)
			require.NoError(t, err)
			req := httptest.NewRequest(http.MethodDelete, fmt.Sprintf("/eth/v1/keystores"), &buf)
			wr := httptest.NewRecorder()
			wr.Body = &bytes.Buffer{}
			srv.DeleteKeystores(wr, req)
			require.Equal(t, http.StatusOK, wr.Code)
			resp := &DeleteKeystoresResponse{}
			require.NoError(t, json.Unmarshal(wr.Body.Bytes(), resp))
			require.Equal(t, len(keys), len(resp.Data))
			slashingProtectionData := &format.EIPSlashingProtectionFormat{}
			require.NoError(t, json.Unmarshal([]byte(resp.SlashingProtection), slashingProtectionData))
			require.Equal(t, true, len(slashingProtectionData.Data) > 0)

			for i := 0; i < len(tc.keys); i++ {
				require.Equal(
					t,
					tc.wantStatuses[i],
					resp.Data[i].Status,
					fmt.Sprintf("Checking status for key %s", tc.keys[i].id),
				)
				if tc.keys[i].wantProtectionData {
					// We check that we can find the key in the slashing protection data.
					var found bool
					for _, dt := range slashingProtectionData.Data {
						if dt.Pubkey == keys[i] {
							found = true
							break
						}
					}
					require.Equal(t, true, found)
				}
			}
		}
	}
}

func TestServer_DeleteKeystores_AttesterOnlyKey(t *testing.T) {
	ctx := t.Context()
	srv := setupServerWithWallet(t)
	km, err := srv.validatorService.Keymanager()
	require.NoError(t, err)
	dr, ok := km.(*derived.Keymanager)
	require.Equal(t, true, ok)
	require.NoError(t, dr.RecoverAccountsFromMnemonic(ctx, mocks.TestMnemonic, derived.DefaultMnemonicLanguage, "", 1))
	publicKeys, err := dr.FetchValidatingPublicKeys(ctx)
	require.NoError(t, err)

	validatorDB, err := kv.NewKVStore(ctx, defaultWalletPath, &kv.Config{PubKeys: publicKeys})
	require.NoError(t, err)
	srv.db = validatorDB
	defer func() {
		require.NoError(t, validatorDB.Close())
	}()

	// Import attestations for a key that is not in the keymanager and has no signed blocks.
	activeKey := hexutil.Encode(publicKeys[0][:])
	attesterOnlyKey := "0xaf2e7ba294e03438ea819bd4033c6c1bf6b04320ee2075b77273c08d02f8a61bcc303c2c06bd3713cb442072ae591494"
	interchange := &format.EIPSlashingProtectionFormat{
		Data: []*format.ProtectionData{{
			Pubkey:             attesterOnlyKey,
			SignedBlocks:       []*format.SignedBlock{},
			SignedAttestations: []*format.SignedAttestation{{SourceEpoch: "0", TargetEpoch: "4"}},
		}},
	}
	interchange.Metadata.InterchangeFormatVersion = format.InterchangeFormatVersion
	interchange.Metadata.GenesisValidatorsRoot = hexutil.Encode(bytesutil.PadTo([]byte{1}, fieldparams.RootLength))
	encoded, err := json.Marshal(interchange)
	require.NoError(t, err)
	require.NoError(t, validatorDB.ImportStandardProtectionJSON(ctx, bytes.NewReader(encoded)))

	var buf bytes.Buffer
	require.NoError(t, json.NewEncoder(&buf).Encode(&DeleteKeystoresRequest{Pubkeys: []string{activeKey, attesterOnlyKey}}))
	req := httptest.NewRequest(http.MethodDelete, "/eth/v1/keystores", &buf)
	wr := httptest.NewRecorder()
	srv.DeleteKeystores(wr, req)
	require.Equal(t, http.StatusOK, wr.Code)
	resp := &DeleteKeystoresResponse{}
	require.NoError(t, json.Unmarshal(wr.Body.Bytes(), resp))
	require.Equal(t, 2, len(resp.Data))
	require.Equal(t, keymanager.StatusDeleted, resp.Data[0].Status)
	require.Equal(t, keymanager.StatusNotActive, resp.Data[1].Status)
	require.NotEqual(t, "null", resp.SlashingProtection)

	exported := &format.EIPSlashingProtectionFormat{}
	require.NoError(t, json.Unmarshal([]byte(resp.SlashingProtection), exported))
	attsByKey := make(map[string]int)
	for _, item := range exported.Data {
		attsByKey[item.Pubkey] = len(item.SignedAttestations)
	}
	require.Equal(t, 2, len(attsByKey))
	require.Equal(t, 0, attsByKey[activeKey])
	require.Equal(t, 1, attsByKey[attesterOnlyKey])
}

func TestServer_DeleteKeystores_FailedSlashingProtectionExport(t *testing.T) {
	for _, isSlashingProtectionMinimal := range []bool{false, true} {
		t.Run(fmt.Sprintf("minimalSlashingProtection:%v", isSlashingProtectionMinimal), func(t *testing.T) {
			ctx := t.Context()
			srv := setupServerWithWallet(t)

			// We recover 3 accounts from a test mnemonic.
			numAccounts := 3
			km, er := srv.validatorService.Keymanager()
			require.NoError(t, er)
			dr, ok := km.(*derived.Keymanager)
			require.Equal(t, true, ok)
			err := dr.RecoverAccountsFromMnemonic(ctx, mocks.TestMnemonic, derived.DefaultMnemonicLanguage, "", numAccounts)
			require.NoError(t, err)
			publicKeys, err := dr.FetchValidatingPublicKeys(ctx)
			require.NoError(t, err)

			// Create a validator database.
			var validatorDB DBIface.ValidatorDB
			if isSlashingProtectionMinimal {
				validatorDB, err = filesystem.NewStore(defaultWalletPath, &filesystem.Config{
					PubKeys: publicKeys,
				})
			} else {
				validatorDB, err = kv.NewKVStore(ctx, defaultWalletPath, &kv.Config{
					PubKeys: publicKeys,
				})
			}

			require.NoError(t, err)
			err = validatorDB.SaveGenesisValidatorsRoot(ctx, make([]byte, fieldparams.RootLength))
			require.NoError(t, err)
			srv.db = validatorDB

			// Have to close it after import is done otherwise it complains db is not open.
			defer func() {
				require.NoError(t, validatorDB.Close())
			}()

			request := &DeleteKeystoresRequest{
				Pubkeys: []string{"0xaf2e7ba294e03438ea819bd4033c6c1bf6b04320ee2075b77273c08d02f8a61bcc303c2c06bd3713cb442072ae591494"},
			}
			var buf bytes.Buffer
			err = json.NewEncoder(&buf).Encode(request)
			require.NoError(t, err)
			req := httptest.NewRequest(http.MethodDelete, fmt.Sprintf("/eth/v1/keystores"), &buf)
			wr := httptest.NewRecorder()
			wr.Body = &bytes.Buffer{}
			srv.DeleteKeystores(wr, req)
			require.Equal(t, http.StatusOK, wr.Code)
			resp := &DeleteKeystoresResponse{}
			require.NoError(t, json.Unmarshal(wr.Body.Bytes(), resp))
			require.Equal(t, 1, len(resp.Data))
			require.Equal(t, keymanager.StatusError, resp.Data[0].Status)
			require.Equal(t, "Could not export slashing protection history as existing non duplicate keys were deleted",
				resp.Data[0].Message,
			)
		})
	}
}

func TestServer_DeleteKeystores_WrongKeymanagerKind(t *testing.T) {
	ctx := t.Context()
	root := make([]byte, fieldparams.RootLength)
	root[0] = 1
	config := &remoteweb3signer.SetupConfig{
		BaseEndpoint:          "http://example.com",
		GenesisValidatorsRoot: root,
		ProvidedPublicKeys:    []string{"0xa2b5aaad9c6efefe7bb9b1243a043404f3362937cfb6b31833929833173f476630ea2cfeb0d9ddf15f97ca8685948820"},
	}
	km, err := remoteweb3signer.NewKeymanager(ctx, config)
	require.NoError(t, err)
	vs := validatormock.NewMockValidatorService(gomock.NewController(t))
	vs.EXPECT().Keymanager().Return(km, nil).AnyTimes()
	vs.EXPECT().RemoteSignerConfig().Return(config).AnyTimes()
	s := &Server{
		walletInitialized: true,
		validatorService:  vs,
	}
	request := &DeleteKeystoresRequest{
		Pubkeys: []string{"0xaf2e7ba294e03438ea819bd4033c6c1bf6b04320ee2075b77273c08d02f8a61bcc303c2c06bd3713cb442072ae591494"},
	}
	var buf bytes.Buffer
	err = json.NewEncoder(&buf).Encode(request)
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodDelete, fmt.Sprintf("/eth/v1/keystores"), &buf)
	wr := httptest.NewRecorder()
	wr.Body = &bytes.Buffer{}
	s.DeleteKeystores(wr, req)
	require.Equal(t, http.StatusInternalServerError, wr.Code)
	require.StringContains(t, "Wrong wallet type", wr.Body.String())
	require.StringContains(t, "Only Imported or Derived wallets can delete accounts", wr.Body.String())
}

func setupServerWithWallet(t testing.TB) *Server {
	ctx := t.Context()
	localWalletDir := setupWalletDir(t)
	defaultWalletPath = localWalletDir
	opts := []accounts.Option{
		accounts.WithWalletDir(defaultWalletPath),
		accounts.WithKeymanagerType(keymanager.Derived),
		accounts.WithWalletPassword(strongPass),
		accounts.WithSkipMnemonicConfirm(true),
	}
	acc, err := accounts.NewCLIManager(opts...)
	require.NoError(t, err)
	w, err := acc.WalletCreate(ctx)
	require.NoError(t, err)
	km, err := w.InitializeKeymanager(ctx, iface.InitKeymanagerConfig{ListenForChanges: false})
	require.NoError(t, err)
	vs := validatormock.NewMockValidatorService(gomock.NewController(t))
	vs.EXPECT().RemoteSignerConfig().Return(nil).AnyTimes()
	vs.EXPECT().Keymanager().Return(km, nil).AnyTimes()

	return &Server{
		walletInitialized: true,
		wallet:            w,
		validatorService:  vs,
	}
}

func TestServer_SetVoluntaryExit(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	ctx := t.Context()
	defaultWalletPath = setupWalletDir(t)
	opts := []accounts.Option{
		accounts.WithWalletDir(defaultWalletPath),
		accounts.WithKeymanagerType(keymanager.Derived),
		accounts.WithWalletPassword(strongPass),
		accounts.WithSkipMnemonicConfirm(true),
	}
	acc, err := accounts.NewCLIManager(opts...)
	require.NoError(t, err)
	w, err := acc.WalletCreate(ctx)
	require.NoError(t, err)
	km, err := w.InitializeKeymanager(ctx, iface.InitKeymanagerConfig{ListenForChanges: false})
	require.NoError(t, err)

	vs := validatormock.NewMockValidatorService(gomock.NewController(t))
	vs.EXPECT().RemoteSignerConfig().Return(nil).AnyTimes()
	vs.EXPECT().Keymanager().Return(km, nil).AnyTimes()

	dr, ok := km.(*derived.Keymanager)
	require.Equal(t, true, ok)
	err = dr.RecoverAccountsFromMnemonic(ctx, mocks.TestMnemonic, derived.DefaultMnemonicLanguage, "", 1)
	require.NoError(t, err)
	pubKeys, err := dr.FetchValidatingPublicKeys(ctx)
	require.NoError(t, err)

	beaconClient := validatormock.NewMockValidatorClient(ctrl)
	mockNodeClient := validatormock.NewMockNodeClient(ctrl)
	// Any time in the past will suffice
	genesisTime := &timestamppb.Timestamp{
		Seconds: time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC).Unix(),
	}

	beaconClient.EXPECT().ValidatorIndex(gomock.Any(), &eth.ValidatorIndexRequest{PublicKey: pubKeys[0][:]}).
		Times(3).
		Return(&eth.ValidatorIndexResponse{Index: 2}, nil)

	beaconClient.EXPECT().DomainData(
		gomock.Any(), // ctx
		gomock.Any(), // epoch
	).Times(3).
		Return(&eth.DomainResponse{SignatureDomain: make([]byte, common.HashLength)}, nil /*err*/)

	mockNodeClient.EXPECT().
		Genesis(gomock.Any(), gomock.Any()).
		Times(3).
		Return(&eth.Genesis{GenesisTime: genesisTime}, nil)

	s := &Server{
		validatorService:          vs,
		beaconNodeValidatorClient: beaconClient,
		wallet:                    w,
		nodeClient:                mockNodeClient,
		walletInitialized:         w != nil,
	}

	type want struct {
		epoch          primitives.Epoch
		validatorIndex uint64
		signature      []byte
	}

	type wantError struct {
		expectedStatusCode int
		expectedErrorMsg   string
	}

	tests := []struct {
		name      string
		epoch     string
		pubkey    string
		w         want
		wError    *wantError
		mockSetup func(s *Server) error
	}{
		{
			name:   "Ok: with epoch",
			epoch:  "30000000",
			pubkey: hexutil.Encode(pubKeys[0][:]),
			w: want{
				epoch:          30000000,
				validatorIndex: 2,
				signature:      []uint8{175, 157, 5, 134, 253, 2, 193, 35, 176, 43, 217, 36, 39, 240, 24, 79, 207, 133, 150, 7, 237, 16, 54, 244, 64, 27, 244, 17, 8, 225, 140, 1, 172, 24, 35, 95, 178, 116, 172, 213, 113, 182, 193, 61, 192, 65, 162, 253, 19, 202, 111, 164, 195, 215, 0, 205, 95, 7, 30, 251, 244, 157, 210, 155, 238, 30, 35, 219, 177, 232, 174, 62, 218, 69, 23, 249, 180, 140, 60, 29, 190, 249, 229, 95, 235, 236, 81, 33, 60, 4, 201, 227, 70, 239, 167, 2},
			},
		},
		{
			name:   "Ok: epoch not set",
			pubkey: hexutil.Encode(pubKeys[0][:]),
			w: want{
				epoch:          0,
				validatorIndex: 2,
				signature:      []uint8{},
			},
		},
		{
			name:  "Error: Missing Public Key in URL Params",
			epoch: "30000000",
			wError: &wantError{
				expectedStatusCode: http.StatusBadRequest,
				expectedErrorMsg:   "pubkey is required",
			},
		},
		{
			name:   "Error: Invalid Public Key Length",
			epoch:  "30000000",
			pubkey: "0x1asd1231",
			wError: &wantError{
				expectedStatusCode: http.StatusBadRequest,
				expectedErrorMsg:   "pubkey is invalid: invalid hex string",
			},
		},
		{
			name:   "Error: No Wallet Found",
			epoch:  "30000000",
			pubkey: hexutil.Encode(pubKeys[0][:]),
			wError: &wantError{
				expectedStatusCode: http.StatusServiceUnavailable,
				expectedErrorMsg:   "No wallet found",
			},
			mockSetup: func(s *Server) error {
				s.wallet = nil
				s.walletInitialized = false
				return nil
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.mockSetup != nil {
				require.NoError(t, tt.mockSetup(s))
			}
			req := httptest.NewRequest("POST", fmt.Sprintf("/eth/v1/validator/{pubkey}/voluntary_exit?epoch=%s", tt.epoch), nil)
			req.SetPathValue("pubkey", tt.pubkey)
			w := httptest.NewRecorder()
			w.Body = &bytes.Buffer{}

			s.SetVoluntaryExit(w, req)
			if tt.wError != nil {
				assert.Equal(t, tt.wError.expectedStatusCode, w.Code)
				require.StringContains(t, tt.wError.expectedErrorMsg, w.Body.String())
				return
			} else {
				assert.Equal(t, http.StatusOK, w.Code)
			}
			resp := &SetVoluntaryExitResponse{}
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), resp))
			if tt.w.epoch == 0 {
				genesisResponse, err := s.nodeClient.Genesis(ctx, &emptypb.Empty{})
				require.NoError(t, err)
				tt.w.epoch, err = client.CurrentEpoch(genesisResponse.GenesisTime)
				require.NoError(t, err)
				req2 := httptest.NewRequest("POST", fmt.Sprintf("/eth/v1/validator/{pubkey}/voluntary_exit?epoch=%s", tt.epoch), nil)
				req2.SetPathValue("pubkey", hexutil.Encode(pubKeys[0][:]))
				w2 := httptest.NewRecorder()
				w2.Body = &bytes.Buffer{}
				s.SetVoluntaryExit(w2, req2)
				if tt.wError != nil {
					assert.Equal(t, tt.wError.expectedStatusCode, w2.Code)
					require.StringContains(t, tt.wError.expectedErrorMsg, w2.Body.String())
				} else {
					assert.Equal(t, http.StatusOK, w2.Code)
					resp2 := &SetVoluntaryExitResponse{}
					require.NoError(t, json.Unmarshal(w2.Body.Bytes(), resp2))
					tt.w.signature, err = hexutil.Decode(resp2.Data.Signature)
					require.NoError(t, err)
				}

			}
			if tt.wError == nil {
				require.Equal(t, fmt.Sprintf("%d", tt.w.epoch), resp.Data.Message.Epoch)
				require.Equal(t, fmt.Sprintf("%d", tt.w.validatorIndex), resp.Data.Message.ValidatorIndex)
				require.NotEmpty(t, resp.Data.Signature)
				bSig, err := hexutil.Decode(resp.Data.Signature)
				require.NoError(t, err)
				ok = bytes.Equal(tt.w.signature, bSig)
				require.Equal(t, true, ok)
			}
		})
	}
}

func TestServer_GetGasLimit(t *testing.T) {
	byteval, err := hexutil.Decode("0xaf2e7ba294e03438ea819bd4033c6c1bf6b04320ee2075b77273c08d02f8a61bcc303c2c06bd3713cb442072ae591493")
	byteval2, err2 := hexutil.Decode("0x1234567878903438ea819bd4033c6c1bf6b04320ee2075b77273c08d02f8a61bcc303c2c06bd3713cb442072ae591493")
	require.NoError(t, err)
	require.NoError(t, err2)

	tests := []struct {
		name     string
		args     *proposer.Settings
		pubkey   [48]byte
		schedule bool
		want     uint64
	}{
		{
			name:     "No proposerSetting at gloas uses the gas limit schedule",
			args:     nil,
			pubkey:   bytesutil.ToBytes48(byteval),
			schedule: true,
			want:     60_000_000,
		},
		{
			name: "ProposerSetting for specific pubkey exists",
			args: &proposer.Settings{
				ProposeConfig: map[[48]byte]*proposer.Option{
					bytesutil.ToBytes48(byteval): {
						BuilderConfig: &proposer.BuilderConfig{GasLimit: 123456789},
					},
				},
				DefaultConfig: &proposer.Option{
					BuilderConfig: &proposer.BuilderConfig{GasLimit: 987654321},
				},
			},
			pubkey: bytesutil.ToBytes48(byteval),
			want:   123456789,
		},
		{
			name: "ProposerSetting for specific pubkey does not exist",
			args: &proposer.Settings{
				ProposeConfig: map[[48]byte]*proposer.Option{
					bytesutil.ToBytes48(byteval): {
						BuilderConfig: &proposer.BuilderConfig{GasLimit: 123456789},
					},
				},
				DefaultConfig: &proposer.Option{
					BuilderConfig: &proposer.BuilderConfig{GasLimit: 987654321},
				},
			},
			// no settings for the following validator, so the gaslimit returned is the default value.
			pubkey: bytesutil.ToBytes48(byteval2),
			want:   987654321,
		},
		{
			name:   "No proposerSetting at all",
			args:   nil,
			pubkey: bytesutil.ToBytes48(byteval),
			want:   params.BeaconConfig().DefaultBuilderGasLimit,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			vs := validatormock.NewMockValidatorService(gomock.NewController(t))
			vs.EXPECT().RemoteSignerConfig().Return(nil).AnyTimes()
			vs.EXPECT().ProposerSettings().Return(tt.args).AnyTimes()
			vs.EXPECT().GenesisTime().Return(time.Time{}).AnyTimes()
			if tt.schedule {
				params.SetupTestConfigCleanup(t)
				cfg := params.BeaconConfig().Copy()
				cfg.GloasForkEpoch = 0
				cfg.GasLimitSchedule = []params.GasLimitScheduleEntry{{Epoch: 0, GasLimit: 60_000_000}}
				params.OverrideBeaconConfig(cfg)
			}
			s := &Server{
				validatorService: vs,
			}
			req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/eth/v1/validator/{pubkey}/gas_limit"), nil)
			req.SetPathValue("pubkey", hexutil.Encode(tt.pubkey[:]))
			w := httptest.NewRecorder()
			w.Body = &bytes.Buffer{}
			s.GetGasLimit(w, req)
			assert.Equal(t, http.StatusOK, w.Code)
			resp := &GetGasLimitResponse{}
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), resp))
			assert.Equal(t, fmt.Sprintf("%d", tt.want), resp.Data.GasLimit)
		})
	}
}

func TestServer_SetGasLimit(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()
	beaconClient := validatormock.NewMockValidatorClient(ctrl)

	pubkey1, err := hexutil.Decode("0xaf2e7ba294e03438ea819bd4033c6c1bf6b04320ee2075b77273c08d02f8a61bcc303c2c06bd3713cb442072ae591493")
	pubkey2, err2 := hexutil.Decode("0xbedefeaa94e03438ea819bd4033c6c1bf6b04320ee2075b77273c08d02f8a61bcc303c2cdddddddddddddddddddddddd")
	require.NoError(t, err)
	require.NoError(t, err2)

	type want struct {
		pubkey   []byte
		gaslimit uint64
	}

	tests := []struct {
		name             string
		pubkey           []byte
		newGasLimit      uint64
		proposerSettings *proposer.Settings
		w                []*want
		wantErr          string
	}{
		{
			name:             "nil settings create fresh v2 settings with the option-level value",
			pubkey:           pubkey1,
			newGasLimit:      9999,
			proposerSettings: nil,
			w:                []*want{{pubkey1, 9999}},
		},
		{
			name:        "empty settings accept the write at the option level",
			pubkey:      pubkey1,
			newGasLimit: 9999,
			proposerSettings: &proposer.Settings{
				ProposeConfig: nil,
				DefaultConfig: nil,
			},
			w: []*want{{pubkey1, 9999}},
		},
		{
			name:        "no builder config anywhere still accepts the write",
			pubkey:      pubkey1,
			newGasLimit: 9999,
			proposerSettings: &proposer.Settings{
				ProposeConfig: nil,
				DefaultConfig: &proposer.Option{BuilderConfig: nil},
			},
			w: []*want{{pubkey1, 9999}},
		},
		{
			name:        "disabled builder no longer gates the write",
			pubkey:      pubkey1,
			newGasLimit: 9999,
			proposerSettings: &proposer.Settings{
				ProposeConfig: map[[48]byte]*proposer.Option{
					bytesutil.ToBytes48(pubkey1): {
						BuilderConfig: &proposer.BuilderConfig{},
					},
				},
				DefaultConfig: nil,
			},
			w: []*want{{pubkey1, 9999}},
		},
		{
			name:        "option-level write wins over an existing builder-level value",
			pubkey:      pubkey2,
			newGasLimit: 9999,
			proposerSettings: &proposer.Settings{
				ProposeConfig: map[[48]byte]*proposer.Option{
					bytesutil.ToBytes48(pubkey2): {
						BuilderConfig: &proposer.BuilderConfig{
							Enabled:  true,
							GasLimit: 12345,
						},
					},
				},
				DefaultConfig: nil,
			},
			w: []*want{{pubkey2, 9999}},
		},
		{
			name:        "write for a key with no option creates one",
			pubkey:      pubkey1,
			newGasLimit: 9999,
			proposerSettings: &proposer.Settings{
				ProposeConfig: map[[48]byte]*proposer.Option{
					bytesutil.ToBytes48(pubkey2): {BuilderConfig: nil},
				},
				DefaultConfig: &proposer.Option{
					BuilderConfig: &proposer.BuilderConfig{Enabled: true},
				},
			},
			w: []*want{{pubkey1, 9999}},
		},
	}
	for _, isSlashingProtectionMinimal := range [...]bool{false, true} {
		for _, tt := range tests {
			t.Run(fmt.Sprintf("%s/isSlashingProtectionMinimal:%v", tt.name, isSlashingProtectionMinimal), func(t *testing.T) {
				validatorDB := dbtest.SetupDB(t, t.TempDir(), [][fieldparams.BLSPubkeyLength]byte{}, isSlashingProtectionMinimal)
				vs := validatormock.NewMockValidatorService(gomock.NewController(t))
				vs.EXPECT().RemoteSignerConfig().Return(nil).AnyTimes()
				vs.EXPECT().ProposerSettings().DoAndReturn(func() *proposer.Settings {
					return tt.proposerSettings.Clone()
				}).AnyTimes()
				var written *proposer.Settings
				vs.EXPECT().UpdateProposerSettings(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, mutate func(*proposer.Settings) (*proposer.Settings, error)) error {
					next, err := mutate(tt.proposerSettings.Clone())
					if err != nil {
						return err
					}
					if next != nil {
						written = next
					}
					return nil
				}).AnyTimes()
				_ = written

				s := &Server{
					validatorService:          vs,
					beaconNodeValidatorClient: beaconClient,
					db:                        validatorDB,
				}

				request := &SetGasLimitRequest{
					GasLimit: fmt.Sprintf("%d", tt.newGasLimit),
				}

				var buf bytes.Buffer
				err = json.NewEncoder(&buf).Encode(request)
				require.NoError(t, err)

				req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/eth/v1/validator/{pubkey}/gas_limit"), &buf)
				req.SetPathValue("pubkey", hexutil.Encode(tt.pubkey))
				w := httptest.NewRecorder()
				w.Body = &bytes.Buffer{}

				s.SetGasLimit(w, req)

				if tt.wantErr != "" {
					assert.NotEqual(t, http.StatusOK, w.Code)
					require.StringContains(t, tt.wantErr, w.Body.String())
				} else {
					assert.Equal(t, http.StatusAccepted, w.Code)
					for _, wantObj := range tt.w {
						require.NotNil(t, written)
						assert.Equal(t, wantObj.gaslimit, uint64(written.GasLimit(bytesutil.ToBytes48(wantObj.pubkey))))
					}
				}
			})
		}
	}
}

func TestServer_SetGasLimit_ValidatorServiceNil(t *testing.T) {
	s := &Server{}
	req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/eth/v1/validator/{pubkey}/gas_limit"), nil)
	w := httptest.NewRecorder()
	w.Body = &bytes.Buffer{}

	s.SetGasLimit(w, req)
	assert.NotEqual(t, http.StatusOK, w.Code)
	require.StringContains(t, "Validator service not ready", w.Body.String())
}

func TestServer_SetGasLimit_InvalidPubKey(t *testing.T) {
	s := &Server{
		validatorService: &client.ValidatorService{},
	}
	req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/eth/v1/validator/{pubkey}/gas_limit"), nil)
	req.SetPathValue("pubkey", "0x00")
	w := httptest.NewRecorder()
	w.Body = &bytes.Buffer{}

	s.SetGasLimit(w, req)
	assert.NotEqual(t, http.StatusOK, w.Code)
	require.StringContains(t, "Invalid pubkey", w.Body.String())
}

func TestServer_SetGasLimit_NilSettings(t *testing.T) {
	// Fresh settings are stamped v2 only once the network schedules gloas.
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.GloasForkEpoch = 100
	params.OverrideBeaconConfig(cfg)
	pubkey, err := hexutil.Decode("0xaf2e7ba294e03438ea819bd4033c6c1bf6b04320ee2075b77273c08d02f8a61bcc303c2c06bd3713cb442072ae591493")
	require.NoError(t, err)

	validatorDB := dbtest.SetupDB(t, t.TempDir(), [][fieldparams.BLSPubkeyLength]byte{}, false)
	vs := validatormock.NewMockValidatorService(gomock.NewController(t))
	vs.EXPECT().RemoteSignerConfig().Return(nil).AnyTimes()
	var written *proposer.Settings
	vs.EXPECT().UpdateProposerSettings(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, mutate func(*proposer.Settings) (*proposer.Settings, error)) error {
		next, err := mutate(nil)
		if err != nil {
			return err
		}
		if next != nil {
			written = next
		}
		return nil
	})
	s := &Server{validatorService: vs, db: validatorDB}

	body, err := json.Marshal(&SetGasLimitRequest{GasLimit: "9999"})
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodPost, "/eth/v1/validator/{pubkey}/gas_limit", bytes.NewReader(body))
	req.SetPathValue("pubkey", hexutil.Encode(pubkey))
	w := httptest.NewRecorder()
	w.Body = &bytes.Buffer{}

	s.SetGasLimit(w, req)
	// Nil settings are created fresh at v2 with the option-level value.
	assert.Equal(t, http.StatusAccepted, w.Code)
	require.NotNil(t, written)
	assert.Equal(t, proposer.SchemaV2, written.Version)
	assert.Equal(t, validator.Uint64(9999), written.ProposeConfig[bytesutil.ToBytes48(pubkey)].GasLimit)
}

func TestServer_DeleteGasLimit(t *testing.T) {
	pubkey1, err := hexutil.Decode("0xaf2e7ba294e03438ea819bd4033c6c1bf6b04320ee2075b77273c08d02f8a61bcc303c2c06bd3713cb442072ae591493")
	pubkey2, err2 := hexutil.Decode("0xbedefeaa94e03438ea819bd4033c6c1bf6b04320ee2075b77273c08d02f8a61bcc303c2cdddddddddddddddddddddddd")
	require.NoError(t, err)
	require.NoError(t, err2)

	// This test changes global default values, we do not want this to side-affect other
	// tests, so store the origin global default and then restore after tests are done.
	originBeaconChainGasLimit := params.BeaconConfig().DefaultBuilderGasLimit
	defer func() {
		params.BeaconConfig().DefaultBuilderGasLimit = originBeaconChainGasLimit
	}()

	globalDefaultGasLimit := validator.Uint64(0xbbdd)

	type want struct {
		pubkey   []byte
		gaslimit validator.Uint64
	}

	tests := []struct {
		name             string
		pubkey           []byte
		proposerSettings *proposer.Settings
		wantError        error
		w                []want
	}{
		{
			name:   "delete existing gas limit with default config",
			pubkey: pubkey1,
			proposerSettings: &proposer.Settings{
				ProposeConfig: map[[48]byte]*proposer.Option{
					bytesutil.ToBytes48(pubkey1): {
						BuilderConfig: &proposer.BuilderConfig{GasLimit: validator.Uint64(987654321)},
					},
					bytesutil.ToBytes48(pubkey2): {
						BuilderConfig: &proposer.BuilderConfig{GasLimit: validator.Uint64(123456789)},
					},
				},
				DefaultConfig: &proposer.Option{
					BuilderConfig: &proposer.BuilderConfig{GasLimit: validator.Uint64(5555)},
				},
			},
			wantError: nil,
			w: []want{
				{
					pubkey: pubkey1,
					// After deletion, use DefaultConfig.BuilderConfig.GasLimitMetaData.
					gaslimit: validator.Uint64(5555),
				},
				{
					pubkey:   pubkey2,
					gaslimit: validator.Uint64(123456789),
				},
			},
		},
		{
			name:   "delete existing gas limit with no default config",
			pubkey: pubkey1,
			proposerSettings: &proposer.Settings{
				ProposeConfig: map[[48]byte]*proposer.Option{
					bytesutil.ToBytes48(pubkey1): {
						BuilderConfig: &proposer.BuilderConfig{GasLimit: validator.Uint64(987654321)},
					},
					bytesutil.ToBytes48(pubkey2): {
						BuilderConfig: &proposer.BuilderConfig{GasLimit: validator.Uint64(123456789)},
					},
				},
			},
			wantError: nil,
			w: []want{
				{
					pubkey: pubkey1,
					// After deletion, use global default, because DefaultConfig is not set at all.
					gaslimit: globalDefaultGasLimit,
				},
				{
					pubkey:   pubkey2,
					gaslimit: validator.Uint64(123456789),
				},
			},
		},
		{
			name:   "delete nonexist gas limit",
			pubkey: pubkey2,
			proposerSettings: &proposer.Settings{
				ProposeConfig: map[[48]byte]*proposer.Option{
					bytesutil.ToBytes48(pubkey1): {
						BuilderConfig: &proposer.BuilderConfig{GasLimit: validator.Uint64(987654321)},
					},
				},
			},
			w: []want{},
		},
		{
			name:   "delete nonexist gas limit 2",
			pubkey: pubkey2,
			w:      []want{},
		},
	}
	for _, isSlashingProtectionMinimal := range [...]bool{false, true} {
		for _, tt := range tests {
			t.Run(fmt.Sprintf("%s/isSlashingProtectionMinimal:%v", tt.name, isSlashingProtectionMinimal), func(t *testing.T) {
				validatorDB := dbtest.SetupDB(t, t.TempDir(), [][fieldparams.BLSPubkeyLength]byte{}, isSlashingProtectionMinimal)
				vs := validatormock.NewMockValidatorService(gomock.NewController(t))
				vs.EXPECT().RemoteSignerConfig().Return(nil).AnyTimes()
				vs.EXPECT().ProposerSettings().DoAndReturn(func() *proposer.Settings {
					return tt.proposerSettings.Clone()
				}).AnyTimes()
				// The handler always runs the transactional update; a 404 row's
				// mutate simply declines to write.
				var written *proposer.Settings
				vs.EXPECT().UpdateProposerSettings(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, mutate func(*proposer.Settings) (*proposer.Settings, error)) error {
					next, err := mutate(tt.proposerSettings.Clone())
					if err != nil {
						return err
					}
					if next != nil {
						written = next
					}
					return nil
				}).AnyTimes()
				s := &Server{
					validatorService: vs,
					db:               validatorDB,
				}
				// Set up global default value for builder gas limit.
				params.BeaconConfig().DefaultBuilderGasLimit = uint64(globalDefaultGasLimit)

				req := httptest.NewRequest(http.MethodDelete, fmt.Sprintf("/eth/v1/validator/{pubkey}/gas_limit"), nil)
				req.SetPathValue("pubkey", hexutil.Encode(tt.pubkey))
				w := httptest.NewRecorder()
				w.Body = &bytes.Buffer{}

				s.DeleteGasLimit(w, req)

				if tt.wantError != nil {
					assert.StringContains(t, tt.wantError.Error(), w.Body.String())
				} else {
					assert.Equal(t, http.StatusNoContent, w.Code)
				}
				if tt.wantError == nil {
					for _, wantedObj := range tt.w {
						assert.Equal(t, wantedObj.gaslimit, written.ProposeConfig[bytesutil.ToBytes48(wantedObj.pubkey)].BuilderConfig.GasLimit)
					}
				}
			})
		}
	}
}

func TestServer_GasLimit_V2Schema(t *testing.T) {
	pubkey1, err := hexutil.Decode("0xaf2e7ba294e03438ea819bd4033c6c1bf6b04320ee2075b77273c08d02f8a61bcc303c2c06bd3713cb442072ae591493")
	require.NoError(t, err)

	originBeaconChainGasLimit := params.BeaconConfig().DefaultBuilderGasLimit
	defer func() {
		params.BeaconConfig().DefaultBuilderGasLimit = originBeaconChainGasLimit
	}()

	setupServer := func(t *testing.T, settings *proposer.Settings) (*Server, func() *proposer.Settings) {
		validatorDB := dbtest.SetupDB(t, t.TempDir(), [][fieldparams.BLSPubkeyLength]byte{}, false)
		vs := validatormock.NewMockValidatorService(gomock.NewController(t))
		vs.EXPECT().RemoteSignerConfig().Return(nil).AnyTimes()
		vs.EXPECT().ProposerSettings().Return(settings).AnyTimes()
		vs.EXPECT().GenesisTime().Return(time.Time{}).AnyTimes()
		var written *proposer.Settings
		vs.EXPECT().UpdateProposerSettings(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, mutate func(*proposer.Settings) (*proposer.Settings, error)) error {
			next, err := mutate(settings.Clone())
			if err != nil {
				return err
			}
			if next != nil {
				written = next
			}
			return nil
		}).AnyTimes()
		return &Server{
			validatorService: vs,
			db:               validatorDB,
		}, func() *proposer.Settings { return written }
	}

	t.Run("SetGasLimit on v2 writes per-validator GasLimit", func(t *testing.T) {
		s, written := setupServer(t, &proposer.Settings{Version: 2})
		body, err := json.Marshal(&SetGasLimitRequest{GasLimit: "12345678"})
		require.NoError(t, err)
		req := httptest.NewRequest(http.MethodPost, "/eth/v1/validator/{pubkey}/gas_limit", bytes.NewReader(body))
		req.SetPathValue("pubkey", hexutil.Encode(pubkey1))
		w := httptest.NewRecorder()
		w.Body = &bytes.Buffer{}

		s.SetGasLimit(w, req)
		assert.Equal(t, http.StatusAccepted, w.Code)
		settings := written()
		opt, found := settings.ProposeConfig[bytesutil.ToBytes48(pubkey1)]
		require.Equal(t, true, found)
		assert.Equal(t, validator.Uint64(12345678), opt.GasLimit)
		assert.Equal(t, true, opt.BuilderConfig == nil)
	})

	t.Run("GetGasLimit returns top-level DefaultConfig.GasLimit on v2", func(t *testing.T) {
		s, _ := setupServer(t, &proposer.Settings{
			Version: 2,
			DefaultConfig: &proposer.Option{
				GasLimit: validator.Uint64(42424242),
			},
		})
		req := httptest.NewRequest(http.MethodGet, "/eth/v1/validator/{pubkey}/gas_limit", nil)
		req.SetPathValue("pubkey", hexutil.Encode(pubkey1))
		w := httptest.NewRecorder()
		w.Body = &bytes.Buffer{}

		s.GetGasLimit(w, req)
		assert.Equal(t, http.StatusOK, w.Code)
		resp := &GetGasLimitResponse{}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), resp))
		assert.Equal(t, "42424242", resp.Data.GasLimit)
	})

	t.Run("DeleteGasLimit unsets the per-validator GasLimit on v2", func(t *testing.T) {
		params.BeaconConfig().DefaultBuilderGasLimit = uint64(0xbbdd)
		s, written := setupServer(t, &proposer.Settings{
			Version: 2,
			ProposeConfig: map[[fieldparams.BLSPubkeyLength]byte]*proposer.Option{
				bytesutil.ToBytes48(pubkey1): {GasLimit: validator.Uint64(99887766)},
			},
		})
		req := httptest.NewRequest(http.MethodDelete, "/eth/v1/validator/{pubkey}/gas_limit", nil)
		req.SetPathValue("pubkey", hexutil.Encode(pubkey1))
		w := httptest.NewRecorder()
		w.Body = &bytes.Buffer{}

		s.DeleteGasLimit(w, req)
		assert.Equal(t, http.StatusNoContent, w.Code)
		// Unset rather than pinned to today's chain default, so the key follows
		// future default gas limit increases; reads resolve the chain default.
		ps := written()
		require.NotNil(t, ps)
		assert.Equal(t, validator.Uint64(0), ps.ProposeConfig[bytesutil.ToBytes48(pubkey1)].GasLimit)
		assert.Equal(t, validator.Uint64(0xbbdd), ps.GasLimit(bytesutil.ToBytes48(pubkey1)))
	})

	t.Run("DeleteGasLimit returns 204 on v2 when no per-validator entry exists", func(t *testing.T) {
		s, written := setupServer(t, nil)
		req := httptest.NewRequest(http.MethodDelete, "/eth/v1/validator/{pubkey}/gas_limit", nil)
		req.SetPathValue("pubkey", hexutil.Encode(pubkey1))
		w := httptest.NewRecorder()
		w.Body = &bytes.Buffer{}

		s.DeleteGasLimit(w, req)
		assert.Equal(t, http.StatusNoContent, w.Code)
		assert.Equal(t, true, written() == nil)
	})
}

func TestServer_ListRemoteKeys(t *testing.T) {
	ctx := t.Context()
	root := make([]byte, fieldparams.RootLength)
	root[0] = 1
	flagKey := "0x93247f2209abcacf57b75a51dafae777f9dd38bc7053d1af526f220a7489a6d3a2753e5f3e8b1cfe39b56f43611df74a"
	fileKey := "0x800057e262bfe42413c2cfce948ff77f11efeea19721f590c8b5b2f32fecb0e164cafba987c80465878408d05b97c9be"
	keyFilePath := filepath.Join(t.TempDir(), "keyfile.txt")
	require.NoError(t, file.WriteFile(keyFilePath, []byte(fileKey+"\n")))
	config := &remoteweb3signer.SetupConfig{
		BaseEndpoint:          "http://example.com",
		GenesisValidatorsRoot: root,
		ProvidedPublicKeys:    []string{flagKey},
		KeyFilePath:           keyFilePath,
	}
	km, err := remoteweb3signer.NewKeymanager(ctx, config)
	require.NoError(t, err)
	vs := validatormock.NewMockValidatorService(gomock.NewController(t))
	vs.EXPECT().Keymanager().Return(km, nil).AnyTimes()
	vs.EXPECT().RemoteSignerConfig().Return(config).AnyTimes()
	s := &Server{
		walletInitialized: true,
		validatorService:  vs,
	}
	t.Run("returns proper data with existing pub keystores", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/eth/v1/remotekeys", nil)
		w := httptest.NewRecorder()
		w.Body = &bytes.Buffer{}
		s.ListRemoteKeys(w, req)
		assert.Equal(t, http.StatusOK, w.Code)
		resp := &ListRemoteKeysResponse{}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), resp))
		wantReadonly := map[string]bool{flagKey: true, fileKey: false}
		require.Equal(t, len(wantReadonly), len(resp.Data))
		for _, key := range resp.Data {
			readonly, ok := wantReadonly[key.Pubkey]
			require.Equal(t, true, ok)
			require.Equal(t, readonly, key.Readonly)
		}
	})
	t.Run("calling list keystores while using a remote wallet returns empty", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/eth/v1/keystores"), nil)
		wr := httptest.NewRecorder()
		wr.Body = &bytes.Buffer{}
		s.ListKeystores(wr, req)
		require.Equal(t, http.StatusOK, wr.Code)
		resp := &ListKeystoresResponse{}
		require.NoError(t, json.Unmarshal(wr.Body.Bytes(), resp))
		require.Equal(t, 0, len(resp.Data))
	})
}

func TestServer_ImportRemoteKeys(t *testing.T) {
	ctx := t.Context()
	root := make([]byte, fieldparams.RootLength)
	root[0] = 1
	keyFilePath := filepath.Join(t.TempDir(), "keyfile.txt")
	require.NoError(t, file.WriteFile(keyFilePath, nil))
	config := &remoteweb3signer.SetupConfig{
		BaseEndpoint:          "http://example.com",
		GenesisValidatorsRoot: root,
		KeyFilePath:           keyFilePath,
	}
	km, err := remoteweb3signer.NewKeymanager(ctx, config)
	require.NoError(t, err)
	vs := validatormock.NewMockValidatorService(gomock.NewController(t))
	vs.EXPECT().Keymanager().Return(km, nil).AnyTimes()
	vs.EXPECT().RemoteSignerConfig().Return(config).AnyTimes()
	s := &Server{
		walletInitialized: true,
		validatorService:  vs,
	}
	pubkey := "0x93247f2209abcacf57b75a51dafae777f9dd38bc7053d1af526f220a7489a6d3a2753e5f3e8b1cfe39b56f43611df74a"
	remoteKeys := []*RemoteKey{
		{
			Pubkey: pubkey,
		},
	}

	t.Run("returns proper data with existing pub keystores", func(t *testing.T) {
		var body bytes.Buffer
		b, err := json.Marshal(&ImportRemoteKeysRequest{RemoteKeys: remoteKeys})
		require.NoError(t, err)
		body.Write(b)
		req := httptest.NewRequest("GET", "/eth/v1/remotekeys", &body)
		w := httptest.NewRecorder()
		w.Body = &bytes.Buffer{}
		s.ImportRemoteKeys(w, req)
		assert.Equal(t, http.StatusOK, w.Code)
		expectedStatuses := []*keymanager.KeyStatus{
			{
				Status:  keymanager.StatusImported,
				Message: fmt.Sprintf("Successfully added pubkey: %v", pubkey),
			},
		}
		resp := &RemoteKeysResponse{}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), resp))
		for i := 0; i < len(resp.Data); i++ {
			require.DeepEqual(t, expectedStatuses[i], resp.Data[i])
			require.Equal(t, fmt.Sprintf("%v", expectedStatuses[i].Status), strings.ToLower(string(resp.Data[i].Status)))
		}
	})

	t.Run("no key file", func(t *testing.T) {
		config := &remoteweb3signer.SetupConfig{
			BaseEndpoint:          "http://example.com",
			GenesisValidatorsRoot: root,
		}
		km, err := remoteweb3signer.NewKeymanager(ctx, config)
		require.NoError(t, err)
		vs := validatormock.NewMockValidatorService(gomock.NewController(t))
		vs.EXPECT().Keymanager().Return(km, nil).AnyTimes()
		vs.EXPECT().RemoteSignerConfig().Return(config).AnyTimes()
		s := &Server{walletInitialized: true, validatorService: vs}

		b, err := json.Marshal(&ImportRemoteKeysRequest{RemoteKeys: []*RemoteKey{{Pubkey: pubkey}}})
		require.NoError(t, err)
		req := httptest.NewRequest("POST", "/eth/v1/remotekeys", bytes.NewReader(b))
		w := httptest.NewRecorder()
		w.Body = &bytes.Buffer{}
		s.ImportRemoteKeys(w, req)

		// Per-key statuses in a 200, never an HTTP error.
		require.Equal(t, http.StatusOK, w.Code)
		resp := &RemoteKeysResponse{}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), resp))
		require.Equal(t, 1, len(resp.Data))
		require.Equal(t, keymanager.StatusError, resp.Data[0].Status)
	})
}

func TestServer_DeleteRemoteKeys(t *testing.T) {
	ctx := t.Context()
	root := make([]byte, fieldparams.RootLength)
	root[0] = 1
	pkey := "0x93247f2209abcacf57b75a51dafae777f9dd38bc7053d1af526f220a7489a6d3a2753e5f3e8b1cfe39b56f43611df74a"
	keyFilePath := filepath.Join(t.TempDir(), "keyfile.txt")
	require.NoError(t, file.WriteFile(keyFilePath, []byte(pkey+"\n")))
	config := &remoteweb3signer.SetupConfig{
		BaseEndpoint:          "http://example.com",
		GenesisValidatorsRoot: root,
		KeyFilePath:           keyFilePath,
	}
	km, err := remoteweb3signer.NewKeymanager(ctx, config)
	require.NoError(t, err)
	vs := validatormock.NewMockValidatorService(gomock.NewController(t))
	vs.EXPECT().Keymanager().Return(km, nil).AnyTimes()
	vs.EXPECT().RemoteSignerConfig().Return(config).AnyTimes()
	s := &Server{
		walletInitialized: true,
		validatorService:  vs,
	}

	t.Run("returns proper data with existing pub keystores", func(t *testing.T) {
		var body bytes.Buffer
		b, err := json.Marshal(&DeleteRemoteKeysRequest{
			Pubkeys: []string{pkey},
		})
		require.NoError(t, err)
		body.Write(b)
		req := httptest.NewRequest("DELETE", "/eth/v1/remotekeys", &body)
		w := httptest.NewRecorder()
		w.Body = &bytes.Buffer{}
		s.DeleteRemoteKeys(w, req)
		assert.Equal(t, http.StatusOK, w.Code)
		expectedStatuses := []*keymanager.KeyStatus{
			{
				Status:  keymanager.StatusDeleted,
				Message: fmt.Sprintf("Successfully deleted pubkey: %v", pkey),
			},
		}
		resp := &RemoteKeysResponse{}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), resp))
		for i := 0; i < len(resp.Data); i++ {
			require.DeepEqual(t, expectedStatuses[i], resp.Data[i])

		}
		expectedKeys, err := km.FetchValidatingPublicKeys(ctx)
		require.NoError(t, err)
		require.Equal(t, 0, len(expectedKeys))
	})

	t.Run("unknown and derived keys", func(t *testing.T) {
		unknownKey := "0xa2b5aaad9c6efefe7bb9b1243a043404f3362937cfb6b31833929833173f476630ea2cfeb0d9ddf15f97ca8685948820"
		// pkey comes from the flag, not the key file, so it is not deletable.
		keyFilePath := filepath.Join(t.TempDir(), "keyfile.txt")
		require.NoError(t, file.WriteFile(keyFilePath, nil))
		config := &remoteweb3signer.SetupConfig{
			BaseEndpoint:          "http://example.com",
			GenesisValidatorsRoot: root,
			KeyFilePath:           keyFilePath,
			ProvidedPublicKeys:    []string{pkey},
		}
		km, err := remoteweb3signer.NewKeymanager(ctx, config)
		require.NoError(t, err)
		vs := validatormock.NewMockValidatorService(gomock.NewController(t))
		vs.EXPECT().Keymanager().Return(km, nil).AnyTimes()
		vs.EXPECT().RemoteSignerConfig().Return(config).AnyTimes()
		s := &Server{walletInitialized: true, validatorService: vs}

		b, err := json.Marshal(&DeleteRemoteKeysRequest{Pubkeys: []string{pkey, unknownKey}})
		require.NoError(t, err)
		req := httptest.NewRequest("DELETE", "/eth/v1/remotekeys", bytes.NewReader(b))
		w := httptest.NewRecorder()
		w.Body = &bytes.Buffer{}
		s.DeleteRemoteKeys(w, req)

		// Nothing matched, but the spec still wants a 200 with statuses in request order.
		require.Equal(t, http.StatusOK, w.Code)
		resp := &RemoteKeysResponse{}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), resp))
		require.Equal(t, 2, len(resp.Data))
		require.Equal(t, keymanager.StatusError, resp.Data[0].Status)
		require.Equal(t, keymanager.StatusNotFound, resp.Data[1].Status)
	})
}

func TestServer_ListFeeRecipientByPubkey(t *testing.T) {
	pubkey := "0xaf2e7ba294e03438ea819bd4033c6c1bf6b04320ee2075b77273c08d02f8a61bcc303c2c06bd3713cb442072ae591493"
	byteval, err := hexutil.Decode(pubkey)
	require.NoError(t, err)

	type want struct {
		EthAddress string
	}

	tests := []struct {
		name string
		args *proposer.Settings
		want *want
	}{
		{
			name: "ProposerSettings.ProposeConfig.FeeRecipientConfig defined for pubkey (and ProposerSettings.DefaultConfig.FeeRecipientConfig defined)",
			args: &proposer.Settings{
				ProposeConfig: map[[48]byte]*proposer.Option{
					bytesutil.ToBytes48(byteval): {
						FeeRecipientConfig: &proposer.FeeRecipientConfig{
							FeeRecipient: common.HexToAddress("0x046Fb65722E7b2455012BFEBf6177F1D2e9738D9"),
						},
					},
				},
				DefaultConfig: &proposer.Option{
					FeeRecipientConfig: &proposer.FeeRecipientConfig{
						FeeRecipient: common.HexToAddress("0xFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFF"),
					},
				},
			},
			want: &want{
				EthAddress: "0x046Fb65722E7b2455012BFEBf6177F1D2e9738D9",
			},
		},
		{
			name: "ProposerSettings.ProposeConfig.FeeRecipientConfig NOT defined for pubkey and ProposerSettings.DefaultConfig.FeeRecipientConfig defined",
			args: &proposer.Settings{
				ProposeConfig: map[[48]byte]*proposer.Option{},
				DefaultConfig: &proposer.Option{
					FeeRecipientConfig: &proposer.FeeRecipientConfig{
						FeeRecipient: common.HexToAddress("0x046Fb65722E7b2455012BFEBf6177F1D2e9738D9"),
					},
				},
			},
			want: &want{
				EthAddress: "0x046Fb65722E7b2455012BFEBf6177F1D2e9738D9",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			vs := validatormock.NewMockValidatorService(gomock.NewController(t))
			vs.EXPECT().RemoteSignerConfig().Return(nil).AnyTimes()
			vs.EXPECT().ProposerSettings().Return(tt.args).AnyTimes()
			s := &Server{
				validatorService: vs,
			}
			req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/eth/v1/validator/{pubkey}/feerecipient"), nil)
			req.SetPathValue("pubkey", pubkey)
			w := httptest.NewRecorder()
			w.Body = &bytes.Buffer{}
			s.ListFeeRecipientByPubkey(w, req)
			assert.Equal(t, http.StatusOK, w.Code)
			resp := &GetFeeRecipientByPubkeyResponse{}
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), resp))
			assert.Equal(t, tt.want.EthAddress, resp.Data.Ethaddress)
		})
	}
}

func TestServer_ListFeeRecipientByPubKey_NoFeeRecipientSet(t *testing.T) {
	vs := validatormock.NewMockValidatorService(gomock.NewController(t))
	vs.EXPECT().RemoteSignerConfig().Return(nil).AnyTimes()
	vs.EXPECT().ProposerSettings().Return(nil)

	s := &Server{
		validatorService: vs,
	}
	req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/eth/v1/validator/{pubkey}/feerecipient"), nil)
	req.SetPathValue("pubkey", "0xaf2e7ba294e03438ea819bd4033c6c1bf6b04320ee2075b77273c08d02f8a61bcc303c2c06bd3713cb442072ae591493")
	w := httptest.NewRecorder()
	w.Body = &bytes.Buffer{}
	s.ListFeeRecipientByPubkey(w, req)
	assert.NotEqual(t, http.StatusOK, w.Code)
	require.StringContains(t, "No fee recipient set", w.Body.String())
}

func TestServer_ListFeeRecipientByPubkey_ValidatorServiceNil(t *testing.T) {
	s := &Server{}
	req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/eth/v1/validator/{pubkey}/feerecipient"), nil)
	req.SetPathValue("pubkey", "0x00")
	w := httptest.NewRecorder()
	w.Body = &bytes.Buffer{}
	s.SetFeeRecipientByPubkey(w, req)
	assert.NotEqual(t, http.StatusOK, w.Code)
	require.StringContains(t, "Validator service not ready", w.Body.String())
}

func TestServer_ListFeeRecipientByPubkey_InvalidPubKey(t *testing.T) {
	s := &Server{
		validatorService: &client.ValidatorService{},
	}

	req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/eth/v1/validator/{pubkey}/feerecipient"), nil)
	req.SetPathValue("pubkey", "0x00")
	w := httptest.NewRecorder()
	w.Body = &bytes.Buffer{}
	s.SetFeeRecipientByPubkey(w, req)
	assert.NotEqual(t, http.StatusOK, w.Code)
	require.StringContains(t, "Invalid pubkey", w.Body.String())
}

func TestServer_FeeRecipientByPubkey(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	beaconClient := validatormock.NewMockValidatorClient(ctrl)
	pubkey := "0xaf2e7ba294e03438ea819bd4033c6c1bf6b04320ee2075b77273c08d02f8a61bcc303c2c06bd3713cb442072ae591493"
	byteval, err := hexutil.Decode(pubkey)
	require.NoError(t, err)

	type want struct {
		valEthAddress     string
		defaultEthaddress string
	}
	tests := []struct {
		name             string
		args             string
		proposerSettings *proposer.Settings
		want             *want
		wantErr          bool
	}{
		{
			name:             "ProposerSetting is nil",
			args:             "0x046Fb65722E7b2455012BFEBf6177F1D2e9738D9",
			proposerSettings: nil,
			want: &want{
				valEthAddress: "0x046Fb65722E7b2455012BFEBf6177F1D2e9738D9",
			},
			wantErr: false,
		},
		{
			name: "ProposerSetting.ProposeConfig is nil",
			args: "0x046Fb65722E7b2455012BFEBf6177F1D2e9738D9",
			proposerSettings: &proposer.Settings{
				ProposeConfig: nil,
			},
			want: &want{
				valEthAddress: "0x046Fb65722E7b2455012BFEBf6177F1D2e9738D9",
			},
			wantErr: false,
		},
		{
			name: "ProposerSetting.ProposeConfig is nil AND ProposerSetting.Defaultconfig is defined",
			args: "0x046Fb65722E7b2455012BFEBf6177F1D2e9738D9",
			proposerSettings: &proposer.Settings{
				ProposeConfig: nil,
				DefaultConfig: &proposer.Option{},
			},
			want: &want{
				valEthAddress: "0x046Fb65722E7b2455012BFEBf6177F1D2e9738D9",
			},
			wantErr: false,
		},
		{
			name: "ProposerSetting.ProposeConfig is defined for pubkey",
			args: "0x046Fb65722E7b2455012BFEBf6177F1D2e9738D9",
			proposerSettings: &proposer.Settings{
				ProposeConfig: map[[48]byte]*proposer.Option{
					bytesutil.ToBytes48(byteval): {},
				},
			},
			want: &want{
				valEthAddress: "0x046Fb65722E7b2455012BFEBf6177F1D2e9738D9",
			},
			wantErr: false,
		},
		{
			name: "ProposerSetting.ProposeConfig not defined for pubkey",
			args: "0x046Fb65722E7b2455012BFEBf6177F1D2e9738D9",
			proposerSettings: &proposer.Settings{
				ProposeConfig: map[[48]byte]*proposer.Option{},
			},
			want: &want{
				valEthAddress: "0x046Fb65722E7b2455012BFEBf6177F1D2e9738D9",
			},
			wantErr: false,
		},
		{
			name: "ProposerSetting.ProposeConfig is nil for pubkey",
			args: "0x046Fb65722E7b2455012BFEBf6177F1D2e9738D9",
			proposerSettings: &proposer.Settings{
				ProposeConfig: map[[48]byte]*proposer.Option{
					bytesutil.ToBytes48(byteval): nil,
				},
			},
			want: &want{
				valEthAddress: "0x046Fb65722E7b2455012BFEBf6177F1D2e9738D9",
			},
			wantErr: false,
		},
		{
			name: "ProposerSetting.ProposeConfig is nil for pubkey AND DefaultConfig is not nil",
			args: "0x046Fb65722E7b2455012BFEBf6177F1D2e9738D9",
			proposerSettings: &proposer.Settings{
				ProposeConfig: map[[48]byte]*proposer.Option{
					bytesutil.ToBytes48(byteval): nil,
				},
				DefaultConfig: &proposer.Option{},
			},
			want: &want{
				valEthAddress: "0x046Fb65722E7b2455012BFEBf6177F1D2e9738D9",
			},
			wantErr: false,
		},
	}
	for _, isSlashingProtectionMinimal := range [...]bool{false, true} {
		for _, tt := range tests {
			t.Run(fmt.Sprintf("%s/isSlashingProtectionMinimal:%v", tt.name, isSlashingProtectionMinimal), func(t *testing.T) {
				validatorDB := dbtest.SetupDB(t, t.TempDir(), [][fieldparams.BLSPubkeyLength]byte{}, isSlashingProtectionMinimal)

				// save a default here
				vs := validatormock.NewMockValidatorService(gomock.NewController(t))
				vs.EXPECT().RemoteSignerConfig().Return(nil).AnyTimes()
				vs.EXPECT().ProposerSettings().DoAndReturn(func() *proposer.Settings {
					return tt.proposerSettings.Clone()
				}).AnyTimes()
				var written *proposer.Settings
				vs.EXPECT().UpdateProposerSettings(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, mutate func(*proposer.Settings) (*proposer.Settings, error)) error {
					next, err := mutate(tt.proposerSettings.Clone())
					if err != nil {
						return err
					}
					if next != nil {
						written = next
					}
					return nil
				}).AnyTimes()
				_ = written
				s := &Server{
					validatorService:          vs,
					beaconNodeValidatorClient: beaconClient,
					db:                        validatorDB,
				}
				request := &SetFeeRecipientByPubkeyRequest{
					Ethaddress: tt.args,
				}

				var buf bytes.Buffer
				err = json.NewEncoder(&buf).Encode(request)
				require.NoError(t, err)

				req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/eth/v1/validator/{pubkey}/feerecipient"), &buf)
				req.SetPathValue("pubkey", pubkey)
				w := httptest.NewRecorder()
				w.Body = &bytes.Buffer{}
				s.SetFeeRecipientByPubkey(w, req)
				assert.Equal(t, http.StatusAccepted, w.Code)

				assert.Equal(t, tt.want.valEthAddress, written.ProposeConfig[bytesutil.ToBytes48(byteval)].FeeRecipientConfig.FeeRecipient.Hex())
			})
		}
	}
}

func TestServer_SetFeeRecipientByPubkey_InvalidPubKey(t *testing.T) {
	s := &Server{
		validatorService: &client.ValidatorService{},
	}
	req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/eth/v1/validator/{pubkey}/feerecipient"), nil)
	req.SetPathValue("pubkey", "0x00")
	w := httptest.NewRecorder()
	w.Body = &bytes.Buffer{}
	s.SetFeeRecipientByPubkey(w, req)
	assert.NotEqual(t, http.StatusAccepted, w.Code)
	require.StringContains(t, "Invalid pubkey", w.Body.String())
}

func TestServer_SetFeeRecipientByPubkey_ZeroFeeRecipient(t *testing.T) {
	pubkey := "0xaf2e7ba294e03438ea819bd4033c6c1bf6b04320ee2075b77273c08d02f8a61bcc303c2c06bd3713cb442072ae591493"

	s := &Server{
		validatorService: &client.ValidatorService{},
	}
	request := &SetFeeRecipientByPubkeyRequest{
		Ethaddress: "0x0000000000000000000000000000000000000000",
	}

	var buf bytes.Buffer
	err := json.NewEncoder(&buf).Encode(request)
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodPost, "/eth/v1/validator/{pubkey}/feerecipient", &buf)
	req.SetPathValue("pubkey", pubkey)
	w := httptest.NewRecorder()
	w.Body = &bytes.Buffer{}
	s.SetFeeRecipientByPubkey(w, req)
	assert.Equal(t, http.StatusBadRequest, w.Code)
	require.StringContains(t, "Cannot set the zero fee recipient address", w.Body.String())
}

func TestServer_SetFeeRecipientByPubkey_InvalidFeeRecipient(t *testing.T) {
	pubkey := "0xaf2e7ba294e03438ea819bd4033c6c1bf6b04320ee2075b77273c08d02f8a61bcc303c2c06bd3713cb442072ae591493"

	s := &Server{
		validatorService: &client.ValidatorService{},
	}
	request := &SetFeeRecipientByPubkeyRequest{
		Ethaddress: "0x00",
	}

	var buf bytes.Buffer
	err := json.NewEncoder(&buf).Encode(request)
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/eth/v1/validator/{pubkey}/feerecipient"), &buf)
	req.SetPathValue("pubkey", pubkey)
	w := httptest.NewRecorder()
	w.Body = &bytes.Buffer{}
	s.SetFeeRecipientByPubkey(w, req)
	assert.NotEqual(t, http.StatusAccepted, w.Code)

	require.StringContains(t, "Invalid ethaddress", w.Body.String())
}

func TestServer_DeleteFeeRecipientByPubkey(t *testing.T) {
	pubkey := "0xaf2e7ba294e03438ea819bd4033c6c1bf6b04320ee2075b77273c08d02f8a61bcc303c2c06bd3713cb442072ae591493"
	byteval, err := hexutil.Decode(pubkey)
	require.NoError(t, err)
	type want struct {
		EthAddress string
	}
	tests := []struct {
		name             string
		proposerSettings *proposer.Settings
		want             *want
		wantErr          bool
	}{
		{
			name: "Happy Path Test",
			proposerSettings: &proposer.Settings{
				ProposeConfig: map[[48]byte]*proposer.Option{
					bytesutil.ToBytes48(byteval): {
						FeeRecipientConfig: &proposer.FeeRecipientConfig{
							FeeRecipient: common.HexToAddress("0x055Fb65722E7b2455012BFEBf6177F1D2e9738D5"),
						},
					},
				},
				DefaultConfig: &proposer.Option{
					FeeRecipientConfig: &proposer.FeeRecipientConfig{
						FeeRecipient: common.HexToAddress("0x046Fb65722E7b2455012BFEBf6177F1D2e9738D9"),
					},
				},
			},
			want: &want{
				EthAddress: common.HexToAddress("0x046Fb65722E7b2455012BFEBf6177F1D2e9738D9").Hex(),
			},
			wantErr: false,
		},
	}
	for _, isSlashingProtectionMinimal := range [...]bool{false, true} {
		for _, tt := range tests {
			t.Run(fmt.Sprintf("%s/isSlashingProtectionMinimal:%v", tt.name, isSlashingProtectionMinimal), func(t *testing.T) {
				validatorDB := dbtest.SetupDB(t, t.TempDir(), [][fieldparams.BLSPubkeyLength]byte{}, isSlashingProtectionMinimal)
				vs := validatormock.NewMockValidatorService(gomock.NewController(t))
				vs.EXPECT().RemoteSignerConfig().Return(nil).AnyTimes()
				vs.EXPECT().ProposerSettings().DoAndReturn(func() *proposer.Settings {
					return tt.proposerSettings.Clone()
				}).AnyTimes()
				var written *proposer.Settings
				vs.EXPECT().UpdateProposerSettings(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, mutate func(*proposer.Settings) (*proposer.Settings, error)) error {
					next, err := mutate(tt.proposerSettings.Clone())
					if err != nil {
						return err
					}
					if next != nil {
						written = next
					}
					return nil
				}).AnyTimes()
				_ = written
				s := &Server{
					validatorService: vs,
					db:               validatorDB,
				}
				req := httptest.NewRequest(http.MethodDelete, fmt.Sprintf("/eth/v1/validator/{pubkey}/feerecipient"), nil)
				req.SetPathValue("pubkey", pubkey)
				w := httptest.NewRecorder()
				w.Body = &bytes.Buffer{}
				s.DeleteFeeRecipientByPubkey(w, req)
				assert.Equal(t, http.StatusNoContent, w.Code)
				assert.Equal(t, true, written.ProposeConfig[bytesutil.ToBytes48(byteval)].FeeRecipientConfig == nil)
			})
		}
	}
}

func TestServer_DeleteFeeRecipientByPubkey_ValidatorServiceNil(t *testing.T) {
	s := &Server{}
	req := httptest.NewRequest(http.MethodDelete, fmt.Sprintf("/eth/v1/validator/{pubkey}/feerecipient"), nil)
	req.SetPathValue("pubkey", "0x1234567878903438ea819bd4033c6c1bf6b04320ee2075b77273c08d02f8a61bcc303c2c06bd3713cb442072ae591493")
	w := httptest.NewRecorder()
	w.Body = &bytes.Buffer{}
	s.DeleteFeeRecipientByPubkey(w, req)
	assert.NotEqual(t, http.StatusNoContent, w.Code)
	require.StringContains(t, "Validator service not ready", w.Body.String())
}

func TestServer_DeleteFeeRecipientByPubkey_InvalidPubKey(t *testing.T) {
	s := &Server{
		validatorService: &client.ValidatorService{},
	}

	req := httptest.NewRequest(http.MethodDelete, fmt.Sprintf("/eth/v1/validator/{pubkey}/feerecipient"), nil)
	req.SetPathValue("pubkey", "0x123")
	w := httptest.NewRecorder()
	w.Body = &bytes.Buffer{}
	s.DeleteFeeRecipientByPubkey(w, req)
	assert.NotEqual(t, http.StatusNoContent, w.Code)

	require.StringContains(t, "pubkey is invalid", w.Body.String())
}

func TestServer_Graffiti(t *testing.T) {
	graffiti := "graffiti"
	pubkey := "0xaf2e7ba294e03438ea819bd4033c6c1bf6b04320ee2075b77273c08d02f8a61bcc303c2c06bd3713cb442072ae591493"
	pubkeyBytes, err := hexutil.Decode(pubkey)
	require.NoError(t, err)
	key := bytesutil.ToBytes48(pubkeyBytes)

	vs := validatormock.NewMockValidatorService(gomock.NewController(t))
	vs.EXPECT().RemoteSignerConfig().Return(nil).AnyTimes()
	vs.EXPECT().SetGraffiti(gomock.Any(), key, []byte(graffiti)).Return(nil)
	vs.EXPECT().Graffiti(gomock.Any(), key).Return([]byte(graffiti), nil)
	vs.EXPECT().DeleteGraffiti(gomock.Any(), key).Return(nil)
	s := &Server{
		validatorService: vs,
	}

	t.Run("set", func(t *testing.T) {
		var buf bytes.Buffer
		require.NoError(t, json.NewEncoder(&buf).Encode(struct {
			Graffiti string `json:"graffiti"`
		}{Graffiti: graffiti}))
		req := httptest.NewRequest(http.MethodPost, "/eth/v1/validator/{pubkey}/graffiti", &buf)
		req.SetPathValue("pubkey", pubkey)
		w := httptest.NewRecorder()
		s.SetGraffiti(w, req)
		require.Equal(t, http.StatusAccepted, w.Code)
	})

	t.Run("set 32 bytes", func(t *testing.T) {
		maxGraffiti := strings.Repeat("a", 30) + "é"
		vs.EXPECT().SetGraffiti(gomock.Any(), key, []byte(maxGraffiti)).Return(nil)
		var buf bytes.Buffer
		require.NoError(t, json.NewEncoder(&buf).Encode(struct {
			Graffiti string `json:"graffiti"`
		}{Graffiti: maxGraffiti}))
		req := httptest.NewRequest(http.MethodPost, "/eth/v1/validator/{pubkey}/graffiti", &buf)
		req.SetPathValue("pubkey", pubkey)
		w := httptest.NewRecorder()
		s.SetGraffiti(w, req)
		require.Equal(t, http.StatusAccepted, w.Code)
	})

	t.Run("set 33 bytes returns 400", func(t *testing.T) {
		// 32 characters but 33 bytes: the limit counts UTF-8 bytes.
		tooLong := strings.Repeat("a", 31) + "é"
		var buf bytes.Buffer
		require.NoError(t, json.NewEncoder(&buf).Encode(struct {
			Graffiti string `json:"graffiti"`
		}{Graffiti: tooLong}))
		req := httptest.NewRequest(http.MethodPost, "/eth/v1/validator/{pubkey}/graffiti", &buf)
		req.SetPathValue("pubkey", pubkey)
		w := httptest.NewRecorder()
		s.SetGraffiti(w, req)
		require.Equal(t, http.StatusBadRequest, w.Code)
		require.StringContains(t, "32 bytes", w.Body.String())
	})

	t.Run("get", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/eth/v1/validator/{pubkey}/graffiti", nil)
		req.SetPathValue("pubkey", pubkey)
		w := httptest.NewRecorder()
		s.GetGraffiti(w, req)
		require.Equal(t, http.StatusOK, w.Code)
		resp := &GetGraffitiResponse{}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), resp))
		require.Equal(t, graffiti, resp.Data.Graffiti)
		require.Equal(t, pubkey, resp.Data.Pubkey)
	})

	t.Run("delete returns 204", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodDelete, "/eth/v1/validator/{pubkey}/graffiti", nil)
		req.SetPathValue("pubkey", pubkey)
		w := httptest.NewRecorder()
		s.DeleteGraffiti(w, req)
		require.Equal(t, http.StatusNoContent, w.Code)
		require.Equal(t, 0, w.Body.Len())
	})
}
