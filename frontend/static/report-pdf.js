import { t } from "./i18n.js";
import { pdfPage } from "./pdf-page.js";
import { pdfDefaults } from "./pdf-options.js";

export function cards(page, items) {
  for (let i = 0; i < items.length; i += 4) {
    const row = items.slice(i, i + 4);
    const height = row.some(item => item[3]) ? 64 : 51;
    const y = page.reserve(height + 8);
    row.forEach(([label, value, color = "#2154c5", secondary], j) => {
      const x = 30 + j * 135;
      page.rect(x, y - 9, 130, height, "#eef3ff");
      page.text(label, x + 7, y + 6, 116, 9);
      page.text(value, x + 7, y + 28, 116, 13, color, true, "left", true);
      if (secondary) page.text(secondary, x + 7, y + 44, 116, 9, "#475569", false, "left", true);
    });
  }
}

function barChart(page, { label, color, peak, axis, values, dates }) {
  const y = page.reserve(144);
  page.text(label, 30, y, 350, 11, "#14233d", true);
  page.text(peak, 565, y, 170, 10, color, true, "right");
  const left = 78;
  const step = (565 - left) / values.length;
  axis.labels.forEach((value, i) => {
    const top = y + 105 - 89 * i / (axis.labels.length - 1);
    page.rect(left, top, 565 - left, .55, "#c8d3e2");
    page.text(value, left - 6, top + 3, 42, 8, "#475569", false, "right");
  });
  const width = Math.min(42, step * .8);
  values.forEach((value, i) => {
    if (value == null) return;
    const h = value / axis.ceiling * 89;
    const center = left + (i + .5) * step;
    page.rect(center - width / 2, y + 105 - h, width, h, color);
    if (step >= 44) page.text(axis.format(value), center, y + 102 - h, step - 4, 8, color, true, "center");
  });
  page.rect(left, y + 105, 565 - left, .7, "#8191a8");
  if (step >= 58) {
    dates.forEach((date, i) => page.text(date, left + (i + .5) * step, y + 120, step - 4, 9, "#14233d", false, "center"));
  } else {
    page.text(dates[0], left, y + 120, 125, 9);
    page.text(dates.at(-1), 565, y + 120, 125, 9, "#14233d", false, "right");
  }
}

function table(page, data) {
  const widths = [82, 105, 61, 93, 92, 102];
  function cells(values, header, shade) {
    const y = page.reserve(23);
    if (header || shade) page.rect(30, y - 10, 535, 23, header ? "#14233d" : "#f4f7fb");
    let x = 30;
    values.forEach((value, i) => {
      const width = widths[i];
      page.text(value, i < 2 ? x + 5 : x + width - 5, y + 5, width - 10, header ? 9 : 10,
        header ? "#fff" : "#14233d", header, i < 2 ? "left" : "right", !header && i >= 2);
      x += width;
    });
  }
  page.heading(t("pdfTable"), 46);
  cells(data.headers, true);
  for (const [i, row] of data.rows.entries()) {
    if (page.y + 23 > 794) {
      page.start();
      cells(data.headers, true);
    }
    cells(row, false, i % 2);
  }
}

export async function reportPDF(data, options = pdfDefaults("report")) {
  const { sections, privateMode } = options;
  const page = await pdfPage(data.title, data.period, privateMode);
  if (!privateMode) {
    for (const label of data.filters) {
      for (const line of page.lines(label, 535)) page.text(line, 30, page.reserve(18), 535);
    }
  }
  if (sections.includes("overview")) {
    cards(page, data.totals.map((value, i) => [data.headers[i + 2], value]));
    page.text(data.note, 30, page.reserve(23), 535, 9, "#475569");
  }
  if (sections.includes("stats") && data.extra?.length) cards(page, data.extra);
  if (sections.includes("charts")) {
    for (const chart of data.charts ?? []) barChart(page, chart);
  }
  if (!privateMode && sections.includes("table")) table(page, data);
  return page.finish();
}

export async function downloadReport(data, options) {
  saveFile(await reportPDF(data, options), data.filename);
}

export function saveFile(blob, filename) {
  const url = URL.createObjectURL(blob);
  const link = document.createElement("a");
  link.href = url;
  link.download = filename;
  link.click();
  setTimeout(() => URL.revokeObjectURL(url), 60000);
}
