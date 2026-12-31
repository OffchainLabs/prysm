package telemetry

import (
	"bytes"
	"context"
	"io"
	"mime"
	"net/http"

	collogpb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/proto"
)

// The exporters cap the response they read at the same size.
const maxAcknowledgementBytes = 4 << 20

// The exporters return a partial rejection as an error of an internal type, so the response is read on its way to them.
type acknowledgement struct {
	observed  bool
	malformed bool
	rejected  int64
}

type acknowledgementKey struct{}

func acknowledgementFrom(ctx context.Context) *acknowledgement {
	a, _ := ctx.Value(acknowledgementKey{}).(*acknowledgement)
	return a
}

// A count outside the request is no acknowledgement, of the rejected records or of the others.
func (a *acknowledgement) rejectedOf(sent int) (int, bool) {
	if !a.observed || a.malformed || a.rejected < 0 || a.rejected > int64(sent) {
		return 0, false
	}
	return int(a.rejected), true
}

func acknowledgeUnary(ctx context.Context, method string, req, reply any, cc *grpc.ClientConn, invoker grpc.UnaryInvoker, opts ...grpc.CallOption) error {
	err := invoker(ctx, method, req, reply, cc, opts...)
	if a := acknowledgementFrom(ctx); a != nil && err == nil {
		if response, ok := reply.(*collogpb.ExportLogsServiceResponse); ok {
			*a = acknowledgement{observed: true, rejected: response.GetPartialSuccess().GetRejectedLogRecords()}
		}
	}
	return err
}

type acknowledgingTransport struct {
	next http.RoundTripper
}

type replayedBody struct {
	io.Reader
	io.Closer
}

func (t acknowledgingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := t.next.RoundTrip(req)
	a := acknowledgementFrom(req.Context())
	if err != nil || a == nil || resp.StatusCode < 200 || resp.StatusCode > 299 {
		return resp, err
	}
	body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxAcknowledgementBytes+1))
	// The exporter reads the same bytes after this, a failed read fails for it again.
	resp.Body = replayedBody{Reader: io.MultiReader(bytes.NewReader(body), resp.Body), Closer: resp.Body}
	*a = acknowledgement{observed: true}
	var response collogpb.ExportLogsServiceResponse
	mediaType, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	switch {
	case readErr != nil || len(body) > maxAcknowledgementBytes:
		a.malformed = true
	case len(body) == 0:
	case mediaType != "application/x-protobuf" || proto.Unmarshal(body, &response) != nil:
		a.malformed = true
	default:
		a.rejected = response.GetPartialSuccess().GetRejectedLogRecords()
	}
	return resp, nil
}
