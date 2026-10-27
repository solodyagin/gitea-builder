package builder

// toolImageSetup устанавливает системные инструменты и закреплённую версию nvm без Node.js.
const toolImageSetup = `RUN apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends git make gcc build-essential ca-certificates bash curl xz-utils && rm -rf /var/lib/apt/lists/*
RUN git clone --depth 1 --branch v0.40.8 https://github.com/nvm-sh/nvm.git /opt/builder-nvm && rm -rf /opt/builder-nvm/.git && chmod -R a+rX /opt/builder-nvm && mkdir -m 1777 /opt/nvm
`

// nodeBuildCommand загружает nvm в shell сборки; версии Node.js и npm-пакеты остаются в tmpfs задания.
func nodeBuildCommand(command string) string {
	return `cp /opt/builder-nvm/nvm.sh /opt/builder-nvm/nvm-exec "$NVM_DIR/"
. "$NVM_DIR/nvm.sh" --no-use
` + command
}
