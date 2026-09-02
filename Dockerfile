# Single image for every HELIOS binary. Which one runs is chosen by the compose
# service's command, so the build cache is shared across all of them. The web
# console is built in its own stage and compiled into the `helios` binary.
#
# Every version, path and identity below is a build argument fed from .env, so
# upgrading Go or moving the data directory is a config change, not an edit.

ARG HELIOS_GO_IMAGE=golang:1.25-alpine
ARG HELIOS_NODE_IMAGE=node:22-alpine
ARG HELIOS_RUNTIME_IMAGE=alpine:3.20

# The console is built first and copied into the Go source tree, where
# //go:embed picks it up. Building it in its own stage keeps node out of the
# runtime image and lets a Go-only change reuse this layer untouched.
FROM ${HELIOS_NODE_IMAGE} AS console

WORKDIR /console

# The lock file first, for the same reason go.mod comes first below.
COPY web/console/package.json web/console/package-lock.json ./
RUN npm ci --no-audit --no-fund

COPY web/console/ ./
RUN npm run build

FROM ${HELIOS_GO_IMAGE} AS build

RUN apk add --no-cache git ca-certificates

WORKDIR /src

# Dependencies first: they change far less often than the code, so this layer
# survives most rebuilds.
COPY go.mod go.sum ./
RUN go mod download

COPY . .

# Into the directory cmd/helios/console.go embeds. Local build output is kept
# out of the context by .dockerignore, so this stage is the only thing that
# fills it and the image never ships a stale bundle.
COPY --from=console /console/dist/ ./cmd/helios/webdist/

ARG HELIOS_VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${HELIOS_VERSION}" \
        -o /out/helios              ./cmd/helios && \
    CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${HELIOS_VERSION}" \
        -o /out/helios-collector    ./cmd/helios-collector && \
    CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${HELIOS_VERSION}" \
        -o /out/helios-demo-service ./demo/services && \
    CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${HELIOS_VERSION}" \
        -o /out/helios-loadgen      ./demo/loadgen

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
