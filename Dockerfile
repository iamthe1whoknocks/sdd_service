# VulnRAG API — multi-stage build of the Go application
#
# Stage 1: build a static binary (CGO disabled, so the alpine/musl builder is
#          safe — the output links no libc at all).
# Stage 2: minimal runtime on alpine + curl for the compose healthcheck.
# Note: HEALTHCHECK is defined in docker-compose.yml (app service) so that
# interval/timeout can be tuned without rebuilding the image.

# Pinned to the toolchain declared in go.mod (`go 1.26.0`). `latest` is a
# floating alias re-pointed on every Go release, so the same commit would build
# with a different compiler over time (non-reproducible build, stale scan
# baseline). Bump this line together with go.mod.
# Digest of the pinned manifest, for byte-exact pinning if ever needed:
#   golang:1.26.0-alpine@sha256:d4c4845f5d60c6a974c6000ce58ae079328d03ab7f721a0734277e69905473e5
FROM golang:1.26.0-alpine AS builder

WORKDIR /src

# Dependency cache: copy go.mod/go.sum first, then sources
COPY go.mod go.sum* ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/server ./cmd/server

# ---- Stage 2: runtime ----
FROM alpine:3.20

RUN apk add --no-cache ca-certificates curl && \
    addgroup -S app && adduser -S -G app app

COPY --from=builder /out/server /usr/local/bin/server

# The vullist is read from disk at startup instead of being downloaded,
# so it must be present in the runtime image at the process working directory.
WORKDIR /app
COPY --chown=app:app vullist.xlsx /app/vullist.xlsx

USER app
EXPOSE 8080

ENTRYPOINT ["/usr/local/bin/server"]