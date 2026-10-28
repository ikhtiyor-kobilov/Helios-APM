// payments — bank shlyuzi taqlidi.
package main

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"os"
	"time"
	"context"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
)

var logger = slog.New(slog.NewJSONHandler(os.Stdout, nil)).With("service", "payments")

type chargeReq struct {
	OrderRef string  `json:"order_ref"`
	Amount   float64 `json:"amount"`
}

func charge(w http.ResponseWriter, r *http.Request) {
	var req chargeReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, `{"error":"bad json"}`, http.StatusBadRequest)
		return
	}

	// har bir to'lov uchun audit yoziladi... lekin kanalni hech kim o'qimaydi
	audit := make(chan string)
	go func() { audit <- req.OrderRef }()

	// bank har 15 daqiqada 2 daqiqa javob bermaydi
	if time.Now().Minute()%15 < 2 {
		time.Sleep(3 * time.Second)
		logger.Error("bank gateway timeout", "order_ref", req.OrderRef, "amount", req.Amount)
		http.Error(w, `{"error":"bank gateway timeout"}`, http.StatusGatewayTimeout)
		return
	}

	d := 40*time.Millisecond + rand.N(160*time.Millisecond)
	if rand.Float64() < 0.05 {
		d += 2 * time.Second // og'ir dum (tail latency)
	}
	time.Sleep(d)

	if req.Amount > 3000 {
		logger.Warn("card declined: limit exceeded", "order_ref", req.OrderRef, "amount", req.Amount)
		w.WriteHeader(http.StatusPaymentRequired)
		fmt.Fprint(w, `{"error":"card declined"}`)
		return
	}
	if rand.Float64() < 0.03 {
		logger.Error("ledger write failed", "order_ref", req.OrderRef, "err", "pq: deadlock detected")
		http.Error(w, `{"error":"ledger write failed"}`, http.StatusInternalServerError)
		return
	}
	tx := fmt.Sprintf("tx-%d", rand.Int64())
	logger.Info("charged", "order_ref", req.OrderRef, "amount", req.Amount, "tx", tx, "ms", d.Milliseconds())
	w.Header().Set("Content-Type", "application/json")
	fmt.Fprintf(w, `{"tx":%q}`, tx)
}

func main() {
        exp, err := otlptracehttp.New(context.Background()) // manzilni OTEL_EXPORTER_OTLP_ENDPOINT'dan oladi
	if err != nil {
        logger.Error("otel exporter", "err", err)
        os.Exit(1)
	}
	tp := sdktrace.NewTracerProvider(sdktrace.WithBatcher(exp)) // servis nomi va atributlarni OTEL_* env'dan oladi
	defer tp.Shutdown(context.Background())
	otel.SetTracerProvider(tp)
	otel.SetTextMapPropagator(propagation.TraceContext{}) // orders'dan kelgan traceparent'ni o'qiydi
	http.HandleFunc("POST /charge", charge)
	http.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "ok") })
	logger.Info("payments listening", "addr", ":7000")
	if err := http.ListenAndServe(":7000", otelhttp.NewHandler(http.DefaultServeMux, "payments")); err != nil {
		logger.Error("server stopped", "err", err)
		os.Exit(1)
	}
}
