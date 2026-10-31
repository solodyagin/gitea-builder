.DEFAULT_GOAL := build
.PHONY: build build-web test check-docs test-web test-e2e lint migrate run builder-image docker init all clean fmt

GO ?= go
PNPM ?= pnpm
BUILDER_IMAGE ?= gitea-builder:2026-10-30.1
export GO PNPM BUILDER_IMAGE
ifneq ($(origin VERSION),undefined)
export VERSION
endif

build:
	@$(GO) run -tags tools make.go build

build-web:
	@$(GO) run -tags tools make.go build-web

test:
	@$(GO) run -tags tools make.go test

check-docs:
	@$(GO) run -tags tools make.go check-docs

test-web:
	@$(GO) run -tags tools make.go test-web

test-e2e:
	@$(GO) run -tags tools make.go test-e2e

lint:
	@$(GO) run -tags tools make.go lint

migrate:
	@$(GO) run -tags tools make.go migrate

run:
	@$(GO) run -tags tools make.go run

builder-image:
	@$(GO) run -tags tools make.go builder-image

docker:
	@$(GO) run -tags tools make.go docker

init:
	@$(GO) run -tags tools make.go init

all:
	@$(GO) run -tags tools make.go all

clean:
	@$(GO) run -tags tools make.go clean

fmt:
	@$(GO) run -tags tools make.go fmt
