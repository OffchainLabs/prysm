# Post-quantum keys

This package derives the leanXMSS key and the VRF key of each validator of a
validator client from a mnemonic or from ERC-8519 keystores, as ERC-8517 and
the ethPandaOps genesis tool do.

## Derivation

```text
                 BIP-39 seed of the mnemonic (empty passphrase)
                                   │
         hardened HMAC-SHA512, master key domain "Ethereum PQ seed",
                  path m/5326/3600/<chain_id>/0/<account>
                                   │
                         account seed (32 bytes)
              ┌────────────────────┴────────────────────┐
HKDF-Expand(seed, "leanXMSS key", 32)        HKDF-Expand(seed, "VRF key", 32)
              │                                         │
leanpq.XmssSecretKeyFromSeedPruned          leanpq.VrfKeyFromSeedPruned
              │                                         │
       XMSS public key                               VRF root
```

- `chain_id` is the `DEPOSIT_CHAIN_ID` of the network.
- `--pq-mnemonic-file` gives the mnemonic and `--pq-accounts` the accounts.
- `--xmss-leaves` and `--vrf-slots` give the ranges the keys are built over.
  They are parameters of the network: a key over another range is another key,
  with another public key or root. They must be those of the genesis tool.

## Keystores

`--xmss-keys-dir` and `--xmss-secrets-dir` replace the mnemonic. The keys
directory holds one ERC-8519 keystore per validator, `0x<xmss_pubkey>.json`, and
the secrets directory its password, `0x<xmss_pubkey>.txt`. A keystore encrypts
the account seed, so the keys are built from it as above, over the same ranges.

- Only the top level of the keys directory is read. Subdirectories, hidden
  files and files not ending in `.json` are ignored.
- A keystore must be named after its `pubkey`, 80 hexadecimal characters.
- Its `path`, if it has one, must be `m/5326/3600/<chain_id>/0/<account>`.
- The key built over `--xmss-leaves` must have the `pubkey` of the keystore.
- A final newline in the password is ignored.

Any error stops the validator client. Nothing is written to these directories.

The validator client names a validator by the 48 byte deposit form of its XMSS
public key: 12 zero bytes, then the key.

## Signing protection

Every signature uses the next leaf of a counter saved in
`<datadir>/validator-client-data/signing-protection/0x<xmss_pubkey>.yaml`. A
key that signed before and lost this file would sign again at used leaves, so
the validator client refuses to start when a key has no file. For keys that
never signed, `--init-signing-protection` creates empty files.

## Cache

A key over leaves `0:65535` takes about 1.4 s to build, a VRF key over slots
`0:1048575` about 0.3 s. The keys of each account are cached in
`<datadir>/pq-key-cache/<chain_id>-<account>.cache`, or `0x<xmss_pubkey>.cache`
for a keystore, about 40 KiB, holding no secret. The file is authenticated with a key derived from the account seed and
names the ranges, so a file of another key or of other ranges is ignored.
