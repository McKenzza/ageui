import { t } from "./i18n.js";
import { pdfPage } from "./pdf-page.js";
import { pdfDefaults } from "./pdf-options.js";

export function cards(page, items) {
  for (let i = 0; i < items.length; i += 4) {
    const y = page.reserve(59);
    items.slice(i, i + 4).forEach(([label, value, color = "#2154c5"], j) => {
      const x = 30 + j * 135;
      page.rect(x, y - 9, 130, 51, "#eef3ff");
      page.text(label, x + 7, y + 6, 116, 9);
      page.text(value, x + 7, y + 28, 116, 13, color, true);
    });
  }
}

function barChart(page, { label, color, peak, max, values, dates }) {
  const y = page.reserve(144);
  page.text(label, 30, y, 350, 11, "#14233d", true);
  page.text(peak, 565, y, 170, 10, color, true, "right");
  const step = 535 / values.length;
  const width = Math.min(42, step * .8);
  values.forEach((value, i) => {
    if (!value) return;
    const h = value / max * 89;
    page.rect(30 + (i + .5) * step - width / 2, y + 105 - h, width, h, color);
  });
  page.rect(30, y + 105, 535, .7, "#8191a8");
  page.text(dates[0], 30, y + 120, 125, 9);
  if (dates.length > 1) page.text(dates.at(-1), 565, y + 120, 125, 9, "#14233d", false, "right");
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
        header ? "#fff" : "#14233d", header, i < 2 ? "left" : "right");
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
