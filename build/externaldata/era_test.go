package externaldata

import (
	"context"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/OffchainLabs/prysm/v7/testing/require"
)

const testLastEra = 1939

func TestPickStartEra(t *testing.T) {
	rnd := rand.New(rand.NewPCG(1, 2))
	const k = 2
	tests := []struct {
		fork     string
		boundary bool
		lo, hi   int64
		want     int64 // the start with boundary set, or -1 for a random start in [lo, hi]
	}{
		{"phase0", false, 0, 287, -1},
		{"phase0", true, 0, 287, 288},
		{"altair", false, 290, 563, -1},
		{"altair", true, 290, 563, 564},
		{"bellatrix", false, 566, 755, -1},
		{"bellatrix", true, 566, 755, 756},
		{"capella", false, 758, 1050, -1},
		{"capella", true, 758, 1050, 1051},
		{"deneb", false, 1053, 1419, -1},
		{"deneb", true, 1053, 1419, 1420},
		{"electra", false, 1422, 1604, -1},
		{"electra", true, 1422, 1604, 1605},
		{"fulu", false, 1607, testLastEra - 17 - k, -1},
		{"any", false, 0, testLastEra - 17 - k, -1},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprintf("%s/boundary=%t", tt.fork, tt.boundary), func(t *testing.T) {
			seen := make(map[int64]bool)
			for range 500 {
				c, err := pickStartEra(tt.fork, k, testLastEra, tt.boundary, "", rnd)
				require.NoError(t, err)
				require.Equal(t, tt.lo, c.lo)
				require.Equal(t, tt.hi, c.hi)
				if tt.want >= 0 {
					require.Equal(t, tt.want, c.start)
					continue
				}
				require.Equal(t, true, c.start >= tt.lo && c.start <= tt.hi, "start %d outside [%d, %d]", c.start, tt.lo, tt.hi)
				seen[c.start] = true
			}
			if tt.want < 0 {
				require.Equal(t, true, len(seen) >= 50, "only %d distinct starts in 500 picks", len(seen))
			}
		})
	}
}

func TestPickStartEraLastEraOfFork(t *testing.T) {
	// With boundary set, the last step is the last era before the next fork, so the end of that step runs the upgrade.
	for i, f := range eraForks[:len(eraForks)-1] {
		for _, k := range []int64{1, 2, 3} {
			t.Run(fmt.Sprintf("%s/count=%d", f.name, k), func(t *testing.T) {
				c, err := pickStartEra(f.name, k, testLastEra, true, "", nil)
				require.NoError(t, err)
				require.Equal(t, eraForks[i+1].start-1, c.start+k-1)
			})
		}
	}
}

func TestPickStartEraFixed(t *testing.T) {
	t.Run("overrides fork and boundary", func(t *testing.T) {
		c, err := pickStartEra("phase0", 2, testLastEra, true, "1606", nil)
		require.NoError(t, err)
		require.Equal(t, int64(1606), c.start)
	})
	t.Run("last file is the latest era", func(t *testing.T) {
		c, err := pickStartEra("any", 1, testLastEra, false, "1937", nil)
		require.NoError(t, err)
		require.Equal(t, int64(1937), c.start)
	})
	t.Run("leading zeros", func(t *testing.T) {
		c, err := pickStartEra("any", 1, testLastEra, false, "007", nil)
		require.NoError(t, err)
		require.Equal(t, int64(7), c.start)
	})
}

func TestPickStartEraErrors(t *testing.T) {
	tests := []struct {
		name, fork, era string
		count, last     int64
		boundary        bool
		want            string
	}{
		{"bad fork", "heze", "", 1, testLastEra, false, `unknown fork "heze"`},
		{"count 0", "any", "", 0, testLastEra, false, "count must be in [1, 16], got 0"},
		{"count 17", "any", "1", 17, testLastEra, false, "count must be in [1, 16], got 17"},
		{"count max int", "any", "1", math.MaxInt64, testLastEra, false, "count must be in [1, 16]"},
		{"era not digits", "any", "12;id", 1, testLastEra, false, "parse era: strconv.ParseUint: parsing \"12;id\": invalid syntax"},
		{"era with space", "any", "1 2", 1, testLastEra, false, "invalid syntax"},
		{"era leading space", "any", " 1", 1, testLastEra, false, "invalid syntax"},
		{"era negative", "any", "-1", 1, testLastEra, false, "invalid syntax"},
		{"era plus sign", "any", "+1", 1, testLastEra, false, "invalid syntax"},
		{"era overflow", "any", "99999999999999999999", 1, testLastEra, false, "value out of range"},
		{"era max int", "any", "9223372036854775807", 1, testLastEra, false, "value out of range"},
		{"era too recent", "any", "1938", 1, testLastEra, false, "start era 1938 with count 1 needs era 1940, but the latest era is 1939"},
		{"boundary without next fork", "fulu", "", 1, testLastEra, true, `boundary needs a fork from phase0 to electra, got "fulu"`},
		{"boundary without fork", "any", "", 1, testLastEra, true, `boundary needs a fork from phase0 to electra, got "any"`},
		{"empty range", "fulu", "", 2, 1620, false, "no start era for fulu in [1607, 1601]"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := pickStartEra(tt.fork, tt.count, tt.last, tt.boundary, tt.era, rand.New(rand.NewPCG(1, 2)))
			require.ErrorContains(t, tt.want, err)
		})
	}
}

