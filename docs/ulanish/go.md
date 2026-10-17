# Go ilovani HELIOS'ga ulash

Go'da avtomatik agent yo'q. Tracer provider `main` da qo'lda quriladi va
kuzatmoqchi bo'lgan har bir kutubxona o'z o'ramiga (`otelhttp`, `otelgrpc`,
`otelsql`) o'raladi. Buning evaziga hech qanday bytecode sehri yo'q.

Avval [README.md](README.md) dagi 1–3 qadamlarni bajaring.

## 1. Paketlar

```bash
go get go.opentelemetry.io/otel \
  go.opentelemetry.io/otel/sdk \
  go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp \
  go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp
```

## 2. Muhit

```bash
export OTEL_EXPORTER_OTLP_ENDPOINT="http://HELIOS-HOST:4318"
export OTEL_EXPORTER_OTLP_PROTOCOL="http/protobuf"
export OTEL_EXPORTER_OTLP_HEADERS="Authorization=Bearer <kalit>"
export OTEL_SERVICE_NAME="checkout"
export OTEL_RESOURCE_ATTRIBUTES="service.namespace=shop,deployment.environment=production,service.version=v2.4.1"
```

## 3. Kod — `tracing.go`

```go
package main

import (
	"context"
	"log"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
)

// initTracing shutdown funksiyasini qaytaradi. Uni jarayon tugashidan oldin
// chaqiring: eksporter paket bilan yuboradi, paketdagi narsa aks holda yo'qoladi.
func initTracing(ctx context.Context) func(context.Context) error {
	// Argumentsiz: eksporter OTEL_EXPORTER_OTLP_ENDPOINT va
	// OTEL_EXPORTER_OTLP_HEADERS ni muhitdan o'qiydi, shuning uchun endpoint
	// ham, kalit ham binarga kirmaydi.
	exporter, err := otlptracehttp.New(ctx)
	if err != nil {
		log.Fatalf("otlp exporter: %v", err)
	}

	provider := sdktrace.NewTracerProvider(sdktrace.WithBatcher(exporter))
	otel.SetTracerProvider(provider)
	// Propagatorsiz span'lar keladi, lekin har bir servis o'z trace'ining
	// ildizi bo'lib ko'rinadi.
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(
		propagation.TraceContext{}, propagation.Baggage{},
	))
	return provider.Shutdown
}
```

`main` da:

```go
shutdown := initTracing(context.Background())
defer shutdown(context.Background())

http.ListenAndServe(":8080", otelhttp.NewHandler(mux, "checkout"))
```

Chiquvchi so'rovlar ham o'ralishi kerak, aks holda zanjir shu yerda uziladi:

```go
client := &http.Client{Transport: otelhttp.NewTransport(http.DefaultTransport)}
```

`context.Context` ni funksiyalar bo'ylab uzating. Go'da trace konteksti faqat
shu orqali yuradi: `context.Background()` chaqirgan joyingiz — span zanjiri
uzilgan joy.

## 4. Loglar

`otelslog` ko'prigi `slog` yozuvlariga trace_id/span_id qo'shadi:

```bash
go get go.opentelemetry.io/contrib/bridges/otelslog \
  go.opentelemetry.io/otel/exporters/otlp/otlplog/otlploghttp \
  go.opentelemetry.io/otel/sdk/log
```

```go
exporter, _ := otlploghttp.New(ctx)
lp := sdklog.NewLoggerProvider(sdklog.WithProcessor(sdklog.NewBatchProcessor(exporter)))
global.SetLoggerProvider(lp)
slog.SetDefault(otelslog.NewLogger("checkout"))
defer lp.Shutdown(ctx)
```

Log `context.Context` bilan yozilishi shart (`slog.InfoContext`), aks holda
unda trace_id bo'lmaydi va korrelyatsiya ishlamaydi.

## 5. Metrikalar

`otlpmetrichttp` + `sdkmetric`, va `otelhttp` o'ramlari HTTP metrikalarini
o'zi beradi:

```go
exporter, _ := otlpmetrichttp.New(ctx)
mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(sdkmetric.NewPeriodicReader(exporter)))
otel.SetMeterProvider(mp)
defer mp.Shutdown(ctx)
```

## 6. Profillar

Go'ning o'z pprof'i HELIOS uchun yetarli. Davriy ravishda yuboring:

```go
var buf bytes.Buffer
pprof.StartCPUProfile(&buf)
time.Sleep(30 * time.Second)
pprof.StopCPUProfile()
http.Post("http://HELIOS-HOST:8080/api/v1/ingest/profiles?service=checkout&type=cpu",
	"application/octet-stream", &buf)
```

## Tuzoqlar

- `shutdown` chaqirilmasa oxirgi 5 sekundlik span'lar yo'qoladi.
- Har bir kutubxona alohida o'raladi: `otelsql` ulanmagan bo'lsa, trace'da
  baza so'rovi ko'rinmaydi.
- `otelhttp.NewHandler` ning ikkinchi argumenti — span nomi. Unga URL
  qo'ymang: har bir ID alohida operatsiya bo'lib ketadi va RED grafiklari
  ma'nosini yo'qotadi.
