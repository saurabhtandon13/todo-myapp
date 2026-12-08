# syntax=docker/dockerfile:1
# ---------- build stage ----------
FROM golang:1.24-alpine AS build

# Module source options (pick whichever your network allows):
#   1. Proxy:   --build-arg HTTPS_PROXY=http://proxy.corp:3128   (Docker passes HTTP(S)_PROXY/NO_PROXY through)
#   2. Mirror:  --build-arg GOPROXY=https://artifactory.corp/api/go/go-remote
#               [--build-arg GOSUMDB=off]   # only if the mirror can't reach sum.golang.org
#   3. Offline: run scripts/vendor-go-deps.sh on a connected machine; the vendor/
#               folder is then used and no network is needed at build time.
ARG GOPROXY=https://proxy.golang.org,direct
ARG GOSUMDB=sum.golang.org
ENV CGO_ENABLED=0 \
    GOOS=linux \
    GOPROXY=${GOPROXY} \
    GOSUMDB=${GOSUMDB}

WORKDIR /src
COPY . .

RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    set -e; \
    if [ -d vendor ]; then \
        echo "Using vendored modules (offline build)"; \
    elif [ ! -f go.sum ]; then \
        echo "go.sum missing - resolving modules (commit go.sum for reproducible builds)"; \
        go mod tidy; \
    fi; \
    go test ./...; \
    go build -trimpath -ldflags="-s -w" -o /out/todo-backend .

# ---------- runtime stage ----------
# Distroless static: no shell, no package manager, just the binary + CA certs.
FROM gcr.io/distroless/static-debian12:nonroot

LABEL org.opencontainers.image.title="todo-backend" \
      org.opencontainers.image.description="TODO API (Go) backed by PostgreSQL; credentials from VCF Secret Store"

COPY --from=build /out/todo-backend /todo-backend

# Fixed non-root UID/GID matching the Kubernetes securityContext
USER 10001:10001
EXPOSE 8000
ENV PORT=8000
ENTRYPOINT ["/todo-backend"]
