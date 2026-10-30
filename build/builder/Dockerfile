# syntax=docker/dockerfile:1
# Версии меняются вручную вместе с тегом образа в конфигурации.
FROM golang:1.27.3-bookworm AS go
FROM node:24.22.1-bookworm-slim
RUN apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
    git make build-essential ca-certificates bash curl xz-utils && \
    rm -rf /var/lib/apt/lists/*
COPY --from=go /usr/local/go /usr/local/go
# Глобальные утилиты хранятся в образе, вне перекрываемого томом /go.
RUN npm install -g pnpm@12.16.1 && npm cache clean --force && \
    mkdir -p /go/bin /src /artifacts && chmod 1777 /go /go/bin /src /artifacts
ENV PATH="/go/bin:/usr/local/go/bin:${PATH}" \
    GOTOOLCHAIN=local \
    PNPM_CONFIG_STORE_DIR=/go/cache/pnpm \
    PNPM_CONFIG_PM_ON_FAIL=error
WORKDIR /src
