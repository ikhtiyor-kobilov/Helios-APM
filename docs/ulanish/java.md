# Java ilovani HELIOS'ga ulash

Java'da eng kam ish: bitta JAR, bitta bayroq. Agent bytecode'ni ish paytida
o'zgartiradi va yuzdan ortiq kutubxonani o'rab oladi — Spring, Servlet, JDBC,
Kafka, Hibernate, HttpClient. Ilova kodi ham, `pom.xml`/`build.gradle` ham
o'zgarmaydi.

Avval [README.md](README.md) dagi 1–3 qadamlarni bajaring.

## 1. Agentni yuklab oling

```bash
curl -sSLO https://github.com/open-telemetry/opentelemetry-java-instrumentation/releases/latest/download/opentelemetry-javaagent.jar
```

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
java -javaagent:./opentelemetry-javaagent.jar -jar your-application.jar
```

Buyruq qatori sizniki bo'lmagan joyda (Tomcat, konteyner, systemd):

```bash
export JAVA_TOOL_OPTIONS="-javaagent:/otel/opentelemetry-javaagent.jar"
```

Dockerfile'da:

```dockerfile
COPY opentelemetry-javaagent.jar /otel/opentelemetry-javaagent.jar
ENV JAVA_TOOL_OPTIONS="-javaagent:/otel/opentelemetry-javaagent.jar"
```

## 4. Loglar

Agent Logback va Log4j2 ga o'zi ulanadi:

```bash
export OTEL_LOGS_EXPORTER="otlp"
```

Fayl/konsol appender'ingizni ham qoldirmoqchi bo'lsangiz, MDC orqali
trace_id ni matn logiga qo'shing — agent uni MDC'ga o'zi joylaydi:

```xml
<pattern>%d %-5level [%X{trace_id}/%X{span_id}] %logger - %msg%n</pattern>
```

## 5. Metrikalar

```bash
export OTEL_METRICS_EXPORTER="otlp"
export OTEL_METRIC_EXPORT_INTERVAL="15000"
```

JVM metrikalari (heap, GC, thread), HTTP server/klient metrikalari va ulanish
pool'lari avtomatik keladi. Micrometer ishlatsangiz, agent uning registry'sini
ham OTLP'ga chiqaradi.

## 6. Shovqinni kamaytirish

```bash
# Faqat ma'lum instrumentatsiyalarni o'chirish:
export OTEL_INSTRUMENTATION_JDBC_ENABLED=false
# Sog'liq tekshiruvlari trace'ni to'ldirmasligi uchun:
export OTEL_INSTRUMENTATION_HTTP_SERVER_EXPERIMENTAL_SPAN_ATTRIBUTES=false
```

## 7. Qo'lda span

Faqat `opentelemetry-instrumentation-annotations` bog'liqligi kerak:

```java
@WithSpan("narxni hisoblash")
public Price calculate(@SpanAttribute("cart.items") int items) { ... }
```

## 8. Metod darajasi (inferred spans)

Agent kutubxona chegaralarini o'lchaydi: kirgan HTTP so'rov, JDBC, HttpClient.
Ular orasidagi o'z kodingiz (`OrderService.load`, stream ichidagi lambda)
trace'da bo'sh joy bo'lib qoladi — Call graph tab'da "izohlanmagan vaqt".
Inferred spans shu bo'shliqni to'ldiradi: sampled span ochiq turgan paytda
async-profiler thread stack'ini har 50 ms'da oladi, extension sample'lardan
`Class#method` nomli oddiy span yasaydi (`is_inferred=true`). HELIOS ularni
Call graph'da `≈` bilan, transaction sahifasidagi "Sekin metodlar"da ko'rsatadi.

Extension tayyor jar bo'lib chiqmaydi: Maven Central'dagi
`opentelemetry-inferred-spans` — kutubxona, bog'liqliklarisiz.
[`deploy/agent/inferred-spans/pom.xml`](../../deploy/agent/inferred-spans/pom.xml)
ularni (async-profiler, disruptor, jctools, agrona) bitta jar'ga yig'adi,
OpenTelemetry API/SDK'ni esa tashlab qoldiradi — ular agentda bor:

```bash
cd deploy/agent/inferred-spans
docker run --rm -v "$PWD":/build -w /build maven:3.9-eclipse-temurin-21 mvn -q -B package
# -> target/helios-inferred-spans.jar (~2 MB)
```

