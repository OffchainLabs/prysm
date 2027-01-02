package izarkeys

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"time"

	ethxmssvrf "ethereum.github.io/eth-xmss-vrf/go"
)

const publishedCacheTimeout = 30 * time.Second

// PublishedCache is the file of leanXMSS tree caches the genesis tool publishes, one record per ERC-8517 account.
type PublishedCache struct {
	url    string // Empty when the file is local.
	path   string
	client *http.Client
	down   atomic.Bool
	hits   atomic.Uint64
}

func NewPublishedCache(location string) (*PublishedCache, error) {
	if !strings.Contains(location, "://") {
		return &PublishedCache{path: location}, nil
	}
	parsed, err := url.Parse(location)
	if err != nil {
		return nil, err
	}
	switch parsed.Scheme {
	case "http", "https":
		return &PublishedCache{url: location, client: &http.Client{Timeout: publishedCacheTimeout}}, nil
	case "file":
		if parsed.Path == "" {
			return nil, errors.New("file URI without a path")
		}
		return &PublishedCache{path: parsed.Path}, nil
	}
	return nil, fmt.Errorf("scheme %q is neither http, https nor file", parsed.Scheme)
}

// A record is the ERC-8519 XMSS cache file of the account, it holds no secret and the library checks it against the public key of the keystore.
func (p *PublishedCache) xmss(ctx context.Context, src source, seed [32]byte) *ethxmssvrf.XmssSecretKey {
	if p == nil || src.pubkey == nil || src.account == nil || p.down.Load() {
		return nil
	}
	lifetime, err := src.leaves.logLifetime()
	if err != nil {
		return nil
	}

	record, err := p.record(ctx, *src.account, cacheFileSize(xmssNodeLength, xmssCacheLevel, lifetime))
	if err != nil {
		var unreachable *url.Error
		var unreadable *fs.PathError
		if !errors.As(err, &unreachable) && !errors.As(err, &unreadable) {
			log.WithError(err).WithField("validator", src.name).Warn("Could not read the published XMSS tree cache, building the key")
			return nil
		}
		if !p.down.Swap(true) {
			log.WithError(err).Warn("Could not reach the published XMSS tree caches, building the keys")
		}
		return nil
	}

	body, err := cacheFileBody(record, xmssNodeLength, xmssCacheLevel, src.leaves)
	if err != nil {
		log.WithError(err).WithField("validator", src.name).Warn("The published XMSS tree cache is not usable, building the key")
		return nil
	}
	key, err := ethxmssvrf.XmssSecretKeyFromCacheBytes(seed, ethxmssvrf.XmssPublicKey(*src.pubkey), body)
	if err != nil {
		log.WithError(err).WithField("validator", src.name).Warn("The published XMSS tree cache does not match the key, building it")
		return nil
	}
	p.hits.Add(1)
	return key
}

func (p *PublishedCache) record(ctx context.Context, account uint32, size int64) ([]byte, error) {
	start := int64(account) * size // lint:ignore uintcast -- A uint32 always fits in an int64.
	if p.url == "" {
		return fileRecord(p.path, start, size)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.url, nil)
	if err != nil {
		return nil, err
	}
	end := start + size - 1
	req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", start, end))
	// Go would decompress a gzip response, which breaks the byte range.
	req.Header.Set("Accept-Encoding", "identity")

	resp, err := p.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err := resp.Body.Close(); err != nil {
			log.WithError(err).Debug("Could not close the XMSS tree cache response")
		}
	}()

	if resp.StatusCode != http.StatusPartialContent {
		return nil, fmt.Errorf("account %d: status %s", account, resp.Status)
	}
	want := fmt.Sprintf("bytes %d-%d/", start, end)
	if got := resp.Header.Get("Content-Range"); !strings.HasPrefix(got, want) {
		return nil, fmt.Errorf("account %d: content range %q, want %s", account, got, want)
	}
	record, err := io.ReadAll(io.LimitReader(resp.Body, size+1))
	if err != nil {
		return nil, fmt.Errorf("account %d: %w", account, err)
	}
	if int64(len(record)) != size {
		return nil, fmt.Errorf("account %d: record of %d bytes, want %d", account, len(record), size)
	}
	return record, nil
}

func fileRecord(path string, start, size int64) ([]byte, error) {
	f, err := os.Open(path) // #nosec G304 -- Path from the operator.
	if err != nil {
		return nil, err
	}
	defer func() {
		if err := f.Close(); err != nil {
			log.WithError(err).Debug("Could not close the XMSS tree cache file")
		}
	}()

	record := make([]byte, size)
	if _, err := f.ReadAt(record, start); err != nil {
		return nil, fmt.Errorf("record at byte %d: %w", start, err)
	}
	return record, nil
}
