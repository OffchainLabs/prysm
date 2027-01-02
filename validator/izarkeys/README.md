# Izar validator keys

This package derives the leanXMSS key and the VRF key of each validator of a
validator client from a mnemonic or from ERC-8519 keystores, as ERC-8517 and
the ethPandaOps genesis tool do.

## Derivation

```text
                 BIP-39 seed of the mnemonic (empty passphrase)
                                   │
         hardened HMAC-SHA512, master key domain "Ethereum PQ seed",
           path m/5326/3600/<chain_id>/<role>/<account>/<generation>
                                   │
                         account seed (32 bytes)
              ┌────────────────────┴────────────────────┐
HKDF-Expand(seed, "leanXMSS key", 32)        HKDF-Expand(seed, "VRF key", 32)
              │                                         │
ethxmssvrf.XmssSecretKeyFromSeed            ethxmssvrf.VrfSecretKeyFromSeed
              │                                         │
       XMSS public key                               VRF root
```

- `chain_id` is the `DEPOSIT_CHAIN_ID` of the network, `role` is 0 for a
  validator and `generation` is 0.
- `--xmss-mnemonic-file` gives the mnemonic and `--xmss-accounts` the accounts.
- `--xmss-leaves` and `--vrf-slots` give the ranges the keys of the mnemonic
  are built over. They are parameters of the network: a key over another range
  is another key, with another public key or root. They must be those of the
  genesis tool. The leaves are `0:last`, with `last` one below a power of two.

## Keystores

`--xmss-keys-dir` and `--xmss-secrets-dir` replace the mnemonic. The keys
directory holds one ERC-8519 keystore per validator, `0x<xmss_pubkey>.json`, and
the secrets directory its password, `0x<xmss_pubkey>.txt`. A keystore encrypts
the account seed, so the keys are built from it as above. Its ranges are its
own: leaves `0:2^xmss_log_lifetime-1` and slots `0:2^vrf_log_lifetime-1`.

- Only the top level of the keys directory is read. Subdirectories, hidden
  files and files not ending in `.json` are ignored.
- A keystore must be named after its `pubkey`, 80 hexadecimal characters.
- It must be version 5, with the `chain_id` of the network and the validator
  `role`.
- Its `path`, if it has one, must be
  `m/5326/3600/<chain_id>/0/<account>/<generation>`.
- A keystore with a lifetime below 32 is pruned and needs
  `--xmss-allow-pruned-keys`. Only development networks use them.
- The keys built must have the `pubkey` and the `vrf_root` of the keystore.
- A final newline in the password is ignored.

### Cache files

`0x<xmss_pubkey>.xmsscache` and `0x<xmss_pubkey>.vrfcache`, next to a keystore,
are its ERC-8519 tree caches: level 13 for XMSS and half the lifetime, rounded
up, for the VRF. A key loads its tree from them in place of building it. They
hold no secret and are checked against the `pubkey` and the `vrf_root` of the
keystore. A file that is missing or does not match is skipped and the tree is
built.

Any error stops the validator client. Nothing is written to these directories.

The validator client names a validator by the 48 byte deposit form of its XMSS
public key: 8 zero bytes, then the key.

## Signing protection

Every signature uses the next leaf of a counter saved in
`<datadir>/signing-protection/0x<xmss_pubkey>.yaml`. Before the Izar fork, no key
signed with XMSS, and the validator client creates the missing files. After it,
a key that signed before and lost this file would sign again at used leaves.
The validator client then refuses to start when a key has no file. For keys that
never signed, `--init-signing-protection` creates empty files.

## Data directory layout

Before the Izar fork, the validator client keeps its EIP-3076 database, complete
(`validator.db`) or minimal (`validator-client-data`, with
`--enable-minimal-slashing-protection`), and a version without the Izar fork can
still run on the data directory. Once the fork is active, only YAML files are
used: at its first start after the fork, the validator client moves the
configuration of the EIP-3076 database into `configuration.yaml` and renames
that database with the `.pre-izar` suffix. Its BLS slashing protection is not
converted.

