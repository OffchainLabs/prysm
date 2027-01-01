package externaldata

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"time"

	"github.com/dustin/go-humanize"
	"github.com/sirupsen/logrus"
)

const (
	eraBaseURL = "https://mainnet.era.nimbus.team/"
	// Era files have no sidecars, so a replayed block must be older than the sidecar retention period.
	// The period is 4096 epochs, which is 16 eras. The last file is N+K+1, so the margin is 16+1.
	eraRetentionMargin = 17
	maxEraCount        = 16
	maxEraIndexSize    = 16 << 20
	eraIndexTimeout    = 2 * time.Minute
	eraHeadTimeout     = time.Minute
	eraAttempts        = 3
)

// eraForks holds the mainnet forks and the first era of each, in order.
var eraForks = []struct {
	name  string
	start int64
}{
	{"phase0", 0},
	{"altair", 290},
	{"bellatrix", 566},
	{"capella", 758},
	{"deneb", 1053},
	{"electra", 1422},
	{"fulu", 1607},
}

var (
	eraName = regexp.MustCompile(`mainnet-(\d{5})-[0-9a-f]{8}\.era`)

	errStalled = errors.New("transfer stalled")
)

type eraChoice struct {
	start, lo, hi int64
}

// EraOptions selects the mainnet era files that FetchEras downloads.
type EraOptions struct {
	Era      string // start era N in digits; empty picks N
	Count    int64  // number K of consecutive eras after N, 1 to 16
	Fork     string // fork to pick N from, or "any"
	Boundary bool   // pick the N whose last step crosses into the fork after Fork
	Dir      string // target directory; empty means <Root()>/era
}

// FetchEras picks a start era N and downloads the mainnet era files N to N+K+1 (used by `make testdata era`).
// It skips a file that is already complete.
func FetchEras(o EraOptions) error {
	begin := time.Now()
	dir := o.Dir
	if dir == "" {
		root := Root()
		if root == "" {
			return errors.New("externaldata: could not locate test-data root")
		}
		dir = filepath.Join(root, "era")
	}

	ctx := context.Background()
	f := &eraFetcher{client: http.DefaultClient, window: time.Minute, minBytes: 200_000 * 60}
	names, last, err := f.index(ctx)
	if err != nil {
		return fmt.Errorf("fetch era index: %w", err)
	}
	rnd := rand.New(rand.NewPCG(rand.Uint64(), rand.Uint64())) // #nosec G404 -- the choice of an era is not a secret
	c, err := pickStartEra(o.Fork, o.Count, last, o.Boundary, o.Era, rnd)
	if err != nil {
		return fmt.Errorf("pick start era: %w", err)
	}
	logrus.WithFields(logrus.Fields{
		"fork":   forkOfEra(c.start),
		"start":  c.start,
		"eras":   o.Count,
		"range":  fmt.Sprintf("[%d, %d]", c.lo, c.hi),
		"latest": last,
		"dir":    dir,
	}).Info("Picked start era")
	if err := reportEraToGitHub(c.start, o.Count, last); err != nil {
		return fmt.Errorf("report era to GitHub: %w", err)
	}

	if err := os.MkdirAll(dir, 0o750); err != nil {
		return fmt.Errorf("mkdir all: %w", err)
	}
	var total int64
	for e := c.start; e <= c.start+o.Count+1; e++ {
		name, ok := names[e]
		if !ok {
			return fmt.Errorf("externaldata: era %d is not in the index", e)
		}
		size, err := f.fetch(ctx, name, filepath.Join(dir, name), fmt.Sprintf("%d/%d", e-c.start+1, o.Count+2))
		if err != nil {
			return fmt.Errorf("fetch era %d: %w", e, err)
		}
		total += size
	}

	logrus.WithFields(logrus.Fields{
		"size":     humanize.Bytes(uint64(total)),
		"duration": time.Since(begin).Round(time.Millisecond),
	}).Info("Fetched all era files")

	return nil
}

