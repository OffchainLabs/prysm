package pqseed

import (
	"encoding/hex"
	"testing"

	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/tyler-smith/go-bip39"
	leanpq "leanvm.org/go"
)

const (
	ercMnemonic   = "abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon about" // Mnemonic of the ERC-8517 test cases.
	ercPassphrase = "TREZOR"                                                                                        // Passphrase of the ERC-8517 test cases.
	// Default mnemonic of the ethereum-package, from which the pq-devnet-2 check values are derived.
	devnetMnemonic = "giant issue aisle success illegal bike spike question tent bar rely arctic volcano long crawl hungry vocal artwork sniff fantasy very lucky have athlete"
	devnetChainID  = 3151908 // Chain ID of the pq-devnet-2 check values: the default of the ethereum-package.
)

// testCase is a test case of ERC-8517, or a check value of pq-devnet-2.
type testCase struct {
	name            string
	seed            []byte
	masterKey       string // Empty if the test case does not give it.
	masterChainCode string // Empty if the test case does not give it.
	path            AccountPath
	pathString      string
	accountSeed     string
	xmssSeed        string
	vrfSeed         string // Empty for a builder.
	xmssPubkey      string // Empty if the test case does not give it.
}

// testCases returns the five test cases of ERC-8517, then the two check values of pq-devnet-2.
func testCases(t *testing.T) []testCase {
	ercSeed := bip39.NewSeed(ercMnemonic, ercPassphrase)
	require.Equal(t, "c55257c360c07c72029aebc1b53c05ed0362ada38ead3e3e9efa3708e53495531f09a6987599d18264c1e1c92f2cf141630c7a3c4ab7c81b2f001698e7463b04", hex.EncodeToString(ercSeed))

	devnetSeed := bip39.NewSeed(devnetMnemonic, "")

	return []testCase{
		{
			name:            "ERC test case 0: mainnet, validator, account 0",
			seed:            ercSeed,
			masterKey:       "677bd6e9a2326115c3ab6bba3b781135e055220703b4049b3a68f3b44e3bc6ce",
			masterChainCode: "608452b43eb5cffb4c40cad053235bd7daae1dcab03c53ccdfea69a7e92982ce",
			path:            AccountPath{ChainID: 1, Role: RoleValidator, Account: 0},
			pathString:      "m/5326/3600/1/0/0",
			accountSeed:     "78897286a417216b2c8fed7023496767bff03e25ce194c3c8123ab1a93feaed1",
			xmssSeed:        "aa81fb7ad2abaadad451a643181480e0c96b3edbfd71a09aea5fe5032072227e",
			vrfSeed:         "e5048c4e07939596458c5b78ce63143c8ba44d228254ab5d8e8325349d740b42",
		},
		{
			name:        "ERC test case 1: mainnet, validator, account 1",
			seed:        ercSeed,
			path:        AccountPath{ChainID: 1, Role: RoleValidator, Account: 1},
			pathString:  "m/5326/3600/1/0/1",
			accountSeed: "6f2f82f43e691d722ec3b2c3c6acd4e27e171089c32147e5b9287d18be9c34c1",
			xmssSeed:    "635f163bd9e56ed4bfd6728a222848d9b165dc239f14addaa92f0831549555bb",
			vrfSeed:     "8d3511f06d95a8e1a6ec04693bb5ad23c6315981472872529f70ef95795f528b",
		},
		{
			name:        "ERC test case 2: mainnet, builder, account 0",
			seed:        ercSeed,
			path:        AccountPath{ChainID: 1, Role: RoleBuilder, Account: 0},
			pathString:  "m/5326/3600/1/1/0",
			accountSeed: "c7e588290de2bacb01c12a2fdab2e5cb7d92d3eaa0ca7dd4964cc5dadc0004c6",
			xmssSeed:    "00d635c0a0c0ff0790158dde24c629ccfdf0e91ee5d3d871fc902a470b68c203",
		},
		{
			name:        "ERC test case 3: Hoodi, validator, account 0",
			seed:        ercSeed,
			path:        AccountPath{ChainID: 560048, Role: RoleValidator, Account: 0},
			pathString:  "m/5326/3600/560048/0/0",
			accountSeed: "0c605f1757ec93579bd21b36fc405485831805b12c83f7192a6d8e2e2288f029",
			xmssSeed:    "0e3230b57757ab5f11b934431ddf1e487ef36d66bbd334b00aec0e70f95345ea",
			vrfSeed:     "170aed89e7a5927d5d51f4879f26c35f20fc09fdc4d921bae4e9decd336b8e53",
		},
		{
			name:            "ERC test case 4: largest chain ID, validator, largest account",
			seed:            decodeHex(t, "3141592653589793238462643383279502884197169399375105820974944592"),
			masterKey:       "4c6871abf495324e1cc4cf7822d24dcfca7e268cd86fb81c79447a3bfe33d433",
			masterChainCode: "3f1a9d39e9ecb890cc8f41786055e60eef457d02d00c3f330379057556eb5965",
			path:            AccountPath{ChainID: 2147483647, Role: RoleValidator, Account: 2147483647},
			pathString:      "m/5326/3600/2147483647/0/2147483647",
			accountSeed:     "467efb6bfc0ee03abf8895395464b3b44600de04dd19d1454ca105ddccc3d0c6",
			xmssSeed:        "3379ba16de185155bdb07f291453a6bd7892c2ec2bd18ee4133d849a38b29ca6",
			vrfSeed:         "44c79c2244df1d8e6b4b30393e223681ed1e6f60c8d74640a63dcd7841b49ca6",
		},
		{
			name:        "pq-devnet-2 check value: account 0",
			seed:        devnetSeed,
			path:        AccountPath{ChainID: devnetChainID, Role: RoleValidator, Account: 0},
			pathString:  "m/5326/3600/3151908/0/0",
			accountSeed: "55fbb215782cdb01ef92bcbdea7b437a5515b505513175c63c89155c75204f8e",
			xmssSeed:    "b4d657dc50d99079133fae51fcc31fad26ec6b0c015fa5935996a3cebe3f92ce",
			vrfSeed:     "8f08bcd86f555c7254b14cb2f9b35afaea02a09eb79e7c60b59d11ec9f5ca9fa",
			xmssPubkey:  "7af1834ab2c0d654f5f7a262e1c7d1422a57718cb03a1a437072a22087d08da1",
		},
		{
			name:        "pq-devnet-2 check value: account 1",
			seed:        devnetSeed,
			path:        AccountPath{ChainID: devnetChainID, Role: RoleValidator, Account: 1},
			pathString:  "m/5326/3600/3151908/0/1",
			accountSeed: "fd3783c0cad0af04cbca453c255fae510bb581569e125798d321be01fb45de13",
			xmssSeed:    "b6903608efa51df64db66792d6000d31fc2d5b95e1f7ed53a8dc203bc1838cb1",
			vrfSeed:     "7982f43ebd688c15a05996ac701abbf8968821a2753ec5d66f30b68971d2292d",
			xmssPubkey:  "dbd6d5a5e0ac91de2d96f48d3b0a4811dc549e671386e6854f6d8ca73e912ba4",
		},
	}
}

