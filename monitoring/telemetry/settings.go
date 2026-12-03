package telemetry

import (
	"crypto/tls"
	"crypto/x509"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/pkg/errors"
)

const (
	protocolGRPC = "grpc"
	protocolHTTP = "http/protobuf"
)

type exporterSettings struct {
	protocol string
	// Set when certificates are configured and the endpoint is not plain HTTP.
	tls     *tls.Config
	timeout time.Duration
}

// The value of the logs variable, or of the general one when the logs variable is not set.
func otlpEnv(name string) (string, string) {
	for _, key := range []string{"OTEL_EXPORTER_OTLP_LOGS_" + name, "OTEL_EXPORTER_OTLP_" + name} {
		if v := os.Getenv(key); v != "" {
			return key, v
		}
	}
	return "", ""
}

// The exporters report a setting they cannot parse to the OpenTelemetry error handler and go on without it, so every setting is checked here first. Values are left out of the errors, they can hold credentials.
func readExporterSettings() (*exporterSettings, error) {
	s := &exporterSettings{protocol: protocolGRPC, timeout: 10 * time.Second}
	if key, v := otlpEnv("PROTOCOL"); v != "" {
		if v != protocolGRPC && v != protocolHTTP {
			return nil, errors.Errorf("%s has an unsupported OTLP logs protocol %q, use %s or %s", key, v, protocolGRPC, protocolHTTP)
		}
		s.protocol = v
	}
	plain := false
	if key, v := otlpEnv("INSECURE"); v != "" {
		switch strings.ToLower(v) {
		case "true":
			plain = true
		case "false":
		default:
			return nil, errors.Errorf("%s must be true or false", key)
		}
	}
	if key, v := otlpEnv("ENDPOINT"); v != "" {
		u, err := url.Parse(v)
		if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
			return nil, errors.Errorf("%s must be an http or https URL", key)
		}
		// As in the exporters, the scheme of the endpoint decides over the insecure setting.
		plain = u.Scheme == "http"
	}
	if key, v := otlpEnv("COMPRESSION"); v != "" && v != "gzip" && v != "none" {
		return nil, errors.Errorf("%s has an unsupported compression %q, use gzip or none", key, v)
	}
	if key, v := otlpEnv("TIMEOUT"); v != "" {
		ms, err := strconv.Atoi(v)
		if err != nil || ms < 0 {
			return nil, errors.Errorf("%s must be a number of milliseconds", key)
		}
		s.timeout = time.Duration(ms) * time.Millisecond
	}
	if key, v := otlpEnv("HEADERS"); v != "" {
		for header := range strings.SplitSeq(v, ",") {
			name, value, found := strings.Cut(header, "=")
			// The exporters report a header they reject together with the whole value of the variable, tokens included, so none may reach them.
			if _, err := url.PathUnescape(value); !found || !isHeaderName(strings.TrimSpace(name)) || err != nil {
				return nil, errors.Errorf("%s must be a comma-separated list of name=value pairs with valid header names", key)
			}
		}
	}
	config := &tls.Config{MinVersion: tls.VersionTLS12}
	configured := false
	if key, path := otlpEnv("CERTIFICATE"); path != "" {
		pem, err := os.ReadFile(path) // #nosec G304 -- the operator names the file
		if err != nil {
			return nil, errors.Wrapf(err, "could not read the certificate file of %s", key)
		}
		config.RootCAs = x509.NewCertPool()
		if !config.RootCAs.AppendCertsFromPEM(pem) {
			return nil, errors.Errorf("the file of %s holds no PEM certificate", key)
		}
		configured = true
	}
	// A client certificate and its key come as a pair from the logs variables or from the general ones, never one from each.
	for _, prefix := range []string{"OTEL_EXPORTER_OTLP_LOGS_", "OTEL_EXPORTER_OTLP_"} {
		certPath, keyPath := os.Getenv(prefix+"CLIENT_CERTIFICATE"), os.Getenv(prefix+"CLIENT_KEY")
		if certPath == "" && keyPath == "" {
			continue
		}
		if certPath == "" || keyPath == "" {
			return nil, errors.Errorf("%sCLIENT_CERTIFICATE and %sCLIENT_KEY must be set together", prefix, prefix)
		}
		pair, err := tls.LoadX509KeyPair(certPath, keyPath)
		if err != nil {
			return nil, errors.Wrapf(err, "could not load the client certificate of %sCLIENT_CERTIFICATE", prefix)
		}
		config.Certificates = []tls.Certificate{pair}
		configured = true
		break
	}
	if configured && !plain {
		s.tls = config
	}
	return s, nil
}

// The token characters of an HTTP header name, the grammar the exporters hold a name to.
func isHeaderName(name string) bool {
	if name == "" {
		return false
	}
	for _, c := range name {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case strings.ContainsRune("!#$%&'*+-.^_`|~", c):
		default:
			return false
		}
	}
	return true
}
