package client

import (
	"maps"
	"net/http"
	"slices"
	"testing"

	"github.com/OffchainLabs/prysm/v7/testing/assert"
	"github.com/OffchainLabs/prysm/v7/testing/require"
)

type recordingTransport struct {
	headers http.Header
}

func (t *recordingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	t.headers = req.Header
	return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody}, nil
}

func TestRoundTrip(t *testing.T) {
	base := &recordingTransport{}
	tr := NewCustomHeadersTransport(base, map[string][]string{
		"x-test":  {"configured-1", "configured-2"},
		"x-extra": {"configured"},
	})
	req, err := http.NewRequest(http.MethodGet, "http://foo", nil)
	require.NoError(t, err)
	req.Header.Set("X-Test", "original")
	originalHeaders := req.Header.Clone()
	wantHeaders := http.Header{
		"X-Test":  {"original", "configured-1", "configured-2"},
		"X-Extra": {"configured"},
	}

	for attempt := 1; attempt <= 2; attempt++ {
		resp, err := tr.RoundTrip(req)
		require.NoError(t, err)
		require.NoError(t, resp.Body.Close())
		assert.Equal(t, true, maps.EqualFunc(wantHeaders, base.headers, slices.Equal),
			"round trip %d: base transport headers = %v, want %v", attempt, base.headers, wantHeaders)
		assert.Equal(t, true, maps.EqualFunc(originalHeaders, req.Header, slices.Equal),
			"round trip %d: original request headers = %v, want %v", attempt, req.Header, originalHeaders)
	}
}
