# Monitoring AgeUI

[Grafana dashboard](../../monitoring/ageui.json) · [Alert rules](../../monitoring/ageui.rules.yml) · [Metric reference](configuration.md#prometheus)

## Connect Prometheus

1. Set `--prometheus-enable` on each backend and frontend instance. The default HTTP endpoints are `127.0.0.1:9091/metrics` and `127.0.0.1:9092/metrics`, respectively.
2. For a local deployment run `prometheus --config.file=monitoring/prometheus.yml` from the repository root. For an existing installation merge the jobs from the [example](../../monitoring/prometheus.yml) into `scrape_configs`, copy `ageui.rules.yml` next to the Prometheus configuration and include it in `rule_files`. Keep the job names for the `AgeUIInstanceDown` rule.
3. Run `promtool check config /path/to/prometheus.yml` and reload the configuration. Check that each address appears as UP under Targets. Query `ageui_build_info` and verify one series per process.

When Prometheus runs on another host or in a separate container, set `--prometheus-listen` to an internal interface it can reach. The metrics listener has no TLS or authentication. Restrict access to the monitoring network.

### Multiple replicas

Scrape each process directly. A load balancer can mix per-process counters and hide leadership changes. Use the same `--metrics-cluster-id` across replicas and distinct IDs for independent clusters. For two servers replace the example scrape jobs with the following configuration.

```yaml
scrape_configs:
  - job_name: ageui-backend
    static_configs:
      - targets: ["api-1:9091", "api-2:9091"]
  - job_name: ageui-frontend
    static_configs:
      - targets: ["web-1:9092", "web-2:9092"]
```

## Grafana

Add a Prometheus data source reachable from the Grafana server. For both processes on the same host use `http://127.0.0.1:9090`. Set the scrape interval to 15 seconds or match your Prometheus configuration.

Under **Dashboards → New → Import** upload `monitoring/ageui.json`. Open **AgeUI · Operations** and use the top selectors to choose the data source, job and instances. The dashboard defaults to six hours with a 30-second refresh interval.

Panels cover service health, HTTP, process resources, HA, databases, Grid Engine, history imports and security. Disabled features and counters without events can show **No data**. HA replicas share cluster snapshots and session counts. Read accounting file size and import offset from the current leader.

## Alerts

Prometheus evaluates the rules. For notifications, connect your Alertmanager through the Prometheus `alerting` section and configure routes for `severity=critical` and `severity=warning`. Without Alertmanager, rule states remain visible on the Prometheus Alerts page.

| Severity | Default conditions |
| --- | --- |
| Critical | Scrape failure, instance unready, database pool down or HA leader count different from one for a minute |
| Warning | HTTP 5xx exceeds 5% with at least five errors over five minutes, sustained for three minutes |
| Warning | HA sync older than 30 seconds for a minute, or a fenced write |
| Warning | Grid Engine snapshot missing, stale or older than three minutes for two minutes |
| Warning | Import error, rejected accounting records or no progress over ten minutes with a backlog above 1 MiB |
| Warning | At least three LDAP errors, 20 origin rejections or 20 throttled logins over five minutes |
| Warning | HTTPS certificate expired or expiring within 14 days for five minutes |

Tune thresholds in `ageui.rules.yml` for your workload. The certificate check covers HTTPS served by AgeUI itself. Monitor external load balancer certificates separately. Run `make monitoring-test` with `promtool` and Python 3 to validate configuration, alert scenarios and dashboard queries.

## LDAP and SSO availability

Hover over or tap a dot on the sign-in page or in the footer for check details. Green indicates success, yellow indicates a response taking at least one second or data older than two minutes, red indicates failure and grey indicates no result yet.

The backend probes LDAP Root DSE and OIDC Discovery every minute with a five-second timeout. An access denial for anonymous reads can confirm LDAP connectivity. Probes use no password and cannot guarantee successful sign-in. Status changes appear in the event feed and do not block sign-in or affect healthz or readyz.

In HA the leader probes providers and shares results through cluster snapshots. Metrics labelled by `provider` include `ageui_auth_provider_up` (1 for fresh successful checks), `ageui_auth_provider_latency_seconds`, `ageui_auth_provider_last_check_timestamp_seconds` and the per-instance counter `ageui_auth_provider_check_errors_total`.
