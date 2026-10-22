# Repository Guidelines

## Project Structure & Module Organization

Follow the applicable [Standard Go Project Layout](https://github.com/golang-standards/project-layout) patterns; add directories only when needed. Update this map when moving files.

- `cmd/server` and `cmd/gb`: Go server and `gb` CLI entry points.
- `internal/`: API/auth, persistent queue, Docker builder, SSH/S3 deployer, storage, configuration, and logging. Keep authorization checks in the API and execution logic in queue/builder/deployer packages.
- `web/src`: Vue 3/TypeScript views, components, and Pinia stores. `web/dist` is embedded into Go binaries; rebuild the frontend before compiling changed UI assets.
- `internal/migrations/sqlite` and `internal/migrations/postgres`: numbered SQL migration pairs. Add matching migrations for both databases; preserve existing data.
- `test/e2e`, `web/tests`, `examples`, and `scripts`: integration fixtures, browser scenarios, sample application/service, and validation helpers.

- `build/package/Dockerfile`: container packaging; use the repository root as build context.
- `deployments/`: Compose services; root `docker-compose.yml` includes them with root-relative paths. Requires Compose 2.20+.
- `docs/`: validation results and work status. Keep `web/embed.go` beside `web/dist` for Go embedding; no public `pkg/` API is maintained.

## Build, Test, and Development Commands

Prerequisites: Go 1.23+, a C compiler for SQLite/CGO, Node.js 22+, pnpm, and Docker for container tests.

- `make init`: generate local configuration and secrets without overwriting existing files. Load `.env` before local execution.
- `make build`: build the SPA and `bin/server`/`bin/gb`.
- `make run`: run the backend with Air reload; `pnpm --dir web dev` starts Vite.
- `make test`: Go race tests and required coverage checks.
- `make test-web`: Vitest tests.
- `make test-e2e`: Docker/testcontainers integration and Playwright tests. Install Chromium with `pnpm --dir web exec playwright install chromium` first.
- `make fmt`: run `go fmt` for normal and E2E Go packages.
- `make lint`: golangci-lint v2, ESLint, and Prettier checks.
- `docker compose up --build -d`: build and start the application with PostgreSQL.

## Coding Style & Naming Conventions

Run `goimports -w -local "gitea-builder" .` and `gofumpt -w .` (tabs); use lowercase package names and descriptive exported identifiers. Follow existing Vue composition API patterns, two-space indentation, and PascalCase component filenames. Prettier specifies single quotes, no semicolons, and a 100-column print width. Use snake_case JSON fields consistently across API and frontend types.

## Testing Guidelines

Use Go `*_test.go` files alongside packages, Vitest `*.test.ts` alongside frontend code, and Playwright `*.spec.ts` under `web/tests`. Maintain at least 70% coverage in queue, builder, and deployer. Test permission boundaries, migration compatibility, cancellation races, and secret handling when affected. Use isolated databases and fixtures rather than production data.

## Commit & Pull Request Guidelines

Existing commit subjects are numeric (`1`, `2`, `3`); no descriptive convention is established. Prefer concise imperative subjects describing the change. PRs should explain behavior, reference relevant issues, list validation performed, document migrations, and include screenshots for UI changes.

## Security & Configuration

Never commit `.env`, private keys, databases, or generated artifacts. Preserve AES-GCM encryption, server-side authorization, and SSH host-key verification. Do not expose credentials in API responses or logs.
