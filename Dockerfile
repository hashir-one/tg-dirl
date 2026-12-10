# syntax=docker/dockerfile:1

FROM golang:1.26-alpine AS builder

WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . .
ARG TARGETOS=linux
ARG TARGETARCH=amd64
ARG APP_VERSION=""
ARG GIT_COMMIT=""
ARG BUILD_TIME=""
RUN LDFLAGS="-s -w"; \
    BT="${BUILD_TIME:-$(date -u +%Y-%m-%dT%H:%M:%SZ)}"; \
    if [ -n "${APP_VERSION}" ]; then LDFLAGS="${LDFLAGS} -X tg-dirl/internal/version.Version=${APP_VERSION}"; fi; \
    if [ -n "${GIT_COMMIT}" ]; then LDFLAGS="${LDFLAGS} -X tg-dirl/internal/version.Commit=${GIT_COMMIT}"; fi; \
    if [ -n "${BT}" ]; then LDFLAGS="${LDFLAGS} -X tg-dirl/internal/version.BuildTime=${BT}"; fi; \
    CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build \
    -trimpath \
    -ldflags="${LDFLAGS}" \
    -o /out/tg-dirl ./cmd/bot && \
    mkdir -p /data/sessions && \
    chown -R 65532:65532 /data

FROM gcr.io/distroless/static-debian12:nonroot

WORKDIR /app
COPY --from=builder /out/tg-dirl /app/tg-dirl
COPY --from=builder --chown=65532:65532 /data /data

ENV PORT=8080 \
    BOT_MODE=worker \
    STREAM_APP_ONLY=true \
    DATA_DIR=/data \
    SESSION_DIR=/data/sessions \
    GOMEMLIMIT=1450MiB
EXPOSE 8080

HEALTHCHECK --interval=30s --timeout=5s --start-period=20s --retries=3 \
    CMD ["/app/tg-dirl", "--healthcheck"]

ENTRYPOINT ["/app/tg-dirl"]
