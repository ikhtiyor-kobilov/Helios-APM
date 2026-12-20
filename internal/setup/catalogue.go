package setup

// The catalogue. Each entry is the shortest path that actually works for that
// runtime, which is not the same as the shortest path in its documentation:
// where an automatic agent exists it is the first snippet, because a newcomer
// evaluating an observability tool should not have to write instrumentation
// code to see their first trace.
//
// Every target configures the SDK through OTEL_ environment variables rather
// than in code. That is deliberate and it is the same reason across all of
// them: an endpoint and a credential compiled into a program are a redeploy
// when either changes, and a key in a source file is a key in a repository.

var catalogue = map[string]Target{
	// --- languages -----------------------------------------------------------

	"go": {
		ID: "go", Label: "Go", Kind: KindLanguage,
		Summary:  "The OpenTelemetry Go SDK, configured from the environment.",
		DocsURL:  "https://opentelemetry.io/docs/languages/go/getting-started/",
		snippets: []snippetTemplate{envSnippet, goInstall, goCode},
		notes: []string{
			"Go has no automatic agent: the tracer provider is created in main, and each library you want traced needs its otelhttp, otelgrpc or otelsql wrapper.",
		},
	},
	"node": {
		ID: "node", Label: "Node.js", Kind: KindLanguage, AutoInstrumented: true,
		Summary:  "Automatic instrumentation, loaded before your application starts.",
		DocsURL:  "https://opentelemetry.io/docs/languages/js/getting-started/nodejs/",
		snippets: []snippetTemplate{envSnippet, nodeInstall, nodeRun},
		notes: []string{
			"The register hook must load before anything else, which is why it is --import rather than a require inside your code.",
		},
	},
	"python": {
		ID: "python", Label: "Python", Kind: KindLanguage, AutoInstrumented: true,
		Summary:  "The opentelemetry-instrument wrapper, which patches supported libraries on import.",
		DocsURL:  "https://opentelemetry.io/docs/languages/python/getting-started/",
		snippets: []snippetTemplate{envSnippet, pythonInstall, pythonRun},
		notes: []string{
			"opentelemetry-bootstrap installs an instrumentation package per library it finds, so run it again after adding a dependency you want traced.",
		},
	},
	"java": {
		ID: "java", Label: "Java", Kind: KindLanguage, AutoInstrumented: true,
		Summary:  "The OpenTelemetry Java agent, attached with -javaagent. No code changes.",
		DocsURL:  "https://opentelemetry.io/docs/zero-code/java/agent/",
		snippets: []snippetTemplate{envSnippet, javaInstall, javaRun},
		notes: []string{
			"The agent instruments over a hundred libraries by bytecode manipulation; nothing in the application or its build changes.",
		},
	},
	"dotnet": {
		ID: "dotnet", Label: ".NET", Kind: KindLanguage, AutoInstrumented: true,
		Summary:  "The OpenTelemetry .NET automatic instrumentation, injected by the CLR profiler.",
		DocsURL:  "https://opentelemetry.io/docs/zero-code/dotnet/",
		snippets: []snippetTemplate{envSnippet, dotnetInstall, dotnetRun},
		notes: []string{
			"The install script writes the profiler environment variables; instrument.sh applies them to the shell that launches your application.",
		},
	},
	"php": {
		ID: "php", Label: "PHP", Kind: KindLanguage, AutoInstrumented: true,
		Summary:  "The opentelemetry PECL extension plus the auto-instrumentation packages.",
		DocsURL:  "https://opentelemetry.io/docs/languages/php/automatic/",
		snippets: []snippetTemplate{envSnippet, phpInstall, phpRun},
		notes: []string{
			"The extension hooks function calls, so it must be enabled in the php.ini the web server uses, not only the CLI one.",
		},
	},
	"ruby": {
		ID: "ruby", Label: "Ruby", Kind: KindLanguage, AutoInstrumented: true,
		Summary:  "The Ruby SDK with instrumentation-all, configured in an initializer.",
		DocsURL:  "https://opentelemetry.io/docs/languages/ruby/getting-started/",
		snippets: []snippetTemplate{envSnippet, rubyInstall, rubyCode},
		notes: []string{
			"use_all installs every instrumentation whose library is already loaded, so require it after your framework, not before.",
		},
	},
	"rust": {
		ID: "rust", Label: "Rust", Kind: KindLanguage,
		Summary:  "The opentelemetry-otlp crate, wired into tracing.",
		DocsURL:  "https://opentelemetry.io/docs/languages/rust/",
		snippets: []snippetTemplate{envSnippet, rustInstall, rustCode},
		notes: []string{
			"Rust has no automatic agent either: spans come from #[instrument] on the functions you care about, or from a middleware layer such as tower-http.",
		},
	},

	// --- platforms -----------------------------------------------------------

	"collector": {
		ID: "collector", Label: "OpenTelemetry Collector", Kind: KindPlatform, AutoInstrumented: true,
		Summary:  "Point an existing collector at HELIOS, or run one as the single egress for a fleet.",
		DocsURL:  "https://opentelemetry.io/docs/collector/configuration/",
		snippets: []snippetTemplate{collectorConfig, collectorRun, pointServiceAtCollector},
		notes: []string{
			"A collector in front of HELIOS is worth having even when services could export directly: it batches, it retries, and it is where you change the endpoint once instead of in every service.",
			"Host, container, database and web-server metrics arrive the same way, through this collector's receivers, without touching application code.",
		},
	},
	"docker-compose": {
		ID: "docker-compose", Label: "Docker Compose", Kind: KindPlatform, AutoInstrumented: true,
		Summary:  "A collector sidecar in your Compose project, which your services export to by name.",
		snippets: []snippetTemplate{collectorConfig, composeService, composeEnv},
		notes: []string{
			"Inside a Compose network a service reaches the collector at http://otel-collector:4318 — localhost there is the container itself.",
		},
	},
	"kubernetes": {
		ID: "kubernetes", Label: "Kubernetes DaemonSet", Kind: KindPlatform, AutoInstrumented: true,
		Summary:  "A collector on every node, reached by pods through the node's own address.",
		snippets: []snippetTemplate{k8sSecret, k8sConfigMap, k8sDaemonSet, k8sPodEnv},
		notes: []string{
			"A DaemonSet keeps the export local to the node, so a pod's telemetry does not cross the cluster before it leaves it.",
			"The key is a Secret and is read into the collector's environment; it never appears in the ConfigMap, which is world-readable in most clusters.",
		},
	},
	"helm": {
		ID: "helm", Label: "Helm values", Kind: KindPlatform, AutoInstrumented: true,
		Summary:  "The same collector through the official chart, if you already deploy with Helm.",
		DocsURL:  "https://github.com/open-telemetry/opentelemetry-helm-charts",
		snippets: []snippetTemplate{helmValues, helmInstall, pointServiceAtCollector},
		notes: []string{
			"The chart's daemonset mode gives the same per-node collector; deployment mode gives one shared instance, which is simpler and a single point of failure.",
		},
	},
}

