# Окружение и интеграции

## Окружение и команды

Версию Go бери из `go.mod` (сейчас 1.27). Нужны C-компилятор для SQLite/CGO,
Node.js 24.15+, pnpm; для контейнерных проверок — Docker.
Все цели Makefile делегируют выполнение в `go run -tags tools make.go <команда>`;
запускай их из корня репозитория. Скрипт поддерживает те же команды без Make,
без аргументов выполняет `build`; `all` — его синоним.
`GO`, `PNPM`, `VERSION`, `BUILDER_IMAGE` можно переопределить через Make или окружение.

- `make init` — создать локальные настройки и секреты средствами Go, не перезаписывая существующие файлы.
  Перед локальным запуском загрузи `.env` в окружение.
  Установка `bin/server` как systemd-службы с `EnvironmentFile` описана в `docs/installation.md`.
- `make builder-image` — вручную собрать образ инструментов; `BUILDER_IMAGE` задаёт тег.
  Тег по умолчанию — `gitea-builder:2026-12-15.1`; он согласован с конфигурацией, Compose и Docker-тестами.
- `make build` — установить frontend-зависимости по lock-файлу, собрать SPA и `bin/{server,gb}`
  для Linux с текущей архитектурой и CGO через `go run -tags tools make.go build`.
  Прямой вызов скрипта также устанавливает frontend-зависимости и собирает SPA.
  Флаги `-s` / `--static` включают статическую линковку.
  Версия сервера встраивается из `git describe --tags --long --always --dirty`;
  `make docker` передаёт её через build argument `VERSION`. `bin/server --version`
  выводит её без запуска зависимостей; версия также есть в стартовом логе и
  авторизованном `GET /api/version`, откуда её получает нижний блок боковой панели UI.
  Общий источник версии — `internal/buildinfo`; без метаданных используется `dev`.
- `make clean` — удалить весь `bin` через `go run -tags tools make.go clean` на любой ОС.
- `make run` — запустить бэкенд через `go run ./cmd/server` без автоперезапуска; `pnpm --dir frontend dev` — Vite для интерфейса.
- `make test` — тесты make.go с `-tags tools -race`, затем Go-тесты приложения с race detector,
  отчёт `coverage.out` и проверка средствами Go порога 70% для queue, builder, deployer.
- `make test-web` — Vitest.
- `pnpm --dir frontend type-check` — проверка приложения, конфигураций, Vitest и Playwright
  через отдельные TypeScript projects; включает `noUncheckedIndexedAccess` для приложения.
- `pnpm --dir frontend lint` — документация, Oxlint, ESLint и Prettier без записи;
  `lint:fix` явно исправляет код, `format` форматирует frontend.
- `make check-docs` — оглавление справки, локальные ссылки и якоря; входит в frontend build/lint.
- `make test-e2e` — Go-интеграционные тесты и Playwright. Заранее установи браузер:
  `pnpm --dir frontend exec playwright install chromium`.
  Браузерные сценарии импортируют `test`/`expect` из `frontend/tests/fixtures.ts` для
  раздельного учёта IP в лимитах входа. Playwright включает локальный получатель
  уведомлений; только изолированный тестовый сервер доверяет loopback-прокси.
- `go test -tags=e2e -run '^TestBuildToolchainDocker$' -v -timeout=10m ./internal/builder` —
  проверка предустановленных Go/CGO, `go install`, Node.js и pnpm в Docker от root и произвольного UID;
  сначала выполните `make builder-image`. `BUILDER_IMAGE` выбирает проверяемый образ.
- `go test -tags=e2e -run '^TestPersistentDependencyCacheDocker$' -v -timeout=6m ./internal/builder` —
  первая установка Go/npm/pnpm из локального тестового registry и повтор без сети;
  нужен готовый образ билдера и локальный Linux Docker с host network.
- `TEST_POSTGRES_DSN=... go test -tags=e2e -run '^TestBuildCachePostgresUpgradeDown$' -v ./internal/migrations` —
  проверка up/down реестра кэшей; DSN должен указывать на отдельную тестовую БД.
- `TEST_POSTGRES_DSN=... go test -tags=e2e -run '^TestZitadelAccountsPostgresUpgradeDown$' -v ./internal/migrations` —
  проверка up/down реестра отключённых идентичностей и блокировки пользователей; нужна отдельная тестовая БД.
