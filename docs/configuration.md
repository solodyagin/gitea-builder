# Настройки сервера

Настройки процесса читаются из `config.yaml` при запуске. Рабочий каталог важен:
от него считаются относительные пути. Изменения YAML и окружения требуют
перезапуска. Настройки проектов и назначений меняются в интерфейсе отдельно.

Полный [пример config.yaml](../configs/config.example.yaml) можно открыть или
скачать из справки. Секреты в него не записывайте.

## YAML

| Параметр                                              | Значение по умолчанию         | Назначение                                                                                                                                                 |
| ----------------------------------------------------- | ----------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `server.host`, `server.port`                          | `0.0.0.0`, `8080`             | Адрес HTTP-сервера                                                                                                                                         |
| `server.cors_origins`                                 | не задан                      | Разрешённые origins; в примере есть `http://localhost:5173`                                                                                                |
| `server.secure_cookie`                                | `false`                       | Включить за HTTPS-прокси                                                                                                                                   |
| `server.trusted_proxies`                              | `[]`                          | IP-адреса и CIDR-подсети доверенных прокси; только от них принимаются `X-Forwarded-For` и `X-Real-IP`. Пример для локального nginx: `["127.0.0.1", "::1"]` |
| `server.access_token_ttl`, `server.refresh_token_ttl` | `15m`, `168h`                 | Время жизни токенов                                                                                                                                        |
| `database.driver`, `database.dsn`                     | `sqlite`, `./data/builder.db` | БД; Compose переопределяет на PostgreSQL                                                                                                                   |
| `queue.max_concurrent`                                | `2`                           | Число worker, от 1 до 32                                                                                                                                   |
| `queue.task_timeout`                                  | `30m`                         | Тайм-аут задания, должен быть положительным                                                                                                                |
| `queue.dedupe_strategy`                               | `replace`                     | `replace`, `skip` или `parallel`                                                                                                                           |
| `builder.docker_host`                                 | `unix:///var/run/docker.sock` | Docker API                                                                                                                                                 |
| `builder.network`                                     | не задан                      | Сеть контейнеров клонирования и сборки                                                                                                                     |
| `builder.image`                                       | `gitea-builder:2026-10-30.1`  | Готовый локальный образ инструментов; обновляется вручную, `BUILDER_IMAGE` имеет приоритет                                                                 |
| `builder.container_user`                              | `root`                        | Пользователь контейнера, допустим UID:GID                                                                                                                  |
| `builder.enable_cache`                                | `true`                        | Постоянный кэш Go/npm/pnpm отдельно для каждого проекта                                                                                                    |
| `builder.cache.max_bytes`                             | `10737418240`                 | Мягкий общий бюджет кэшей; `0` отключает ограничение объёма                                                                                                |
| `builder.cache.idle_ttl`                              | `720h`                        | Удаление неиспользуемых кэшей после простоя                                                                                                                |
| `builder.cache.cleanup_interval`                      | `1h`                          | Интервал обслуживания кэшей через Docker API                                                                                                               |
| `builder.artifacts_dir`                               | `./data/artifacts`            | Сохранённые артефакты                                                                                                                                      |
| `builder.workdir`                                     | `./data/builds`               | Поле совместимости; исходники в Docker volumes                                                                                                             |
| `deployer.ssh_key_path`, `deployer.known_hosts_path`  | не заданы                     | В примере `./secrets/deploy_key`, `./secrets/known_hosts`                                                                                                  |
| `deployer.strict_host_key`                            | `true`                        | Проверка подлинности SSH; для каталога назначений обязательна                                                                                              |
| `deployer.transport`                                  | `scp`                         | `scp` или `sftp`                                                                                                                                           |
| `deployer.rsync`                                      | `false`                       | Поле совместимости, внешний rsync не запускается                                                                                                           |
| `logging.level`, `logging.format`, `logging.dir`      | `info`, `json`, `./data/logs` | Журналы процесса и шагов                                                                                                                                   |
| `webhook.dedupe_window`                               | нулевое                       | Поле совместимости; дедупликация SHA действует по всей истории                                                                                             |

`replace` отменяет старые pending той же ветки, `skip` использует существующую
pending, `parallel` сохраняет разные коммиты. Один проект выполняется последовательно
при любой стратегии. Повтор одинакового SHA требует явного retry.

Дополнительные секции имеют отдельные руководства:

- `retention` — [очистка и дисковое пространство](storage.md).
- `gitea` — [статусы commit](gitea-statuses.md).
- `notifications` — [SMTP и подписанные webhook](notifications.md).
- `zitadel` — [Device Flow, автосоздание и карта ролей](zitadel.md); при включении обязательна непустая `role_mapping`.

## Переменные окружения и секреты

| Переменная                                                         | Назначение                                                                        |
| ------------------------------------------------------------------ | --------------------------------------------------------------------------------- |
| `SECRET_KEY` / `SECRET_KEY_FILE`                                   | Обязательный ключ AES-GCM: 64 hex-символа, 32 байта                               |
| `JWT_SECRET` / `JWT_SECRET_FILE`                                   | Секрет JWT, минимум 32 символа; env переопределяет YAML                           |
| `ADMIN_PASSWORD` / `ADMIN_PASSWORD_FILE`                           | Начальный пароль admin, минимум 12 символов; не меняет существующего пользователя |
| `DATABASE_DRIVER`, `DATABASE_DSN`                                  | Переопределяют параметры БД                                                       |
| `DATABASE_PASSWORD_FILE`                                           | Дописывает пароль в PostgreSQL DSN формата key/value; не задавайте его дважды     |
| `BUILDER_IMAGE`                                                    | Переопределяет готовый локальный образ билдера                                    |
| `BUILDER_NETWORK`                                                  | Переопределяет сеть рабочих контейнеров                                           |
| `GITEA_TOKEN` / `GITEA_TOKEN_FILE`                                 | Отдельный токен исходящих статусов Gitea                                          |
| Имя из `notifications.smtp.password_env` и его вариант `_FILE`     | Пароль SMTP; AUTH разрешён только с TLS                                           |
| Имя из `notifications.channels[].secret_env` и его вариант `_FILE` | HMAC-ключ webhook-канала                                                          |

Для пар env/`_FILE` непустая переменная имеет приоритет. Файлы должны читаться
пользователем процесса. Compose генерирует основные секреты один раз; для локального
запуска используйте `make init`, затем явно загрузите `.env` в окружение.
`POSTGRES_PASSWORD` из локального `.env.example` не заменяет конфигурацию DSN
сервера; в штатном Compose пароль PostgreSQL берётся из `generated-secrets`.

Не меняйте `SECRET_KEY` без плана миграции credentials. Не вставляйте секреты
в команды для обращения в поддержку и не публикуйте конфиг с реальными значениями.
Инструкции эксплуатации и восстановления: [установка](installation.md).