func TestMasterNode(t *testing.T) {
	for _, tc := range testCases(t) {
		if tc.masterKey == "" {
			continue
		}

		t.Run(tc.name, func(t *testing.T) {
			master, err := masterNode(tc.seed)
			require.NoError(t, err)
			require.Equal(t, tc.masterKey, hex.EncodeToString(master.key[:]))
			require.Equal(t, tc.masterChainCode, hex.EncodeToString(master.chainCode[:]))
		})
	}

	t.Run("shortest and longest seeds", func(t *testing.T) {
		for _, length := range []int{minSeedLength, maxSeedLength} {
			_, err := masterNode(make([]byte, length))
			require.NoError(t, err)
		}
	})

	t.Run("seed too short", func(t *testing.T) {
		_, err := masterNode(make([]byte, minSeedLength-1))
		require.ErrorIs(t, err, ErrInvalidSeedLength)
	})

	t.Run("seed too long", func(t *testing.T) {
		_, err := masterNode(make([]byte, maxSeedLength+1))
		require.ErrorIs(t, err, ErrInvalidSeedLength)
	})
}

func TestAccountSeed(t *testing.T) {
	for _, tc := range testCases(t) {
		t.Run(tc.name, func(t *testing.T) {
			accountSeed, err := AccountSeed(tc.seed, tc.path)
			require.NoError(t, err)
			require.Equal(t, tc.accountSeed, hex.EncodeToString(accountSeed[:]))
		})
	}

	seed := make([]byte, 32)
	refused := []struct {
		name    string
		seed    []byte
		path    AccountPath
		wantErr error
	}{
		{
			name:    "seed too short",
			seed:    make([]byte, minSeedLength-1),
			path:    AccountPath{ChainID: 1},
			wantErr: ErrInvalidSeedLength,
		},
		{
			name:    "chain ID 0",
			seed:    seed,
			path:    AccountPath{ChainID: 0},
			wantErr: ErrInvalidChainID,
		},
		{
			name:    "chain ID 2^31",
			seed:    seed,
			path:    AccountPath{ChainID: hardenedOffset},
			wantErr: ErrInvalidChainID,
		},
		{
			name:    "unsupported role",
			seed:    seed,
			path:    AccountPath{ChainID: 1, Role: 2},
			wantErr: ErrInvalidRole,
		},
		{
			name:    "account 2^31",
			seed:    seed,
			path:    AccountPath{ChainID: 1, Account: hardenedOffset},
			wantErr: ErrInvalidAccount,
		},
	}

	for _, tc := range refused {
		t.Run(tc.name, func(t *testing.T) {
			_, err := AccountSeed(tc.seed, tc.path)
			require.ErrorIs(t, err, tc.wantErr)
		})
	}
}

