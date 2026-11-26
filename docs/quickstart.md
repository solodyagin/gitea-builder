# Первый запуск и первая сборка

Цель — запустить Gitea Builder и получить артефакт из репозитория Gitea.
Нужны Linux, Git, Docker Engine, Docker Compose 2.20+ и доступ к Docker socket.
Команды выполняются из корня клонированного репозитория Gitea Builder.

## Запустите сервер

Проверьте Docker: команда должна показать Client и Server без ошибки доступа.

```sh
docker version
docker compose version
mkdir -p secrets
docker build -f build/builder/Dockerfile -t gitea-builder:2026-11-26.1 .
docker compose up --build -d
docker compose ps
curl -fsS http://localhost:8080/readyz
```

Откройте `http://localhost:8080`. Пользователь — `admin`. Получите начальный пароль
локально; не отправляйте вывод команды в обращения поддержки или журналы CI.

```sh
docker compose run --rm --no-deps --entrypoint cat secrets-init /secrets/admin_password
```

Compose автоматически создаёт PostgreSQL и секреты в постоянных томах. Повторный
запуск сохраняет их. `docker compose down -v` удаляет данные и для обновления не нужен.

## Подключите Gitea

Если своего Gitea ещё нет, запустите демонстрационный сервис:

```sh
docker compose --profile gitea up -d
```

Откройте `http://localhost:3000`, завершите настройку и создайте репозиторий.
В сети Compose сервер Gitea доступен как `gitea:3000`, Gitea Builder — как `server:8080`.
`localhost` внутри контейнера указывает на сам контейнер.

## Создайте проект

Войдите администратором, откройте **Проекты → Добавить проект** и задайте:

- Название проекта и URL репозитория. Для Gitea из этого Compose:
  `http://gitea:3000/OWNER/REPO.git`.
- Целевую ветку, например `main`.
- Секрет вебхука: нажмите **Создать**, затем используйте то же значение в Gitea.
- Команду сборки, подходящую вашему проекту, и glob артефактов.

Для первой проверки можно использовать репозиторий с таким файлом `main.c`:

```c
#include <stdio.h>
int main(void) {
    puts("Hello from Gitea Builder");
    return 0;
}
```

Команда сборки — `gcc main.c -o /artifacts/hello`, glob — `hello`.
Хост деплоя оставьте пустым: сначала проверим сборку. Сохраните проект.
Для приватного репозитория настройте отдельные [Git credentials](private-repositories.md).

## Настройте webhook

В Gitea откройте **Settings → Webhooks → Add Webhook → Gitea**:

1. URL — адрес из карточки проекта. Для этого Compose используйте
   `http://server:8080/api/webhook/PROJECT_ID`, заменив ID.
2. Метод — POST, content type — `application/json`.
3. Секрет — значение из проекта Gitea Builder.
4. Событие — **Push events**.

Сделайте новый commit и push в целевую ветку. В **Сборках** откройте задание и логи
шагов. Успешная сборка имеет статус `success`; при пустом хосте деплой отключён.
Ответ webhook `202` означает только постановку в очередь, а не успех сборки.

## Перейдите к деплою

Подготовьте [SSH-сервер](deploy-host.md), затем назначьте его проекту и повторите
сборку. Для S3, окружений и отката используйте [руководство пользователя](usage.md).
При ошибке начните с [диагностики](troubleshooting.md).
