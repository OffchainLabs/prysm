package izarkeys

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	ethxmssvrf "ethereum.github.io/eth-xmss-vrf/go"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/io/file"
)

const (
	CacheDirName = "izar-key-cache"
	cacheMagic   = "PRYIZ\x00\x03"
	cacheHeader  = len(cacheMagic) + 16 + fieldparams.XMSSPubkeyLength + fieldparams.VRFNodeLength + 4
)

var cacheMACDomain = []byte("Prysm Izar key cache v3")

// The tag is keyed by the account seed, so a file another key or another party wrote cannot pass for this one.
type diskCache struct {
	path   string
	macKey []byte
}

func (c Config) cache(seed [32]byte, name string) *diskCache {
	if c.CacheDir == "" {
		return nil
	}
	mac := hmac.New(sha256.New, seed[:])
	mac.Write(cacheMACDomain)
	return &diskCache{
		path:   filepath.Join(c.CacheDir, name+".cache"),
		macKey: mac.Sum(nil),
	}
}

func (c *diskCache) tag(body []byte) []byte {
	mac := hmac.New(sha256.New, c.macKey)
	mac.Write(body)
	return mac.Sum(nil)
}

func (c *diskCache) read(xmssSeed, vrfSeed [32]byte, leaves, slots Range) *Keys {
	if c == nil {
		return nil
	}
	keys, err := c.load(xmssSeed, vrfSeed, leaves, slots)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			log.WithError(err).WithField("path", c.path).Warn("Ignoring the unusable XMSS and VRF key cache")
		}
		return nil
	}
	return keys
}

func rangeBytes(leaves, slots Range) []byte {
	out := make([]byte, 0, 16)
	for _, v := range []uint32{leaves.First, leaves.Last, slots.First, slots.Last} {
		out = binary.LittleEndian.AppendUint32(out, v)
	}
	return out
}

func (c *diskCache) load(xmssSeed, vrfSeed [32]byte, leaves, slots Range) (*Keys, error) {
	content, err := os.ReadFile(c.path)
	if err != nil {
		return nil, err
	}
	if len(content) < cacheHeader+sha256.Size || string(content[:len(cacheMagic)]) != cacheMagic {
		return nil, errors.New("unknown format")
	}
	body, tag := content[:len(content)-sha256.Size], content[len(content)-sha256.Size:]
	if !hmac.Equal(tag, c.tag(body)) {
		return nil, errors.New("authentication failed")
	}

	payload := body[len(cacheMagic):]
	if !bytes.Equal(payload[:16], rangeBytes(leaves, slots)) {
		return nil, errors.New("keys over other ranges")
	}
	payload = payload[16:]
	pubkey := xmssPubkey(payload[:fieldparams.XMSSPubkeyLength])
	payload = payload[fieldparams.XMSSPubkeyLength:]
	root := vrfRoot(payload[:fieldparams.VRFNodeLength])
	payload = payload[fieldparams.VRFNodeLength:]
	xmssLen := uint64(binary.LittleEndian.Uint32(payload))
	payload = payload[4:]
	if xmssLen > uint64(len(payload)) {
		return nil, errors.New("truncated")
	}

	xmss, err := ethxmssvrf.XmssSecretKeyFromCacheBytes(xmssSeed, ethxmssvrf.XmssPublicKey(pubkey), payload[:xmssLen])
	if err != nil {
		return nil, fmt.Errorf("XMSS cache: %w", err)
	}
	vrf, err := ethxmssvrf.VrfSecretKeyFromCacheBytes(vrfSeed, ethxmssvrf.VrfPublicKey(root), payload[xmssLen:])
	if err != nil {
		closeKeys(&Keys{XMSS: xmss})
		return nil, fmt.Errorf("VRF cache: %w", err)
	}
	return &Keys{XMSS: xmss, VRF: vrf, VRFRoot: root}, nil
}

func (c *diskCache) write(keys *Keys, leaves, slots Range) error {
	if c == nil {
		return nil
	}
	pubkey, err := keys.XMSS.PublicKey()
	if err != nil {
		return err
	}
	xmssCache, err := keys.XMSS.CacheToBytes()
	if err != nil {
		return err
	}
	vrfCache, err := keys.VRF.CacheToBytes()
	if err != nil {
		return err
	}

	content := make([]byte, 0, cacheHeader+len(xmssCache)+len(vrfCache)+sha256.Size)
	content = append(content, cacheMagic...)
	content = append(content, rangeBytes(leaves, slots)...)
	content = append(content, pubkey[:]...)
	content = append(content, keys.VRFRoot[:]...)
	content = binary.LittleEndian.AppendUint32(content, uint32(len(xmssCache))) // #nosec G115 -- A cache is far below 4 GiB.
	content = append(content, xmssCache...)
	content = append(content, vrfCache...)
	content = append(content, c.tag(content)...)

	if err := file.MkdirAll(filepath.Dir(c.path)); err != nil {
		return err
	}
	return file.WriteFile(c.path, content)
}
