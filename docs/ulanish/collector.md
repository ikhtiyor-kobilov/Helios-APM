# Kodga tegmasdan ulash: Collector, Compose, Kubernetes

Servislarni to'g'ridan-to'g'ri HELIOS'ga eksport qildirish ishlaydi, lekin
oldida bitta OpenTelemetry Collector turishi deyarli har doim foydali:

- u paketlaydi va qayta urinadi — HELIOS restart bo'lsa telemetriya emas,
  kechikish yo'qoladi;
- endpoint bir marta, bitta joyda o'zgaradi — har bir servisda emas;
- API kalit **faqat collector'da** turadi, ichki tarmoqdagi servislarga
  o'z hisob ma'lumoti kerak bo'lmaydi;
- host, konteyner, baza va web-server metrikalari ilova kodiga tegmasdan,
  shu collector'ning receiver'lari orqali keladi.

## 1. Collector konfiguratsiyasi — `otel-collector.yaml`

```yaml
receivers:
  otlp:
    protocols:
      grpc:
        endpoint: 0.0.0.0:4317
      http:
        endpoint: 0.0.0.0:4318

processors:
  # Paketlash — eksport har bir span uchun bitta so'rov bo'lib qolmasligi uchun.
  batch:
    timeout: 5s
    send_batch_size: 512
  # Xotira chegarasi qo'yilmagan collector backend sekinlashganda o'zi
  # kuzatishi kerak bo'lgan avariyaga aylanadi.
  memory_limiter:
    check_interval: 1s
    limit_percentage: 75
    spike_limit_percentage: 15
  resource:
    attributes:
      - key: deployment.environment
        value: production
        action: upsert

exporters:
  otlphttp/helios:
    endpoint: http://HELIOS-HOST:4318
    headers:
      Authorization: "Bearer <kalit>"
    retry_on_failure:
      enabled: true
      initial_interval: 5s
      max_interval: 30s
    sending_queue:
      enabled: true
      queue_size: 1000

service:
  pipelines:
    traces:
      receivers: [otlp]
      processors: [memory_limiter, resource, batch]
      exporters: [otlphttp/helios]
    logs:
      receivers: [otlp]
      processors: [memory_limiter, resource, batch]
      exporters: [otlphttp/helios]
    metrics:
      receivers: [otlp]
      processors: [memory_limiter, resource, batch]
      exporters: [otlphttp/helios]
```

`logs` va `metrics` quvurlari HELIOS'da o'sha signallar yoqilgan bo'lsagina
ishlaydi (`HELIOS_LOGS_ENABLED`, `HELIOS_METRICS_ENABLED`). O'chirilgan bo'lsa
collector `404` oladi.

## 2. Ishga tushirish

```bash
docker run --rm -p 4317:4317 -p 4318:4318 \
  -v "$(pwd)/otel-collector.yaml:/etc/otelcol-contrib/config.yaml" \
  otel/opentelemetry-collector-contrib:latest
```

## 3. Servisni collector'ga yo'naltirish

```bash
export OTEL_EXPORTER_OTLP_ENDPOINT="http://localhost:4318"
export OTEL_SERVICE_NAME="checkout"
export OTEL_RESOURCE_ATTRIBUTES="deployment.environment=production"
# Kalit collector'da qoladi: ichki servislar unga hisob ma'lumotisiz eksport qiladi.
```

Bu qadam ko'pincha tushib qoladi: collector ko'tarilgani bilan, unga hech kim
eksport qilmasa hech narsa kelmaydi.

---

## Docker Compose

`docker-compose.yml` ga collector'ni qo'shing:

```yaml
services:
  otel-collector:
    image: otel/opentelemetry-collector-contrib:latest
    command: ["--config=/etc/otelcol-contrib/config.yaml"]
    volumes:
      - ./otel-collector.yaml:/etc/otelcol-contrib/config.yaml:ro
    ports:
      - "4317:4317"
      - "4318:4318"
    restart: unless-stopped
```

Va servisni unga qarating:

```yaml
  checkout:
    environment:
      # Collector'ning servis nomi, localhost emas: konteyner ichida
      # localhost — o'sha konteynerning o'zi.
      OTEL_EXPORTER_OTLP_ENDPOINT: "http://otel-collector:4318"
      OTEL_SERVICE_NAME: "checkout"
      OTEL_RESOURCE_ATTRIBUTES: "deployment.environment=production"
    depends_on:
      - otel-collector
```

