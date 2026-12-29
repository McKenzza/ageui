import { attachTooltip, dismissTooltipWithin } from "./tooltip.js";
import { t } from "./i18n.js";
import { dateFormat } from "./time-zone.js";

const panel = document.querySelector("#system-status");
const grid = panel.querySelector("#system-grid");
const message = panel.querySelector("p");
let controller, timer, data, error;

function element(parent, tag, value) {
  const node = document.createElement(tag);
  node.textContent = value;
  parent.append(node);
  return node;
}

function render() {
  grid.replaceChildren();
  const lang = document.documentElement.lang;
  const format = dateFormat(lang, { dateStyle: "short", timeStyle: "medium" });
  const date = value => value ? format.format(new Date(value)) : "—";
  const number = value => value.toLocaleString(lang, { maximumFractionDigits: 2 });
  const ms = value => new Intl.NumberFormat(lang, { style: "unit", unit: "millisecond", maximumFractionDigits: 2 }).format(value);
  const bytes = value => {
    const i = Math.min(4, Math.floor(Math.log2(Math.max(1, value)) / 10));
    return number(value / 1024 ** i) + " " + ["B", "KiB", "MiB", "GiB", "TiB"][i];
  };
  message.textContent = error ? t("systemError") : data?.sample ?
    data.instance + " · " + date(data.sample.at) : t("catalogLoading");
  if (!data) return;
  const metrics = data.sample?.metrics || {};
  const status = state => t("authStatus_" + state);
  const available = value => value ? "available" : "unavailable";
  let card;
  function group(title) {
    card = element(grid, "article", "");
    card.className = "panel";
    element(card, "h3", title);
  }
  function row(name, value, state) {
    const line = element(card, "div", "");
    element(line, "span", name);
    const result = element(line, "strong", value);
    if (state) result.dataset.state = state;
  }
  function metric(key, title, display = number) {
    for (const [label, value] of Object.entries(metrics[key] || {})) {
      row([title, label].filter(Boolean).join(" · "), display(value));
    }
  }
  const timestamp = seconds => date(seconds * 1000);
  const latency = seconds => ms(seconds * 1000);
  group(t("systemServices"));
  for (const [name, values] of [["Grid Engine", metrics.grid_engine_snapshot_stale], ["DB", metrics.db_up]]) {
    let state = "unknown";
    if (values) state = name === "DB" ? available(Object.values(values).every(Boolean)) :
      Object.values(values).some(Boolean) ? "stale" : "available";
    row(name, status(state), state);
  }
  for (const key of ["ldap", "oidc", "smtp"]) {
    const probe = data.providers[key];
    row(key.toUpperCase(), probe ? status(probe.status) + (probe.checked_at ? " · " + ms(probe.latency_ms) : "") : t("systemOff"), probe?.status);
  }
  for (const prefix of ["", "smtp_"]) {
    const expiry = metrics[prefix + "tls_certificate_expiry_timestamp_seconds"]?.[""];
    if (expiry) row((prefix ? "SMTP " : "") + "TLS", timestamp(expiry),
      expiry * 1000 < Date.now() ? "unavailable" : expiry * 1000 < Date.now() + 30 * 86400000 ? "slow" : "available");
  }
  group("AgeUI · HA");
  if (data.frontend) row("Frontend", data.frontend);
  if (!data.instances?.length) row("Backend", status("unknown"));
  for (const item of data.instances || []) {
    const state = item.role === "stale" ? "stale" : available(item.ready);
    row(item.id, [t("systemRole_" + item.role), item.build, status(state), date(item.seen)].join(" · "), state);
  }
  metric("start_time_seconds", t("systemStart"), timestamp);
  metric("ha_last_sync_timestamp_seconds", "HA sync", timestamp);
  metric("ha_leader_changes_total", "HA ↔");
  if (!data.sample) return;
  group("Grid Engine");
  for (const [source, stale] of Object.entries(metrics.grid_engine_snapshot_stale || {})) {
    const state = stale ? "stale" : "available";
    row(source, status(state) + " · " + timestamp(metrics.grid_engine_snapshot_timestamp_seconds?.[source]), state);
  }
  metric("grid_engine_command_duration_seconds", "Ø", latency);
  metric("grid_engine_commands_total", "Σ");
  metric("grid_engine_command_errors_total", t("systemErrors"));
  metric("grid_engine_command_timeouts_total", "Timeout");
  group("API");
  metric("auth_sessions_active", t("activeSessions"));
  metric("http_requests_total", "HTTP");
  metric("http_rate", "HTTP/s");
  row("HTTP 5xx", number(metrics.http_errors_total?.[""] || 0));
  metric("http_percentile_seconds", "HTTP ≤", latency);
  metric("go_goroutines", "Goroutines");
  metric("go_memstats_heap_alloc_bytes", "Heap", bytes);
  metric("gc_total", "GC");
  if (metrics.db_up) {
    group(t("systemPools"));
    for (const [pool, up] of Object.entries(metrics.db_up)) {
      const state = available(up);
      const ping = metrics.db_query_duration_seconds?.[pool];
      row(pool, [status(state), ping == null ? "" : "Ø " + latency(ping),
        metrics.db_connections_in_use?.[pool] + " / " + (metrics.db_connections_max?.[pool] || "∞")].filter(Boolean).join(" · "), state);
    }
    metric("db_sqlite_size_bytes", "SQLite", bytes);
    metric("replay_lag_bytes", "WAL Δ", bytes);
    metric("history_replica_paused", "Replica", paused => status(available(!paused)));
  }
  if (metrics.history_import_ready) {
    group(t("systemArchive"));
    metric("history_import_ready", "accounting", v => status(available(v)));
    metric("history_import_progress_percent", "accounting", v => number(v) + "%");
    metric("accounting_committed_bytes", "Offset", bytes);
    metric("accounting_size_bytes", "accounting", bytes);
    metric("history_import_records_total", "Σ");
    metric("import_records_per_second", t("systemSpeed"));
    metric("import_remaining_seconds", t("systemRemaining"), v =>
      new Intl.NumberFormat(lang, { style: "unit", unit: "minute", maximumFractionDigits: 1 }).format(v / 60));
    metric("history_import_errors_total", t("systemErrors"));
    metric("history_import_last_update_timestamp_seconds", "Import", timestamp);
    metric("history_rollup_pending_hours", "Rollup · h");
    metric("history_rollup_lag_seconds", "Rollup · Δ s");
    metric("history_postgres_sample_success", "PostgreSQL", v => status(available(v)));
    metric("history_table_bytes", "Data", bytes);
    metric("history_index_bytes", "Index", bytes);
    metric("history_partitions", t("systemPartitions"));
    metric("history_last_analyze_timestamp_seconds", "ANALYZE", timestamp);
    metric("history_cache_bytes", t("systemCache"), bytes);
    metric("history_cache_entries", t("systemCache"));
    metric("history_cache_requests_total", t("systemCache"));
  }
  if (Object.keys(data.workers || {}).length) {
    group(t("systemWorkers"));
    for (const [worker, start] of Object.entries(data.workers)) row(worker, date(start), "available");
  }
  if (metrics.email_queue_sample_success && metrics.smtp_monitor_active?.[""]) {
    group("SMTP");
    metric("email_queue_sample_success", t("systemQueue"), v => status(available(v)));
    if (metrics.email_queue_sample_success[""]) {
      metric("email_queue_size", t("systemQueue"));
      metric("email_queue_retry", t("systemRetry"));
    }
    metric("email_last_success_timestamp_seconds", "SMTP", timestamp);
  }
}

async function refresh() {
  clearTimeout(timer);
  controller?.abort();
  const current = controller = new AbortController();
  try {
    const response = await fetch("/api/admin/system", { signal: AbortSignal.any([current.signal, AbortSignal.timeout(10000)]) });
    if (!response.ok) throw new Error();
    const result = await response.json();
    if (current.signal.aborted) return;
    data = { ...result, frontend: response.headers.get("X-AgeUI-Frontend") };
    error = false;
  } catch {
    if (current.signal.aborted) return;
    data = undefined;
    error = true;
  }
  render();
  timer = setTimeout(refresh, 15000);
}

export function showSystem(active) {
  controller?.abort();
  clearTimeout(timer);
  data = undefined;
  error = false;
  if (!active) dismissTooltipWithin(panel);
  panel.hidden = !active;
  grid.replaceChildren();
  if (active) {
    render();
    void refresh();
  }
}

const refreshButton = panel.querySelector("button");
attachTooltip(refreshButton, { label: () => t("refreshNow") });
refreshButton.onclick = refresh;
document.addEventListener("languagechange", () => { if (!panel.hidden) render(); });
