.PHONY: build build-web test test-e2e test-web lint migrate run docker init fmt check-docs builder-image

GO ?= go
PNPM ?= pnpm
VERSION := $(shell git describe --tags --long --always --dirty 2>/dev/null || echo dev)
BUILDER_IMAGE ?= gitea-builder:2026-10-28.1

build: build-web
	mkdir -p bin
	CGO_ENABLED=1 $(GO) build -trimpath -ldflags="-X gitea-builder/internal/buildinfo.version=$(VERSION)" -o bin/server ./cmd/server
	CGO_ENABLED=1 $(GO) build -trimpath -o bin/gb ./cmd/gb

build-web:
	$(PNPM) --dir web install --frozen-lockfile
	$(PNPM) --dir web run build

test:
	$(GO) test -race -coverprofile=coverage.out ./...
	$(GO) tool cover -func=coverage.out
	python3 scripts/check-coverage.py coverage.out

check-docs:
	$(PNPM) --dir web run check:docs

test-web:
	$(PNPM) --dir web test

test-e2e:
	$(GO) test -tags=e2e -timeout=15m -v ./test/e2e
	$(PNPM) --dir web exec playwright test

lint:
	golangci-lint run
	$(PNPM) --dir web run lint

migrate:
	$(GO) run ./cmd/gb --config=config.yaml migrate up

run:
	$(GO) run github.com/air-verse/air@v1.61.7 -c .air.toml

builder-image:
	docker build -f build/builder/Dockerfile -t $(BUILDER_IMAGE) .

docker:
	docker build -f build/package/Dockerfile --build-arg VERSION="$(VERSION)" -t gitea-builder:local .

init:
	python3 scripts/init.py

all: build

clean:
	rm -rf bin

fmt:
	$(GO) fmt ./...
	GOFLAGS='-tags=e2e' $(GO) fmt ./test/e2e