// --- shared --------------------------------------------------------------

// envSnippet is the whole configuration for every SDK that reads the standard
// variables, which is all of them. It is the first block in every language
// target so the reader sees that the interesting part is four lines long.
var envSnippet = snippetTemplate{
	title: "Environment", language: "bash",
	body: `export OTEL_EXPORTER_OTLP_ENDPOINT="{{.Endpoint}}"
export OTEL_EXPORTER_OTLP_HEADERS="Authorization=Bearer {{.APIKey}}"
export OTEL_SERVICE_NAME="{{.Service}}"
export OTEL_RESOURCE_ATTRIBUTES="deployment.environment={{.Environment}}"
# Protocol: HTTP/protobuf is the safest default — it crosses proxies that gRPC does not.
export OTEL_EXPORTER_OTLP_PROTOCOL="http/protobuf"`,
}

// --- language snippets ---------------------------------------------------

var goInstall = snippetTemplate{
	title: "Install", language: "bash",
	body: `go get go.opentelemetry.io/otel \
  go.opentelemetry.io/otel/sdk \
  go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp \
  go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp`,
}

var goCode = snippetTemplate{
	title: "Wire the tracer provider", filename: "tracing.go", language: "go",
	body: `package main

import (
	"context"
	"log"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
)

// initTracing returns a shutdown function. Call it before the process exits:
// the exporter batches, and what is in the batch is lost otherwise.
func initTracing(ctx context.Context) func(context.Context) error {
	// No arguments: the exporter reads OTEL_EXPORTER_OTLP_ENDPOINT and
	// OTEL_EXPORTER_OTLP_HEADERS from the environment, so the endpoint and the
	// key are never compiled into the binary.
	exporter, err := otlptracehttp.New(ctx)
	if err != nil {
		log.Fatalf("otlp exporter: %v", err)
	}

	provider := sdktrace.NewTracerProvider(sdktrace.WithBatcher(exporter))
	otel.SetTracerProvider(provider)
	// Without a propagator the spans arrive, but every service looks like the
	// root of its own trace.
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(
		propagation.TraceContext{}, propagation.Baggage{},
	))
	return provider.Shutdown
}

// In main:
//
//	shutdown := initTracing(context.Background())
//	defer shutdown(context.Background())
//
// and wrap your HTTP server:
//
//	http.ListenAndServe(":8080", otelhttp.NewHandler(mux, "{{.Service}}"))`,
}