Jar'ni agent yoniga qo'ying va yoqing:

```bash
export OTEL_JAVAAGENT_EXTENSIONS=/otel/helios-inferred-spans.jar
export OTEL_INFERRED_SPANS_ENABLED=true
# Faqat ilovangiz paketi — aks holda Spring va Hikari ichki metodlari ham span bo'ladi:
export OTEL_INFERRED_SPANS_INCLUDED_CLASSES="com.example.*"
```

Dockerfile'da:

```dockerfile
COPY opentelemetry-javaagent.jar helios-inferred-spans.jar /otel/
ENV JAVA_TOOL_OPTIONS="-javaagent:/otel/opentelemetry-javaagent.jar" \
    OTEL_JAVAAGENT_EXTENSIONS=/otel/helios-inferred-spans.jar \
    OTEL_INFERRED_SPANS_ENABLED=true \
    OTEL_INFERRED_SPANS_INCLUDED_CLASSES="com.example.*"
```

Ishlayotganini HELIOS'siz tekshirish — span'larni konsolga chiqaring va bir
nechta sekin so'rov yuboring:

```bash
OTEL_TRACES_EXPORTER=logging java -jar app.jar 2>&1 | grep is_inferred
# ... 'OrderService#load' : <trace_id> <span_id> INTERNAL [tracer: inferred-spans:...] ... is_inferred=true
```

HELIOS'da: trace → **Call graph** tab, `≈` belgili tugunlar.

| O'zgaruvchi | Standart | Nima qiladi |
| --- | --- | --- |
| `OTEL_INFERRED_SPANS_SAMPLING_INTERVAL` | `50ms` | Sample oralig'i. Undan qisqa metod ko'pincha ko'rinmaydi; kamaytirsangiz overhead oshadi |
| `OTEL_INFERRED_SPANS_MIN_DURATION` | `0ms` | Bundan qisqa inferred span tashlab yuboriladi |
| `OTEL_INFERRED_SPANS_INCLUDED_CLASSES` | `*` | Qaysi klasslar span bo'ladi (vergul bilan, `*` wildcard) |
| `OTEL_INFERRED_SPANS_EXCLUDED_CLASSES` | `java.*`, `jdk.*`, `org.apache.tomcat.*`, ... | Qaysilari hech qachon |
| `OTEL_INFERRED_SPANS_LIB_DIRECTORY` | `java.io.tmpdir` | async-profiler'ning native `.so` fayli shu yerga ochiladi |

Inferred spans tuzoqlari:

- Vaqt — o'lchov emas, taxmin: aniqligi ± sampling interval. 50 ms'dan
  qisqa metod ko'pincha umuman chiqmaydi. `practice/08-java-spring` dagi
  `/books/report` (31 ta tez so'rov) 50 ms'da 30 so'rovdan 1 tasida, 10 ms'da
  300 tadan 177 tasida inferred span berdi.
- Span'lar profil sessiyasi tugagach keladi (~5 s kechikish) — trace bir
  necha soniya o'tib to'ladi. HELIOS sampler'i kech kelgan span'ni trace'ning
  qaroriga ergashtiradi.
- Faqat sampled trace'lar profil qilinadi; virtual thread'lar profil
  qilinmaydi.
- async-profiler Linux va macOS'da ishlaydi (Alpine/musl ham — tekshirilgan);
  Windows'da yo'q.
- `/tmp` `noexec` bilan mount qilingan bo'lsa native kutubxona yuklanmaydi —
  `OTEL_INFERRED_SPANS_LIB_DIRECTORY` ni yozish va bajarish mumkin bo'lgan
  katalogga qarating.
- Inferred span'lar operations ro'yxatiga va alert tanlagichlariga tushmaydi
  (ClickHouse rollup'i ularni o'tkazib yuboradi) — ular faqat trace ichida.

## Tuzoqlar

- `JAVA_TOOL_OPTIONS` allaqachon band bo'lsa, ustidan yozmang — qo'shing.
- Agent JAR'i konteyner ichida mavjud bo'lishi kerak; yo'l noto'g'ri bo'lsa
  JVM `Error opening zip file` deb butunlay ishga tushmaydi.
- Java 8'da eng yangi agent ishlamaydi; o'sha holatda 1.x oxirgi mos relizini
  oling.
- `-javaagent` `-jar` dan **oldin** turishi shart.
