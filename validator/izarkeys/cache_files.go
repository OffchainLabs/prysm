package izarkeys

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"

	ethxmssvrf "ethereum.github.io/eth-xmss-vrf/go"
)

const (
	xmssCacheExtension = ".xmsscache"
	vrfCacheExtension  = ".vrfcache"
	cacheFileVersion   = 1
	cacheFileHeader    = 10
	xmssCacheLevel     = 13
	xmssNodeLength     = 20
	vrfNodeLength      = 40
)

// Spec: ERC-8519 VRF cache, the default level is ceil(b / 2)
func vrfCacheLevel(lifetime uint32) uint32 {
	return (lifetime + 1) / 2
}

func cacheFileSize(nodeLength int64, level, lifetime uint32) int64 {
	return cacheFileHeader + nodeLength<<(max(lifetime, level)-level)
}

// Spec: ERC-8519 cache format, the checks that come before any node is hashed
func cacheFileBody(content []byte, nodeLength int64, level uint32, indices Range) ([]byte, error) {
	lifetime, err := indices.logLifetime()
	if err != nil {
		return nil, err
	}
	if len(content) < cacheFileHeader {
		return nil, errors.New("shorter than its header")
	}
	if content[0] != cacheFileVersion {
		return nil, fmt.Errorf("version %d, want %d", content[0], cacheFileVersion)
	}
	if uint32(content[1]) != level {
		return nil, fmt.Errorf("level %d, want %d", content[1], level)
	}
	if got := (Range{First: binary.LittleEndian.Uint32(content[2:]), Last: binary.LittleEndian.Uint32(content[6:])}); got != indices {
		return nil, fmt.Errorf("covers %d:%d, the keystore covers %d:%d", got.First, got.Last, indices.First, indices.Last)
	}
	if want := cacheFileSize(nodeLength, level, lifetime); int64(len(content)) != want {
		return nil, fmt.Errorf("%d bytes, want %d", len(content), want)
	}
	// eth-xmss-vrf takes the endpoints then the nodes, at these levels only.
	return content[2:], nil
}

func readCacheFile(path string, nodeLength int64, level uint32, indices Range) []byte {
	content, err := os.ReadFile(path) // #nosec G304 -- Next to a keystore of the operator.
	if err == nil {
		content, err = cacheFileBody(content, nodeLength, level, indices)
	}
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			log.WithError(err).WithField("path", path).Warn("Ignoring the unusable key cache file, building the tree")
		}
		return nil
	}
	return content
}

// The library checks the nodes against the public key of the keystore, the file holds no secret.
func (s source) xmssFromFile(seed [32]byte) *ethxmssvrf.XmssSecretKey {
	if s.cachePath == "" {
		return nil
	}
	path := s.cachePath + xmssCacheExtension
	body := readCacheFile(path, xmssNodeLength, xmssCacheLevel, s.leaves)
	if body == nil {
		return nil
	}
	key, err := ethxmssvrf.XmssSecretKeyFromCacheBytes(seed, ethxmssvrf.XmssPublicKey(*s.pubkey), body)
	if err != nil {
		log.WithError(err).WithField("path", path).Warn("The XMSS cache file does not match the keystore, building the tree")
		return nil
	}
	return key
}

func (s source) vrfFromFile(seed [32]byte) *ethxmssvrf.VrfSecretKey {
	if s.cachePath == "" {
		return nil
	}
	lifetime, err := s.slots.logLifetime()
	if err != nil {
		return nil
	}
	path := s.cachePath + vrfCacheExtension
	body := readCacheFile(path, vrfNodeLength, vrfCacheLevel(lifetime), s.slots)
	if body == nil {
		return nil
	}
	key, err := ethxmssvrf.VrfSecretKeyFromCacheBytes(seed, ethxmssvrf.VrfPublicKey(*s.vrfRoot), body)
	if err != nil {
		log.WithError(err).WithField("path", path).Warn("The VRF cache file does not match the keystore, building the tree")
		return nil
	}
	return key
}