var nodeInstall = snippetTemplate{
	title: "Install", language: "bash",
	body: `npm install @opentelemetry/api @opentelemetry/auto-instrumentations-node`,
}

var nodeRun = snippetTemplate{
	title: "Run", language: "bash",
	body: `node --import @opentelemetry/auto-instrumentations-node/register app.js

# Already using a process manager? The same thing as an environment variable:
export NODE_OPTIONS="--import @opentelemetry/auto-instrumentations-node/register"`,
}

var pythonInstall = snippetTemplate{
	title: "Install", language: "bash",
	body: `pip install opentelemetry-distro opentelemetry-exporter-otlp
# Installs an instrumentation package for each library it finds in the environment.
opentelemetry-bootstrap -a install`,
}

var pythonRun = snippetTemplate{
	title: "Run", language: "bash",
	body: `opentelemetry-instrument python app.py

# Gunicorn, uvicorn and celery are wrapped the same way:
opentelemetry-instrument gunicorn -w 4 app:application`,
}

var javaInstall = snippetTemplate{
	title: "Download the agent", language: "bash",
	body: `curl -sSLO https://github.com/open-telemetry/opentelemetry-java-instrumentation/releases/latest/download/opentelemetry-javaagent.jar`,
}

var javaRun = snippetTemplate{
	title: "Run", language: "bash",
	body: `java -javaagent:./opentelemetry-javaagent.jar -jar your-application.jar

# In a container, where the command line is not yours to change:
export JAVA_TOOL_OPTIONS="-javaagent:/otel/opentelemetry-javaagent.jar"

# Optional: show SQL with its real values instead of ?. Leave off in
# production, the values (names, phones, cards) are then stored in traces.
# export OTEL_INSTRUMENTATION_COMMON_DB_STATEMENT_SANITIZER_ENABLED=false
# export OTEL_INSTRUMENTATION_JDBC_EXPERIMENTAL_CAPTURE_QUERY_PARAMETERS=true`,
}

var dotnetInstall = snippetTemplate{
	title: "Install", language: "bash",
	body: `curl -sSfL https://github.com/open-telemetry/opentelemetry-dotnet-instrumentation/releases/latest/download/otel-dotnet-auto-install.sh -O
sh ./otel-dotnet-auto-install.sh`,
}

var dotnetRun = snippetTemplate{
	title: "Run", language: "bash",
	body: `. $HOME/.otel-dotnet-auto/instrument.sh
dotnet run`,
}

var phpInstall = snippetTemplate{
	title: "Install", language: "bash",
	body: `pecl install opentelemetry
echo "extension=opentelemetry.so" >> "$(php -i | grep '^Loaded Configuration File' | cut -d'>' -f2 | tr -d ' ')"

composer require \
  open-telemetry/sdk \
  open-telemetry/exporter-otlp \
  open-telemetry/opentelemetry-auto-slim \
  open-telemetry/opentelemetry-auto-laravel`,
}

var phpRun = snippetTemplate{
	title: "Enable", language: "bash",
	body: `export OTEL_PHP_AUTOLOAD_ENABLED=true
# Then restart php-fpm so the extension and the variables are picked up.
systemctl restart php-fpm`,
}

var rubyInstall = snippetTemplate{
	title: "Install", language: "bash",
	body: `bundle add opentelemetry-sdk opentelemetry-exporter-otlp opentelemetry-instrumentation-all`,
}

