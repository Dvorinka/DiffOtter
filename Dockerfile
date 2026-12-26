# syntax=docker/dockerfile:1

FROM node:22-alpine AS web-builder
RUN corepack enable
WORKDIR /src/web
COPY web/package.json web/pnpm-lock.yaml web/pnpm-workspace.yaml ./
RUN pnpm install --frozen-lockfile
COPY api/openapi.yaml /src/api/openapi.yaml
COPY web/ ./
RUN pnpm run build

FROM golang:1.27-alpine AS go-builder
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ ./cmd/
COPY internal/ ./internal/
COPY --from=web-builder /src/web/dist/ ./internal/webui/dist/
ARG VERSION=2.1.0
ARG BUILD_SHA=unknown
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w -X github.com/Dvorinka/DiffOtter/internal/cli.Version=${VERSION} -X github.com/Dvorinka/DiffOtter/internal/cli.BuildSHA=${BUILD_SHA}" -o /out/diffotter ./cmd/diffotter

FROM alpine:3.21
RUN apk add --no-cache ca-certificates git \
    && adduser -D -u 10001 diffotter \
    && mkdir -p /data \
    && chown diffotter:diffotter /data
COPY --from=go-builder /out/diffotter /usr/local/bin/diffotter
USER diffotter
EXPOSE 8080 8787
HEALTHCHECK --interval=15s --timeout=3s --start-period=5s --retries=3 \
    CMD wget -qO- http://127.0.0.1:8080/v1/readyz || exit 1
ENTRYPOINT ["diffotter"]
CMD ["api", "serve", "--demo", "--listen", "0.0.0.0:8080"]
