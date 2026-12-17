# cloud-pricer

Система расчёта и хранения стоимости потребления облачных ресурсов.
Два микросервиса на Go, две отдельные PostgreSQL БД.

## Архитектура

```
Client
  │
  ▼
Ingestion Service (:8080)
  ├── валидация запроса
  ├── при ошибке → пишет в invalid_metrics (своя БД)
  └── пересылает в Pricing Engine
        │
        ▼
  Pricing Engine (:8081)
    ├── POST /v1/usage      → считает + сохраняет потребление
    ├── POST /v1/estimate   → только считает, ничего не пишет
    └── GET  /v1/products   → справочник продуктов

  Pricing DB (:5432)         Ingestion DB (:5433)
    ├── products               └── invalid_metrics
    ├── users
    └── consumption
```

## Демо со скриншотами

[docs/demo/index.html](docs/demo/index.html) — пошаговый показ: нагрузка, ошибки клиента, трейс, авария БД и алерты.
Файл самодостаточный, открывается в браузере; скриншоты отдельно лежат в [docs/demo/img/](docs/demo/img/).

## Observability: локальный запуск

Требуются Docker CLI, доступный Docker daemon (Linux, WSL2, Docker Desktop или Colima),
Docker Compose (CLI plugin `docker compose` или `docker-compose`),
Python 3 для сквозной проверки; Go ≥1.23 для локальных тестов. Если установлена Colima, скрипт использует её
socket и при необходимости запускает VM; иначе — текущий Docker daemon.

```bash
./observability.sh up     # собирает сервисы и поднимает весь стек (с Colima — запускает и её)
./observability.sh load   # 120 секунд, 5 RPS; старт только после /readyz HTTP 200
python3 scripts/verify.py # проверяет все сигналы и корреляцию через Grafana API
./observability.sh ps
./observability.sh down   # данные в Docker volumes сохраняются
```