var rubyCode = snippetTemplate{
	title: "Configure", filename: "config/initializers/opentelemetry.rb", language: "ruby",
	body: `require "opentelemetry/sdk"
require "opentelemetry/exporter/otlp"
require "opentelemetry/instrumentation/all"

OpenTelemetry::SDK.configure do |c|
  c.service_name = "{{.Service}}"
  # use_all installs every instrumentation whose library is already loaded,
  # which is why this file belongs after the framework has booted.
  c.use_all
end`,
}

var rustInstall = snippetTemplate{
	title: "Install", language: "bash",
	body: `cargo add opentelemetry opentelemetry_sdk opentelemetry-otlp \
  tracing tracing-subscriber tracing-opentelemetry`,
}

var rustCode = snippetTemplate{
	title: "Wire the tracer", filename: "src/telemetry.rs", language: "rust",
	body: `use opentelemetry::trace::TracerProvider as _;
use opentelemetry_otlp::WithExportConfig;
use tracing_subscriber::prelude::*;

// The exporter reads OTEL_EXPORTER_OTLP_ENDPOINT and OTEL_EXPORTER_OTLP_HEADERS
// from the environment, so neither the endpoint nor the key is in the binary.
pub fn init() -> opentelemetry_sdk::trace::SdkTracerProvider {
    let exporter = opentelemetry_otlp::SpanExporter::builder()
        .with_http()
        .build()
        .expect("otlp exporter");

    let provider = opentelemetry_sdk::trace::SdkTracerProvider::builder()
        .with_batch_exporter(exporter)
        .build();

    tracing_subscriber::registry()
        .with(tracing_opentelemetry::layer().with_tracer(provider.tracer("{{.Service}}")))
        .with(tracing_subscriber::fmt::layer())
        .init();

    // Returned rather than dropped: dropping the provider flushes, and doing
    // that at the end of init would ship no spans at all.
    provider
}`,
}

// --- platform snippets ---------------------------------------------------

var collectorConfig = snippetTemplate{
	title: "Collector configuration", filename: "otel-collector.yaml", language: "yaml",
	body: `receivers:
  otlp:
    protocols:
      grpc:
        endpoint: 0.0.0.0:4317
      http:
        endpoint: 0.0.0.0:4318

processors:
  # Batching is what keeps the export from being one request per span.
  batch:
    timeout: 5s
    send_batch_size: 512
  # A collector that is not memory-limited becomes the outage it was meant to
  # observe when the backend is slow.
  memory_limiter:
    check_interval: 1s
    limit_percentage: 75
    spike_limit_percentage: 15
  resource:
    attributes:
      - key: deployment.environment
        value: {{.Environment}}
        action: upsert

exporters:
  otlphttp/helios:
    endpoint: {{.Endpoint}}
    headers:
      Authorization: "Bearer {{.APIKey}}"
    # Retry and queue: a HELIOS restart should cost latency, not telemetry.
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
      exporters: [otlphttp/helios]`,
}

var collectorRun = snippetTemplate{
	title: "Run the collector", language: "bash",
	body: `docker run --rm -p 4317:4317 -p 4318:4318 \
  -v "$(pwd)/otel-collector.yaml:/etc/otelcol-contrib/config.yaml" \
  otel/opentelemetry-collector-contrib:latest`,
}

// pointServiceAtCollector is the step every fleet-wide path shares and the one
// most often left out of a collector's documentation: the collector receives
// nothing until a service is told to export to it, and the service name it
// reports is the one the console will show.
var pointServiceAtCollector = snippetTemplate{
	title: "Point a service at the collector", language: "bash",
	body: `export OTEL_EXPORTER_OTLP_ENDPOINT="http://localhost:4318"
export OTEL_SERVICE_NAME="{{.Service}}"
export OTEL_RESOURCE_ATTRIBUTES="deployment.environment={{.Environment}}"
# The key stays on the collector: services inside your network export to it
# without a credential of their own.`,
}

var composeService = snippetTemplate{
	title: "Compose service", filename: "docker-compose.yml", language: "yaml",
	body: `services:
  otel-collector:
    image: otel/opentelemetry-collector-contrib:latest
    command: ["--config=/etc/otelcol-contrib/config.yaml"]
    volumes:
      - ./otel-collector.yaml:/etc/otelcol-contrib/config.yaml:ro
    ports:
      - "4317:4317"
      - "4318:4318"
    restart: unless-stopped`,
}

