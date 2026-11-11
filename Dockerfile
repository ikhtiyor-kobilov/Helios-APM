# Single image for every HELIOS Go binary. Which one runs is chosen by the
# compose service's command, so the build cache is shared across all of them.
# The web console is not in it: it is its own image, web/console/Dockerfile.
#
# Every version, path and identity below is a build argument fed from .env, so
# upgrading Go or moving the data directory is a config change, not an edit.

ARG HELIOS_GO_IMAGE=golang:1.26.11-alpine
ARG HELIOS_RUNTIME_IMAGE=alpine:3.20

FROM ${HELIOS_GO_IMAGE} AS build

RUN apk add --no-cache git ca-certificates

WORKDIR /src

# Dependencies first: they change far less often than the code, so this layer
# survives most rebuilds.
COPY go.mod go.sum ./
# This host's outbound TLS is intercepted and long reads are reset mid-stream,
# so a single download of the whole graph usually dies halfway. The cache mount
# keeps what already arrived — including across a failed build — and each retry
# fetches only the rest.
RUN --mount=type=cache,target=/go/pkg/mod \
        for attempt in 1 2 3 4 5; do \
            go mod download && exit 0; \
            echo "go mod download failed (attempt $attempt), retrying"; \
            sleep 5; \
        done; \
        exit 1

COPY . .

ARG HELIOS_VERSION=dev
# The same module cache the download stage filled, plus Go's compile cache so a
# rebuild only recompiles what changed.
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${HELIOS_VERSION}" \
        -o /out/helios              ./cmd/helios && \
    CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${HELIOS_VERSION}" \
        -o /out/helios-collector    ./cmd/helios-collector

FROM ${HELIOS_RUNTIME_IMAGE}

ARG HELIOS_RUN_USER=helios
ARG HELIOS_RUN_UID=10001
ARG HELIOS_DATA_DIR=/var/lib/helios

RUN apk add --no-cache ca-certificates tzdata wget && \
    adduser -D -u "${HELIOS_RUN_UID}" "${HELIOS_RUN_USER}" && \
    # Create the data directory in the image and give it to the runtime user.
    # Docker copies a mount point's ownership onto a fresh named volume, so
    # without this the volume arrives root-owned and the collector cannot write
    # its write-ahead log.
    mkdir -p "${HELIOS_DATA_DIR}" && \
    chown -R "${HELIOS_RUN_USER}:${HELIOS_RUN_USER}" "${HELIOS_DATA_DIR}"

COPY --from=build /out/ /usr/local/bin/

USER ${HELIOS_RUN_USER}
WORKDIR /home/${HELIOS_RUN_USER}

# CMD, not ENTRYPOINT: compose selects the binary with `command:`, and an
# ENTRYPOINT would turn that selection into an argument to `helios` instead.
CMD ["/usr/local/bin/helios"]
