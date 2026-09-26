package ingest

import (
	"context"
	"log/slog"
	"math"
	"net/http"
	"strings"
	"time"

	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"

	"github.com/helios-io/helios/internal/otlp"
)

// UnaryGuard is Guard for the OTLP/gRPC receiver.
//
// Without it the gRPC port was a way around everything the HTTP port
// enforces: a collector told to require a key still took anonymous spans on
// 4317, and a key over its quota could keep sending there at full rate.
func UnaryGuard(opts GuardOptions) grpc.UnaryServerInterceptor {
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}

	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		// The message is already decoded here, so its encoded size is what the
		// sender paid to put on the wire — the gRPC counterpart of
		// ContentLength, which MaxRecvMsgSize has already bounded.
		var size int64
		if m, ok := req.(proto.Message); ok {
			size = int64(proto.Size(m))
		}

		v := admit(ctx, opts, grpcCredential(ctx), size)
		if v.allowed {
			if v.prefix != "" {
				ctx = otlp.WithKeyPrefix(ctx, v.prefix)
			}
			return handler(ctx, req)
		}

		remote := ""
		if p, ok := peer.FromContext(ctx); ok && p.Addr != nil {
			remote = p.Addr.String()
		}

		if v.throttled != nil {
			if opts.Recorder != nil {
				opts.Recorder.Record(Event{
					KeyPrefix: v.prefix, Outcome: OutcomeQuotaRejected, Count: 1, Detail: v.throttled.Reason,
				})
			}
			retry := v.throttled.RetryAfter
			if retry < time.Second {
				retry = time.Second
			}
			retry = time.Duration(math.Ceil(retry.Seconds())) * time.Second
			logger.Warn("ingest request throttled", "transport", "grpc",
				"key_prefix", v.prefix, "reason", v.throttled.Reason, "retry_after_s", int(retry.Seconds()),
				"remote", remote)

			// OTLP exporters retry RESOURCE_EXHAUSTED only when the server says
			// when to, so the RetryInfo is what makes this a back-off rather
			// than a dropped batch.
			st := status.New(codes.ResourceExhausted, v.throttled.Reason)
			if detailed, err := st.WithDetails(&errdetails.RetryInfo{RetryDelay: durationpb.New(retry)}); err == nil {
				st = detailed
			}
			return nil, st.Err()
		}

		if opts.Recorder != nil {
			opts.Recorder.Record(Event{
				KeyPrefix: v.prefix, Outcome: OutcomeAuthRejected, Count: 1, Detail: v.detail,
			})
		}
		logger.Warn("ingest request refused", "transport", "grpc",
			"status", v.status, "key_prefix", v.prefix, "reason", v.detail, "remote", remote)
		return nil, status.Error(grpcCode(v.status), v.detail)
	}
}

// grpcCredential reads the key from the same two headers the HTTP guard reads.
// gRPC metadata keys are lower-case.
func grpcCredential(ctx context.Context) string {
	md, ok := metadata.FromIncomingContext(ctx)
	if !ok {
		return ""
	}
	if vs := md.Get(strings.ToLower(APIKeyHeader)); len(vs) > 0 {
		if v := strings.TrimSpace(vs[0]); v != "" {
			return v
		}
	}
	const bearer = "Bearer "
	if vs := md.Get("authorization"); len(vs) > 0 && strings.HasPrefix(vs[0], bearer) {
		return strings.TrimSpace(strings.TrimPrefix(vs[0], bearer))
	}
	return ""
}

func grpcCode(httpStatus int) codes.Code {
	switch httpStatus {
	case http.StatusUnauthorized:
		return codes.Unauthenticated
	case http.StatusForbidden:
		return codes.PermissionDenied
	case http.StatusServiceUnavailable:
		return codes.Unavailable
	case http.StatusTooManyRequests:
		return codes.ResourceExhausted
	default:
		return codes.Internal
	}
}
