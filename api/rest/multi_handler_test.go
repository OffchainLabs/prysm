package rest

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/OffchainLabs/prysm/v7/api"
	"github.com/OffchainLabs/prysm/v7/network/httputil"
	"github.com/OffchainLabs/prysm/v7/testing/assert"
	"github.com/OffchainLabs/prysm/v7/testing/require"
)

type testResponse struct {
	Host string `json:"host"`
}

func TestNewMultiHandler(t *testing.T) {
	_, err := newMultiHandler(nil)
	require.ErrorContains(t, "at least one handler", err)
}

func TestHost(t *testing.T) {
	t.Run("single endpoint", func(t *testing.T) {
		mh := multi(t, "http://first:3500")
		require.Equal(t, "http://first:3500", mh.Host())
	})

	t.Run("all endpoints, comma-separated", func(t *testing.T) {
		mh := multi(t, "http://first:3500", "http://second:3500")
		require.Equal(t, "http://first:3500,http://second:3500", mh.Host())
	})

	t.Run("endpoints are raw, redaction is the caller's job", func(t *testing.T) {
		mh := multi(t, "http://user:password@first:3500", "http://second:3500")
		require.Equal(t, "http://user:password@first:3500,http://second:3500", mh.Host())
		require.Equal(t, "http://user:xxxxx@first:3500,http://second:3500", api.RedactEndpointList(mh.Host()))
	})
}

func TestEndpointHandlers(t *testing.T) {
	t.Run("single endpoint returns the handler itself", func(t *testing.T) {
		mh := multi(t, "http://first:3500")
		handlers := EndpointHandlers(mh)
		require.Equal(t, 1, len(handlers))
		require.Equal(t, Handler(mh), handlers[0])
	})

	t.Run("multiple endpoints split in configuration order", func(t *testing.T) {
		mh := multi(t, "http://first:3500", "http://second:3500")
		handlers := EndpointHandlers(mh)
		require.Equal(t, 2, len(handlers))
		require.Equal(t, "http://first:3500", handlers[0].Host())
		require.Equal(t, "http://second:3500", handlers[1].Host())
	})

	t.Run("each handler queries only its own endpoint", func(t *testing.T) {
		var firstHits, secondHits int32
		first := jsonServer(t, 0, http.StatusOK, &firstHits)
		second := jsonServer(t, 0, http.StatusOK, &secondHits)

		handlers := EndpointHandlers(multi(t, first.URL, second.URL))
		require.Equal(t, 2, len(handlers))
		code, err := handlers[1].GetStatusCode(t.Context(), "/x")
		require.NoError(t, err)
		require.Equal(t, http.StatusOK, code)
		assert.Equal(t, int32(0), atomic.LoadInt32(&firstHits))
		assert.Equal(t, int32(1), atomic.LoadInt32(&secondHits))
	})
}

func TestMultiHandlerGet(t *testing.T) {
	t.Run("primary serves without fanout", func(t *testing.T) {
		var primaryHits, secondaryHits int32
		primary := jsonServer(t, 0, http.StatusOK, &primaryHits)
		secondary := jsonServer(t, 0, http.StatusOK, &secondaryHits)

		mh := multi(t, primary.URL, secondary.URL)
		var resp testResponse
		require.NoError(t, mh.Get(context.Background(), "/x", &resp))
		assert.NotEqual(t, "", resp.Host)
		assert.Equal(t, int32(1), atomic.LoadInt32(&primaryHits), "primary should serve the read")
		assert.Equal(t, int32(0), atomic.LoadInt32(&secondaryHits), "secondary should not be contacted while the primary is healthy")
	})

	t.Run("nil response discards the body but still contacts the node", func(t *testing.T) {
		var hits int32
		srv := jsonServer(t, 0, http.StatusOK, &hits)

		mh := multi(t, srv.URL)
		require.NoError(t, mh.Get(context.Background(), "/x", nil))
		assert.Equal(t, int32(1), atomic.LoadInt32(&hits), "the node should be queried even when the body is discarded")
	})
}

func TestMultiHandlerGetSSZ(t *testing.T) {
	srv := sszServer(t, "payload")

	mh := multi(t, srv.URL)
	body, header, err := mh.GetSSZ(context.Background(), "/x")
	require.NoError(t, err)
	assert.Equal(t, "payload", string(body))
	assert.Equal(t, api.OctetStreamMediaType, header.Get("Content-Type"))
}

func TestMultiHandlerGetStatusCode(t *testing.T) {
	t.Run("returns 200 when any node is ready", func(t *testing.T) {
		syncing := jsonServer(t, 0, http.StatusPartialContent, nil) // 206
		ready := jsonServer(t, 0, http.StatusOK, nil)               // 200

		mh := multi(t, syncing.URL, ready.URL)
		code, err := mh.GetStatusCode(context.Background(), "/eth/v1/node/health")
		require.NoError(t, err)
		assert.Equal(t, http.StatusOK, code)
	})

	t.Run("returns a non-200 status when no node is ready", func(t *testing.T) {
		syncing := jsonServer(t, 0, http.StatusPartialContent, nil)         // 206
		unavailable := jsonServer(t, 0, http.StatusServiceUnavailable, nil) // 503

		mh := multi(t, syncing.URL, unavailable.URL)
		code, err := mh.GetStatusCode(context.Background(), "/eth/v1/node/health")
		require.NoError(t, err)
		assert.NotEqual(t, http.StatusOK, code)
		assert.Equal(t, true, code == http.StatusPartialContent || code == http.StatusServiceUnavailable,
			"should report the last non-200 status observed")
	})

	t.Run("returns an error when every node fails at the transport level", func(t *testing.T) {
		const deadHost = "http://127.0.0.1:1" // connection refused

		mh := multi(t, deadHost, deadHost)
		code, err := mh.GetStatusCode(context.Background(), "/eth/v1/node/health")
		require.NotNil(t, err)
		assert.Equal(t, 0, code)
	})

	t.Run("returns the context error when canceled before any node responds", func(t *testing.T) {
		slow := jsonServer(t, 30*time.Second, http.StatusOK, nil) // won't respond during the test
		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)

		mh := multi(t, slow.URL)

		// Cancel once GetStatusCode is blocked waiting for a result, so its select
		// observes ctx.Done() before the (cancellation-induced) result arrives.
		go func() {
			time.Sleep(50 * time.Millisecond)
			cancel()
		}()

		code, err := mh.GetStatusCode(ctx, "/eth/v1/node/health")
		require.NotNil(t, err)
		assert.Equal(t, 0, code)
	})
}

