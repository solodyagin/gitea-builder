.DEFAULT_GOAL := build
TARGETS := build build-web test check-docs test-web test-e2e lint migrate run builder-image docker init all clean fmt

GO ?= go
PNPM ?= pnpm
BUILDER_IMAGE ?= gitea-builder:2026-11-26.1
export GO PNPM BUILDER_IMAGE
ifneq ($(origin VERSION),undefined)
export VERSION
endif

.PHONY: $(TARGETS)
$(TARGETS):
	@$(GO) run -tags tools make.go $@
