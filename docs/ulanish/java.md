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

## Tuzoqlar

- `JAVA_TOOL_OPTIONS` allaqachon band bo'lsa, ustidan yozmang — qo'shing.
- Agent JAR'i konteyner ichida mavjud bo'lishi kerak; yo'l noto'g'ri bo'lsa
  JVM `Error opening zip file` deb butunlay ishga tushmaydi.
- Java 8'da eng yangi agent ishlamaydi; o'sha holatda 1.x oxirgi mos relizini
  oling.
- `-javaagent` `-jar` dan **oldin** turishi shart.
