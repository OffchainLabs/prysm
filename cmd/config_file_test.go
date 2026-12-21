package cmd

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/urfave/cli/v2"
)

func TestLoadFlagsFromConfig(t *testing.T) {
	for _, tt := range []struct {
		name     string
		yaml     string
		override []string
		want     int
		wantErr  string
	}{
		{name: "first YAML document", yaml: "test.count: 100\n---\nunknown: 1", want: 100},
		{name: "alias", yaml: "count: 7", want: 7},
		{name: "dotted key", yaml: "test.count: 11", want: 11},
		{name: "nested key", yaml: "test:\n  count: 13", want: 13},
		{name: "CLI wins", yaml: "count: 7", override: []string{"--test.count", "17"}, want: 17},
		{name: "unknown key", yaml: "count: 7\nmisspelled: true", wantErr: `unknown flag "misspelled"`},
		{name: "chain config", yaml: "SLOTS_PER_EPOCH: 32", wantErr: `unknown flag "SLOTS_PER_EPOCH"`},
		{name: "duplicate key", yaml: "count: 7\ncount: 8", wantErr: `mapping key "count" already defined`},
		{name: "wrong type", yaml: "test.count: seven", wantErr: "Mismatched type for flag 'test.count'. Expected 'int'"},
		{name: "unknown nested key", yaml: "test:\n  cout: 7", wantErr: `unknown flag "test.cout"`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "flags 100%.yaml")
			require.NoError(t, os.WriteFile(path, []byte(tt.yaml), 0600))
			flags := WrapFlags([]cli.Flag{ConfigFileFlag, &cli.IntFlag{Name: "test.count", Aliases: []string{"count"}}})
			applied := -1
			app := &cli.App{
				Name:           "validator",
				Flags:          flags,
				ExitErrHandler: func(*cli.Context, error) {},
				Before: WithConfigFile(flags, func(ctx *cli.Context) error {
					applied = ctx.Int("test.count")
					return nil
				}),
				Action: func(*cli.Context) error { return nil },
			}
			err := app.Run(append([]string{"validator", "--" + ConfigFileFlag.Name, path}, tt.override...))
			if tt.wantErr != "" {
				require.ErrorContains(t, fmt.Sprintf("validator: --%s %q:", ConfigFileFlag.Name, path), err)
				require.ErrorContains(t, tt.wantErr, err)
				var exit cli.ExitCoder
				require.Equal(t, true, errors.As(err, &exit))
				require.Equal(t, 1, exit.ExitCode())
				require.Equal(t, -1, applied)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tt.want, applied)
		})
	}
}

func TestConfigFileForSubcommand(t *testing.T) {
	global := WrapFlags([]cli.Flag{ConfigFileFlag, &cli.StringFlag{Name: "verbosity"}})
	local := WrapFlags([]cli.Flag{&cli.IntFlag{Name: "num-accounts"}})
	load := func(ctx *cli.Context) error { return LoadFlagsFromConfig(ctx, ctx.Command.Flags) }
	app := &cli.App{
		Name:   "validator",
		Flags:  global,
		Before: load,
		Commands: []*cli.Command{{
			Name: "wallet", Subcommands: []*cli.Command{{
				Name: "recover", Flags: local, Before: load,
				Action: func(ctx *cli.Context) error {
					require.Equal(t, "debug", ctx.String("verbosity"))
					require.Equal(t, 3, ctx.Int("num-accounts"))
					return nil
				},
			}},
		}},
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, "verbosity: debug\nnum-accounts: 3")
	}))
	t.Cleanup(server.Close)
	require.NoError(t, app.Run([]string{"validator", "--" + ConfigFileFlag.Name, server.URL, "wallet", "recover"}))
}

func TestReadFlagConfigURL(t *testing.T) {
	const limit = 8 << 20
	for _, size := range []int{limit, limit + 1} {
		t.Run(fmt.Sprintf("%d bytes", size), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.(http.Flusher).Flush()
				_, _ = fmt.Fprint(w, strings.Repeat(" ", size))
			}))
			t.Cleanup(server.Close)
			data, _, err := readFlagConfig(t.Context(), server.URL)
			if size > limit {
				require.ErrorContains(t, "limit 8388608 bytes", err)
				require.IsNil(t, data)
				return
			}
			require.NoError(t, err)
			require.Equal(t, limit, len(data))
		})
	}

	t.Run("deadline during body read", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		}))
		t.Cleanup(server.Close)
		ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
		defer cancel()
		data, _, err := readFlagConfig(ctx, server.URL)
		require.ErrorIs(t, err, context.DeadlineExceeded)
		require.IsNil(t, data)
	})

	t.Run("HTTP status", func(t *testing.T) {
		server := httptest.NewServer(http.NotFoundHandler())
		t.Cleanup(server.Close)
		_, source, err := readFlagConfig(t.Context(), server.URL+"/example?sample=example")
		require.Equal(t, server.URL, source)
		require.ErrorContains(t, "HTTP status 404", err)
	})

	t.Run("transport error", func(t *testing.T) {
		server := httptest.NewServer(http.NotFoundHandler())
		server.Close()
		_, source, err := readFlagConfig(t.Context(), server.URL+"/example?sample=example")
		require.Equal(t, server.URL, source)
		require.ErrorContains(t, "HTTP request failed", err)
		require.Equal(t, false, strings.Contains(err.Error(), "example"))
	})

	t.Run("invalid URL", func(t *testing.T) {
		_, source, err := readFlagConfig(t.Context(), "https://example.org/%invalid")
		require.Equal(t, "URL", source)
		require.ErrorContains(t, "invalid configuration URL", err)
		require.Equal(t, false, strings.Contains(err.Error(), "%invalid"))
	})

	t.Run("unsupported scheme", func(t *testing.T) {
		_, _, err := readFlagConfig(t.Context(), "ftp://example.org/config")
		require.ErrorContains(t, `unsupported URL scheme "ftp"`, err)
	})
}