The layouts below are for two validators.

### Complete (BoltDB) database

1. Before the upgrade to the first version supporting XMSS:

   ```text
   <datadir>
   └── validator.db
   ```

2. After the upgrade, before the Izar fork. The XMSS files are created when the
   keys are loaded:

   ```text
   <datadir>
   ├── signing-protection
   │   ├── 0x<xmss_pubkey_1>.yaml
   │   └── 0x<xmss_pubkey_2>.yaml
   └── validator.db
   ```

3. After the Izar fork, before any restart: same as 2. The XMSS files protect
   the signatures, `validator.db` only serves the configuration.

4. After the first restart after the Izar fork:

   ```text
   <datadir>
   ├── configuration.yaml
   ├── signing-protection
   │   ├── 0x<xmss_pubkey_1>.yaml
   │   └── 0x<xmss_pubkey_2>.yaml
   └── validator.db.pre-izar
   ```

### Minimal database

1. Before the upgrade to the first version supporting XMSS:

   ```text
   <datadir>
   └── validator-client-data
       ├── configuration.yaml
       └── slashing-protection
           ├── 0x<bls_pubkey_1>.yaml
           └── 0x<bls_pubkey_2>.yaml
   ```

2. After the upgrade, before the Izar fork. `signing-protection` is out of
   `validator-client-data`: a version without the Izar fork never sees it.

   ```text
   <datadir>
   ├── signing-protection
   │   ├── 0x<xmss_pubkey_1>.yaml
   │   └── 0x<xmss_pubkey_2>.yaml
   └── validator-client-data
       ├── configuration.yaml
       └── slashing-protection
           ├── 0x<bls_pubkey_1>.yaml
           └── 0x<bls_pubkey_2>.yaml
   ```

3. After the Izar fork, before any restart: same as 2. The BLS
   `slashing-protection` files stop changing.

4. After the first restart after the Izar fork:

   ```text
   <datadir>
   ├── configuration.yaml
   ├── signing-protection
   │   ├── 0x<xmss_pubkey_1>.yaml
   │   └── 0x<xmss_pubkey_2>.yaml
   └── validator-client-data.pre-izar
       ├── configuration.yaml
       └── slashing-protection
           ├── 0x<bls_pubkey_1>.yaml
           └── 0x<bls_pubkey_2>.yaml
   ```

### New validator, started after the Izar fork

```text
<datadir>
├── configuration.yaml
└── signing-protection
    ├── 0x<xmss_pubkey_1>.yaml
    └── 0x<xmss_pubkey_2>.yaml
```

## Published tree caches

`--xmss-cache-url` gives the file of tree caches the genesis tool publishes, as
an HTTP(S) URL, a file URI or a path: one record per ERC-8517 account, each the
ERC-8519 level 13 XMSS cache file of that account. A record is read alone, with
a range request over HTTP.

- Only keystores use it, and only without an `.xmsscache` file next to them.
  The record of a keystore is the one of the account of its `path`, and is
  checked against the public key the keystore names. A keystore without a
  `path` and an account of the mnemonic build their keys.
- A record holds no secret, but the public key must be the right one: a tree
  over another root would sign again at used leaves. It comes from the
  keystore, never from the file.
- A record that is missing or does not match is skipped with a warning and the
  key is built. A file that cannot be reached is given up for every key.

## Cache

Keys built or loaded from cache files are kept on disk, so only the first start
builds them or reads the published file. The keys of each account are cached in
`<datadir>/izar-key-cache/<chain_id>-<account>.cache`, or `0x<xmss_pubkey>.cache`
for a keystore, holding no secret. The file is authenticated with a key derived
from the account seed and names the ranges, so a file of another key or of
other ranges is ignored.
