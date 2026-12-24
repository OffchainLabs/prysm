package kzg

import (
	"sync"
	"testing"

	"github.com/OffchainLabs/prysm/v7/testing/require"
)

func TestStart(t *testing.T) {
	t.Run("sets the context", func(t *testing.T) {
		require.NoError(t, Start())
		require.NotNil(t, kzgContext)
	})

	t.Run("concurrent calls load the setup once", func(t *testing.T) {
		require.NoError(t, Start())
		loaded := kzgContext

		var wg sync.WaitGroup
		errs := make([]error, 8)
		for i := range errs {
			wg.Go(func() { errs[i] = Start() })
		}
		wg.Wait()

		for _, err := range errs {
			require.NoError(t, err)
		}
		require.Equal(t, true, loaded == kzgContext)
	})
}

// TestLazyStart checks that the trusted setup is loaded on demand, without an explicit call to Start.
// Run alone, this test panics in c-kzg if ComputeCells does not wait for the trusted setup.
func TestLazyStart(t *testing.T) {
	cells, err := ComputeCells(&Blob{})
	require.NoError(t, err)
	require.NotEqual(t, 0, len(cells))
}
