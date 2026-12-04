# syntax=docker/dockerfile:1

FROM golang:1.26-alpine AS builder

WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . .
ARG TARGETOS=linux
ARG TARGETARCH=amd64
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build \
    -trimpath \
    -ldflags="-s -w" \
    -o /out/tg-dirl ./cmd/bot && \
    mkdir -p /data/sessions && \
    chown -R 65532:65532 /data

FROM gcr.io/distroless/static-debian12:nonroot

WORKDIR /app
COPY --from=builder /out/tg-dirl /app/tg-dirl
COPY --from=builder --chown=65532:65532 /data /data

ENV PORT=8080 \
    DATA_DIR=/data \
    SESSION_DIR=/data/sessions \
    GOMEMLIMIT=384MiB
EXPOSE 8080

HEALTHCHECK --interval=30s --timeout=5s --start-period=20s --retries=3 \
    CMD ["/app/tg-dirl", "--healthcheck"]

ENTRYPOINT ["/app/tg-dirl"]