func TestXMSSSeed(t *testing.T) {
	for _, tc := range testCases(t) {
		t.Run(tc.name, func(t *testing.T) {
			xmssSeed := XMSSSeed([SeedLength]byte(decodeHex(t, tc.accountSeed)))
			require.Equal(t, tc.xmssSeed, hex.EncodeToString(xmssSeed[:]))

			if tc.xmssPubkey == "" {
				return
			}

			// Building the key takes about a CPU second.
			key, err := leanpq.XmssSecretKeyFromSeed(xmssSeed)
			require.NoError(t, err)
			defer key.Close()

			pubkey, err := key.PublicKey()
			require.NoError(t, err)
			require.Equal(t, tc.xmssPubkey, hex.EncodeToString(pubkey[:]))
		})
	}
}

func TestVRFSeed(t *testing.T) {
	for _, tc := range testCases(t) {
		if tc.vrfSeed == "" {
			continue
		}

		t.Run(tc.name, func(t *testing.T) {
			vrfSeed := VRFSeed([SeedLength]byte(decodeHex(t, tc.accountSeed)))
			require.Equal(t, tc.vrfSeed, hex.EncodeToString(vrfSeed[:]))
		})
	}
}

func TestAccountPath_String(t *testing.T) {
	for _, tc := range testCases(t) {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.pathString, tc.path.String())
		})
	}
}

func TestParsePath(t *testing.T) {
	for _, tc := range testCases(t) {
		t.Run(tc.name, func(t *testing.T) {
			path, err := ParsePath(tc.pathString)
			require.NoError(t, err)
			require.Equal(t, tc.path, path)
		})
	}

	refused := []struct {
		name string
		path string
	}{
		{name: "empty", path: ""},
		{name: "ERC-2334 path", path: "m/12381/3600/0/0/0"},
		{name: "older ERC-8517 draft", path: "m/5326/3600/0"},
		{name: "too many levels", path: "m/5326/3600/1/0/0/0"},
		{name: "no master node", path: "5326/3600/1/0/0"},
		{name: "other coin type", path: "m/5326/60/1/0/0"},
		{name: "hardened marker", path: "m/5326'/3600'/1'/0'/0'"},
		{name: "leading zero", path: "m/5326/3600/01/0/0"},
		{name: "plus sign", path: "m/5326/3600/+1/0/0"},
		{name: "negative", path: "m/5326/3600/-1/0/0"},
		{name: "chain ID 0", path: "m/5326/3600/0/0/0"},
		{name: "chain ID 2^31", path: "m/5326/3600/2147483648/0/0"},
		{name: "unsupported role", path: "m/5326/3600/1/2/0"},
		{name: "account 2^31", path: "m/5326/3600/1/0/2147483648"},
		{name: "above uint32", path: "m/5326/3600/1/0/4294967296"},
	}

	for _, tc := range refused {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParsePath(tc.path)
			require.ErrorIs(t, err, ErrInvalidPath)
		})
	}
}

// decodeHex returns the bytes of the hexadecimal string `s`.
func decodeHex(t *testing.T, s string) []byte {
	b, err := hex.DecodeString(s)
	require.NoError(t, err)

	return b
}
