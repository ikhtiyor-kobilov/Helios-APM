# HELIOS host agent: the OpenTelemetry Collector (contrib) run by the OpAMP
# supervisor, so HELIOS can change the few settings it offers (Administration →
# Agents) and the supervisor falls back to the last configuration that worked
# when one does not.
#
# The supervisor image carries no collector; the collector image carries no
# shell for the supervisor to live in. This puts the one binary into the other.
# Both versions move together: the supervisor writes the collector's opamp
# extension configuration and expects that version's keys.

ARG OTEL_VERSION=0.165.0

FROM otel/opentelemetry-collector-contrib:${OTEL_VERSION} AS collector

FROM ghcr.io/open-telemetry/opentelemetry-collector-releases/opentelemetry-collector-opampsupervisor:${OTEL_VERSION}
COPY --from=collector /otelcol-contrib /otelcol-contrib
COPY supervisor.yaml /etc/otel/supervisor.yaml
# The supervisor keeps the agent's instance id and the last configuration that
# worked here; a named volume mounted on it starts with this owner.
USER root
RUN mkdir -p /var/lib/otelcol/supervisor && chown 10001:10001 /var/lib/otelcol/supervisor
USER 10001:10001
ENTRYPOINT ["/usr/local/bin/opampsupervisor"]
CMD ["--config=/etc/otel/supervisor.yaml"]