func TestMultiHandlerPost(t *testing.T) {
	const body = `{"a":1}`

	t.Run("single handler short-circuits to the sole node", func(t *testing.T) {
		var hits int32
		srv := jsonServer(t, 0, http.StatusOK, &hits)

		mh := multi(t, srv.URL)
		var resp testResponse
		require.NoError(t, mh.Post(context.Background(), "/submit", nil, bytes.NewBufferString(body), &resp))
		assert.NotEqual(t, "", resp.Host)
		assert.Equal(t, int32(1), atomic.LoadInt32(&hits))
	})

	t.Run("broadcasts to every node", func(t *testing.T) {
		var hits1, hits2 int32
		bn1 := jsonServer(t, 0, http.StatusOK, &hits1)
		bn2 := jsonServer(t, 0, http.StatusOK, &hits2)

		mh := multi(t, bn1.URL, bn2.URL)
		var resp testResponse
		require.NoError(t, mh.Post(context.Background(), "/submit", nil, bytes.NewBufferString(body), &resp))

		// The second node may be written after Post returns (detached context).
		require.NoError(t, waitFor(func() bool {
			return atomic.LoadInt32(&hits1) == 1 && atomic.LoadInt32(&hits2) == 1
		}))
	})

	t.Run("succeeds when any node accepts", func(t *testing.T) {
		bad := jsonServer(t, 0, http.StatusInternalServerError, nil)
		good := jsonServer(t, 0, http.StatusOK, nil)

		mh := multi(t, bad.URL, good.URL)
		var resp testResponse
		require.NoError(t, mh.Post(context.Background(), "/submit", nil, bytes.NewBufferString(body), &resp))
	})

	t.Run("fails when every node fails", func(t *testing.T) {
		bad1 := jsonServer(t, 0, http.StatusInternalServerError, nil)
		bad2 := jsonServer(t, 0, http.StatusBadGateway, nil)

		mh := multi(t, bad1.URL, bad2.URL)
		var resp testResponse
		require.NotNil(t, mh.Post(context.Background(), "/submit", nil, bytes.NewBufferString(body), &resp))
	})

	t.Run("nil response discards the body across the fleet", func(t *testing.T) {
		var goodHits, badHits int32
		good := jsonServer(t, 0, http.StatusOK, &goodHits)
		bad := jsonServer(t, 0, http.StatusInternalServerError, &badHits)

		mh := multi(t, good.URL, bad.URL)
		require.NoError(t, mh.Post(context.Background(), "/submit", nil, bytes.NewBufferString(body), nil))

		// Both nodes are contacted; the failing node exercises the nil-resp error path.
		require.NoError(t, waitFor(func() bool {
			return atomic.LoadInt32(&goodHits) == 1 && atomic.LoadInt32(&badHits) == 1
		}))
	})

	t.Run("surfaces a response decode error", func(t *testing.T) {
		bn1 := jsonServer(t, 0, http.StatusOK, nil)
		bn2 := jsonServer(t, 0, http.StatusOK, nil)

		mh := multi(t, bn1.URL, bn2.URL)
		var resp int // the JSON object body cannot be decoded into an int
		require.NotNil(t, mh.Post(context.Background(), "/submit", nil, bytes.NewBufferString(body), &resp))
	})
}

func TestMultiHandlerPostSSZ(t *testing.T) {
	const body = "ssz-bytes"

	t.Run("single handler short-circuits to the sole node", func(t *testing.T) {
		srv := sszServer(t, "accepted")

		mh := multi(t, srv.URL)
		requirePostSSZOK(t, mh, body)
	})

	t.Run("succeeds when any node accepts", func(t *testing.T) {
		bad := jsonServer(t, 0, http.StatusInternalServerError, nil)
		good := sszServer(t, "accepted")

		mh := multi(t, bad.URL, good.URL)
		requirePostSSZOK(t, mh, body)
	})

	// In a mixed fleet where one node accepts SSZ and another rejects the body with 415,
	// PostSSZ must surface the 415 so the caller can re-broadcast via JSON, rather than
	// hiding it behind the accepting node's success and never reaching the rejecting node.
	t.Run("surfaces a 415 so the caller can fall back to JSON", func(t *testing.T) {
		accepts := sszServer(t, "accepted")
		rejects := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "Unsupported media type: application/octet-stream", http.StatusUnsupportedMediaType)
		}))
		t.Cleanup(rejects.Close)

		mh := multi(t, accepts.URL, rejects.URL)
		err := mh.PostSSZ(context.Background(), "/publish", nil, bytes.NewBufferString(body))
		require.NotNil(t, err)
		assert.Equal(t, true, errors.Is(err, &httputil.DefaultJsonError{Code: http.StatusUnsupportedMediaType}),
			"a node's 415 must surface so the caller falls back to JSON")
	})

	t.Run("returns the joined error when every node fails", func(t *testing.T) {
		bad1 := jsonServer(t, 0, http.StatusInternalServerError, nil)
		bad2 := jsonServer(t, 0, http.StatusBadGateway, nil)

		mh := multi(t, bad1.URL, bad2.URL)
		err := mh.PostSSZ(context.Background(), "/publish", nil, bytes.NewBufferString(body))
		require.NotNil(t, err)
	})

	t.Run("returns the context error when canceled before any node accepts", func(t *testing.T) {
		release := make(chan struct{})
		srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
			<-release
		}))
		t.Cleanup(srv.Close)
		t.Cleanup(func() { close(release) })

		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		mh := multi(t, srv.URL, srv.URL)
		err := mh.PostSSZ(ctx, "/publish", nil, bytes.NewBufferString(body))
		assert.Equal(t, true, errors.Is(err, context.Canceled))
	})
}

