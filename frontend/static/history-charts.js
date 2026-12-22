import "./vendor/chart.js/chart.umd.min.js";
import { t } from "./i18n.js";
import { timeZone } from "./time-zone.js";

const panel = document.querySelector("#history-charts");
const note = panel.querySelector(".history-note");
const plots = panel.querySelector(".history-plots");
const charts = [];
let source, request, timeline;

function clearCharts() {
  for (const chart of charts.splice(0)) chart.destroy();
  plots.hidden = true;
}

function draw() {
  clearCharts();
  if (!timeline || !panel.open || panel.hidden) return;
  const labels = Object.keys(timeline).sort();
  // During a clock rollback the same local hour occurs with two offsets.
  if (labels[0]?.length > 10) {
    labels.sort((a, b) => a.slice(0, 16).localeCompare(b.slice(0, 16)) || Number(b.slice(-5)) - Number(a.slice(-5)));
  }
  const names = [t("notifySucceeded"), t("notifyFailed")];
  const colors = ["#16986b", "#df515b"];
  const datasets = ["successful", "failed"].map((key, i) => ({
    label: names[i], backgroundColor: colors[i], data: labels.map(label => timeline[label][key]),
  }));
  const counts = datasets.map(set => set.data.reduce((sum, n) => sum + n, 0));
  const total = counts[0] + counts[1];
  note.hidden = total > 0;
  if (!total) {
    note.textContent = t("historyEmpty");
    return;
  }
  plots.hidden = false;
  const style = getComputedStyle(panel);
  const color = style.getPropertyValue("--muted").trim();
  const grid = { color: style.getPropertyValue("--divider").trim() };
  const locale = document.documentElement.lang;
  const percent = new Intl.NumberFormat(locale, { style: "percent", maximumFractionDigits: 1 });
  const shares = counts.map(n => percent.format(n / total));
  const common = { responsive: true, maintainAspectRatio: false, animation: false, locale, color };
  charts.push(new globalThis.Chart(plots.querySelector(".history-bars"), {
    type: "bar", data: { labels, datasets },
    options: {
      ...common,
      interaction: { mode: "index", intersect: false },
      plugins: { legend: { display: false } },
      scales: {
        x: { stacked: true, grid: { display: false }, ticks: {
          color, maxTicksLimit: 8, maxRotation: 0,
          callback: (_, i) => labels[i].length > 10 ? labels[i].slice(11, 16) : labels[i].length === 10 ? labels[i].slice(5) : labels[i],
        } },
        y: { stacked: true, beginAtZero: true, grid, ticks: { color, precision: 0 } },
      },
    },
  }));
  charts.push(new globalThis.Chart(plots.querySelector(".history-ring"), {
    type: "doughnut",
    data: { labels: names.map((name, i) => name + " · " + shares[i]),
      datasets: [{ data: counts, backgroundColor: colors, borderWidth: 0 }] },
    options: { ...common, plugins: { legend: {
      position: "bottom", onClick: null, labels: { color, boxWidth: 12 },
    } } },
  }));
}

async function update() {
  request?.abort();
  request = undefined;
  note.removeAttribute("data-loading");
  clearCharts();
  if (!panel.open || !source) return;
  if (timeline) return draw();
  const controller = new AbortController();
  request = controller;
  note.hidden = false;
  note.textContent = t("historyLoading");
  note.setAttribute("data-loading", "");
  try {
    const response = await fetch(source, { signal: controller.signal });
    if (!response.ok) throw new Error();
    const result = await response.json();
    if (controller.signal.aborted) return;
    timeline = result.timeline ?? {};
    draw();
  } catch {
    if (controller.signal.aborted) return;
    clearCharts();
    note.hidden = false;
    note.textContent = t("historyError");
  } finally {
    if (request === controller) {
      request = undefined;
      note.removeAttribute("data-loading");
    }
  }
}

export function syncHistoryCharts(page, params) {
  let next;
  if (page?.jobs.length) {
    params.set("pagination", "timeline");
    params.set("timezone", timeZone);
    params.set("cursor", page.snapshot_cursor);
    next = "/api/jobs/history?" + params;
  }
  panel.hidden = !next;
  if (next === source) return;
  source = next;
  timeline = undefined;
  void update();
}

panel.addEventListener("toggle", update);
document.addEventListener("themechange", draw);
document.addEventListener("languagechange", draw);
