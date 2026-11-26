# Gitea Builder

Self-hosted CI/CD для Gitea: Go API и CLI, Docker-сборки, SSH/S3-деплой,
SQLite/PostgreSQL и интерфейс Vue 3.

## Быстрый запуск

Требуются Linux, Docker Engine, Compose 2.20+ и доступ к Docker socket.
Выполняйте команды из корня репозитория:

```sh
mkdir -p secrets
docker build -f build/builder/Dockerfile -t gitea-builder:2026-11-26.1 .
docker compose up --build -d
# Получить начальный пароль admin локально, не публикуя вывод:
docker compose run --rm --no-deps --entrypoint cat secrets-init /secrets/admin_password
```

Откройте `http://localhost:8080`, пользователь `admin`.
Compose создаёт БД и секреты однократно. Не удаляйте том `generated-secrets`:
потеря `SECRET_KEY` делает сохранённые credentials нечитаемыми.
[Пошагово: первая сборка и подключение Gitea](docs/quickstart.md).

## Справка

В приложении откройте **Справка**: статьи и поиск работают без интернета,
материалы включены в сборку. Те же исходники доступны в репозитории:

- [Оглавление](docs/index.md).
- [Установка, HTTPS, обновление и резервные копии](docs/installation.md).
- [Подготовка SSH-сервера деплоя](docs/deploy-host.md).
- [Проекты, сборки, окружения и права](docs/usage.md).
- [Настройки YAML и переменные окружения](docs/configuration.md).
- [Решение проблем](docs/troubleshooting.md).
- [Локальное окружение разработчика и проверки](docs/development.md).
- [Подробный справочник, CLI, S3 и Zitadel](docs/handbook.md).

## Разработка

Версию Go берите из `go.mod` (сейчас 1.27). Нужны C-компилятор для SQLite/CGO,
Node.js 24.15+, pnpm 11.25+ и Docker для контейнерных проверок.

```sh
make init
set -a
. ./.env
set +a
make build
make run
# Во втором терминале:
pnpm --dir frontend dev
```

Проверки: `make test`, `make test-web`, `make check-docs`, `make lint`, `make test-e2e`.
[Требования и описание проверок](docs/development.md).
Карта проекта и правила изменений — в [AGENTS.md](AGENTS.md).
