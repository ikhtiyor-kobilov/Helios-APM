# Single image for every SIRIUS Go binary. Which one runs is chosen by the
# compose service's command, so the build cache is shared across all of them.
# The web console is not in it: it is its own image, web/console/Dockerfile.
#
# Every version, path and identity below is a build argument fed from .env, so
# upgrading Go or moving the data directory is a config change, not an edit.

ARG SIRIUS_GO_IMAGE=golang:1.26.12-alpine
ARG SIRIUS_RUNTIME_IMAGE=alpine:3.24

FROM ${SIRIUS_GO_IMAGE} AS build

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

ARG SIRIUS_VERSION=dev
# The same module cache the download stage filled, plus Go's compile cache so a
# rebuild only recompiles what changed.
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${SIRIUS_VERSION}" \
        -o /out/sirius              ./cmd/sirius && \
    CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${SIRIUS_VERSION}" \
        -o /out/sirius-collector    ./cmd/sirius-collector

FROM ${SIRIUS_RUNTIME_IMAGE}

ARG SIRIUS_RUN_USER=sirius
ARG SIRIUS_RUN_UID=10001
ARG SIRIUS_DATA_DIR=/var/lib/sirius

# The upgrade takes the fixes shipped since the base image was cut.
RUN apk upgrade --no-cache && \
    apk add --no-cache ca-certificates tzdata wget && \
    adduser -D -u "${SIRIUS_RUN_UID}" "${SIRIUS_RUN_USER}" && \
    # Create the data directory in the image and give it to the runtime user.
    # Docker copies a mount point's ownership onto a fresh named volume, so
    # without this the volume arrives root-owned and the collector cannot write
    # its write-ahead log.
    mkdir -p "${SIRIUS_DATA_DIR}" && \
    chown -R "${SIRIUS_RUN_USER}:${SIRIUS_RUN_USER}" "${SIRIUS_DATA_DIR}"

COPY --from=build /out/ /usr/local/bin/

USER ${SIRIUS_RUN_USER}
WORKDIR /home/${SIRIUS_RUN_USER}

# CMD, not ENTRYPOINT: compose selects the binary with `command:`, and an
# ENTRYPOINT would turn that selection into an argument to `sirius` instead.
CMD ["/usr/local/bin/sirius"]
