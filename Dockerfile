# Single image for every HELIOS Go binary. Which one runs is chosen by the
# compose service's command, so the build cache is shared across all of them.

FROM golang:1.25-alpine AS build

RUN apk add --no-cache git ca-certificates

WORKDIR /src

# Dependencies first: they change far less often than the code, so this layer
# survives most rebuilds.
COPY go.mod go.sum ./
RUN go mod download

COPY . .

ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" \
        -o /out/helios              ./cmd/helios && \
    CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" \
        -o /out/helios-collector    ./cmd/helios-collector && \
    CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" \
        -o /out/helios-demo-service ./demo/services && \
    CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" \
        -o /out/helios-loadgen      ./demo/loadgen

FROM alpine:3.20

RUN apk add --no-cache ca-certificates tzdata wget && \
    adduser -D -u 10001 helios && \
    # Create the WAL directory in the image and give it to the runtime user.
    # Docker copies a mount point's ownership onto a fresh named volume, so
    # without this the volume arrives root-owned and the collector cannot write
    # its write-ahead log.
    mkdir -p /var/lib/helios && \
    chown -R helios:helios /var/lib/helios

COPY --from=build /out/ /usr/local/bin/

USER helios
WORKDIR /home/helios

# CMD, not ENTRYPOINT: compose selects the binary with `command:`, and an
# ENTRYPOINT would turn that selection into an argument to `helios` instead.
CMD ["/usr/local/bin/helios"]