func TestMultiHandlerPostSSZWithFallback(t *testing.T) {
	// A strict SSZ response preference can draw a 406 from servers that only
	// serve JSON, so plain posts must accept only JSON responses.
	t.Run("accepts only JSON responses", func(t *testing.T) {
		var acceptHeader atomic.Value
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			acceptHeader.Store(r.Header.Get("Accept"))
			w.WriteHeader(http.StatusOK)
		}))
		t.Cleanup(srv.Close)

		mh := multi(t, srv.URL)
		require.NoError(t, mh.PostSSZWithFallback(
			context.Background(),
			"/publish",
			nil,
			func() ([]byte, error) { return []byte("ssz"), nil },
			func() ([]byte, error) { return []byte(`{"json":true}`), nil },
		))
		assert.Equal(t, api.JsonMediaType, acceptHeader.Load())
	})

	t.Run("tracks support per node and endpoint", func(t *testing.T) {
		var acceptsSSZ, acceptsJSON, rejectsSSZ, rejectsJSON int32
		accepts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Content-Type") == api.OctetStreamMediaType {
				atomic.AddInt32(&acceptsSSZ, 1)
			} else {
				atomic.AddInt32(&acceptsJSON, 1)
			}
			w.WriteHeader(http.StatusOK)
		}))
		t.Cleanup(accepts.Close)
		rejects := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Content-Type") == api.OctetStreamMediaType {
				atomic.AddInt32(&rejectsSSZ, 1)
				http.Error(w, "unsupported", http.StatusUnsupportedMediaType)
				return
			}
			atomic.AddInt32(&rejectsJSON, 1)
			w.WriteHeader(http.StatusOK)
		}))
		t.Cleanup(rejects.Close)

		mh := multi(t, accepts.URL, rejects.URL)
		// The call returns as soon as the SSZ-capable node accepts, so the node that
		// needs the JSON fallback is still writing in the background; wait for its
		// writes before the next call so the cache and the counters stay deterministic.
		post := func(endpoint string, wantSSZ, wantJSON int32) error {
			err := mh.PostSSZWithFallback(
				context.Background(),
				endpoint,
				nil,
				func() ([]byte, error) { return []byte("ssz"), nil },
				func() ([]byte, error) { return []byte(`{"json":true}`), nil },
			)
			if err != nil {
				return err
			}

			return waitFor(func() bool {
				return atomic.LoadInt32(&rejectsSSZ) == wantSSZ && atomic.LoadInt32(&rejectsJSON) == wantJSON
			})
		}

		require.NoError(t, post("/publish", 1, 1))
		require.NoError(t, post("/publish", 1, 2))
		require.NoError(t, post("/other", 2, 3))
		require.NoError(t, waitFor(func() bool { return atomic.LoadInt32(&acceptsSSZ) == 3 }))

		assert.Equal(t, int32(3), atomic.LoadInt32(&acceptsSSZ))
		assert.Equal(t, int32(0), atomic.LoadInt32(&acceptsJSON), "SSZ-capable node must not be downgraded or receive a duplicate")
		assert.Equal(t, int32(2), atomic.LoadInt32(&rejectsSSZ), "415 must be cached for only the rejecting node and endpoint")
		assert.Equal(t, int32(3), atomic.LoadInt32(&rejectsJSON))
	})

	t.Run("non-415 does not poison cache", func(t *testing.T) {
		var sszHits, jsonHits int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Content-Type") == api.OctetStreamMediaType {
				atomic.AddInt32(&sszHits, 1)
			} else {
				atomic.AddInt32(&jsonHits, 1)
			}
			http.Error(w, "boom", http.StatusInternalServerError)
		}))
		t.Cleanup(srv.Close)

		mh := multi(t, srv.URL)
		for range 2 {
			err := mh.PostSSZWithFallback(
				context.Background(),
				"/publish",
				nil,
				func() ([]byte, error) { return []byte("ssz"), nil },
				func() ([]byte, error) { return []byte(`{"json":true}`), nil },
			)
			require.NotNil(t, err)
		}

		assert.Equal(t, int32(2), atomic.LoadInt32(&sszHits))
		assert.Equal(t, int32(0), atomic.LoadInt32(&jsonHits))
	})

	t.Run("canceled caller still falls back", func(t *testing.T) {
		var (
			release     = make(chan struct{})
			releaseOnce sync.Once
			jsonHits    int32
		)

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Content-Type") == api.OctetStreamMediaType {
				<-release
				http.Error(w, "unsupported", http.StatusUnsupportedMediaType)
				return
			}
			atomic.AddInt32(&jsonHits, 1)
			w.WriteHeader(http.StatusOK)
		}))
		t.Cleanup(srv.Close)
		t.Cleanup(func() { releaseOnce.Do(func() { close(release) }) })

		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		mh := multi(t, srv.URL, srv.URL)
		err := mh.PostSSZWithFallback(
			ctx,
			"/publish",
			nil,
			func() ([]byte, error) { return []byte("ssz"), nil },
			func() ([]byte, error) { return []byte(`{"json":true}`), nil },
		)
		assert.Equal(t, true, errors.Is(err, context.Canceled))

		releaseOnce.Do(func() { close(release) })
		require.NoError(t, waitFor(func() bool { return atomic.LoadInt32(&jsonHits) == 2 }))
	})

	t.Run("single node honors cancellation", func(t *testing.T) {
		hit := make(chan struct{}, 1)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			hit <- struct{}{}
			w.WriteHeader(http.StatusOK)
		}))
		t.Cleanup(srv.Close)

		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		mh := multi(t, srv.URL)
		err := mh.PostSSZWithFallback(
			ctx,
			"/publish",
			nil,
			func() ([]byte, error) { return []byte("ssz"), nil },
			func() ([]byte, error) { return []byte(`{"json":true}`), nil },
		)
		assert.Equal(t, true, errors.Is(err, context.Canceled))

		select {
		case <-hit:
			t.Fatal("single-node publish ignored caller cancellation")
		case <-time.After(50 * time.Millisecond):
		}
	})

	t.Run("cached node skips SSZ marshal", func(t *testing.T) {
		var sszHits, jsonHits, sszMarshals int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Content-Type") == api.OctetStreamMediaType {
				atomic.AddInt32(&sszHits, 1)
				http.Error(w, "unsupported", http.StatusUnsupportedMediaType)
				return
			}
			atomic.AddInt32(&jsonHits, 1)
			w.WriteHeader(http.StatusOK)
		}))
		t.Cleanup(srv.Close)

		mh := multi(t, srv.URL)
		for range 2 {
			err := mh.PostSSZWithFallback(
				context.Background(),
				"/publish",
				nil,
				func() ([]byte, error) {
					atomic.AddInt32(&sszMarshals, 1)
					return []byte("ssz"), nil
				},
				func() ([]byte, error) { return []byte(`{"json":true}`), nil },
			)
			require.NoError(t, err)
		}

		assert.Equal(t, int32(1), atomic.LoadInt32(&sszHits))
		assert.Equal(t, int32(1), atomic.LoadInt32(&sszMarshals))
		assert.Equal(t, int32(2), atomic.LoadInt32(&jsonHits))
	})

	t.Run("first success returns without waiting for the slow node", func(t *testing.T) {
		var (
			slowParked  = make(chan struct{}, 1)
			slowRelease = make(chan struct{})
			releaseOnce sync.Once
			slowHits    int32
		)

		fast := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
		}))
		t.Cleanup(fast.Close)

		// The slow node parks mid-request and only counts the write once released.
		slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			slowParked <- struct{}{}
			<-slowRelease
			atomic.AddInt32(&slowHits, 1)
			w.WriteHeader(http.StatusOK)
		}))
		t.Cleanup(slow.Close)
		t.Cleanup(func() { releaseOnce.Do(func() { close(slowRelease) }) })

		mh := multi(t, fast.URL, slow.URL)
		errs := make(chan error, 1)
		go func() {
			errs <- mh.PostSSZWithFallback(
				context.Background(),
				"/publish",
				nil,
				func() ([]byte, error) { return []byte("ssz"), nil },
				func() ([]byte, error) { return []byte(`{"json":true}`), nil },
			)
		}()

		// Both nodes are contacted; the slow one is now holding its request open.
		select {
		case <-slowParked:
		case <-time.After(time.Second):
			t.Fatal("slow node never received the write")
		}

		// The fast node has answered, so the call must not wait for the slow one.
		select {
		case err := <-errs:
			require.NoError(t, err)
		case <-time.After(time.Second):
			t.Fatal("PostSSZWithFallback waited for every node instead of the first success")
		}

		// The broadcast is not dropped on the early return: releasing the slow node
		// afterwards still lets its detached write complete.
		releaseOnce.Do(func() { close(slowRelease) })
		require.NoError(t, waitFor(func() bool { return atomic.LoadInt32(&slowHits) == 1 }))
	})

	t.Run("retries SSZ after cache expires", func(t *testing.T) {
		var sszHits int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Content-Type") == api.OctetStreamMediaType {
				atomic.AddInt32(&sszHits, 1)
			}
			w.WriteHeader(http.StatusOK)
		}))
		t.Cleanup(srv.Close)

		mh := multi(t, srv.URL)
		mh.sszUnsupported.Store(sszSupportKey{host: srv.URL, endpoint: "/publish"}, time.Now().Add(-sszUnsupportedTTL))
		err := mh.PostSSZWithFallback(
			context.Background(),
			"/publish",
			nil,
			func() ([]byte, error) { return []byte("ssz"), nil },
			func() ([]byte, error) { return []byte(`{"json":true}`), nil },
		)
		require.NoError(t, err)

		assert.Equal(t, int32(1), atomic.LoadInt32(&sszHits))
	})
}

