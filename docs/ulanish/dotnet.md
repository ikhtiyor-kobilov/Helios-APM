# .NET ilovani HELIOS'ga ulash

.NET'da CLR profiler API orqali avtomatik instrumentatsiya ishlaydi: ASP.NET
Core, HttpClient, SqlClient, StackExchange.Redis va boshqalar kodga tegmasdan
o'raladi.

Avval [README.md](README.md) dagi 1–3 qadamlarni bajaring.

## 1. O'rnatish

```bash
curl -sSfL https://github.com/open-telemetry/opentelemetry-dotnet-instrumentation/releases/latest/download/otel-dotnet-auto-install.sh -O
sh ./otel-dotnet-auto-install.sh
```

Skript `$HOME/.otel-dotnet-auto/` ga kerakli fayllarni va `instrument.sh` ni
yozadi. Windows'da `OpenTelemetry.DotNet.Auto.psm1` moduli xuddi shu ishni
qiladi.

## 2. Muhit

```bash
export OTEL_EXPORTER_OTLP_ENDPOINT="http://HELIOS-HOST:4318"
export OTEL_EXPORTER_OTLP_PROTOCOL="http/protobuf"
export OTEL_EXPORTER_OTLP_HEADERS="Authorization=Bearer <kalit>"
export OTEL_SERVICE_NAME="checkout"
export OTEL_RESOURCE_ATTRIBUTES="service.namespace=shop,deployment.environment=production,service.version=v2.4.1"
```

## 3. Ishga tushirish

```bash
. $HOME/.otel-dotnet-auto/instrument.sh
dotnet run
```

`instrument.sh` profiler o'zgaruvchilarini (`CORECLR_ENABLE_PROFILING`,
`CORECLR_PROFILER`, `DOTNET_ADDITIONAL_DEPS` va h.k.) shu shell'ga qo'yadi.
Ular ilovani ishga tushiradigan **o'sha** jarayonda bo'lishi kerak: systemd
unit'ida `EnvironmentFile=`, Dockerfile'da `ENV` orqali bering.

## 4. Loglar

```bash
export OTEL_LOGS_EXPORTER="otlp"
```

`ILogger` orqali yozilgan hamma narsa OTLP'ga chiqadi va joriy `Activity`
dan trace_id/span_id oladi.

## 5. Metrikalar

```bash
export OTEL_METRICS_EXPORTER="otlp"
export OTEL_METRIC_EXPORT_INTERVAL="15000"
```

`System.Diagnostics.Metrics` hisoblagichlaringiz ham shu yo'l bilan keladi.

## 6. Qo'lda span

`ActivitySource` — .NET'ning o'z API'si, qo'shimcha paketsiz:

```csharp
private static readonly ActivitySource Source = new("checkout");

using var activity = Source.StartActivity("narxni hisoblash");
activity?.SetTag("cart.items", items);
```

Agent sizning `ActivitySource` nomingizni ko'rishi uchun:

```bash
export OTEL_DOTNET_AUTO_TRACES_ADDITIONAL_SOURCES="checkout"
```

Busiz qo'lda yozgan span'laringiz chiqmaydi — bu eng ko'p uchraydigan xato.

## Tuzoqlar

- Alpine (musl) uchun alohida reliz arxivi bor; noto'g'risi olinsa profiler
  jim yuklanmaydi.
- IIS ostida o'zgaruvchilar application pool darajasida berilishi kerak.
- Profiler yoqilgan holda ilova sekin ishga tushadi (bir necha yuz ms) — bu
  normal.
