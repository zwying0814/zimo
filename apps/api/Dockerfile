FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS builder

ARG TARGETOS
ARG TARGETARCH

WORKDIR /src

COPY apps/api/go.mod apps/api/go.sum ./
RUN go mod download
COPY apps/api/cmd ./cmd
COPY apps/api/internal ./internal

RUN mkdir -p /out/models \
    && CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
       go build -trimpath -ldflags="-s -w" -o /out/zimo ./cmd/zimo

FROM scratch

WORKDIR /app

COPY --from=builder --chown=65532:65532 /out/zimo /app/zimo
COPY --from=builder --chown=65532:65532 /out/models /app/models

ENV ZIMO_LISTEN=0.0.0.0:8765 \
    ZIMO_MODELS_DIR=/app/models

USER 65532:65532
EXPOSE 8765

HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
    CMD ["/app/zimo", "healthcheck", "--url", "http://127.0.0.1:8765/api/v1/languages"]

ENTRYPOINT ["/app/zimo"]
