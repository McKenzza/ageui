# Мониторинг AgeUI

[Дашборд Grafana](../../monitoring/ageui.json) · [Правила оповещений](../../monitoring/ageui.rules.yml) · [Список метрик](configuration.md#prometheus)

## Подключение Prometheus

1. Включите `--prometheus-enable` на каждом экземпляре бэкенда и фронтенда. По умолчанию метрики доступны через HTTP на `127.0.0.1:9091/metrics` и `127.0.0.1:9092/metrics` соответственно.
2. Для локального запуска из корня проекта используйте `prometheus --config.file=monitoring/prometheus.yml`. В действующей установке перенесите задания из [примера](../../monitoring/prometheus.yml) в существующий раздел `scrape_configs`, скопируйте `ageui.rules.yml` рядом с конфигурацией Prometheus и добавьте его в `rule_files`. Сохраните имена заданий для правила `AgeUIInstanceDown`.
3. Проверьте конфигурацию командой `promtool check config /путь/к/prometheus.yml` и перезагрузите её. В разделе Targets проверьте состояние UP для каждого адреса. Запрос `ageui_build_info` должен вернуть по серии для каждого процесса.

Если Prometheus работает на другой машине или в отдельном контейнере, задайте `--prometheus-listen` на доступном ему внутреннем интерфейсе. Порт метрик работает без TLS и авторизации. Ограничьте доступ к нему сетью мониторинга.

### Несколько реплик

Опрашивайте каждый процесс напрямую. За балансировщиком смена реплики искажает счётчики и мешает определить лидера. Используйте один `cluster` для реплик одного кластера и разные значения `--metrics-cluster-id` для независимых кластеров. Пример замены раздела `scrape_configs` для двух серверов:

```yaml
scrape_configs:
  - job_name: ageui-backend
    static_configs:
      - targets: ["api-1:9091", "api-2:9091"]
  - job_name: ageui-frontend
    static_configs:
      - targets: ["web-1:9092", "web-2:9092"]
```

### Обслуживание истории PostgreSQL

При включенном мониторинге каждый backend раз в минуту обновляет показатели в фоне. Запрос к `/metrics` читает готовые значения. Проверяйте успешность последнего опроса по `ageui_history_postgres_sample_success` и время последнего успешного опроса по `ageui_history_postgres_sample_timestamp_seconds`.

- `ageui_history_table_bytes`, `ageui_history_index_bytes` и `ageui_history_partitions` показывают размер данных, размер индексов и число партиций по таблицам за все месяцы и кластеры. Не суммируйте показания экземпляров с общей БД.
- `ageui_history_last_analyze_timestamp_seconds` показывает время последнего успешного ANALYZE от AgeUI отдельно для истории и сводок.
- `ageui_history_rollup_ready` показывает готовность сводок, `ageui_history_rollup_pending_hours` — сколько часовых интервалов ожидают пересчета. `ageui_history_rollup_lag_seconds` отсчитывает время с постановки самого старого элемента в очередь. Для ранее накопленной очереди отсчет начинается при обновлении схемы.
- `ageui_db_query_duration_seconds` включает ожидание соединения и обработку результата. Для обслуживания используйте операции `history_prepare_partitions`, `history_analyze_history` и `history_analyze_rollup`.

Правила `AgeUIHistoryRollupsStalled` и `AgeUIHistoryPostgresSampleFailed` сигнализируют о длительном ожидании при неизменном размере очереди и о повторяющихся сбоях опроса соответственно.

### Пулы истории PostgreSQL

Для сравнения нагрузки используйте метку `pool` у `ageui_db_connections_in_use`, `ageui_db_connections_max` и `ageui_db_connection_wait_seconds_total`. Отдельно видны `history`, `history_stats`, `history_reports`, `history_workers` и опциональный `history_replica`. При подключенной реплике счетчик `ageui_history_report_fallbacks_total` показывает переключения отчетов на основной сервер.

Метрика `ageui_history_replica_paused` показывает состояние каждого пула реплики. Значение `1` означает, что запросы идут сразу на основной сервер до успешной фоновой проверки. При `0` чтение с реплики разрешено, но ее актуальность проверяется при запросе. Счетчики `ageui_history_*_fallbacks_total` учитывают и запросы во время паузы. Успешные чтения отчетов с реплики учитывает `ageui_history_report_replica_reads_total`.

Пул `history_replica_stats` обслуживает статистику истории. Счётчик `ageui_history_stats_replica_reads_total` показывает число успешных расчётов на реплике, `ageui_history_stats_fallbacks_total` — число переходов на основной сервер. Попадания в кэш не увеличивают эти счётчики.

Пул `history_replica_pages` обслуживает страницы истории, карточки и поиск. `ageui_history_pages_replica_reads_total` считает успешные чтения с реплики, а `ageui_history_pages_fallbacks_total` — повторные попытки на основном сервере. Глобальный поиск и карточки задач в эти счётчики не входят.

Для поиска по завершённым задачам используйте `ageui_history_search_replica_reads_total` и `ageui_history_search_fallbacks_total`. Для карточек, включая просмотр по общей ссылке, используйте `ageui_history_details_replica_reads_total` и `ageui_history_details_fallbacks_total`. Счётчики учитывают чтение карточки целиком независимо от числа пакетов запусков. Попадания в кэш не учитываются.

### Кэш истории

Метрика `ageui_history_cache_requests_total` содержит тип данных `kind` и исход запроса `result`. Значение `hit` означает готовый ответ, `miss` — новый расчёт, `shared` — ожидание общего расчёта, `bypass` — обход при заполнении всех мест активными запросами. Метрики `ageui_history_cache_bytes` и `ageui_history_cache_entries` показывают объём буферов и число сохранённых результатов на бэкенде. Счётчик `ageui_history_cache_evictions_total` учитывает вытеснения и удалённые просроченные записи.

Доля попаданий по типу данных за пять минут

```promql
sum by (cluster, kind) (rate(ageui_history_cache_requests_total{result="hit"}[5m]))
/
sum by (cluster, kind) (rate(ageui_history_cache_requests_total[5m]))
```

## Grafana

Добавьте источник данных Prometheus, доступный серверу Grafana. Для локального запуска на одной машине подойдёт `http://127.0.0.1:9090`. Укажите интервал сбора 15 секунд или фактический интервал Prometheus.

В **Dashboards → New → Import** загрузите `monitoring/ageui.json`. Откройте **AgeUI · Operations** и выберите источник данных, задание и экземпляры в верхней строке. По умолчанию дашборд показывает последние 6 часов и обновляется каждые 30 секунд.

Панели показывают состояние сервисов, HTTP, ресурсы процессов, HA, БД, Grid Engine, импорт истории и безопасность. Для выключенных функций и счётчиков без событий возможен статус **No data**. При сравнении снимков и числа сессий в HA учитывайте, что реплики отражают один кластер. Размер файла и позицию импорта смотрите на текущем лидере.

## Оповещения

Правила вычисляет Prometheus. Для отправки уведомлений подключите действующий Alertmanager через раздел `alerting` конфигурации Prometheus и настройте маршруты для меток `severity=critical` и `severity=warning`. Без Alertmanager состояния правил доступны в Prometheus на странице Alerts.

| Уровень | Условия по умолчанию |
| --- | --- |
| Critical | В течение минуты недоступен сбор метрик, экземпляр не готов, пул БД недоступен или число лидеров HA отличается от одного |
| Warning | Доля HTTP 5xx выше 5% при минимум пяти ошибках за 5 минут, условие сохраняется 3 минуты |
| Warning | Синхронизация HA отстаёт более чем на 30 секунд в течение минуты или отклонена запись прежнего лидера |
| Warning | Снимок Grid Engine отсутствует, устарел или старше 3 минут, условие сохраняется 2 минуты |
| Warning | Ошибка импорта, отклонённые парсером записи или отсутствие прогресса за 10 минут при отставании более 1 МиБ |
| Warning | За 5 минут произошли минимум 3 ошибки LDAP, 20 отклонений Origin или 20 ограничений входа |
| Warning | Сертификат HTTPS истекает менее чем через 14 дней или уже истёк, условие сохраняется 5 минут |

Пороги в `ageui.rules.yml` можно менять под нагрузку кластера. Проверка сертификатов относится к HTTPS самого AgeUI. Сертификат внешнего балансировщика проверяйте отдельно. Для проверки конфигурации, сценариев оповещения и запросов дашборда выполните `make monitoring-test` с установленными `promtool` и Python 3.

## Доступность LDAP и SSO

На странице входа и в нижней панели наведите курсор на кружок или коснитесь его, чтобы узнать результат и время проверки. Зелёный означает успешный ответ, жёлтый — ответ за секунду или дольше либо данные старше двух минут, красный — ошибку, серый — отсутствие результата.

Бэкенд раз в минуту проверяет LDAP Root DSE и OIDC Discovery с таймаутом 5 секунд. Отказ в правах на анонимное чтение может подтверждать связь с LDAP. Проверки не используют пароль и не гарантируют успешный вход. Состояние не блокирует вход и не влияет на healthz и readyz. События фиксируют сбой, замедление и восстановление.

В HA проверку выполняет лидер. Реплики получают результат со снимком кластера. Метрики с меткой `provider` включают `ageui_auth_provider_up` (1 при свежем успешном ответе), `ageui_auth_provider_latency_seconds`, `ageui_auth_provider_last_check_timestamp_seconds` и локальный счётчик `ageui_auth_provider_check_errors_total`.

## Почта и уведомления

При включённом SMTP бэкенд раз в минуту проверяет соединение, TLS и авторизацию, если они настроены, и выполняет SMTP NOOP без отправки письма. Лимит проверки — 5 секунд. От 1 секунды статус считается медленным, после 2 минут без проверки данные устаревают. Индикатор в «Настройки → Электронная почта» работает и без Prometheus. Сбой почты не меняет готовность приложения.

В HA лидер выполняет проверку и распространяет результат со снимком кластера. Для состояния общей очереди выбирайте экземпляр с `ageui_smtp_monitor_active == 1` и `ageui_email_queue_sample_success == 1`. Очередь опрашивается каждые 15 секунд при включённом Prometheus. Счётчики попыток локальны для каждой реплики.

| Метрики | Значение |
|---|---|
| `ageui_smtp_enabled`, `ageui_smtp_up`, `ageui_smtp_latency_seconds` | Настройка, успешность свежей проверки и её длительность |
| `ageui_smtp_tls_certificate_expiry_timestamp_seconds` | Срок действия сертификата сервера в Unix-секундах, 0 при отсутствии данных |
| `ageui_email_sent_total`, `ageui_email_failed_total`, `ageui_email_retries_total` | Сервер принял письмо, окончательная ошибка, повторная попытка. Первые две метрики учитывают тестовые письма |
| `ageui_email_delivery_duration_seconds` | Гистограмма длительности попыток отправки |
| `ageui_email_last_success_timestamp_seconds`, `ageui_email_last_failure_timestamp_seconds` | Последняя успешная и неудачная попытка, включая временные ошибки |
| `ageui_email_queue_size`, `ageui_email_queue_pending`, `ageui_email_queue_processing`, `ageui_email_queue_retry` | Всего писем, ожидают первой попытки, обрабатываются, ожидают повтора |
| `ageui_email_queue_oldest_age_seconds`, `ageui_email_queue_expired_total`, `ageui_email_queue_sent_total` | Возраст самого старого письма, удалено по сроку, принято из очереди |
| `ageui_email_errors_total{operation,reason}` | Ошибки проверки, тестовой отправки, доставки или очереди |

Возможные причины — `dns_error`, `connection_refused`, `timeout`, `connection_error`, `tls_error`, `auth_failed`, `recipient_rejected`, `temporary_failure`, `permanent_failure`, `database_error`. Адреса и ответы сервера в метки не попадают.

[Правила](../../monitoring/ageui.rules.yml) включают `AgeUISMTPDown` (5 минут), `AgeUIEmailQueueBacklog` (более 100 писем), `AgeUIEmailDeliveryDelayed` (более 15 минут), `AgeUIEmailDeliveryFailed` (окончательная ошибка за 10 минут), `AgeUISMTPCertificateExpiring` (менее 14 дней) и `AgeUIEmailQueueStalled` (рост очереди без успешных отправок за 10 минут, возраст старейшего письма от 10 минут). Тестовые письма не влияют на определение остановки очереди.

## Центр уведомлений

При подключённом хранилище бэкенд публикует метрики с префиксом `ageui_notifications_`. Шесть панелей Inbox в Grafana показывают состояние обработки без имён пользователей и объектов.

- `created_total`, `read_total`, `aggregated_total`, `suppressed_total` и `cleanup_total` считают новые записи, прочтения, объединённые события, кратковременные проблемы до подтверждения и удалённые записи. Счётчики локальны для экземпляра.
- `worker_active` отмечает активный обработчик. Для `unread` и `incidents_active` используйте только активный экземпляр с `sample_success=1`. Инциденты считаются по подпискам.
- `delay_seconds` измеряет возраст самого давнего подходящего завершения задачи в каждой обработанной партии. `cleanup_duration_seconds` измеряет длительность очистки.
- `errors_total{operation}` разделяет ошибки по операциям. `last_poll_timestamp_seconds`, `last_cleanup_timestamp_seconds` и `cleanup_interval_seconds` позволяют проверить регулярность работы.

Правила `AgeUINotificationsWorkerStalled`, `AgeUINotificationsSampleFailed` и `AgeUINotificationsCleanupOverdue` проверяют активный экземпляр. Проверьте подключение к БД и логи обработчика, если нет успешного опроса, выборки или очистки. `AgeUINotificationsErrors` сообщает об ошибках за 10 минут, `AgeUINotificationsDelayed` — о задержке более 120 секунд за тот же период. При задержках проверьте доступность и свежесть accounting.
