# Prometheus-метрики

Gitea Builder отдаёт метрики в формате Prometheus на `GET /metrics` основного HTTP-сервера.
Endpoint работает без JWT, чтобы Prometheus мог опрашивать его напрямую. Если сервер
доступен из интернета, ограничьте доступ к `/metrics` в reverse proxy или сети.
Имена проектов, ID сборок, Git URL, SHA, пользователи и секреты в метки не попадают.

## Метрики приложения

| Имя                             | Тип       | Метки                       | Значение                                                                                 |
| ------------------------------- | --------- | --------------------------- | ---------------------------------------------------------------------------------------- |
| `builds_total`                  | counter   | `status`                    | Число сохранённых переходов сборок в состояние; `pending` соответствует событию `queued` |
| `build_duration_seconds`        | histogram | —                           | Время между `started_at` и `finished_at` у сборок с обоими значениями                    |
| `queue_length`                  | gauge     | —                           | Число сборок в состоянии `pending`                                                       |
| `active_workers`                | gauge     | —                           | Число сборок в состояниях `running` и `cancel_requested`                                 |
| `webhook_requests_total`        | counter   | `result`                    | Результаты обработки webhook: `accepted`, `duplicate`, `ignored`, `rejected`             |
| `http_requests_total`           | counter   | `method`, `route`, `status` | Число завершённых HTTP-запросов                                                          |
| `http_request_duration_seconds` | histogram | `method`, `route`           | Длительность HTTP-запросов в секундах                                                    |

`builds_total` содержит состояния `pending`, `running`, `success`, `failed`, `cancelled`,
`cancel_requested`. Это история переходов, а не текущее число сборок. Эти счётчики
и гистограмма сборок восстанавливаются из БД после перезапуска. Удаление истории
может уменьшить их значения. Незавершённые сборки не входят в гистограмму;
отрицательная длительность при расхождении часов учитывается как ноль.
Границы корзин: 1, 5, 10, 30, 60, 300, 600, 1800, 3600 секунд и `+Inf`.
Чтение БД для каждого scrape ограничено пятью секундами. При ошибке БД `/metrics`
возвращает HTTP 500, чтобы Prometheus выставил `up = 0`, вместо ложных нулей.
Гистограмма читает сохранённые времена сборок: стоимость опроса растёт с историей.

HTTP- и webhook-счётчики хранятся в памяти и обнуляются после перезапуска.
`route` — шаблон Gin, например `/api/builds/:id`, а не URL с ID или query string.
Неизвестные пути и SPA-ресурсы объединены в `unmatched`; нестандартные HTTP-методы —
в `OTHER`. `/metrics` исключён из HTTP-статистики. Длительность использует стандартные
корзины Prometheus Go client: от 0,005 до 10 секунд и `+Inf`.
Streaming-запросы учитываются при закрытии соединения вместе со временем потока.
Webhook-запросы, остановленные middleware до обработчика (например, HTTP 429),
учитываются в HTTP-метриках, но не в `webhook_requests_total`.

Также доступны стандартные метрики Go (`go_*`: goroutines, память, GC) и процесса
(`process_*`: CPU, память, файловые дескрипторы, время запуска; набор зависит от ОС).
Каждый экземпляр сервера имеет отдельный реестр. Если несколько серверов используют
общую БД, метрики сборок повторяются на каждом экземпляре: не суммируйте их по `instance`.

## Настройка Prometheus

Пример: [`examples/prometheus.yml`](../examples/prometheus.yml). Он подходит для
Prometheus, запущенного на том же хосте, что и сервер на порту 8080.
При запуске Prometheus в Docker-сети приложения замените target на `server:8080`.

```yaml
scrape_configs:
  - job_name: gitea-builder
    scrape_interval: 15s
    scrape_timeout: 10s
    static_configs:
      - targets: ["localhost:8080"]
```

Проверка endpoint:

```sh
curl --fail http://localhost:8080/metrics
```

## Примеры PromQL

Доля HTTP-ошибок сервера (за исключением scrape-запросов):

```promql
sum(rate(http_requests_total{job="gitea-builder",status=~"5.."}[5m]))
/
clamp_min(sum(rate(http_requests_total{job="gitea-builder"}[5m])), 1e-9)
```

95-й перцентиль длительности HTTP-запросов по маршрутам:

```promql
histogram_quantile(0.95,
  sum by (le, route) (rate(http_request_duration_seconds_bucket{job="gitea-builder"}[5m]))
)
```

Число завершившихся ошибкой сборок за час на одном экземпляре:

```promql
increase(builds_total{job="gitea-builder",instance="localhost:8080",status="failed"}[1h])
```

Для оповещений используйте `up{job="gitea-builder"} == 0` с выдержкой времени,
а также длительный рост `queue_length` при занятом пуле `active_workers`.