func TestPickStartEraBoundaryEmptyRange(t *testing.T) {
	saved := eraForks
	t.Cleanup(func() { eraForks = saved })
	eraForks = eraForks[:0:0]
	eraForks = append(eraForks, saved[0], saved[1])
	eraForks[1].start = 5

	t.Run("count fits the fork", func(t *testing.T) {
		c, err := pickStartEra("phase0", 5, testLastEra, true, "", nil)
		require.NoError(t, err)
		require.Equal(t, int64(0), c.start)
	})
	t.Run("count is larger than the fork", func(t *testing.T) {
		_, err := pickStartEra("phase0", 6, testLastEra, true, "", nil)
		require.ErrorContains(t, "no start era for phase0 in [0, -2]", err)
	})
}

func TestForkOfEra(t *testing.T) {
	for era, want := range map[int64]string{0: "phase0", 289: "phase0", 290: "altair", 1606: "electra", 1607: "fulu", 1939: "fulu"} {
		t.Run(fmt.Sprint(era), func(t *testing.T) {
			require.Equal(t, want, forkOfEra(era))
		})
	}
}

func TestParseEraIndex(t *testing.T) {
	t.Run("era files", func(t *testing.T) {
		page := []byte(`<a href="mainnet-00001-40cf2f3c.era">mainnet-00001-40cf2f3c.era</a>
<a href="mainnet-01939-942f903c.era">x</a> <a href="../mainnet-00002-zzzzzzzz.era">bad</a> mainnet-00003-76b05bfe.era.part`)
		names, last, err := parseEraIndex(page)
		require.NoError(t, err)
		require.Equal(t, int64(1939), last)
		require.DeepEqual(t, map[int64]string{
			1:    "mainnet-00001-40cf2f3c.era",
			3:    "mainnet-00003-76b05bfe.era",
			1939: "mainnet-01939-942f903c.era",
		}, names)
	})
	t.Run("no era files", func(t *testing.T) {
		_, _, err := parseEraIndex([]byte("nothing"))
		require.ErrorContains(t, "no era file in the index", err)
	})
}

func TestEraDownload(t *testing.T) {
	body := strings.Repeat("e", 100_000)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/missing":
			http.NotFound(w, r)
		case "/stall":
			w.Header().Set("Content-Length", "1000")
			_, _ = w.Write([]byte("x"))
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		default:
			http.ServeContent(w, r, "f.era", time.Time{}, strings.NewReader(body))
		}
	}))
	defer srv.Close()
	f := &eraFetcher{client: srv.Client(), window: 200 * time.Millisecond, minBytes: 1000}
	ctx := context.Background()

	requireNoFile := func(t *testing.T, path string) {
		_, err := os.Stat(path)
		require.ErrorIs(t, err, os.ErrNotExist)
	}

	t.Run("complete file", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "f.era")
		require.Equal(t, false, f.complete(ctx, srv.URL+"/f", path))
		require.NoError(t, f.download(ctx, srv.URL+"/f", path))
		got, err := os.ReadFile(path)
		require.NoError(t, err)
		require.Equal(t, body, string(got))
		requireNoFile(t, path+".part")
		require.Equal(t, true, f.complete(ctx, srv.URL+"/f", path))
	})
	t.Run("truncated file is not complete", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "f.era")
		require.NoError(t, os.WriteFile(path, []byte(body[:10]), 0o600))
		require.Equal(t, false, f.complete(ctx, srv.URL+"/f", path))
	})
	t.Run("stalled transfer", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "f.era")
		require.ErrorIs(t, f.download(ctx, srv.URL+"/stall", path), errStalled)
		requireNoFile(t, path)
	})
	t.Run("not found", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "f.era")
		require.ErrorContains(t, "404 Not Found", f.download(ctx, srv.URL+"/missing", path))
		requireNoFile(t, path)
	})
}

func TestEraRetry(t *testing.T) {
	t.Run("returns the last error", func(t *testing.T) {
		calls := 0
		err := retry(func() error {
			calls++
			return fmt.Errorf("attempt %d", calls)
		})
		require.ErrorContains(t, "attempt 3", err)
		require.Equal(t, eraAttempts, calls)
	})
	t.Run("stops after a success", func(t *testing.T) {
		calls := 0
		err := retry(func() error {
			calls++
			if calls < 2 {
				return errors.New("fail")
			}
			return nil
		})
		require.NoError(t, err)
		require.Equal(t, 2, calls)
	})
}

// chunked writes chunks of size bytes at the given interval until it has written total bytes.
func chunked(size, total int, interval time.Duration) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", fmt.Sprint(total))
		tick := time.NewTicker(interval)
		defer tick.Stop()
		for sent := 0; sent < total; sent += size {
			if _, err := w.Write([]byte(strings.Repeat("x", size))); err != nil {
				return
			}
			w.(http.Flusher).Flush()
			select {
			case <-tick.C:
			case <-r.Context().Done():
				return
			}
		}
	}
}

func TestEraDownloadStallWindow(t *testing.T) {
	tests := []struct {
		name    string
		handler http.HandlerFunc
		want    error
	}{
		{"trickle below minimum", chunked(10, 500, 10*time.Millisecond), errStalled},
		{"steady for three windows", chunked(500, 15000, 10*time.Millisecond), nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(tt.handler)
			defer srv.Close()
			f := &eraFetcher{client: srv.Client(), window: 100 * time.Millisecond, minBytes: 1000}
			err := f.download(context.Background(), srv.URL+"/f", filepath.Join(t.TempDir(), "f.era"))
			if tt.want == nil {
				require.NoError(t, err)
				return
			}
			require.ErrorIs(t, err, tt.want)
		})
	}
}
