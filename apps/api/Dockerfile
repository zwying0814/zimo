FROM --platform=$BUILDPLATFORM node:24-alpine AS web-builder

WORKDIR /src

RUN corepack enable
COPY package.json pnpm-lock.yaml pnpm-workspace.yaml ./
COPY apps/web/package.json ./apps/web/package.json
RUN pnpm install --frozen-lockfile
COPY apps/web ./apps/web
RUN pnpm --filter @zimo/web build

FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS builder

ARG TARGETOS
ARG TARGETARCH

WORKDIR /src

COPY apps/api/go.mod apps/api/go.sum ./
RUN go mod download
COPY apps/api/cmd ./cmd
COPY apps/api/internal ./internal
COPY --from=web-builder /src/apps/web/dist ./web

RUN mkdir -p /out/models /out/web \
    && cp -R ./web/. /out/web/ \
    && CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
       go build -trimpath -ldflags="-s -w" -o /out/zimo ./cmd/zimo

FROM scratch

WORKDIR /app

COPY --from=builder --chown=65532:65532 /out/zimo /app/zimo
COPY --from=builder --chown=65532:65532 /out/models /app/models
COPY --from=builder --chown=65532:65532 /out/web /app/web

ENV ZIMO_LISTEN=0.0.0.0:8765 \
    ZIMO_MODELS_DIR=/app/models \
    ZIMO_WEB_DIR=/app/web

USER 65532:65532
EXPOSE 8765

HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
    CMD ["/app/zimo", "healthcheck", "--url", "http://127.0.0.1:8765/api/v1/languages"]

ENTRYPOINT ["/app/zimo"]
