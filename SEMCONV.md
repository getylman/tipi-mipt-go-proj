# Semantic conventions Cloud Pricer

## Контракт OpenTelemetry

Все три сигнала создаются OpenTelemetry Go SDK и экспортируются OTLP/HTTP в
`OTEL_EXPORTER_OTLP_ENDPOINT` (Compose: `http://otel-collector:4318`).
Collector маршрутизирует трейсы в Tempo, метрики remote_write в Prometheus,
логи через нативный OTLP endpoint Loki. Scrape приложения, Promtail и
Prometheus client library не используются.

Официальные контракты:
- [HTTP spans](https://opentelemetry.io/docs/specs/semconv/http/http-spans/)
- [HTTP metrics](https://opentelemetry.io/docs/specs/semconv/http/http-metrics/)
- [Database spans](https://opentelemetry.io/docs/specs/semconv/db/database-spans/)
- [Database metrics](https://opentelemetry.io/docs/specs/semconv/db/database-metrics/)
- [PostgreSQL](https://opentelemetry.io/docs/specs/semconv/db/postgresql/)
- [Resources](https://opentelemetry.io/docs/specs/semconv/resource/)

Ресурсы: `service.name` = `ingestion|pricing`, `service.namespace` =
`cloud-pricer`, `service.version` = `1.0.0`, `service.instance.id` = hostname,
`deployment.environment.name` = `dev|prod`; SDK добавляет `telemetry.sdk.*`.
Переменные `OTEL_RESOURCE_ATTRIBUTES` поддерживаются; явные атрибуты приложения
имеют приоритет. Не применяются устаревшие `deployment.environment` и `db.system`.

HTTP инструментирован `otelhttp`, в Compose обязательно
`OTEL_SEMCONV_STABILITY_OPT_IN=http`: стабильные `http.request.method`,
`http.response.status_code`, `http.route`, `url.*`, `server.address`,
`server.port`, `network.protocol.version` по применимости. Спаны SERVER/CLIENT;
имя SERVER `METHOD /v1/route`. `http.route` — шаблон, не пользовательский URL.
W3C TraceContext/Baggage передаются клиентом Ingestion в Pricing.
Метрики `http.server.request.duration` / `http.client.request.duration`,
Histogram в секундах, стандартные границы otelhttp, включая 0.5s.
Инициализация SDK также фиксирует opt-in=http, поэтому ручной запуск
сохраняет тот же стабильный контракт.

DB: CLIENT-спаны `SELECT products`, `INSERT users`, `INSERT consumption`,
`INSERT invalid_metrics`; batch consumption: `BATCH INSERT consumption`.
Имя span равно `db.query.summary`, namespace хранится атрибутом. Атрибуты:
`db.system.name=postgresql`, `db.namespace`, `db.collection.name`,
`db.operation.name`, `db.query.summary`, `server.address`, `server.port`.
Длительность `db.client.operation.duration` в `s`, Histogram с границами
`[.001,.005,.01,.05,.1,.5,1,5,10]`. Один span/измерение на операцию репозитория;
для consumption охватывает BeginTx, все INSERT и Commit (batch).
Декодирование строк входит в длительность; batch span содержит
`db.operation.batch.size`. При ошибке PostgreSQL `error.type` и
`db.response.status_code` содержат SQLSTATE; при прочей ошибке
`error.type=database_error`,
статус span ERROR. SQL, параметры, DSN, пароли и raw_payload не экспортируются.
Миграции и SQL-пробы не включаются в бизнес-DB метрики.

## Собственные метрики (версия 1)

Префикс пространства имён `cloud_pricer`, scope `cloud-pricer/business`.
Метрики монотонные, экспорт cumulative; сброс при перезапуске обрабатывает rate/increase.

| Инструмент SDK | Тип / UCUM unit | Момент записи | Атрибуты |
|---|---|---|---|
| `cloud_pricer.requests` | Int64 Counter / `{request}` | После завершения API handler | `cloud_pricer.operation`, `cloud_pricer.outcome` |
| `cloud_pricer.items` | Int64 Counter / `{item}` | Pricing: успешный расчёт estimate или commit usage | `cloud_pricer.operation` |

`cloud_pricer.operation` — закрытый набор `usage|estimate|products` для requests;
`usage|estimate` для items. `cloud_pricer.outcome` — `success` (HTTP <400),
`rejected` (400–499), `failure` (500–599). Requests отражают локальный HTTP исход,
а не финансовую проводку. Ingestion не дублирует items; items для estimate —
рассчитанные позиции, для usage — записанные строки consumption. Денежные
суммы разных единиц/валют не суммируются в метрику выручки.

Нельзя добавлять user_id, trace_id, error.message, SQL и произвольный product_id
в labels метрик: кардинальность ограничена перечислениями и маршрутами.
Идентификаторы разрешены в структурированных логах и trace context.

Prometheus нормализует точки в `_` и добавляет суффиксы: `cloud_pricer_requests_total`,
`cloud_pricer_items_total`, `http_server_request_duration_seconds_{count,sum,bucket}`,
`db_client_operation_duration_seconds_{count,sum,bucket}`. Ресурсы становятся
labels (`service_name`, `deployment_environment_name`), атрибуты — например
`http_response_status_code`, `cloud_pricer_outcome`.

## Логи и корреляция

slog → otelslog bridge → Logs SDK → OTLP → Collector → Loki. Каждая запись
в контексте запроса содержит нативные OTLP TraceID/SpanID и строковые атрибуты
`trace_id`, `span_id`; Info request-completed гарантирует запись и для успешного
запроса, и для ошибки. Вызовы InfoContext/WarnContext/ErrorContext сохраняют контекст.
Стартовые и shutdown-сообщения связаны с отдельными INTERNAL lifecycle-спанами
`service.start` / `service.shutdown` и также имеют валидный trace_id.
Loki хранит trace_id как structured metadata, не индексирует его label.
Grafana: Logs → TraceID → Tempo; Tempo → Logs; exemplars → Tempo.

## SLI/SLO (одинаковы для каждого сервиса)

Окно: скользящие 5 минут, только завершённые `/v1/*` запросы.
`/health`, `/healthz`, `/readyz` исключены; пробы не создают бизнес-метрик.

- Availability SLI = `1 - count(HTTP >=500) / count(all)`; SLO ≥99%.
  4xx считаются доступным ответом сервиса (ошибка вызывающего).
- Latency SLI = `count(duration <=0.5s) / count(all)`; SLO ≥95%.
  В знаменателе все завершённые запросы, включая ошибки.
- Error budget remaining = `1 - (1 - availability) / 0.01`; может быть отрицательным.
- Нулевой трафик: SLI не определён (NaN/No data), не равен 100%.

Правила Grafana-managed, по три на сервис: availability <.99, latency <.95,
и отсутствие HTTP метрик >2m (`absent_over_time`). Evaluation каждые 10s,
нарушение должно сохраняться 1m. Отсутствие запросов после первого обращения
не вызывает telemetry-absent: cumulative SDK продолжает отправлять метрики;
до первого запроса отсутствие HTTP серий нормально, но через 3m вызовет alert.
SLO правила: NoData=OK (отдельный сигнал отсутствия), execution error=Error.
Это учебные короткие SLO; long-window burn-rate правила можно добавить для production.
Встроенный Grafana Alertmanager группирует и отправляет уведомления локальному
webhook `alert-receiver`; смотреть `./observability.sh logs alert-receiver`.
