// Package testing captures the OTLP log requests of a telemetry emitter, so tests can read the records a node would export.
package testing

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/OffchainLabs/prysm/v7/monitoring/telemetry"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"go.opentelemetry.io/otel/exporters/otlp/otlplog/otlploghttp"
	collogpb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	"google.golang.org/protobuf/proto"
)

// DumpEnv names a directory that keeps every OTLP request, for the validators of the measurement spec.
const DumpEnv = "PQ_TELEMETRY_DUMP"

type Record struct {
	Event     string
	ContextID string
	ErrorType string
	Timestamp uint64
	Data      map[string]any
}

type Capture struct {
	Emitter *telemetry.Emitter
	t       *testing.T
	mu      sync.Mutex
	bodies  [][]byte
}

func NewCapture(t *testing.T) *Capture {
	t.Setenv("OTEL_RESOURCE_ATTRIBUTES", "eth.node.id=test-node")
	c := &Capture{t: t}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		body, err := io.ReadAll(req.Body)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		c.mu.Lock()
		c.bodies = append(c.bodies, body)
		c.mu.Unlock()
		w.Header().Set("Content-Type", "application/x-protobuf")
	}))
	exporter, err := otlploghttp.New(t.Context(), otlploghttp.WithEndpointURL(server.URL+"/v1/logs"), otlploghttp.WithInsecure())
	require.NoError(t, err)
	c.Emitter, err = telemetry.New(t.Context(), telemetry.Config{Families: []string{telemetry.FamilyPQ}, ServiceName: "prysm-bn", Exporter: exporter})
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, c.Emitter.Shutdown(context.Background()))
		server.Close()
	})
	return c
}

func (c *Capture) Records() []Record {
	c.t.Helper()
	require.NoError(c.t, c.Emitter.Flush(context.Background()))
	c.mu.Lock()
	defer c.mu.Unlock()
	var records []Record
	for i, body := range c.bodies {
		if dir := os.Getenv(DumpEnv); dir != "" {
			name := strings.ReplaceAll(c.t.Name(), "/", "_")
			require.NoError(c.t, os.WriteFile(filepath.Join(dir, fmt.Sprintf("%s-%03d.bin", name, i)), body, 0o600))
		}
		request := &collogpb.ExportLogsServiceRequest{}
		require.NoError(c.t, proto.Unmarshal(body, request))
		for _, resource := range request.GetResourceLogs() {
			for _, scope := range resource.GetScopeLogs() {
				for _, log := range scope.GetLogRecords() {
					r := Record{Event: log.GetEventName(), Timestamp: log.GetTimeUnixNano(), Data: make(map[string]any)}
					for _, kv := range log.GetAttributes() {
						switch key := kv.GetKey(); {
						case key == "eth.telemetry.context_id":
							r.ContextID = kv.GetValue().GetStringValue()
						case key == "error.type":
							r.ErrorType = kv.GetValue().GetStringValue()
						case strings.HasPrefix(key, "pq."):
							r.Data[strings.TrimPrefix(key, "pq.")] = plain(kv.GetValue())
						}
					}
					records = append(records, r)
				}
			}
		}
	}
	return records
}

func plain(v *commonpb.AnyValue) any {
	switch value := v.GetValue().(type) {
	case *commonpb.AnyValue_StringValue:
		return value.StringValue
	case *commonpb.AnyValue_BoolValue:
		return value.BoolValue
	case *commonpb.AnyValue_IntValue:
		return value.IntValue
	case *commonpb.AnyValue_ArrayValue:
		items := make([]any, 0, len(value.ArrayValue.GetValues()))
		for _, item := range value.ArrayValue.GetValues() {
			items = append(items, plain(item))
		}
		return items
	case *commonpb.AnyValue_KvlistValue:
		fields := make(map[string]any)
		for _, kv := range value.KvlistValue.GetValues() {
			fields[kv.GetKey()] = plain(kv.GetValue())
		}
		return fields
	}
	return nil
}

func Of(records []Record, event string) []Record {
	var matched []Record
	for _, r := range records {
		if r.Event == event {
			matched = append(matched, r)
		}
	}
	return matched
}

// Field walks the maps of a record, a missing key gives nil.
func (r Record) Field(path ...string) any {
	var value any = r.Data
	for _, key := range path {
		fields, ok := value.(map[string]any)
		if !ok {
			return nil
		}
		value = fields[key]
	}
	return value
}