func TestReadUntil(t *testing.T) {
	// noopFn is never consulted: the fake rounds below ignore the query function.
	noopFn := func(context.Context, *handler) (string, error) { return "", nil }
	// accept is likewise ignored by the fake rounds.
	accept := func(string) bool { return true }

	t.Run("returns immediately on a match", func(t *testing.T) {
		var calls int
		round := func(context.Context, []*handler, fallbackBound, func(string) bool, queryFunc[string]) (string, bool, bool, []error) {
			calls++
			return "matched", true, true, nil
		}

		val, matched, err := queryUntilAccepted(context.Background(), nil, queryConfig{}, accept, round, noopFn)
		require.NoError(t, err)
		assert.Equal(t, true, matched)
		assert.Equal(t, "matched", val)
		assert.Equal(t, 1, calls, "a match should stop after the first round")
	})

	t.Run("returns the best-effort fallback when nothing matches and repoll is off", func(t *testing.T) {
		round := func(context.Context, []*handler, fallbackBound, func(string) bool, queryFunc[string]) (string, bool, bool, []error) {
			return "fallback", false, true, nil
		}

		val, matched, err := queryUntilAccepted(context.Background(), nil, queryConfig{}, accept, round, noopFn)
		require.NoError(t, err)
		assert.Equal(t, false, matched)
		assert.Equal(t, "fallback", val)
	})

	t.Run("returns the joined error when nothing matches and no usable response", func(t *testing.T) {
		sentinel := errors.New("boom")
		round := func(context.Context, []*handler, fallbackBound, func(string) bool, queryFunc[string]) (string, bool, bool, []error) {
			return "", false, false, []error{sentinel}
		}

		_, matched, err := queryUntilAccepted(context.Background(), nil, queryConfig{}, accept, round, noopFn)
		assert.Equal(t, false, matched)
		require.NotNil(t, err)
		assert.Equal(t, true, errors.Is(err, sentinel))
	})

	t.Run("repolls until a match within the deadline", func(t *testing.T) {
		var calls int
		round := func(context.Context, []*handler, fallbackBound, func(string) bool, queryFunc[string]) (string, bool, bool, []error) {
			calls++
			if calls >= 3 {
				return "fresh", true, true, nil
			}
			return "stale", false, true, nil
		}

		cfg := queryConfig{pollInterval: time.Millisecond, deadline: time.Now().Add(2 * time.Second)}
		val, matched, err := queryUntilAccepted(context.Background(), nil, cfg, accept, round, noopFn)
		require.NoError(t, err)
		assert.Equal(t, true, matched)
		assert.Equal(t, "fresh", val)
		assert.Equal(t, true, calls >= 3, "should have repolled across multiple rounds")
	})

	t.Run("stops on the first usable response in UntilAny2xx mode", func(t *testing.T) {
		var calls int
		round := func(context.Context, []*handler, fallbackBound, func(string) bool, queryFunc[string]) (string, bool, bool, []error) {
			calls++
			return "stale", false, true, nil // usable 2xx response, but not a match
		}

		cfg := queryConfig{pollInterval: time.Millisecond, deadline: time.Now().Add(2 * time.Second), repollMode: UntilAny2xx}
		val, matched, err := queryUntilAccepted(context.Background(), nil, cfg, accept, round, noopFn)
		require.NoError(t, err)
		assert.Equal(t, false, matched)
		assert.Equal(t, "stale", val)
		assert.Equal(t, 1, calls, "any 2xx response should stop re-polling in UntilAny2xx mode")
	})

	t.Run("repolls on a total failure until a usable response in UntilAny2xx mode", func(t *testing.T) {
		var calls int
		round := func(context.Context, []*handler, fallbackBound, func(string) bool, queryFunc[string]) (string, bool, bool, []error) {
			calls++
			if calls >= 3 {
				return "stale", false, true, nil // finally a usable response
			}
			return "", false, false, nil // total failure: no usable response this round
		}

		cfg := queryConfig{pollInterval: time.Millisecond, deadline: time.Now().Add(2 * time.Second), repollMode: UntilAny2xx}
		val, matched, err := queryUntilAccepted(context.Background(), nil, cfg, accept, round, noopFn)
		require.NoError(t, err)
		assert.Equal(t, false, matched)
		assert.Equal(t, "stale", val)
		assert.Equal(t, true, calls >= 3, "should have repolled across rounds while every node failed")
	})

	t.Run("returns the fallback when canceled during the poll wait", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		round := func(context.Context, []*handler, fallbackBound, func(string) bool, queryFunc[string]) (string, bool, bool, []error) {
			return "stale", false, true, nil // ok=true records a fallback
		}

		// Cancel while readUntil is blocked in the (long) poll wait.
		go func() {
			time.Sleep(50 * time.Millisecond)
			cancel()
		}()

		cfg := queryConfig{pollInterval: time.Hour, deadline: time.Now().Add(time.Hour)}
		val, matched, err := queryUntilAccepted(ctx, nil, cfg, accept, round, noopFn)
		require.NoError(t, err)
		assert.Equal(t, false, matched)
		assert.Equal(t, "stale", val)
	})

	t.Run("returns the context error when canceled during the poll wait with no fallback", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		round := func(context.Context, []*handler, fallbackBound, func(string) bool, queryFunc[string]) (string, bool, bool, []error) {
			return "", false, false, nil // ok=false leaves no fallback
		}

		go func() {
			time.Sleep(50 * time.Millisecond)
			cancel()
		}()

		cfg := queryConfig{pollInterval: time.Hour, deadline: time.Now().Add(time.Hour)}
		_, matched, err := queryUntilAccepted(ctx, nil, cfg, accept, round, noopFn)
		assert.Equal(t, false, matched)
		require.NotNil(t, err)
		assert.Equal(t, true, errors.Is(err, context.Canceled))
	})
}