// reportEraToGitHub writes the picked era to the environment and the step summary of a GitHub Actions job.
// It does nothing outside GitHub Actions.
func reportEraToGitHub(start, count, last int64) error {
	if p := os.Getenv("GITHUB_ENV"); p != "" {
		if err := appendLine(p, fmt.Sprintf("ERA_N=%d\nERA_K=%d", start, count)); err != nil {
			return fmt.Errorf("append environment: %w", err)
		}
	}
	if p := os.Getenv("GITHUB_STEP_SUMMARY"); p != "" {
		line := fmt.Sprintf("Fork %s, start era %d, count %d, latest era %d. Repeat with workflow_dispatch era=%d.",
			forkOfEra(start), start, count, last, start)
		if err := appendLine(p, line); err != nil {
			return fmt.Errorf("append step summary: %w", err)
		}
	}
	return nil
}

// pickStartEra returns the start era N. The step from era N imports the blocks of slots [N*8192, (N+1)*8192), so a start in
// [lo, hi] keeps the K steps and the last boundary block inside the fork. If boundary is set, N is hi+1 instead, so the
// last step runs the upgrade into the next fork. A fixed era overrides boundary.
func pickStartEra(fork string, count, last int64, boundary bool, fixed string, rnd *rand.Rand) (eraChoice, error) {
	if count < 1 || count > maxEraCount {
		return eraChoice{}, fmt.Errorf("count must be in [1, %d], got %d", maxEraCount, count)
	}
	c := eraChoice{lo: 0, hi: last - eraRetentionMargin - count}
	hasNextFork := false
	if fork != "any" {
		i := eraForkIndex(fork)
		if i < 0 {
			return eraChoice{}, fmt.Errorf("unknown fork %q", fork)
		}
		c.lo = eraForks[i].start
		if i+1 < len(eraForks) {
			c.hi = eraForks[i+1].start - count - 1
			hasNextFork = true
		}
	}
	switch {
	case fixed != "":
		n, err := strconv.ParseUint(fixed, 10, 32)
		if err != nil {
			return eraChoice{}, fmt.Errorf("parse era: %w", err)
		}
		// lint:ignore uintcast -- bitSize 32 keeps n below 1<<32.
		c.start = int64(n)
		if end := c.start + count + 1; end > last {
			return eraChoice{}, fmt.Errorf("start era %d with count %d needs era %d, but the latest era is %d", c.start, count, end, last)
		}
	case boundary:
		if !hasNextFork {
			return eraChoice{}, fmt.Errorf("boundary needs a fork from %s to %s, got %q", eraForks[0].name, eraForks[len(eraForks)-2].name, fork)
		}
		c.start = c.hi + 1
		if c.start < c.lo {
			return eraChoice{}, fmt.Errorf("no start era for %s in [%d, %d]", fork, c.lo, c.hi)
		}
	default:
		if c.hi < c.lo {
			return eraChoice{}, fmt.Errorf("no start era for %s in [%d, %d]", fork, c.lo, c.hi)
		}
		c.start = c.lo + rnd.Int64N(c.hi-c.lo+1)
	}
	return c, nil
}

func eraForkIndex(name string) int {
	for i, f := range eraForks {
		if f.name == name {
			return i
		}
	}
	return -1
}

func forkOfEra(era int64) string {
	name := eraForks[0].name
	for _, f := range eraForks {
		if era >= f.start {
			name = f.name
		}
	}
	return name
}

// parseEraIndex returns the era file names in the index page by era number, and the latest era.
func parseEraIndex(page []byte) (map[int64]string, int64, error) {
	names := make(map[int64]string)
	last := int64(-1)
	for _, m := range eraName.FindAllSubmatch(page, -1) {
		n, err := strconv.ParseInt(string(m[1]), 10, 64)
		if err != nil {
			return nil, 0, fmt.Errorf("parse era number: %w", err)
		}
		names[n] = string(m[0])
		last = max(last, n)
	}
	if last < 0 {
		return nil, 0, errors.New("no era file in the index")
	}
	return names, last, nil
}

type eraFetcher struct {
	client *http.Client
	// A transfer fails when it receives less than minBytes in one window.
	window   time.Duration
	minBytes int64
}