var composeEnv = snippetTemplate{
	title: "Point a service at it", filename: "docker-compose.yml", language: "yaml",
	body: `  {{.Service}}:
    environment:
      # The collector's service name, not localhost: inside a container
      # localhost is that container.
      OTEL_EXPORTER_OTLP_ENDPOINT: "http://otel-collector:4318"
      OTEL_SERVICE_NAME: "{{.Service}}"
      OTEL_RESOURCE_ATTRIBUTES: "deployment.environment={{.Environment}}"
    depends_on:
      - otel-collector`,
}

var k8sSecret = snippetTemplate{
	title: "Store the key", language: "bash",
	body: `kubectl create namespace observability --dry-run=client -o yaml | kubectl apply -f -
kubectl -n observability create secret generic helios-ingest \
  --from-literal=api-key='{{.APIKey}}'`,
}

var k8sConfigMap = snippetTemplate{
	title: "Collector configuration", filename: "collector-configmap.yaml", language: "yaml",
	body: `apiVersion: v1
kind: ConfigMap
metadata:
  name: otel-collector-config
  namespace: observability
data:
  config.yaml: |
    receivers:
      otlp:
        protocols:
          grpc:
            endpoint: 0.0.0.0:4317
          http:
            endpoint: 0.0.0.0:4318
    processors:
      batch:
        timeout: 5s
      memory_limiter:
        check_interval: 1s
        limit_percentage: 75
        spike_limit_percentage: 15
      k8sattributes:
        # Pod, namespace and node become span attributes, so a trace can be
        # traced back to the workload that produced it.
        passthrough: false
    exporters:
      otlphttp/helios:
        endpoint: {{.Endpoint}}
        headers:
          # Read from the Secret through the environment; the ConfigMap itself
          # is readable by anyone who can list ConfigMaps.
          Authorization: "Bearer ${env:HELIOS_INGEST_KEY}"
    service:
      pipelines:
        traces:
          receivers: [otlp]
          processors: [memory_limiter, k8sattributes, batch]
          exporters: [otlphttp/helios]`,
}

var k8sDaemonSet = snippetTemplate{
	title: "DaemonSet", filename: "collector-daemonset.yaml", language: "yaml",
	body: `apiVersion: apps/v1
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
          configMap: {name: otel-collector-config}`,
}

var k8sPodEnv = snippetTemplate{
	title: "Point workloads at the node's collector", language: "yaml",
	body: `env:
  # The node's own address, so telemetry does not cross the cluster to leave it.
  - name: OTEL_EXPORTER_OTLP_ENDPOINT
    value: "http://$(HOST_IP):4318"
  - name: HOST_IP
    valueFrom:
      fieldRef: {fieldPath: status.hostIP}
  - name: OTEL_SERVICE_NAME
    value: "{{.Service}}"
  - name: OTEL_RESOURCE_ATTRIBUTES
    value: "deployment.environment={{.Environment}}"`,
}

var helmValues = snippetTemplate{
	title: "Values", filename: "helios-values.yaml", language: "yaml",
	body: `mode: daemonset
image:
  repository: otel/opentelemetry-collector-contrib

extraEnvs:
  - name: HELIOS_INGEST_KEY
    valueFrom:
      secretKeyRef: {name: helios-ingest, key: api-key}

config:
  exporters:
    otlphttp/helios:
      endpoint: {{.Endpoint}}
      headers:
        Authorization: "Bearer ${env:HELIOS_INGEST_KEY}"
  service:
    pipelines:
      traces:
        receivers: [otlp]
        processors: [memory_limiter, batch]
        exporters: [otlphttp/helios]`,
}

var helmInstall = snippetTemplate{
	title: "Install", language: "bash",
	body: `kubectl -n observability create secret generic helios-ingest \
  --from-literal=api-key='{{.APIKey}}'

helm repo add open-telemetry https://open-telemetry.github.io/opentelemetry-helm-charts
helm upgrade --install otel-collector open-telemetry/opentelemetry-collector \
  --namespace observability --values helios-values.yaml`,
}
