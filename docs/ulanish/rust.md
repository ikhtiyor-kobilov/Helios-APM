# Rust ilovani HELIOS'ga ulash

Rust'da avtomatik agent yo'q. Span'lar `#[instrument]` atributidan yoki
`tower-http` kabi middleware qatlamidan keladi. `tracing` ekotizimi bilan
ishlaydi, shuning uchun mavjud `tracing` chaqiruvlaringiz o'zgarmaydi.

Avval [README.md](README.md) dagi 1–3 qadamlarni bajaring.

## 1. Crate'lar

```bash
cargo add opentelemetry opentelemetry_sdk opentelemetry-otlp \
  tracing tracing-subscriber tracing-opentelemetry
```

## 2. Muhit

```bash
export OTEL_EXPORTER_OTLP_ENDPOINT="http://HELIOS-HOST:4318"
export OTEL_EXPORTER_OTLP_PROTOCOL="http/protobuf"
export OTEL_EXPORTER_OTLP_HEADERS="Authorization=Bearer <kalit>"
export OTEL_SERVICE_NAME="checkout"
export OTEL_RESOURCE_ATTRIBUTES="service.namespace=shop,deployment.environment=production,service.version=v2.4.1"
```

## 3. Kod — `src/telemetry.rs`

```rust
use opentelemetry::trace::TracerProvider as _;
use opentelemetry_otlp::WithExportConfig;
use tracing_subscriber::prelude::*;

// Eksporter OTEL_EXPORTER_OTLP_ENDPOINT va OTEL_EXPORTER_OTLP_HEADERS ni
// muhitdan o'qiydi, shuning uchun na endpoint, na kalit binarga kiradi.
pub fn init() -> opentelemetry_sdk::trace::SdkTracerProvider {
    let exporter = opentelemetry_otlp::SpanExporter::builder()
        .with_http()
        .build()
        .expect("otlp exporter");

    let provider = opentelemetry_sdk::trace::SdkTracerProvider::builder()
        .with_batch_exporter(exporter)
        .build();

    tracing_subscriber::registry()
        .with(tracing_opentelemetry::layer().with_tracer(provider.tracer("checkout")))
        .with(tracing_subscriber::fmt::layer())
        .init();

    // Qaytariladi, tashlab yuborilmaydi: provider drop bo'lganda flush qiladi,
    // buni init oxirida qilish esa umuman span yubormaslik degani.
    provider
}
```

`main` da:

```rust
#[tokio::main]
async fn main() {
    let provider = telemetry::init();
    run().await;
    provider.shutdown().ok();   // oxirgi paketni yuboradi
}
```

`with_http()` ishlashi uchun `opentelemetry-otlp` ning `http-proto` feature'i
yoqilgan bo'lishi kerak. gRPC (4317) ishlatsangiz — `.with_tonic()` va
`grpc-tonic` feature'i.

## 4. Span qo'shish

```rust
#[tracing::instrument(skip(db), fields(cart.items = items.len()))]
async fn calculate(db: &Pool, items: &[Item]) -> Price { ... }
```

Axum/Tower serverida har bir so'rovga span:

```rust
use tower_http::trace::TraceLayer;
let app = Router::new().route("/", get(handler))
    .layer(TraceLayer::new_for_http());
```

`reqwest` bilan chiquvchi so'rovlarda kontekst uzatilishi uchun
`reqwest-tracing` + `reqwest-middleware` kerak, aks holda keyingi servis
alohida trace boshlaydi.

## 5. Loglar

`opentelemetry-appender-tracing` `tracing` yozuvlarini OTLP loglariga
aylantiradi va ularga joriy span'ning trace_id sini qo'yadi:

```bash
cargo add opentelemetry-appender-tracing
```

## 6. Profillar

`pprof` crate'i pprof formatida yozadi, HELIOS shuni qabul qiladi:

```rust
let guard = pprof::ProfilerGuard::new(100)?;
// ... 30 soniya ...
let report = guard.report().build()?;
let mut body = Vec::new();
report.pprof()?.write_to_vec(&mut body)?;
// POST /api/v1/ingest/profiles?service=checkout&type=cpu
```

## Tuzoqlar

- `provider` ni `let _ = init();` deb tashlasangiz, u darhol drop bo'ladi va
  hech qanday span ketmaydi.
- `#[instrument]` faqat siz qo'ygan joyda span beradi — trace'dagi "bo'shliq"
  odatda instrumentlanmagan funksiya.
- Bloklovchi (`std::fs`, sinxron DB) chaqiruvlar async span ichida davomiylikni
  buzadi; `spawn_blocking` ishlatilsa span kontekstini qo'lda uzating.
