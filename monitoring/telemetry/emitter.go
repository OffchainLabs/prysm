// Package telemetry exports measurement events as OpenTelemetry log records, following the eth.telemetry event contract.
package telemetry

import (
	"context"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlplog/otlploggrpc"
	"go.opentelemetry.io/otel/exporters/otlp/otlplog/otlploghttp"
	otellog "go.opentelemetry.io/otel/log"
	sdklog "go.opentelemetry.io/otel/sdk/log"
	"go.opentelemetry.io/otel/sdk/resource"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
)

const (
	SchemaVersion = "eth.telemetry/0.6"
	ScopeName     = "github.com/OffchainLabs/prysm/monitoring/telemetry"
	ScopeVersion  = "0.6.0"
	ModeAttribute = "production"

	nodeIDAttribute     = "eth.node.id"
	instanceIDAttribute = "service.instance.id"
	serviceAttribute    = "service.name"

	queueSize     = 8192
	maxBatch      = 512
	flushInterval = time.Second
)

type Config struct {
	Families    []string
	ServiceName string
	// Replaces the OTLP exporter built from the environment.
	Exporter sdklog.Exporter
	// Zero for the default, a test sets it to decide what a batch holds.
	flush time.Duration
}

type Emitter struct {
	provider  *sdklog.LoggerProvider
	logger    otellog.Logger
	proc      *processor
	seq       atomic.Int64
	families  map[string]bool
	processID string
	nodeID    string
	service   string
	origin    time.Time
}

func New(ctx context.Context, cfg Config) (*Emitter, error) {
	if len(cfg.Families) == 0 {
		return nil, errors.New("no event family selected")
	}
	env, err := resource.New(ctx, resource.WithFromEnv())
	if err != nil {
		return nil, errors.Wrap(err, "could not read the OpenTelemetry resource attributes")
	}
	e := &Emitter{
		families:  make(map[string]bool, len(cfg.Families)),
		processID: uuid.NewString(),
		service:   cfg.ServiceName,
		origin:    time.Now(),
	}
	for _, f := range cfg.Families {
		e.families[f] = true
	}
	for _, kv := range env.Attributes() {
		switch string(kv.Key) {
		case nodeIDAttribute:
			e.nodeID = kv.Value.AsString()
		case serviceAttribute:
			if name := kv.Value.AsString(); name != "" {
				e.service = name
			}
		case instanceIDAttribute:
			log.Warn("Ignoring the configured service.instance.id, telemetry events use a new one for every process start")
		}
	}
	if e.nodeID == "" {
		return nil, errors.Errorf("OTEL_RESOURCE_ATTRIBUTES must set %s when --%s is used", nodeIDAttribute, FlagName)
	}
	if e.service == "" {
		return nil, errors.New("telemetry events need a service name")
	}
	res, err := resource.Merge(env, resource.NewSchemaless(
		attribute.String(instanceIDAttribute, e.processID),
		attribute.String(serviceAttribute, e.service),
	))
	if err != nil {
		return nil, errors.Wrap(err, "could not build the OpenTelemetry resource")
	}
	exporter := cfg.Exporter
	if exporter == nil {
		if exporter, err = newExporter(ctx); err != nil {
			return nil, err
		}
	}
	registerEvents(cfg.Families)
	if cfg.flush == 0 {
		cfg.flush = flushInterval
	}
	e.proc = newProcessor(exporter, cfg.flush)
	e.provider = sdklog.NewLoggerProvider(
		sdklog.WithResource(res),
		sdklog.WithProcessor(e.proc),
		// A truncated record would pass for a complete one, so no limit is taken from the environment.
		sdklog.WithAttributeValueLengthLimit(-1),
		sdklog.WithAttributeCountLimit(-1),
	)
	e.logger = e.provider.Logger(ScopeName, otellog.WithInstrumentationVersion(ScopeVersion))
	return e, nil
}

