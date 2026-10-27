# Установка и эксплуатация

Этот раздел предназначен администратору сервера Gitea Builder.
Для первого запуска используйте [быстрый сценарий](quickstart.md).
Сервер деплоя готовится [отдельно](deploy-host.md).

## Требования сервера

Нужны Linux и Docker Engine с совместимым API; для установки через Compose — Compose 2.20+.
Сервер Gitea Builder должен иметь доступ к Gitea, Docker, SSH-целям или S3 и достаточное
место для образов, артефактов и логов. Базовый рабочий контейнер ограничен 2 GiB RAM
и до 2 CPU; учитывайте число параллельных сборок и потребности ОС/БД.

Docker socket предоставляет процессу сервера широкие права на хост. Используйте
доверенные репозитории; для недоверенного кода требуется отдельная изоляция runner.
Запускайте один экземпляр Gitea Builder на одну БД: несколько scheduler-реплик не поддерживаются.

## Установка через Compose

Из корня репозитория выполните команды [первого запуска](quickstart.md).
Compose использует PostgreSQL; порт БД наружу не опубликован. Постоянные данные:

| Том или каталог     | Содержимое                                                            |
| ------------------- | --------------------------------------------------------------------- |
| `pg-data`           | PostgreSQL: проекты, пользователи, история, зашифрованные credentials |
| `generated-secrets` | Ключ AES-GCM, JWT и начальные пароли                                  |
| `builder-data`      | Артефакты, логи и данные восстановления                               |
| `./secrets`         | Настроенные вручную SSH-ключи и `known_hosts`                         |

Имена реальных Docker volumes включают префикс Compose-проекта. Не меняйте его
при обновлении без явного переноса томов.

## Конфигурация и HTTPS

Образ содержит пример `config.yaml`. Чтобы использовать свой конфиг, подготовьте
его по [примеру настроек](configuration.md), смонтируйте в `/app/config.yaml`
через дополнительный Compose-файл и передавайте этот файл при каждом запуске.
Не заменяйте сгенерированные секреты: Compose уже передаёт их через `_FILE`.
Изменения конфига применяются после перезапуска процесса.

Поставьте перед приложением HTTPS reverse proxy и включите `server.secure_cookie`.
Прокси должен поддерживать WebSocket и длительные SSE-соединения без буферизации,
а его access log — исключать query string: там могут передаваться access-токены.
Для frontend на другом origin настройте точный список `server.cors_origins`.
Ограничьте прямой доступ к порту приложения средствами сети.

Для определения IP пользователя укажите адреса, с которых nginx подключается
к приложению, в `server.trusted_proxies`. Для nginx на том же хосте с подключением
через loopback:

```yaml
server:
  trusted_proxies: ["127.0.0.1", "::1"]
```

В соответствующем `location` nginx передавайте IP клиента:

```nginx
proxy_set_header X-Real-IP $remote_addr;
proxy_set_header X-Forwarded-For $remote_addr;
```

Этот пример рассчитан на один nginx перед приложением. При нескольких прокси
настройте передачу цепочки `X-Forwarded-For` на каждом узле; приложение проверяет
её справа налево до первого недоверенного адреса. `X-Forwarded-For` имеет приоритет
перед `X-Real-IP`. Для контейнерного или удалённого nginx укажите фактический IP
или узкую CIDR-подсеть прокси. Не задавайте доверие ко всему интернету:
это позволит подменять IP в журналах и обходить ограничения запросов.
Пустой список (по умолчанию) отключает доверие к заголовкам; некорректный IP
или CIDR останавливает запуск с ошибкой конфигурации. После изменения перезапустите приложение.

Проверьте вход, страницу сборки и обновление логов через публичный HTTPS-адрес.
`/healthz` проверяет процесс, `/readyz` — также БД и Docker.

## Запуск без Compose

Для сборки из исходников нужны Go версии из `go.mod` (сейчас 1.27), C-компилятор
для SQLite/CGO, Node.js 22+, pnpm 11.25+ и Docker.
На Debian/Ubuntu нужны также `build-essential`, `git`, `ca-certificates`.

```sh
make init
set -a
. ./.env
set +a
make build
./bin/server --config=config.yaml
```

`make init` сохраняет существующие файлы. Сервер сам по себе не читает `.env`.
Команды запускайте из каталога с конфигом; относительные пути считаются от текущего
рабочего каталога. Для постоянного запуска настройте службу, рабочий каталог,
переменные/secret-файлы и время на штатное завершение не менее 80 секунд.
Frontend встроен в бинарник, Node.js при его работе не требуется.

### Установка службы systemd

Пример ниже рассчитан на системную службу Debian/Ubuntu, стандартный Docker socket
и новую установку в `/opt/builder`. Сначала выполните `make init` и `make build`
из корня репозитория. Если сервер уже запущен вручную с той же БД, остановите его
перед запуском службы.

Создайте отдельного системного пользователя и установите файлы из корня репозитория:

```sh
sudo useradd --system --user-group --home-dir /opt/builder --no-create-home --shell /usr/sbin/nologin builder
sudo usermod --append --groups docker builder
sudo install -d -o root -g builder -m 0750 /opt/builder /opt/builder/bin
sudo install -m 0755 bin/server /opt/builder/bin/server
sudo install -o root -g builder -m 0640 config.yaml /opt/builder/config.yaml
sudo install -o root -g root -m 0600 .env /opt/builder/.env
sudo install -d -o builder -g builder -m 0700 /opt/builder/data /opt/builder/secrets
```