func TestRoundFor(t *testing.T) {
	// The two strategies can't be compared as function values, so distinguish them
	// by behavior: raceRound launches a goroutine per handler (every handler is
	// queried), while inOrderRound queries sequentially and stops at the first match.
	accept := func(string) bool { return true } // every response matches

	t.Run("race queries every handler concurrently", func(t *testing.T) {
		var calls int32
		fn := func(context.Context, *handler) (string, error) {
			atomic.AddInt32(&calls, 1)
			return "ok", nil
		}

		round := roundFor[string](queryConfig{race: true})
		handlers := []*handler{newTestHandler("http://a"), newTestHandler("http://b")}
		val, matched, ok, _ := round(context.Background(), handlers, fallbackBound{}, accept, fn)
		assert.Equal(t, true, matched)
		assert.Equal(t, true, ok)
		assert.Equal(t, "ok", val)
		require.NoError(t, waitFor(func() bool { return atomic.LoadInt32(&calls) == 2 }))
	})

	t.Run("in-order stops at the first matching handler", func(t *testing.T) {
		var calls int32
		fn := func(context.Context, *handler) (string, error) {
			atomic.AddInt32(&calls, 1)
			return "ok", nil
		}

		round := roundFor[string](queryConfig{race: false})
		handlers := []*handler{newTestHandler("http://a"), newTestHandler("http://b")}
		val, matched, ok, _ := round(context.Background(), handlers, fallbackBound{}, accept, fn)
		assert.Equal(t, true, matched)
		assert.Equal(t, true, ok)
		assert.Equal(t, "ok", val)
		assert.Equal(t, int32(1), atomic.LoadInt32(&calls), "in-order should query only the first handler once it matches")
	})
}

func TestRaceRound(t *testing.T) {
	handlers := []*handler{newTestHandler("http://a"), newTestHandler("http://b")}

	t.Run("returns the first response satisfying accept", func(t *testing.T) {
		accept := func(s string) bool { return s == "fresh" }
		fn := func(_ context.Context, h *handler) (string, error) {
			if h == handlers[1] {
				return "fresh", nil
			}
			return "stale", nil
		}

		val, matched, ok, errs := raceRound(context.Background(), handlers, fallbackBound{}, accept, fn)
		assert.Equal(t, true, matched)
		assert.Equal(t, true, ok)
		assert.Equal(t, "fresh", val)
		assert.Equal(t, 0, len(errs))
	})

	t.Run("falls back to a usable response when none match", func(t *testing.T) {
		accept := func(string) bool { return false } // nothing matches
		fn := func(context.Context, *handler) (string, error) { return "stale", nil }

		val, matched, ok, _ := raceRound(context.Background(), handlers, fallbackBound{}, accept, fn)
		assert.Equal(t, false, matched)
		assert.Equal(t, true, ok, "a non-matching 2XX is still a usable response")
		assert.Equal(t, "stale", val)
	})

	t.Run("reports failure when every handler errors", func(t *testing.T) {
		sentinel := errors.New("boom")
		accept := func(string) bool { return true }
		fn := func(context.Context, *handler) (string, error) { return "", sentinel }

		_, matched, ok, errs := raceRound(context.Background(), handlers, fallbackBound{}, accept, fn)
		assert.Equal(t, false, matched)
		assert.Equal(t, false, ok)
		assert.Equal(t, len(handlers), len(errs))
		assert.Equal(t, true, errors.Is(errors.Join(errs...), sentinel))
	})

	t.Run("stops waiting for a hung handler at the fallback deadline", func(t *testing.T) {
		accept := func(string) bool { return false } // the responding node is lagging
		fn := func(ctx context.Context, h *handler) (string, error) {
			if h == handlers[1] {
				<-ctx.Done() // hung: only unblocks when the deadline fires
				return "", ctx.Err()
			}

			return "stale", nil
		}

		// A read deadline far beyond the fallback deadline stands in for the slot deadline.
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()

		start := time.Now()
		val, matched, ok, _ := raceRound(ctx, handlers, fallbackBound{deadline: time.Now().Add(20 * time.Millisecond)}, accept, fn)
		assert.Equal(t, false, matched)
		assert.Equal(t, true, ok)
		assert.Equal(t, "stale", val, "the usable response must be returned rather than waiting on the hung node")
		assert.Equal(t, true, time.Since(start) < 10*time.Second, "the round must not wait for the read deadline")
	})

	t.Run("returns the fallback when the context is canceled with a usable response in hand", func(t *testing.T) {
		release := make(chan struct{})
		t.Cleanup(func() { close(release) })

		accept := func(string) bool { return false }
		fn := func(_ context.Context, h *handler) (string, error) {
			if h == handlers[1] {
				<-release // hung, and deaf to cancellation
				return "", errors.New("released")
			}

			return "stale", nil
		}

		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)

		// Cancel once the round is blocked waiting on the hung handler, so its
		// select observes ctx.Done() with the first response already recorded.
		go func() {
			time.Sleep(50 * time.Millisecond)
			cancel()
		}()

		val, matched, ok, errs := raceRound(ctx, handlers, fallbackBound{}, accept, fn)
		assert.Equal(t, false, matched)
		assert.Equal(t, true, ok, "a response collected before the cancellation is still usable")
		assert.Equal(t, "stale", val)
		assert.Equal(t, true, errors.Is(errors.Join(errs...), context.Canceled))
	})

	t.Run("returns promptly when the context is canceled with nothing in hand", func(t *testing.T) {
		accept := func(string) bool { return true }
		fn := func(ctx context.Context, _ *handler) (string, error) {
			<-ctx.Done()
			return "", ctx.Err()
		}

		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		_, matched, ok, errs := raceRound(ctx, handlers, fallbackBound{}, accept, fn)
		assert.Equal(t, false, matched)
		assert.Equal(t, false, ok)
		assert.Equal(t, true, errors.Is(errors.Join(errs...), context.Canceled))
	})
}

