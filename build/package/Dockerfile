# syntax=docker/dockerfile:1
FROM node:24.22.1-bookworm-slim AS web
WORKDIR /src/frontend
RUN npm install -g pnpm@12.16.1
COPY frontend/package.json frontend/pnpm-lock.yaml frontend/pnpm-workspace.yaml ./
RUN pnpm install --frozen-lockfile
COPY frontend/ ./
COPY README.md AGENTS.md /src/
COPY docs/ /src/docs/
COPY configs/config.example.yaml /src/configs/config.example.yaml
COPY examples/prometheus.yml examples/myapp.service /src/examples/
COPY scripts/check-docs.mjs /src/scripts/check-docs.mjs
RUN pnpm run build

FROM golang:1.27-bookworm AS go
ARG VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /src/web/app ./web/app
RUN CGO_ENABLED=1 go build -trimpath -ldflags="-s -w -X gitea-builder/internal/buildinfo.version=${VERSION}" -o /out/server ./cmd/server && \
    CGO_ENABLED=1 go build -trimpath -ldflags='-s -w' -o /out/acli ./cmd/acli

FROM gcr.io/distroless/base-debian12:latest
WORKDIR /app
COPY --from=go /out/server /app/server
COPY --from=go /out/acli /app/acli
COPY configs/config.example.yaml /app/config.yaml
EXPOSE 8080
ENTRYPOINT ["/app/server"]
CMD ["--config=/app/config.yaml"]