Группа `docker` должна существовать после установки Docker Engine; она даёт службе
доступ к `/var/run/docker.sock`. Для другого Docker endpoint настройте
`builder.docker_host` и соответствующие права доступа.
Команды копирования конфига и `.env` предназначены для первой установки:
при обновлении сохраняйте действующие настройки и секреты.

Отредактируйте `/opt/builder/config.yaml` перед запуском. Если используете
SSH-ключ и `known_hosts` из файлов, разместите их в `/opt/builder/secrets`
по путям из конфига и разрешите пользователю `builder` их чтение.
Пользователь `builder` запускает сам Gitea Builder; пользователь `deploy` из
[подготовки сервера деплоя](deploy-host.md) находится на целевом сервере.

Создайте `/etc/systemd/system/gitea-builder.service`:

```ini
[Unit]
Description=Gitea Builder server
Wants=network-online.target
Requires=docker.service
After=network-online.target docker.service

[Service]
Type=simple
User=builder
Group=builder
WorkingDirectory=/opt/builder
EnvironmentFile=/opt/builder/.env
ExecStart=/opt/builder/bin/server --config=/opt/builder/config.yaml
Restart=on-failure
RestartSec=5s
TimeoutStopSec=90s
UMask=0077

[Install]
WantedBy=multi-user.target
```

`EnvironmentFile` явно загружает переменные из `.env` перед запуском процесса:
systemd и сервер не ищут этот файл автоматически. Используйте строки `ИМЯ=значение`
без `export`; файл от `make init` уже имеет подходящий формат. `JWT_SECRET`
перекрывает `server.jwt_secret` из YAML. Файл с правами `0600`, принадлежащий root,
читает системный менеджер systemd, поэтому пользователю `builder` доступ к нему не нужен.

`WorkingDirectory` задаёт базу относительных путей: при стандартных настройках
SQLite создаётся в `/opt/builder/data/builder.db`, логи шагов — в `data/logs`,
артефакты — в `data/artifacts`. База и миграции создаются при запуске, каталоги
логов и артефактов — по мере выполнения сборок. Исходники сборок находятся в Docker
volumes; каталог `builder.workdir` не используется. Логи процесса поступают в journal.

Включите автозапуск и запустите службу:

```sh
sudo systemctl daemon-reload
sudo systemctl enable --now gitea-builder.service
sudo systemctl status gitea-builder.service --no-pager
sudo journalctl -u gitea-builder.service -f
```

Для выхода из просмотра журнала нажмите `Ctrl+C`. При стандартном порте проверьте
готовность приложения командой `curl --fail http://127.0.0.1:8080/readyz`, затем
вход и тестовую сборку через интерфейс.

После изменения `.env` или `config.yaml` выполните
`sudo systemctl restart gitea-builder.service`. После изменения unit-файла сначала
выполните `sudo systemctl daemon-reload`, затем перезапустите службу.
Для остановки используйте `sudo systemctl stop gitea-builder.service`:
`TimeoutStopSec=90s` оставляет время на штатное завершение очереди и HTTP-сервера.

## Обновление

1. Запишите текущую ревизию/образ и сделайте согласованную резервную копию.
2. Получите проверенную версию исходников или образа.
3. Для Compose выполните `docker compose up --build -d` с теми же Compose-файлами
   и именем проекта. Для systemd соберите новую версию через `make build`, остановите
   службу, замените `/opt/builder/bin/server` командой
   `sudo install -m 0755 bin/server /opt/builder/bin/server` и запустите службу.
   Сохраняйте прежние `.env`, конфиг и `data`.
4. Проверьте `docker compose ps` или `systemctl status gitea-builder.service`,
   `/readyz`, вход и тестовую сборку.

Миграции применяются автоматически при старте. Возврат старого бинарника не
отменяет миграции; совместимость схемы проверяйте до отката версии.

## Резервная копия и восстановление

Выберите окно обслуживания и остановите приём сборок. Штатно остановите сервер,
дождитесь завершения процесса. Сохраните согласованно БД, `generated-secrets`,
`builder-data`, каталог SSH-секретов, конфиг и Compose overrides.
Для PostgreSQL используйте логическую копию `pg_dump` либо согласованную копию
остановленного тома. Для SQLite копируйте закрытую БД вместе с оставшимися WAL/SHM
файлами; не копируйте один активный `.db` во время записи.

Храните копию с ограниченным доступом: она содержит секреты. Потеря `SECRET_KEY`
делает сохранённые credentials нечитаемыми. При восстановлении сначала верните
данные и прежние секреты, затем запустите совместимую версию сервера. Проверьте
вход, доступность сохранённых артефактов и деплой на тестовую цель.
Репетируйте восстановление в отдельном окружении.

## Наблюдение и очистка

Настройте [Prometheus](metrics.md), контролируйте очередь и свободное место.
В **Настройки → Хранение и место на диске** сначала выполните предпросмотр очистки.
[Политика хранения](storage.md) защищает текущие, закреплённые и используемые откатами
артефакты; история БД не очищается. Автоочистка по умолчанию выключена.
