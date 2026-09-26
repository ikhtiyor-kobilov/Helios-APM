package ingest_test

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/helios-io/helios/internal/auth"
	"github.com/helios-io/helios/internal/ingest"
	"github.com/helios-io/helios/internal/otlp"
)

func callUnary(t *testing.T, opts ingest.GuardOptions, md metadata.MD) (reached bool, prefix string, err error) {
	t.Helper()
	opts.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	ctx := context.Background()
	if md != nil {
		ctx = metadata.NewIncomingContext(ctx, md)
	}
	_, err = ingest.UnaryGuard(opts)(ctx, nil, &grpc.UnaryServerInfo{FullMethod: "/otlp/Export"},
		func(ctx context.Context, _ any) (any, error) {
			reached = true
			prefix = otlp.KeyPrefixFromContext(ctx)
			return nil, nil
		})
	return reached, prefix, err
}

func ingestPrincipal(q auth.Quota) ingest.Resolver {
	return resolverFunc(func(context.Context, string, bool) (*auth.Principal, error) {
		return &auth.Principal{
			Kind: auth.KindAPIKey, Role: auth.RoleEditor, Scopes: []auth.Scope{auth.ScopeIngest}, Quota: q,
		}, nil
	})
}

func TestUnaryGuardPassesAnonymousCallsWhenNoKeyIsRequired(t *testing.T) {
	reached, _, err := callUnary(t, ingest.GuardOptions{}, nil)
	if err != nil || !reached {
		t.Fatalf("reached=%v err=%v: an upgrade must not break a running gRPC exporter", reached, err)
	}
}

func TestUnaryGuardRefusesAnonymousCallsWhenAKeyIsRequired(t *testing.T) {
	obs := &recordingObserver{}
	reached, _, err := callUnary(t, ingest.GuardOptions{Required: true, Recorder: obs}, nil)
	if reached {
		t.Fatal("the gRPC port took an anonymous export with keys required")
	}
	if status.Code(err) != codes.Unauthenticated {
		t.Fatalf("code = %v, want Unauthenticated", status.Code(err))
	}
	if len(obs.events) != 1 || obs.events[0].Outcome != ingest.OutcomeAuthRejected {
		t.Fatalf("events = %+v, want one auth_rejected", obs.events)
	}
}

func TestUnaryGuardReadsBothHeaders(t *testing.T) {
	for _, md := range []metadata.MD{
		metadata.Pairs("authorization", "Bearer "+testKey),
		metadata.Pairs("x-helios-api-key", testKey),
	} {
		reached, prefix, err := callUnary(t, ingest.GuardOptions{
			Required: true, Resolver: ingestPrincipal(auth.Quota{}),
		}, md)
		if err != nil || !reached {
			t.Fatalf("%v: reached=%v err=%v", md, reached, err)
		}
		if prefix != "0011aabb" {
			t.Errorf("%v: prefix = %q, want the key's prefix on the context", md, prefix)
		}
	}
}

func TestUnaryGuardRefusesAKeyWithoutTheIngestScope(t *testing.T) {
	_, _, err := callUnary(t, ingest.GuardOptions{
		Required: true,
		Resolver: resolverFunc(func(context.Context, string, bool) (*auth.Principal, error) {
			return &auth.Principal{Kind: auth.KindAPIKey, Role: auth.RoleViewer, Scopes: []auth.Scope{auth.ScopeRead}}, nil
		}),
	}, metadata.Pairs("authorization", "Bearer "+testKey))
	if status.Code(err) != codes.PermissionDenied {
		t.Fatalf("code = %v, want PermissionDenied", status.Code(err))
	}
}

func TestUnaryGuardThrottlesWithRetryInfo(t *testing.T) {
	opts := ingest.GuardOptions{
		Required: true, Resolver: ingestPrincipal(auth.Quota{RPS: 1}), Quotas: ingest.NewLimiter(),
	}
	md := metadata.Pairs("authorization", "Bearer "+testKey)
	if _, _, err := callUnary(t, opts, md); err != nil {
		t.Fatalf("the first call inside the quota failed: %v", err)
	}
	reached, _, err := callUnary(t, opts, md)
	if reached {
		t.Fatal("a throttled export reached the pipeline")
	}
	st := status.Convert(err)
	if st.Code() != codes.ResourceExhausted {
		t.Fatalf("code = %v, want ResourceExhausted", st.Code())
	}
	var retry *errdetails.RetryInfo
	for _, d := range st.Details() {
		if ri, ok := d.(*errdetails.RetryInfo); ok {
			retry = ri
		}
	}
	if retry == nil || retry.GetRetryDelay().AsDuration() <= 0 {
		t.Fatal("no RetryInfo: OTLP exporters drop a RESOURCE_EXHAUSTED batch without one")
	}
}