- `TEST_POSTGRES_DSN=... go test -tags=e2e -run '^TestBuiltinRolesPostgresUpgradeDown$' -v ./internal/migrations` —
  проверка up/down встроенных ролей и переноса прежних разрешений; нужна отдельная тестовая БД.
- `TEST_POSTGRES_DSN=... go test -tags=e2e -run '^TestGitBuildCredentialsPostgresUpgradeDown$' -v ./internal/migrations` —
  проверка up/down разрешения Git-авторизации в сборке с сохранением credentials; нужна отдельная тестовая БД.
- `TEST_POSTGRES_DSN=... go test -tags=e2e -run '^TestRemoveUpdatePublicationPostgresUpgradeDown$' -v ./internal/migrations` —
  проверка up/down удаления таблиц публикации обновлений; нужна отдельная тестовая БД.
- `make fmt` — форматирование Go, включая E2E-пакет.
- `make lint` — golangci-lint v2, ESLint и проверка Prettier.
- `docker compose up --build -d` — собрать и запустить приложение с PostgreSQL.

После изменения frontend-исходников пересобери SPA перед сборкой Go-бинарников.

## Миграции и безопасность

- Добавляй согласованные нумерованные пары `up`/`down` для SQLite и PostgreSQL.
  Не переписывай уже применённые миграции; сохраняй существующие данные.
- Права проверяются на сервере. Ограничения интерфейса не заменяют авторизацию API.
- Сохраняй AES-GCM для секретов, проверку SSH host key и защиту от подмены путей артефактов.
- Не включай в коммиты `.env`, ключи, базы данных, логи, бинарники и результаты сборки.
- Не раскрывай пароли, токены, приватные ключи и расшифрованные секреты в API,
  ошибках, логах, документации и тестовых артефактах.

## Frontend и внешние контракты

- CLI `gb project add --deploy-targets='<JSON-массив>'` создаёт SSH-план из целей каталога.
  Прежние `--deploy-host`, `--deploy-user`, `--deploy-path`, `--service` удалены.

- Используй pnpm и существующий `frontend/pnpm-lock.yaml`; меняй зависимости и lockfile согласованно только по задаче.
  Версии и допустимый диапазон Node бери из `frontend/package.json`, инструменты контейнерных сборок — из Dockerfile билдера.
- Переменные `VITE_` доступны браузеру. Не помещай в них секреты; не копируй значения локального окружения в инструкции, фикстуры и логи.
  Адрес dev backend и базовый API задаются конфигурацией Vite, а не новыми адресами внутри компонентов.
- При диагностике окружения учитывай режим Vite, все применимые `.env*` и переменные процесса;
  не делай вывод об итоговом значении по одному файлу. Обработку значений сверяй с `frontend/vite.config.ts`.
  После изменения переменных окружения перезапускай dev-сервер, чтобы он применил новые значения.
- Сохраняй общий клиент `frontend/src/api.ts`: Bearer-токен, cookie credentials, объединение параллельных refresh,
  однократный повтор после 401 и переход на вход при отказе обновления. Изменения согласуй с auth-store и роутером.
- Для ошибок API используй существующий формат и `errorText`. Не вводи формат ответа или клиент из другого проекта.
- Сохраняй контракт WebSocket событий сборок, авторизацию, переподключение и освобождение ресурсов.
  Не добавляй токены и URL с секретами в логи или тестовые артефакты.
- В маршрутах сохраняй параметры, ленивую загрузку и серверные ограничения ролей. Интерфейс не заменяет проверку доступа в API.
- Недоверенный HTML не выводи без соответствующей очистки. Для Markdown справки сохраняй отключение HTML/изображений и ограничение ссылок;
  для логов изучай существующую обработку, не считай преобразование ANSI или Markdown защитой само по себе.
- `frontend/auto-imports.d.ts` и `frontend/components.d.ts` генерируются плагинами Vite; не редактируй их вручную.
  После генерации проверяй связь diff с задачей. Не редактируй вручную `web/app`, coverage и кэши.

Подробные ограничения релизов, пользователей, интеграций и блокировок перечислены в [карте проекта](structure.md).
Выбор обязательных проверок — в [тестировании](testing.md).

Персональная почта использует `notifications.smtp`; старые каналы `type: email` и
списки `to` отклоняются при загрузке конфигурации. Не переносите адреса автоматически.
Подробности подтверждения адреса, правил и обновления — в [справке](../../docs/notifications.md).
