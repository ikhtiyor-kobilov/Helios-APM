// Command helios-estate sends the traces of a synthetic estate — a thousand
// services in a hundred applications over a hundred databases, by default —
// to an OTLP/HTTP endpoint, so HELIOS can be seen and measured at the size it
// is built for without a thousand real services.
//
//	helios-estate -endpoint http://127.0.0.1:4318/v1/traces -rate 50
//
// Everything it sends is tagged with its own environment (-env, "estate"
// by default), so it can be filtered out of, or purged from, an instance that
// also holds real data. It is a load generator for a test instance; it has no
// business pointing at production.
package main

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"log"
	"math/rand/v2"
	"net/http"
	"os"
	"os/signal"
	"time"

	coltracev1 "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	tracev1 "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/proto"
)

func main() {
	var (
		endpoint = flag.String("endpoint", "http://127.0.0.1:4318/v1/traces", "OTLP/HTTP traces endpoint")
		key      = flag.String("key", os.Getenv("HELIOS_ESTATE_KEY"), "ingest API key, sent as a bearer token (or HELIOS_ESTATE_KEY)")
		services = flag.Int("services", 1000, "how many services")
		apps     = flag.Int("apps", 100, "how many applications they are spread over")
		dbs      = flag.Int("dbs", 100, "how many databases and brokers")
		env      = flag.String("env", "estate", "deployment.environment of everything sent")
		rate     = flag.Float64("rate", 50, "requests entering the estate per second")
		duration = flag.Duration("duration", 0, "stop after this long (0: until interrupted)")
		seed     = flag.Uint64("seed", 1, "the estate's shape; the same seed is the same estate")
	)
	flag.Parse()

	e := buildEstate(*seed, *services, *apps, *dbs)
	log.Printf("estate: %d services in %d applications, %d backends, %d doors; %.0f requests/s to %s",
		len(e.services), *apps, len(e.backends), len(e.doors), *rate, *endpoint)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if *duration > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, *duration)
		defer cancel()
	}

	t := &tracer{e: &e, rng: rand.New(rand.NewPCG(*seed, uint64(time.Now().UnixNano())))}
	client := &http.Client{Timeout: 10 * time.Second}
	tick := time.NewTicker(time.Second)
	defer tick.Stop()

	var carry float64
	for sent := 0; ; {
		select {
		case <-ctx.Done():
			log.Printf("stopped after %d requests", sent)
			return
		case now := <-tick.C:
			carry += *rate
			n := int(carry)
			carry -= float64(n)
			body := batch(t, *env, n, now)
			if err := post(ctx, client, *endpoint, *key, body); err != nil {
				log.Printf("send: %v", err)
				continue
			}
			sent += n
		}
	}
}

// batch builds one export request of n requests, spans grouped by service so
// each service is one resource, as a real SDK would send them.
func batch(t *tracer, env string, n int, now time.Time) *coltracev1.ExportTraceServiceRequest {
	byService := map[int][]*tracev1.Span{}
	for i := 0; i < n; i++ {
		door := t.e.doors[t.rng.IntN(len(t.e.doors))]
		end := now.Add(-time.Duration(t.rng.IntN(1000)) * time.Millisecond)
		for _, s := range t.trace(door, end) {
			byService[s.service] = append(byService[s.service], s.span)
		}
	}
	req := &coltracev1.ExportTraceServiceRequest{}
	for idx, spans := range byService {
		req.ResourceSpans = append(req.ResourceSpans, &tracev1.ResourceSpans{
			Resource:   resourceOf(&t.e.services[idx], env),
			ScopeSpans: []*tracev1.ScopeSpans{{Spans: spans}},
		})
	}
	return req
}

func post(ctx context.Context, client *http.Client, endpoint, key string, req *coltracev1.ExportTraceServiceRequest) error {
	body, err := proto.Marshal(req)
	if err != nil {
		return err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	httpReq.Header.Set("Content-Type", "application/x-protobuf")
	if key != "" {
		httpReq.Header.Set("Authorization", "Bearer "+key)
	}
	res, err := client.Do(httpReq)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 {
		return fmt.Errorf("%s answered %s", endpoint, res.Status)
	}
	return nil
}
