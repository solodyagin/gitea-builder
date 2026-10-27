package builder

// goToolchainStage предоставляет закреплённую версию Go для архитектуры Docker-хоста.
const goToolchainStage = "FROM golang:1.27.3-bookworm AS builder_go_toolchain\n"

// toolImageSetup устанавливает Go, системные инструменты и nvm без Node.js.
const toolImageSetup = `RUN apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends git make gcc build-essential ca-certificates bash curl xz-utils && rm -rf /var/lib/apt/lists/*
RUN git clone --depth 1 --branch v0.40.8 https://github.com/nvm-sh/nvm.git /opt/builder-nvm && rm -rf /opt/builder-nvm/.git && chmod -R a+rX /opt/builder-nvm && mkdir -m 1777 /opt/nvm /go
COPY --from=builder_go_toolchain /usr/local/go /usr/local/go
ENV PATH="/go/bin:/usr/local/go/bin:${PATH}"
`

// nodeBuildCommand загружает nvm в shell сборки; версии Node.js и npm-пакеты остаются в tmpfs задания.
func nodeBuildCommand(command string) string {
	return `cp /opt/builder-nvm/nvm.sh /opt/builder-nvm/nvm-exec "$NVM_DIR/"
. "$NVM_DIR/nvm.sh" --no-use
` + command
}