func newExporter(ctx context.Context) (sdklog.Exporter, error) {
	settings, err := readExporterSettings()
	if err != nil {
		return nil, err
	}
	if settings.protocol == protocolHTTP {
		// A client of its own replaces the exporter's, with it go the certificates and the timeout the exporter would have read.
		transport := &http.Transport{
			Proxy:                 http.ProxyFromEnvironment,
			DialContext:           (&net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
			ForceAttemptHTTP2:     true,
			MaxIdleConns:          100,
			IdleConnTimeout:       90 * time.Second,
			TLSHandshakeTimeout:   10 * time.Second,
			ExpectContinueTimeout: time.Second,
			TLSClientConfig:       settings.tls,
		}
		client := &http.Client{Transport: acknowledgingTransport{next: transport}, Timeout: settings.timeout}
		exporter, err := otlploghttp.New(ctx, otlploghttp.WithHTTPClient(client))
		return exporter, errors.Wrap(err, "could not create the OTLP HTTP log exporter")
	}
	options := []otlploggrpc.Option{otlploggrpc.WithDialOption(grpc.WithChainUnaryInterceptor(acknowledgeUnary))}
	if settings.tls != nil {
		// The gRPC exporter reads the certificate variables and then dials without them, so they are passed in.
		options = append(options, otlploggrpc.WithTLSCredentials(credentials.NewTLS(settings.tls)))
	}
	exporter, err := otlploggrpc.New(ctx, options...)
	return exporter, errors.Wrap(err, "could not create the OTLP gRPC log exporter")
}

func (e *Emitter) Enabled(family string) bool {
	return e != nil && e.families[family]
}

func (e *Emitter) ProcessID() string {
	return e.processID
}

func (e *Emitter) NodeID() string {
	return e.nodeID
}

func (e *Emitter) Origin() time.Time {
	return e.origin
}

// Point is a captured timing point, the monotonic part counts from the process origin.
func (e *Emitter) Point(t time.Time) otellog.Value {
	return otellog.MapValue(
		otellog.String("process_id", e.processID),
		otellog.String("unix_ns", strconv.FormatInt(t.UnixNano(), 10)),
		otellog.String("mono_ns", strconv.FormatInt(max(t.Sub(e.origin).Nanoseconds(), 0), 10)),
	)
}

func (e *Emitter) Ref(id string) otellog.Value {
	return otellog.MapValue(otellog.String("process_id", e.processID), otellog.String("id", id))
}

// Emit never blocks, a full queue drops the event and counts it.
func (e *Emitter) Emit(event string, at time.Time, contextID, errorType string, attrs ...otellog.KeyValue) {
	var r otellog.Record
	r.SetEventName(event)
	// The exporter sends an empty body when none is set, which is neither absent nor a display string.
	r.SetBody(otellog.StringValue(event))
	r.SetTimestamp(at)
	r.SetSeverity(otellog.SeverityInfo)
	r.AddAttributes(
		otellog.String("eth.telemetry.schema_version", SchemaVersion),
		otellog.Int64("eth.telemetry.event_seq", e.seq.Add(1)-1),
		otellog.String("eth.telemetry.context_id", contextID),
		otellog.String("eth.telemetry.mode", ModeAttribute),
	)
	if errorType != "" {
		r.AddAttributes(otellog.String("error.type", errorType))
	}
	r.AddAttributes(attrs...)
	eventsGenerated.WithLabelValues(event).Inc()
	e.logger.Emit(context.Background(), r)
}

func (e *Emitter) Flush(ctx context.Context) error {
	return e.provider.ForceFlush(ctx)
}

func (e *Emitter) Shutdown(ctx context.Context) error {
	return e.provider.Shutdown(ctx)
}

// The SDK batch processor does not report what it drops by event family, so batching is done here.
type processor struct {
	exporter sdklog.Exporter
	queue    chan sdklog.Record
	flush    chan chan error
	stop     chan struct{}
	done     chan struct{}
	interval time.Duration
	// Cancelled when a shutdown runs out of time, the timeout of an export is the exporter's own.
	ctx    context.Context
	cancel context.CancelFunc
	// Held shared by every admission and exclusively to close it, so no event slips in behind the last drain.
	admission sync.RWMutex
	closed    bool
}

func newProcessor(exporter sdklog.Exporter, interval time.Duration) *processor {
	ctx, cancel := context.WithCancel(context.Background())
	p := &processor{
		exporter: exporter,
		queue:    make(chan sdklog.Record, queueSize),
		flush:    make(chan chan error),
		stop:     make(chan struct{}),
		done:     make(chan struct{}),
		ctx:      ctx,
		cancel:   cancel,
		interval: interval,
	}
	go p.run()
	return p
}

func (*processor) Enabled(context.Context, sdklog.EnabledParameters) bool {
	return true
}

func (p *processor) OnEmit(_ context.Context, r *sdklog.Record) error {
	p.admission.RLock()
	defer p.admission.RUnlock()
	if p.closed {
		eventsDropped.WithLabelValues(r.EventName(), dropShutdown).Inc()
		return nil
	}
	select {
	case p.queue <- r.Clone():
	default:
		eventsDropped.WithLabelValues(r.EventName(), dropQueueFull).Inc()
	}
	return nil
}

func (p *processor) run() {
	defer close(p.done)
	batch := make([]sdklog.Record, 0, maxBatch)
	ticker := time.NewTicker(p.interval)
	defer ticker.Stop()
	for {
		select {
		case r := <-p.queue:
			batch = append(batch, r)
			if len(batch) >= maxBatch {
				batch, _ = p.export(batch)
			}
		case <-ticker.C:
			batch, _ = p.export(batch)
		case ack := <-p.flush:
			var err error
			batch, err = p.drain(batch)
			ack <- err
		case <-p.stop:
			unsent, _ := p.drain(batch)
			for i := range unsent {
				p.abandon(unsent[i].EventName())
			}
			return
		}
	}
}

func (p *processor) drain(batch []sdklog.Record) ([]sdklog.Record, error) {
	var first error
	export := func() {
		var err error
		if batch, err = p.export(batch); first == nil {
			first = err
		}
	}
	for {
		select {
		case r := <-p.queue:
			batch = append(batch, r)
			if len(batch) >= maxBatch {
				export()
			}
		default:
			export()
			return batch, first
		}
	}
}

func (p *processor) export(batch []sdklog.Record) ([]sdklog.Record, error) {
	if len(batch) == 0 {
		return batch, nil
	}
	ack := new(acknowledgement)
	err := p.exporter.Export(context.WithValue(p.ctx, acknowledgementKey{}, ack), batch)
	// The response decides, the exporter returns an error for a request the collector answered in part.
	rejected, acknowledged := ack.rejectedOf(len(batch))
	if acknowledged || (err == nil && !ack.observed) {
		p.acknowledged(batch, rejected)
		return batch[:0], nil
	}
	if err == nil {
		err = errors.New("the collector answered with an acknowledgement that cannot be used")
	}
	exportErrors.Inc()
	log.WithError(err).WithField("events", len(batch)).Debug("Could not export telemetry events")
	kept := batch[:0]
	for i := range batch {
		// Every later event refers to its context record, so that one stays in the batch until a collector takes it.
		if strings.HasSuffix(batch[i].EventName(), ".context") {
			kept = append(kept, batch[i])
			continue
		}
		p.abandon(batch[i].EventName())
	}
	return kept, err
}

func (*processor) abandon(event string) {
	eventsDropped.WithLabelValues(event, dropExportFailed).Inc()
	eventsExportFailed.WithLabelValues(event).Inc()
}

// A rejected record is not sent again, the collector has answered for the whole request.
func (*processor) acknowledged(batch []sdklog.Record, rejected int) {
	if rejected == 0 {
		for i := range batch {
			eventsExported.WithLabelValues(batch[i].EventName()).Inc()
		}
		return
	}
	event := batch[0].EventName()
	for i := range batch {
		if batch[i].EventName() != event {
			event = unknownEvent
			break
		}
	}
	eventsExported.WithLabelValues(event).Add(float64(len(batch) - rejected))
	eventsDropped.WithLabelValues(event, dropExportRejected).Add(float64(rejected))
	log.WithFields(logrus.Fields{"events": len(batch), "rejected": rejected}).Debug("The collector rejected telemetry events")
}

func (p *processor) ForceFlush(ctx context.Context) error {
	// Buffered so the export loop never waits on a caller that gave up.
	ack := make(chan error, 1)
	select {
	case p.flush <- ack:
	case <-p.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case err := <-ack:
		if err != nil {
			return errors.Wrap(err, "telemetry events were not exported")
		}
	case <-ctx.Done():
		return ctx.Err()
	}
	return p.exporter.ForceFlush(ctx)
}

func (p *processor) Shutdown(ctx context.Context) error {
	p.admission.Lock()
	first := !p.closed
	p.closed = true
	p.admission.Unlock()
	if first {
		close(p.stop)
	}
	select {
	case <-p.done:
		p.cancel()
		return p.exporter.Shutdown(ctx)
	case <-ctx.Done():
	}
	// A stalled collector must not hold the node, what is left in the export is counted as failed.
	p.cancel()
	select {
	case <-p.done:
	case <-time.After(time.Second):
	}
	_ = p.exporter.Shutdown(ctx)
	return errors.Wrap(ctx.Err(), "telemetry events were still being exported")
}