// index downloads the index page. It returns the era file names by era number, and the latest era.
func (f *eraFetcher) index(ctx context.Context) (map[int64]string, int64, error) {
	var names map[int64]string
	var last int64
	err := retry(func() error {
		ctx, cancel := context.WithTimeout(ctx, eraIndexTimeout)
		defer cancel()
		resp, err := f.get(ctx, http.MethodGet, eraBaseURL)
		if err != nil {
			return err
		}
		defer func() { _ = resp.Body.Close() }()
		page, err := io.ReadAll(io.LimitReader(resp.Body, maxEraIndexSize))
		if err != nil {
			return fmt.Errorf("read index: %w", err)
		}
		names, last, err = parseEraIndex(page)
		if err != nil {
			return fmt.Errorf("parse index: %w", err)
		}
		return nil
	})
	return names, last, err
}

func (f *eraFetcher) get(ctx context.Context, method, url string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, url, nil)
	if err != nil {
		return nil, fmt.Errorf("new request: %w", err)
	}
	resp, err := f.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s %s: %w", method, url, err)
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		return nil, fmt.Errorf("%s %s: %s", method, url, resp.Status)
	}
	return resp, nil
}

// fetch downloads one era file unless it is already complete. It returns the size of the file.
func (f *eraFetcher) fetch(ctx context.Context, name, path, progress string) (int64, error) {
	start := time.Now()
	url := eraBaseURL + name
	cached := f.complete(ctx, url, path)
	if !cached {
		if err := retry(func() error { return f.download(ctx, url, path) }); err != nil {
			return 0, err
		}
	}
	info, err := os.Stat(path)
	if err != nil {
		return 0, fmt.Errorf("stat: %w", err)
	}
	logrus.WithFields(logrus.Fields{
		"file":     name,
		"count":    progress,
		"cached":   cached,
		"size":     humanize.Bytes(uint64(info.Size())),
		"duration": time.Since(start).Round(time.Millisecond),
	}).Info("Fetched era file")
	return info.Size(), nil
}

// complete reports whether the file exists with the size that the server reports.
func (f *eraFetcher) complete(ctx context.Context, url, path string) bool {
	info, err := os.Stat(path)
	if err != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, eraHeadTimeout)
	defer cancel()
	resp, err := f.get(ctx, http.MethodHead, url)
	if err != nil {
		return false
	}
	_ = resp.Body.Close()
	return resp.ContentLength == info.Size()
}

// download writes the file to path.part and renames it to path when the transfer is complete.
func (f *eraFetcher) download(ctx context.Context, url, path string) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	timer := time.AfterFunc(f.window, func() { cancel(errStalled) })
	defer timer.Stop()

	resp, err := f.get(ctx, http.MethodGet, url)
	if err != nil {
		return stallCause(ctx, err)
	}
	defer func() { _ = resp.Body.Close() }()
	part := path + ".part"
	out, err := os.Create(part) // #nosec G304
	if err != nil {
		return fmt.Errorf("create %s: %w", part, err)
	}
	_, err = io.Copy(out, &stallReader{r: resp.Body, timer: timer, window: f.window, minBytes: f.minBytes})
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fmt.Errorf("download %s: %w", url, stallCause(ctx, err))
	}
	if err := os.Rename(part, path); err != nil {
		return fmt.Errorf("rename %s: %w", part, err)
	}
	return nil
}

func stallCause(ctx context.Context, err error) error {
	if errors.Is(context.Cause(ctx), errStalled) {
		return errStalled
	}
	return err
}

// stallReader restarts the stall timer each time minBytes more bytes arrive.
type stallReader struct {
	r        io.Reader
	timer    *time.Timer
	window   time.Duration
	minBytes int64
	n        int64
}

func (s *stallReader) Read(p []byte) (int, error) {
	n, err := s.r.Read(p)
	s.n += int64(n)
	if s.n >= s.minBytes {
		s.n = 0
		s.timer.Reset(s.window)
	}
	return n, err
}

func retry(fn func() error) error {
	var err error
	for i := 1; i <= eraAttempts; i++ {
		if err = fn(); err == nil {
			return nil
		}
		if i < eraAttempts {
			logrus.WithError(err).WithField("attempt", fmt.Sprintf("%d/%d", i, eraAttempts)).Warn("Era request failed, retrying")
		}
	}
	return err
}

func appendLine(path, line string) error {
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600) // #nosec G304
	if err != nil {
		return fmt.Errorf("open %s: %w", path, err)
	}
	if _, err := fmt.Fprintln(f, line); err != nil {
		_ = f.Close()
		return fmt.Errorf("write %s: %w", path, err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("close %s: %w", path, err)
	}
	return nil
}