Grafana: **http://localhost:3000**, логин/пароль **admin / admin**.
При первом запуске пароль можно задать `GRAFANA_ADMIN_PASSWORD=... ./observability.sh up`;
для verify.py передать ту же переменную. После первого запуска пароль хранится в volume.
Дашборд: [Cloud Pricer · RED & SLO](http://localhost:3000/d/cloud-pricer-overview).
Также доступны отдельные дашборды [Ingestion](http://localhost:3000/d/cloud-pricer-ingestion)
и [Pricing](http://localhost:3000/d/cloud-pricer-pricing). Переключатель `service`
в обзорном дашборде выбирает Ingestion или Pricing. Дашборд показывает RPS,
коды ответов, p50/p95/p99, DB p95, бизнес-метрики, SLI, error budget и логи.
Данные появляются после нагрузки; без завершённых запросов SLI не определён.

```text
Go HTTP / repository / slog
       │ OpenTelemetry SDK: traces + metrics + logs
       ▼ OTLP/HTTP :4318
OpenTelemetry Collector
       ├─ OTLP/gRPC ──────────── Tempo
       ├─ Prometheus remote_write ─ Prometheus
       └─ OTLP/HTTP ──────────── Loki
                                   ▲
                    Grafana (3 provisioned Data Sources)
```

Приложения не экспортируют /metrics; Prometheus не скрейпит приложения.
Логи создаются через otelslog и Logs SDK, без сбора stdout. Просмотр логов продукта
в Grafana/Loki; `observability.sh logs` показывает эксплуатационные логи контейнеров.
SQL-инструментирование охватывает чтение каталога, upsert пользователя,
транзакцию consumption и запись invalid_metrics с передачей request context.
Трейсы сохраняются целиком (100% sampling для учебного окружения).

Контракты: [SEMCONV.md](SEMCONV.md), [OpenAPI](openapi.yaml).
`GET /healthz` проверяет liveness; `GET /readyz` — доступность БД,
а в Ingestion дополнительно `/readyz` Pricing. При отказе зависимости readiness=503,
liveness=200. `/health` сохранён как совместимый alias. Пробы не входят в RED/SLO.
Остановка по SIGTERM завершает HTTP-запросы и flush всех SDK providers.

### Скрипты управления и демонстрации отказов

Все команды выполняются из корня проекта через `observability.sh`:

```bash
# 1. Весь продукт и observability, включая запуск Colima, если она установлена
./observability.sh up

# 2. Остановить весь проект, включая нагрузочные контейнеры, сохранив volumes
./observability.sh down
# Остановить проект и VM Colima, если она установлена (остановит и другие проекты в этой VM);
# без Colima — то же, что down
./observability.sh shutdown

# 3. Нагрузка: длительность, целевой RPS; FAILURE_EVERY=N — 404 на каждый N-й запрос
LOAD_DURATION=300 LOAD_RPS=10 ./observability.sh load
LOAD_DURATION=180 LOAD_RPS=5 FAILURE_EVERY=4 ./observability.sh load

# 4. Отказы: baseline → остановка → проверки → выдержка → восстановление
./observability.sh demo pricing-db
./observability.sh demo ingestion-db
./observability.sh demo pricing
./observability.sh demo ingestion
./observability.sh demo otel-collector
./observability.sh demo all  # обе БД и оба микросервиса по очереди

# Длительности в секундах: baseline / отказ / нагрузка после восстановления
./observability.sh demo pricing --warmup 15 --hold 120 --recovery 30 --rps 5
# Быстрый технический прогон всех четырёх сценариев
./observability.sh demo all --warmup 1 --hold 1 --recovery 1 --rps 3

# Ручное управление для показа в двух терминалах
./observability.sh stop pricing-db
./observability.sh start pricing-db
./observability.sh ps
./observability.sh logs alert-receiver
./observability.sh verify
./observability.sh demo --help
```

Перед `demo` стек должен быть запущен. Python 3 требуется на хосте.
Параметры по умолчанию: `--warmup 10 --hold 90 --recovery 15 --rps 5`.
Демо начинает нагрузку только после успешных `/readyz` обоих сервисов,
продолжает её во время отказа и проверяет восстановление бизнес-запросом.
При ошибке, Ctrl+C или SIGTERM выполняется восстановление остановленного
компонента. SIGKILL и закрытие VM не позволяют выполнить cleanup;
в этом случае восстановите компонент командой `start` или весь стек через `up`.
При неуспешной проверке скрипт завершается с ненулевым кодом.
Сценарии не удаляют volumes и не очищают данные. Нагрузка пишет тестовое потребление.

| Сценарий | Ожидаемые пробы | Поведение API / наблюдение |
|---|---|---|
| `pricing-db` | Оба `/healthz`=200, оба `/readyz`=503 | Ingestion usage=502, Pricing возвращает DB-ошибки; RED/SLO |
| `ingestion-db` | Ingestion readiness=503, Pricing readiness=200; liveness обоих=200 | Валидный usage=200, невалидный запрос=400; ошибка сохранения invalid_metrics в Loki |
| `pricing` | Pricing недоступен; Ingestion healthz=200, readyz=503 | Ingestion usage=502, upstream-ошибки в трейсе |
| `ingestion` | Ingestion недоступен; пробы Pricing=200 | Ошибки соединения у клиента; каталог Pricing продолжает работать |
| `otel-collector` | Пробы обоих сервисов=200 | API продолжает работать, доставка телеметрии прерывается и возобновляется после запуска Collector |

Короткий прогон проверяет HTTP-поведение и восстановление. Для демонстрации
availability-алёрта используйте `demo pricing-db --hold 150`
(см. «SLO и проверка алёртов»).
При остановке самого Ingestion он не может отправлять HTTP 500 и свои метрики;
для алёрта отсутствия телеметрии используйте `--hold 210` (окно 2m + for 1m
и запас на evaluation). При отказе БД Ingestion рост HTTP 500 не ожидается.
`--recovery 360` позволяет показать выход ошибок из 5-минутного SLO-окна.
Если во время ручной демонстрации запускаете нагрузку, сделайте это **до**
`stop`: новый генератор при неготовом сервисе будет ждать readiness.
RPS — целевой: генератор последовательный, таймауты во время отказа снижают
фактическую интенсивность запросов.

### SLO и проверка алёртов

Для каждого сервиса: **≥99% ответов HTTP <500 / 5m** и
**≥95% запросов ≤500ms / 5m**. Проверка каждые 10s; нарушение в течение 1m
вызывает alert. Дополнительно активировано правило отсутствия телеметрии.
Итого шесть Grafana-managed правил в папке **Cloud Pricer**.
Встроенный Grafana Alertmanager отправляет firing/resolved в локальный webhook.

```bash
./observability.sh demo pricing-db --hold 150
./observability.sh logs alert-receiver
```

Сценарий даёт 10s нормальной нагрузки, останавливает БД Pricing на 150s, затем
запускает её и ещё 15s шлёт запросы; весь прогон занимает около 3 минут.
Пока БД недоступна, Pricing отвечает 500, а Ingestion — 502, что нарушает
доступность обоих сервисов. В Grafana **Alerting → Alert rules** состояния
переходят Normal → Pending → Firing. Ориентиры от момента остановки БД:
Pending через 15–30s, `ingestion: availability SLO` и `pricing: availability SLO`
в Firing через 75–90s; точное время зависит от фазы экспорта
метрик и evaluation. В логах alert-receiver появляется JSON уведомление.

Алёрты остаются в Firing после восстановления БД, пока ошибочные запросы не
выйдут из 5-минутного окна: перед повторным показом подождите не менее 6 минут.
Нормальная нагрузка: `LOAD_DURATION=360 ./observability.sh load`.

Ответы 4xx бюджет доступности не расходуют. `FAILURE_EVERY=4` подставляет в каждый
четвёртый запрос неизвестный product_id (оба сервиса отвечают 404), поэтому
availability-алёрты от такой нагрузки не срабатывают:

```bash
LOAD_DURATION=180 FAILURE_EVERY=4 ./observability.sh load
```
Локальные данные PostgreSQL, Tempo, Loki, Prometheus и Grafana сохраняются в volumes;
retention телеметрии — 7 дней. Порты опубликованы только на localhost.

### Корреляция

В Loki откройте запись и поле **TraceID / View trace** — переход в Tempo.
В Tempo доступен переход **Logs** обратно в Loki; exemplars HTTP-гистограмм
связаны с Tempo. `scripts/verify.py` отправляет W3C traceparent и проверяет,
что оба сервиса и SQL находятся в одном trace и по этому trace_id есть логи
обоих сервисов. Также проверяет запись отклонённого payload в отдельном trace,
все PromQL запросы дашборда и наличие шести активных alert rules.

### Проверка кода

```bash
go test ./shared/... ./ingestion/... ./pricing/...
go vet ./shared/... ./ingestion/... ./pricing/...
```

Тесты shared проверяют W3C propagation через SERVER → CLIENT → SERVER,
стабильные HTTP атрибуты, нативные OTLP TraceID/SpanID и строковые поля логов,
readiness при отказе БД/зависимого сервиса и независимость liveness.
Интеграционные тесты pricing требуют работающих сервисов; без них пропускаются.

### Прежний запуск

`./run.sh` и `./demo.sh` сохранены. Для полного конвейера используйте
`./observability.sh up`. При ручном запуске задайте
`OTEL_EXPORTER_OTLP_ENDPOINT=http://localhost:4318` и
`OTEL_EXPORTER_OTLP_PROTOCOL=http/protobuf` обоим сервисам.

## Демонстрация

```bash
# Полная демонстрация: юнит-тесты + HTTP запросы + интеграционные тесты
./demo.sh

# Только HTTP запросы (нужен ./run.sh)
./demo.sh http

# Только юнит-тесты (без сервисов)
./demo.sh unit

# Только интеграционные тесты (нужен ./run.sh)
./demo.sh integ
```

## Продукты

| ID | Описание | Цена | Единица |
|---|---|---|---|
| `vcpu` | Virtual CPU | 2.50 | core |
| `ram_gb` | RAM | 0.80 | gb |
| `disk_gb` | SSD Disk | 0.15 | gb |
| `network_mbps` | Network | 0.05 | mbps |

Пример: 4 vCPU + 16 GB RAM + 100 GB disk = **37.80**

## Структура

```
cloud-pricer/
├── run.sh                     # запуск и остановка
├── demo.sh                    # демонстрация и тесты
├── go.work
│
├── shared/                    # общие типы, логгер, ошибки
├── ingestion/                 # Ingestion Service (:8080)
│   ├── cmd/main.go            # точка входа; config.MustValidate() в начале
│   ├── config/                # Load() + MustValidate() (валидация при старте)
│   ├── migrations/
│   └── internal/
│       ├── handler/           # HTTP-хендлеры + интерфейсы PricingClient, InvalidStore
│       ├── validator/         # валидация запросов + тесты
│       ├── client/            # реализация HTTP-клиента к Pricing Engine
│       ├── invalid/           # репозиторий невалидных метрик
│       └── mocks/             # моки для юнит-тестов handler
│
└── pricing/                   # Pricing Engine (:8081)
    ├── cmd/main.go            # точка входа; config.MustValidate() в начале
    ├── config/                # Load() + MustValidate() (валидация при старте)
    ├── migrations/
    ├── integration_test.go    # интеграционные тесты (пропускаются без живых сервисов)
    ├── db/queries/            # SQL запросы (sqlc)
    ├── db/sqlc/               # сгенерированный код
    └── internal/
        ├── handler/           # HTTP-хендлеры + интерфейс ProductLister
        ├── usage/             # бизнес-логика usage + интерфейсы + тесты
        ├── estimate/          # бизнес-логика estimate + интерфейс + тесты
        ├── repository/        # реализации репозиториев (конкретные типы)
        └── mocks/             # моки для юнит-тестов usage/estimate
```

## Переменные окружения

| Сервис | Переменная | По умолчанию |
|---|---|---|
| Оба | `LOG_LEVEL` | `info` |
| Оба | `LOG_FORMAT` | `text` |
| Оба | `ENVIRONMENT` | `dev` |
| Оба | `DATABASE_URL` | — обязательный |
| Ingestion | `PRICING_ENGINE_URL` | — обязательный |
| Ingestion | `MAX_ITEMS` | `50` |
| Pricing | `HTTP_PORT` | `8081` |
| Ingestion | `HTTP_PORT` | `8080` |