---

## Kubernetes: har bir node'da DaemonSet

### Kalitni Secret'ga qo'ying

```bash
kubectl create namespace observability --dry-run=client -o yaml | kubectl apply -f -
kubectl -n observability create secret generic helios-ingest \
  --from-literal=api-key='<kalit>'
```

### ConfigMap — `collector-configmap.yaml`

```yaml
apiVersion: v1
kind: ConfigMap
metadata:
  name: otel-collector-config
  namespace: observability
data:
  config.yaml: |
    receivers:
      otlp:
        protocols:
          grpc: {endpoint: 0.0.0.0:4317}
          http: {endpoint: 0.0.0.0:4318}
    processors:
      batch: {timeout: 5s}
      memory_limiter:
        check_interval: 1s
        limit_percentage: 75
        spike_limit_percentage: 15
      k8sattributes:
        # Pod, namespace va node span atributiga aylanadi, shunda trace'ni
        # uni chiqargan workload'gacha kuzatib borish mumkin.
        passthrough: false
    exporters:
      otlphttp/helios:
        endpoint: http://HELIOS-HOST:4318
        headers:
          # Secret'dan muhit orqali o'qiladi; ConfigMap'ning o'zi ko'pchilik
          # klasterda hamma uchun o'qiladigan narsa.
          Authorization: "Bearer ${env:HELIOS_INGEST_KEY}"
    service:
      pipelines:
        traces:
          receivers: [otlp]
          processors: [memory_limiter, k8sattributes, batch]
          exporters: [otlphttp/helios]
```

### DaemonSet — `collector-daemonset.yaml`

```yaml
apiVersion: apps/v1
kind: DaemonSet
metadata:
  name: otel-collector
  namespace: observability
spec:
  selector:
    matchLabels: {app: otel-collector}
  template:
    metadata:
      labels: {app: otel-collector}
    spec:
      containers:
        - name: otel-collector
          image: otel/opentelemetry-collector-contrib:latest
          args: ["--config=/conf/config.yaml"]
          env:
            - name: HELIOS_INGEST_KEY
              valueFrom:
                secretKeyRef: {name: helios-ingest, key: api-key}
          ports:
            - {containerPort: 4317, hostPort: 4317, name: otlp-grpc}
            - {containerPort: 4318, hostPort: 4318, name: otlp-http}
          resources:
            limits: {memory: 512Mi}
            requests: {cpu: 100m, memory: 256Mi}
          volumeMounts:
            - {name: config, mountPath: /conf}
      volumes:
        - name: config
          configMap: {name: otel-collector-config}
```

### Pod'larni node'ning collector'iga yo'naltirish

```yaml
env:
  # Node'ning o'z manzili: telemetriya klasterdan chiqishdan oldin
  # klaster bo'ylab yurmaydi.
  - name: HOST_IP
    valueFrom:
      fieldRef: {fieldPath: status.hostIP}
  - name: OTEL_EXPORTER_OTLP_ENDPOINT
    value: "http://$(HOST_IP):4318"
  - name: OTEL_SERVICE_NAME
    value: "checkout"
  - name: OTEL_RESOURCE_ATTRIBUTES
    value: "deployment.environment=production"
```

`HOST_IP` `OTEL_EXPORTER_OTLP_ENDPOINT` dan **oldin** e'lon qilinishi kerak:
Kubernetes `$(...)` ni faqat oldin kelgan o'zgaruvchilardan almashtiradi.

---

## Helm

Rasmiy chart bilan xuddi shu collector:

```yaml
# values.yaml
mode: daemonset
config:
  exporters:
    otlphttp/helios:
      endpoint: http://HELIOS-HOST:4318
      headers:
        Authorization: "Bearer <kalit>"
  service:
    pipelines:
      traces:
        exporters: [otlphttp/helios]
```

```bash
helm repo add open-telemetry https://open-telemetry.github.io/opentelemetry-helm-charts
helm install otel-collector open-telemetry/opentelemetry-collector \
  -n observability --create-namespace -f values.yaml
```

`daemonset` rejimi — har bir node'da bitta collector. `deployment` rejimi —
bitta umumiy nusxa: soddaroq, lekin yagona uzilish nuqtasi.
