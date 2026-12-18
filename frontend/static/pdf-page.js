import { t } from "./i18n.js";

const blue = "#2154c5";
const ink = "#14233d";
const fonts = { regular: "DejaVuSans.ttf", bold: "DejaVuSans-Bold.ttf", hi: "hi.woff", zh: "zh.woff" };

async function asset(url) {
  const response = await fetch(url);
  if (!response.ok) throw new Error("Missing PDF asset");
  return response;
}

// Keep the mark as paths and rectangles, using the same SVG as the toolbar.
function drawLogo(doc, svg) {
  doc.save().translate(30, 18).scale(.82);
  for (const shape of svg.querySelectorAll("rect,path")) {
    const attr = name => shape.getAttribute(name);
    if (shape.localName === "path") {
      doc.path(attr("d")).lineWidth(+attr("stroke-width")).lineCap("round").lineJoin("round").stroke(attr("stroke"));
    } else {
      doc.roundedRect(+attr("x"), +attr("y"), +attr("width"), +attr("height"), +attr("rx"));
      const fill = attr("fill") || shape.parentNode.getAttribute("fill");
      if (attr("stroke")) doc.fillAndStroke(fill, attr("stroke"));
      else doc.fill(fill);
    }
  }
  doc.restore();
}

export async function pdfPage(title, subtitle, privateMode) {
  const build = document.querySelector("#build-id");
  const user = privateMode ? "" : document.querySelector("#current-user").textContent;
  const cluster = privateMode ? "" : build.dataset.cluster;
  const version = build.textContent || "—";
  const created = new Date();
  const date = created.toISOString().slice(0, 19).replace("T", " ") + " UTC";
  const [{ default: PDFDocument }, svg, buffers] = await Promise.all([
    import("./vendor/pdfkit/pdfkit.js"),
    asset("/ageui-mark.svg").then(r => r.text()).then(xml => new DOMParser().parseFromString(xml, "image/svg+xml")),
    Promise.all(Object.values(fonts).map(file => asset("/vendor/pdfkit/" + file).then(r => r.arrayBuffer()))),
  ]);
  const doc = new PDFDocument({
    font: null, autoFirstPage: false, bufferPages: true, size: [595, 842], margin: 0,
    info: { Title: title, Author: user || "AgeUI", Creator: "AgeUI " + version, CreationDate: created },
  });
  Object.keys(fonts).forEach((key, i) => doc.registerFont(key, buffers[i]));
  const output = new Promise((resolve, reject) => {
    const parts = [];
    doc.on("data", chunk => parts.push(chunk));
    doc.on("error", reject);
    doc.on("end", () => resolve(new Blob(parts, { type: "application/pdf" })));
  });

  // Preserve entire shaping runs for Devanagari, including vowel signs.
  function runs(value, size, bold) {
    const parts = String(value).replace(/[\r\n\t]/g, " ").match(/[\u0900-\u097f\u200c\u200d]+|[\u3000-\u9fff\uff00-\uffef]+|[^\u0900-\u097f\u200c\u200d\u3000-\u9fff\uff00-\uffef]+/gu) ?? [];
    return parts.map(part => {
      const font = /^[\u0900-\u097f\u200c\u200d]/u.test(part) ? "hi"
        : /^[\u3000-\u9fff\uff00-\uffef]/u.test(part) ? "zh" : bold ? "bold" : "regular";
      return { part, font, width: doc.font(font).fontSize(size).widthOfString(part) };
    });
  }
  function text(value, x, baseline, width, size = 10, color = ink, bold = false, align = "left") {
    const parts = runs(value, size, bold);
    const length = parts.reduce((sum, p) => sum + p.width, 0);
    if (!length) return;
    const scale = Math.min(1, width / length);
    const offset = align === "right" ? length : align === "center" ? length / 2 : 0;
    doc.save().translate(x, baseline).scale(scale, 1).fillColor(color);
    let at = -offset;
    for (const run of parts) {
      doc.font(run.font).fontSize(size).text(run.part, at, 0, { lineBreak: false, baseline: "alphabetic" });
      at += run.width;
    }
    doc.restore();
  }
  function rect(x, top, width, height, color) {
    doc.rect(x, top, width, height).fill(color);
  }
  let y = 0;
  function start() {
    doc.addPage();
    rect(0, 0, 595, 5, blue);
    drawLogo(doc, svg);
    text("AgeUI", 63, 38, 66, 17, blue, true);
    text(title, 143, 38, 422, 15, ink, true);
    text(subtitle, 30, 62, 535, 10);
    rect(30, 73, 535, .7, "#cedaea");
    y = 94;
  }
  function reserve(height) {
    if (y + height > 794) start();
    const top = y;
    y += height;
    return top;
  }
  function heading(label, following = 20) {
    if (y + 26 + following > 794) start();
    text(label, 30, reserve(26) + 6, 535, 12, blue, true);
  }
  function lines(value, width, size = 10) {
    const result = [];
    for (let line of String(value).split(/\r?\n/)) {
      while (line) {
        const chars = Array.from(line.slice(0, 240));
        let low = 1, high = chars.length;
        while (low < high) {
          const mid = Math.ceil((low + high) / 2);
          const length = runs(chars.slice(0, mid).join(""), size, false).reduce((sum, r) => sum + r.width, 0);
          if (length <= width) low = mid;
          else high = mid - 1;
        }
        let piece = chars.slice(0, low).join("");
        if (piece.length < line.length && piece.lastIndexOf(" ") > piece.length / 2) piece = piece.slice(0, piece.lastIndexOf(" ") + 1);
        result.push(piece);
        line = line.slice(piece.length);
      }
    }
    return result;
  }
  function finish() {
    const count = doc.bufferedPageRange().count;
    for (let i = 0; i < count; i++) {
      doc.switchToPage(i);
      rect(30, 801, 535, .6, "#cedaea");
      const identity = [cluster && t("pdfCluster") + " · " + cluster, user && t("username") + " · " + user].filter(Boolean);
      text(["AgeUI " + version, ...identity].join("   /   "), 30, 820, 308, 8, "#475569");
      text(date, 354, 820, 146, 8, "#475569");
      text(`${i + 1} / ${count}`, 565, 820, 55, 9, blue, true, "right");
    }
    doc.end();
    return output;
  }
  start();
  return { doc, text, rect, reserve, heading, lines, start, finish, get y() { return y; } };
}
