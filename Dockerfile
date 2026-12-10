# Pure Go multi-stage build for MCP directory introspection & execution (Glama / HOL Registry)
FROM golang:1.26-alpine AS builder

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -ldflags="-s -w" -o /out/agy-dart ./cmd/agy-dart

FROM alpine:3.21

RUN addgroup -S agy && adduser -S -G agy agy
WORKDIR /app

COPY --from=builder --chown=agy:agy /out/agy-dart /app/agy-dart
COPY --chown=agy:agy plugin.json mcp_config.json LICENSE SECURITY.md THIRD_PARTY_NOTICES.md ./

RUN mkdir -p /workspace && chown agy:agy /workspace

ENV HOME=/tmp \
    ANTIGRAVITY_WORKSPACE_ROOT=/workspace \
    AGY_DART_CONFIG_PATH=/tmp/agy-dart-config.json \
    AGY_DART_DB_PATH=/tmp/agy-dart-context.db \
    AGY_DART_SCHEMA_PROFILE=full

USER agy
WORKDIR /workspace

ENTRYPOINT ["/app/agy-dart", "mcp", "unified", "--sandbox-tmp"]