func TestInOrderRound(t *testing.T) {
	handlers := []*handler{newTestHandler("http://a"), newTestHandler("http://b")}

	t.Run("returns the first response satisfying accept", func(t *testing.T) {
		accept := func(s string) bool { return s == "fresh" }
		fn := func(_ context.Context, h *handler) (string, error) {
			if h == handlers[0] {
				return "fresh", nil
			}
			return "stale", nil
		}

		val, matched, ok, errs := inOrderRound(context.Background(), handlers, fallbackBound{}, accept, fn)
		assert.Equal(t, true, matched)
		assert.Equal(t, true, ok)
		assert.Equal(t, "fresh", val)
		assert.Equal(t, 0, len(errs))
	})

	t.Run("falls back to a usable response when none match", func(t *testing.T) {
		accept := func(string) bool { return false } // nothing matches
		fn := func(context.Context, *handler) (string, error) { return "stale", nil }

		val, matched, ok, _ := inOrderRound(context.Background(), handlers, fallbackBound{}, accept, fn)
		assert.Equal(t, false, matched)
		assert.Equal(t, true, ok, "a non-matching 2XX is still a usable response")
		assert.Equal(t, "stale", val)
	})

	t.Run("reports failure when every handler errors", func(t *testing.T) {
		sentinel := errors.New("boom")
		accept := func(string) bool { return true }
		fn := func(context.Context, *handler) (string, error) { return "", sentinel }

		_, matched, ok, errs := inOrderRound(context.Background(), handlers, fallbackBound{}, accept, fn)
		assert.Equal(t, false, matched)
		assert.Equal(t, false, ok)
		assert.Equal(t, len(handlers), len(errs))
		assert.Equal(t, true, errors.Is(errors.Join(errs...), sentinel))
	})

	t.Run("stops when the context is already canceled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		accept := func(string) bool { return true }
		fn := func(context.Context, *handler) (string, error) { return "ok", nil }

		_, matched, ok, errs := inOrderRound(ctx, handlers, fallbackBound{}, accept, fn)
		assert.Equal(t, false, matched)
		assert.Equal(t, false, ok)
		assert.Equal(t, true, errors.Is(errors.Join(errs...), context.Canceled))
	})
}

func TestBroadcastWrite(t *testing.T) {
	t.Run("propagates the caller's deadline to the detached writes", func(t *testing.T) {
		deadline := time.Now().Add(time.Hour)
		ctx, cancel := context.WithDeadline(context.Background(), deadline)
		defer cancel()

		var (
			gotDeadline  time.Time
			haveDeadline bool
		)
		fn := func(c context.Context, _ *handler) (string, error) {
			gotDeadline, haveDeadline = c.Deadline()
			return "ok", nil
		}

		val, err := broadcastWrite(ctx, []*handler{newTestHandler("http://a")}, fn)
		require.NoError(t, err)
		assert.Equal(t, "ok", val)
		assert.Equal(t, true, haveDeadline, "the detached write should inherit the caller's deadline")
		assert.Equal(t, deadline, gotDeadline)
	})

	t.Run("returns the first success without a caller deadline", func(t *testing.T) {
		fn := func(context.Context, *handler) (string, error) { return "ok", nil }

		val, err := broadcastWrite(context.Background(), []*handler{newTestHandler("http://a")}, fn)
		require.NoError(t, err)
		assert.Equal(t, "ok", val)
	})

	t.Run("returns the joined error when every handler fails", func(t *testing.T) {
		sentinel := errors.New("boom")
		fn := func(context.Context, *handler) (string, error) { return "", sentinel }

		handlers := []*handler{newTestHandler("http://a"), newTestHandler("http://b")}
		_, err := broadcastWrite(context.Background(), handlers, fn)
		require.NotNil(t, err)
		assert.Equal(t, true, errors.Is(err, sentinel))
	})

	t.Run("returns the context error when canceled with nothing buffered", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		release := make(chan struct{})
		t.Cleanup(func() { close(release) })

		// fn blocks so no result is ever buffered; the drain must hit its default
		// branch and surface the context error.
		fn := func(context.Context, *handler) (string, error) {
			<-release
			return "late", nil
		}

		go func() {
			time.Sleep(50 * time.Millisecond)
			cancel()
		}()

		_, err := broadcastWrite(ctx, []*handler{newTestHandler("http://a")}, fn)
		assert.Equal(t, true, errors.Is(err, context.Canceled))
	})

}

func TestCloneBuffer(t *testing.T) {
	t.Run("returns nil when the original data is nil", func(t *testing.T) {
		assert.Equal(t, true, cloneBuffer(nil, []byte("ignored")) == nil)
	})

	t.Run("returns an independent copy of raw", func(t *testing.T) {
		raw := []byte("payload")
		buf := cloneBuffer(bytes.NewBuffer(raw), raw)
		require.NotNil(t, buf)
		assert.Equal(t, "payload", buf.String())

		// Mutating the original bytes must not affect the clone.
		raw[0] = 'X'
		assert.Equal(t, "payload", buf.String())
	})
}

// waitFor polls cond for up to a second.
func waitFor(cond func() bool) error {
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return nil
		}
		time.Sleep(5 * time.Millisecond)
	}
	if cond() {
		return nil
	}
	return context.DeadlineExceeded
}

// newTestHandler builds a *handler pointing at the given base URL.
func newTestHandler(host string) *handler {
	return newHandler(http.Client{Timeout: 5 * time.Second}, host)
}

func multi(t *testing.T, hosts ...string) *multiHandler {
	handlers := make([]*handler, 0, len(hosts))
	for _, host := range hosts {
		handlers = append(handlers, newTestHandler(host))
	}

	multiHandler, err := newMultiHandler(handlers)
	require.NoError(t, err)

	return multiHandler
}

func jsonServer(t *testing.T, delay time.Duration, status int, hits *int32) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits != nil {
			atomic.AddInt32(hits, 1)
		}
		if delay > 0 {
			select {
			case <-time.After(delay):
			case <-r.Context().Done():
				return
			}
		}
		w.Header().Set("Content-Type", api.JsonMediaType)
		w.WriteHeader(status)
		if status >= 200 && status < 300 {
			_, _ = w.Write([]byte(`{"host":"` + r.Host + `"}`))
		} else {
			_, _ = w.Write([]byte(`{"code":` + http.StatusText(status) + `,"message":"err"}`))
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// sszServer serves body as an octet-stream 200.
func sszServer(t *testing.T, body string) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", api.OctetStreamMediaType)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv
}

