package cmd

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"time"

	"github.com/OffchainLabs/prysm/v7/api/client"
	"github.com/urfave/cli/v2"
	"github.com/urfave/cli/v2/altsrc"
	"gopkg.in/yaml.v3"
)

// WithConfigFile loads the client flags before running its startup hook.
func WithConfigFile(flags []cli.Flag, before cli.BeforeFunc) cli.BeforeFunc {
	return func(ctx *cli.Context) error {
		if err := LoadFlagsFromConfig(ctx, flags); err != nil {
			return cli.Exit(err, 1)
		}
		return before(ctx)
	}
}

// LoadFlagsFromConfig applies the YAML settings for the current command.
func LoadFlagsFromConfig(ctx *cli.Context, flags []cli.Flag) error {
	flagName := ConfigFileFlag.Name
	path := ctx.String(flagName)
	if path == "" || !ctx.IsSet(flagName) {
		return nil
	}
	data, source, err := readFlagConfig(ctx.Context, path)
	if err != nil {
		return fmt.Errorf("read --%s %q: %w", flagName, source, err)
	}
	command, known := configFlagNames(ctx, flags)
	input, err := parseFlagConfig(path, data, known)
	if err == nil {
		err = altsrc.ApplyInputSourceValues(ctx, input, flags)
	}
	if err != nil {
		return fmt.Errorf("%s: --%s %q: %w", command, flagName, source, err)
	}
	return nil
}

func parseFlagConfig(path string, data []byte, known map[string]bool) (*altsrc.MapInputSource, error) {
	var values map[string]any
	if err := yaml.Unmarshal(data, &values); err != nil {
		return nil, err
	}
	if err := validateConfigKeys(values, "", known); err != nil {
		return nil, err
	}
	settings := make(map[any]any, len(values))
	for name, value := range values {
		settings[name] = value
	}
	return altsrc.NewMapInputSource(path, settings), nil
}

// The parent and the selected subcommand apply their flags from the same file.
func configFlagNames(ctx *cli.Context, flags []cli.Flag) (string, map[string]bool) {
	command := ctx.Command
	path := command.Name
	allowed := slices.Clone(flags)
	for _, parent := range ctx.Lineage()[1:] {
		if parent.Command != nil && parent.Command.Name != "" {
			path = parent.Command.Name + " " + path
			allowed = append(allowed, parent.Command.Flags...)
		}
	}
	for _, arg := range ctx.Args().Slice() {
		command = command.Command(arg)
		if command == nil {
			break
		}
		path += " " + command.Name
		allowed = append(allowed, command.Flags...)
	}
	names := make(map[string]bool)
	for _, f := range allowed {
		for _, name := range f.Names() {
			names[name] = true
		}
	}
	return path, names
}

func validateConfigKeys(values map[string]any, prefix string, known map[string]bool) error {
	for _, key := range slices.Sorted(maps.Keys(values)) {
		name := prefix + key
		if known[name] {
			continue
		}
		// Dotted flags such as log.vmodule also accept nested YAML mappings.
		nested, ok := values[key].(map[string]any)
		if !ok || len(nested) == 0 {
			return fmt.Errorf("unknown flag %q", name)
		}
		if err := validateConfigKeys(nested, name+".", known); err != nil {
			return err
		}
	}
	return nil
}

const remoteConfigTimeout = 30 * time.Second

var configURLScheme = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9+.-]*://`)

func readFlagConfig(ctx context.Context, path string) ([]byte, string, error) {
	if filepath.IsAbs(path) || !configURLScheme.MatchString(path) {
		data, err := os.ReadFile(path)
		return data, path, err
	}

	ctx, cancel := context.WithTimeout(ctx, remoteConfigTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, path, nil)
	if err != nil || req.URL.Hostname() == "" {
		return nil, "URL", errors.New("invalid configuration URL")
	}
	if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
		return nil, "URL", fmt.Errorf("unsupported URL scheme %q", req.URL.Scheme)
	}
	source := req.URL.Scheme + "://" + req.URL.Host
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, source, ctx.Err()
		}
		// Transport errors can contain the full URL, including its query string.
		return nil, source, errors.New("HTTP request failed")
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, source, fmt.Errorf("HTTP status %d", resp.StatusCode)
	}
	data, err := client.ReadResponseBody(resp.Body, client.MaxBodySize)
	return data, source, err
}
