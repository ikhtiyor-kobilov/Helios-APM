# The HELIOS console image: the built single-page app behind nginx, which also
# proxies /api/ to the API service.
#
# The console is its own image so that a front-end release ships without
# rebuilding or restarting the API, and the API image carries no front-end
# toolchain or bundle. The browser still sees one origin: the app and its API
# are both reached at whatever address this container is published on, so no
# CORS entry, no API base URL baked into the bundle, and the session cookie
# stays first-party.
#
# Built with this directory as the context (docker-compose.yml, CI), so it
# can only depend on what is in web/console.

ARG HELIOS_NODE_IMAGE=node:22-alpine
ARG HELIOS_CONSOLE_RUNTIME_IMAGE=nginxinc/nginx-unprivileged:1.30-alpine

FROM ${HELIOS_NODE_IMAGE} AS build

WORKDIR /console

# The lock file first: the dependency layer then survives every change that
# does not touch the dependencies.
COPY package.json package-lock.json ./
# The registry is reached over the same intercepted TLS that resets the Go
# downloads, so tarballs time out mid-install. npm's own retries cover a single
# request; the cache mount plus the loop cover the whole install, because every
# tarball that did arrive is still in the cache on the next attempt.
ENV npm_config_fetch_retries=5 \
    npm_config_fetch_retry_maxtimeout=120000 \
    npm_config_fetch_timeout=600000
RUN --mount=type=cache,target=/root/.npm \
        for attempt in 1 2 3 4 5; do \
            npm ci --no-audit --no-fund && exit 0; \
            echo "npm ci failed (attempt $attempt), retrying"; \
            sleep 5; \
        done; \
        exit 1

COPY . .
RUN npm run build

# The unprivileged variant: the master process never runs as root, and it
# listens on a port above 1024, so the container needs no capability at all.
FROM ${HELIOS_CONSOLE_RUNTIME_IMAGE}

ARG HELIOS_VERSION=dev
LABEL org.opencontainers.image.title="helios-console" \
      org.opencontainers.image.description="HELIOS web console" \
      org.opencontainers.image.version="${HELIOS_VERSION}"

# The stock server block listens on 8080 and serves the nginx welcome page;
# left in place it would answer next to ours. The upgrade takes the fixes
# shipped since the base image was cut, which the trivy gate otherwise finds
# in every build until upstream rebuilds the tag. nginx and its modules come
# from nginx.org's own Alpine repository and are pinned to an exact version
# in /etc/apk/world, so a plain upgrade never moves them. They are re-pinned
# here to a reviewed release from that repository; the image already holds
# its signing key, so the packages are still verified. Raise NGINX_PKG (and
# NJS_PKG with it) on purpose; drop both once the base tag ships them.
ARG NGINX_PKG=1.30.7-r1
ARG NJS_PKG=1.30.7.1.0.2-r1
USER root
RUN apk upgrade --no-cache && \
    apk add --no-cache \
      -X "https://nginx.org/packages/alpine/v$(cut -d. -f1,2 /etc/alpine-release)/main" \
      "nginx=${NGINX_PKG}" "nginx-module-geoip=${NGINX_PKG}" \
      "nginx-module-image-filter=${NGINX_PKG}" "nginx-module-xslt=${NGINX_PKG}" \
      "nginx-module-njs=${NJS_PKG}" && \
    nginx -v && \
    rm -f /etc/nginx/conf.d/default.conf /etc/nginx/conf.d/default.conf.apk-new
USER 101

COPY docker/nginx.conf /etc/nginx/nginx.conf
COPY docker/snippets/ /etc/nginx/snippets/
# Rendered into conf.d by the image's entrypoint at start, with the variables
# below substituted, so one image runs on every deployment.
COPY docker/templates/ /etc/nginx/templates/
# Root-owned and so read-only to the server: nothing it serves can be changed
# by the process serving it.
COPY --from=build --chown=0:0 /console/dist/ /usr/share/nginx/html/

# HELIOS_API_UPSTREAM is host:port of the API as this container resolves it.
# The filter keeps envsubst away from nginx's own $variables; the resolver
# list is what lets the upstream follow the API to a new address. The worker
# autotune is left off: it rewrites nginx.conf, which a read-only root
# filesystem does not allow.
ENV HELIOS_CONSOLE_PORT=8081 \
    HELIOS_API_UPSTREAM=api:8080 \
    NGINX_ENTRYPOINT_LOCAL_RESOLVERS=1 \
    NGINX_ENVSUBST_FILTER="^(HELIOS_|NGINX_LOCAL_RESOLVERS$)"

EXPOSE 8081