// requirePostSSZOK posts and asserts acceptance.
func requirePostSSZOK(t *testing.T, mh *multiHandler, body string) {
	t.Helper()
	err := mh.PostSSZ(context.Background(), "/publish", nil, bytes.NewBufferString(body))
	require.NoError(t, err)
}

func TestMultiHandlerRequestSSZWithFallback(t *testing.T) {
	t.Run("returns accepting node body and headers", func(t *testing.T) {
		var acceptHeader atomic.Value
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			acceptHeader.Store(r.Header.Get("Accept"))
			w.Header().Set("X-Test-Header", "yes")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("resp-body"))
		}))
		t.Cleanup(srv.Close)

		mh := multi(t, srv.URL)
		body, header, err := mh.RequestSSZWithFallback(
			context.Background(),
			"/produce",
			nil,
			func() ([]byte, error) { return []byte("ssz"), nil },
			func() ([]byte, error) { return []byte(`{"json":true}`), nil },
		)
		require.NoError(t, err)
		assert.Equal(t, "resp-body", string(body))
		assert.Equal(t, "yes", header.Get("X-Test-Header"))
		assert.Equal(t, sszPreferredAccept(), acceptHeader.Load())
	})

	t.Run("json fallback response is returned on 415", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Content-Type") == api.OctetStreamMediaType {
				http.Error(w, "unsupported", http.StatusUnsupportedMediaType)
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("json-accepted"))
		}))
		t.Cleanup(srv.Close)

		mh := multi(t, srv.URL)
		body, _, err := mh.RequestSSZWithFallback(
			context.Background(),
			"/produce",
			nil,
			func() ([]byte, error) { return []byte("ssz"), nil },
			func() ([]byte, error) { return []byte(`{"json":true}`), nil },
		)
		require.NoError(t, err)
		assert.Equal(t, "json-accepted", string(body))
	})

	t.Run("no options try nodes in order and fail over", func(t *testing.T) {
		bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "boom", http.StatusInternalServerError)
		}))
		t.Cleanup(bad.Close)
		good := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("good-body"))
		}))
		t.Cleanup(good.Close)

		mh := multi(t, bad.URL, good.URL)
		body, _, err := mh.RequestSSZWithFallback(
			context.Background(),
			"/produce",
			nil,
			func() ([]byte, error) { return []byte("ssz"), nil },
			func() ([]byte, error) { return []byte(`{"json":true}`), nil },
		)
		require.NoError(t, err)
		assert.Equal(t, "good-body", string(body))
	})

	t.Run("no options stop at the first accepting node", func(t *testing.T) {
		var firstHits, secondHits int32
		first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			atomic.AddInt32(&firstHits, 1)
			w.WriteHeader(http.StatusOK)
		}))
		t.Cleanup(first.Close)
		second := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			atomic.AddInt32(&secondHits, 1)
			w.WriteHeader(http.StatusOK)
		}))
		t.Cleanup(second.Close)

		mh := multi(t, first.URL, second.URL)
		_, _, err := mh.RequestSSZWithFallback(
			context.Background(),
			"/produce",
			nil,
			func() ([]byte, error) { return []byte("ssz"), nil },
			func() ([]byte, error) { return []byte(`{"json":true}`), nil },
		)
		require.NoError(t, err)
		assert.Equal(t, int32(1), atomic.LoadInt32(&firstHits))
		assert.Equal(t, int32(0), atomic.LoadInt32(&secondHits), "in-order read must not contact nodes past the first success")
	})

	t.Run("no options join errors when every node fails", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "boom", http.StatusInternalServerError)
		}))
		t.Cleanup(srv.Close)

		mh := multi(t, srv.URL, srv.URL)
		_, _, err := mh.RequestSSZWithFallback(
			context.Background(),
			"/produce",
			nil,
			func() ([]byte, error) { return []byte("ssz"), nil },
			func() ([]byte, error) { return []byte(`{"json":true}`), nil },
		)
		require.NotNil(t, err)
		assert.StringContains(t, "boom", err.Error())
	})

	t.Run("options race nodes and do not wait for the slowest", func(t *testing.T) {
		fast := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("fast"))
		}))
		t.Cleanup(fast.Close)
		slowRelease := make(chan struct{})
		slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			<-slowRelease
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("slow"))
		}))
		t.Cleanup(func() { close(slowRelease); slow.Close() })

		mh := multi(t, slow.URL, fast.URL)
		start := time.Now()
		body, _, err := mh.RequestSSZWithFallback(
			context.Background(),
			"/produce",
			nil,
			func() ([]byte, error) { return []byte("ssz"), nil },
			func() ([]byte, error) { return []byte(`{"json":true}`), nil },
			WithRace(),
		)
		require.NoError(t, err)
		assert.Equal(t, "fast", string(body))
		require.Equal(t, true, time.Since(start) < 2*time.Second, "must not wait for the slow node")
	})

	t.Run("memo key ignores query parameters", func(t *testing.T) {
		var sszHits int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Content-Type") == api.OctetStreamMediaType {
				atomic.AddInt32(&sszHits, 1)
				http.Error(w, "unsupported", http.StatusUnsupportedMediaType)
				return
			}
			w.WriteHeader(http.StatusOK)
		}))
		t.Cleanup(srv.Close)

		mh := multi(t, srv.URL)
		for _, endpoint := range []string{"/produce/1?randao=aa", "/produce/2?randao=bb", "/produce/3?randao=cc"} {
			_, _, err := mh.RequestSSZWithFallback(
				context.Background(),
				endpoint,
				nil,
				func() ([]byte, error) { return []byte("ssz"), nil },
				func() ([]byte, error) { return []byte(`{"json":true}`), nil },
			)
			require.NoError(t, err)
		}
		assert.Equal(t, int32(1), atomic.LoadInt32(&sszHits), "the same route with varying slot segments must probe SSZ once")

		var sszHits2 int32
		srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Content-Type") == api.OctetStreamMediaType {
				atomic.AddInt32(&sszHits2, 1)
				http.Error(w, "unsupported", http.StatusUnsupportedMediaType)
				return
			}
			w.WriteHeader(http.StatusOK)
		}))
		t.Cleanup(srv2.Close)
		mh2 := multi(t, srv2.URL)
		for _, endpoint := range []string{"/produce?slot=1", "/produce?slot=2", "/produce?slot=3"} {
			_, _, err := mh2.RequestSSZWithFallback(
				context.Background(),
				endpoint,
				nil,
				func() ([]byte, error) { return []byte("ssz"), nil },
				func() ([]byte, error) { return []byte(`{"json":true}`), nil },
			)
			require.NoError(t, err)
		}
		assert.Equal(t, int32(1), atomic.LoadInt32(&sszHits2), "same path with different query params must probe SSZ once")
	})
}

func TestQueryUntilAccepted(t *testing.T) {
	// A node answering 204 keeps failing the accept predicate, so the read re-polls
	// until the deadline. The caller must still see the node's status rather than the
	// cancellation of whichever round the deadline happened to interrupt.
	t.Run("node status survives a deadline-interrupted final round", func(t *testing.T) {
		var hits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			hits.Add(1)
			w.WriteHeader(http.StatusNoContent)
		}))
		t.Cleanup(srv.Close)

		mh := multi(t, srv.URL)
		_, _, err := mh.GetSSZ(
			context.Background(),
			"/x",
			WithRace(),
			WithSSZAccept(func([]byte, http.Header) bool { return false }),
			WithDeadline(time.Now().Add(300*time.Millisecond)),
			WithRepoll(UntilAccepted),
		)
		require.NotNil(t, err)
		assert.Equal(t, true, errors.Is(err, &httputil.DefaultJsonError{Code: http.StatusNoContent}),
			"caller must be able to classify the node's 204, got: "+err.Error())
		assert.Equal(t, true, hits.Load() > 1, "the read should have re-polled")
	})

	// Checking the deadline before each round avoids most doomed rounds, but one that
	// starts with a sliver of budget can still be cut mid-flight and must not mask the
	// answer the nodes already gave.
	t.Run("node status survives a round cut off mid-flight", func(t *testing.T) {
		var hits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if hits.Add(1) == 1 {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			// Later requests stall until the client gives up on them.
			<-r.Context().Done()
		}))
		t.Cleanup(srv.Close)

		mh := multi(t, srv.URL)
		_, _, err := mh.GetSSZ(
			context.Background(),
			"/x",
			WithRace(),
			WithSSZAccept(func([]byte, http.Header) bool { return false }),
			WithDeadline(time.Now().Add(250*time.Millisecond)),
			WithRepoll(UntilAccepted),
		)
		require.NotNil(t, err)
		assert.Equal(t, true, errors.Is(err, &httputil.DefaultJsonError{Code: http.StatusNoContent}),
			"caller must be able to classify the node's 204, got: "+err.Error())
		assert.Equal(t, int32(2), hits.Load(), "a second round should have started and been cut off")
	})

	// A caller giving up between rounds must see both the nodes' last answer and its
	// own cancellation, so either can be classified downstream.
	t.Run("caller cancellation keeps the node status and the cancellation", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNoContent)
		}))
		t.Cleanup(srv.Close)

		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)
		go func() {
			time.Sleep(20 * time.Millisecond) // lands inside the first poll sleep
			cancel()
		}()

		mh := multi(t, srv.URL)
		_, _, err := mh.GetSSZ(
			ctx,
			"/x",
			WithRace(),
			WithSSZAccept(func([]byte, http.Header) bool { return false }),
			WithDeadline(time.Now().Add(time.Hour)),
			WithRepoll(UntilAccepted),
		)
		require.NotNil(t, err)
		assert.Equal(t, true, errors.Is(err, &httputil.DefaultJsonError{Code: http.StatusNoContent}),
			"node status must survive, got: "+err.Error())
		assert.Equal(t, true, errors.Is(err, context.Canceled),
			"cancellation must survive, got: "+err.Error())
	})

	// The fallback deadline only ends the wait for an accepted response: a node that
	// has not answered at all by then still gets until the deadline to answer.
	t.Run("node answering after the fallback deadline is still used", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-time.After(300 * time.Millisecond):
			case <-r.Context().Done():
				return
			}
			_, err := w.Write([]byte("late"))
			require.NoError(t, err)
		}))
		t.Cleanup(srv.Close)

		now := time.Now()
		mh := multi(t, srv.URL)
		body, _, err := mh.GetSSZ(
			context.Background(),
			"/x",
			WithRace(),
			WithSSZAccept(func([]byte, http.Header) bool { return false }),
			WithDeadline(now.Add(5*time.Second)),
			WithFallbackDeadline(now.Add(50*time.Millisecond)),
			WithRepoll(UntilAccepted),
		)
		require.NoError(t, err)
		assert.Equal(t, "late", string(body))
	})

	// With a usable response in hand, re-polling for an accepted one stops at the
	// fallback deadline rather than at the deadline.
	t.Run("usable response in hand stops re-polling at the fallback deadline", func(t *testing.T) {
		var hits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			hits.Add(1)
			_, err := w.Write([]byte("stale"))
			require.NoError(t, err)
		}))
		t.Cleanup(srv.Close)

		start := time.Now()
		mh := multi(t, srv.URL)
		body, _, err := mh.GetSSZ(
			context.Background(),
			"/x",
			WithRace(),
			WithSSZAccept(func([]byte, http.Header) bool { return false }),
			WithDeadline(start.Add(5*time.Second)),
			WithFallbackDeadline(start.Add(200*time.Millisecond)),
			WithRepoll(UntilAccepted),
		)
		require.NoError(t, err)
		assert.Equal(t, "stale", string(body))
		assert.Equal(t, true, hits.Load() > 1, "the read should have re-polled")
		assert.Equal(t, true, time.Since(start) < 2*time.Second, "the read should have stopped at the fallback deadline")
	})

	// A round started with a usable response already in hand must not wait on a
	// stalled node past the fallback deadline.
	t.Run("later round does not outwait the fallback deadline", func(t *testing.T) {
		var hits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if hits.Add(1) == 1 {
				_, err := w.Write([]byte("stale"))
				require.NoError(t, err)
				return
			}
			// Later requests stall until the client gives up on them.
			<-r.Context().Done()
		}))
		t.Cleanup(srv.Close)

		start := time.Now()
		mh := multi(t, srv.URL)
		body, _, err := mh.GetSSZ(
			context.Background(),
			"/x",
			WithRace(),
			WithSSZAccept(func([]byte, http.Header) bool { return false }),
			WithDeadline(start.Add(5*time.Second)),
			WithFallbackDeadline(start.Add(200*time.Millisecond)),
			WithRepoll(UntilAccepted),
		)
		require.NoError(t, err)
		assert.Equal(t, "stale", string(body))
		assert.Equal(t, int32(2), hits.Load(), "a second round should have started and been cut off")
		assert.Equal(t, true, time.Since(start) < 2*time.Second, "the read should have stopped at the fallback deadline")
	})
}
