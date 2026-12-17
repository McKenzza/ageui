// Use browser font shaping for every UI language. Only JPEG bytes and numeric
// references enter the PDF structure, never user-provided strings.
function pdfDocument() {
  const parts = [];
  const offsets = [0];
  const pages = [];
  let size = 0;
  function append(value) {
    parts.push(value);
    size += typeof value === "string" ? value.length : value.size;
  }
  function object(id, body, stream) {
    offsets[id] = size;
    append(`${id} 0 obj\n<< ${body}`);
    if (stream) {
      append(` /Length ${stream.size} >>\nstream\n`);
      append(stream);
      append("\nendstream");
    } else {
      append(" >>");
    }
    append("\nendobj\n");
  }
  append("%PDF-1.4\n");
  object(1, "/Type /Catalog /Pages 2 0 R");
  return {
    addPage(canvas, jpeg) {
      const id = 3 + pages.length * 3;
      pages.push(`${id} 0 R`);
      object(id, `/Type /Page /Parent 2 0 R /MediaBox [0 0 595 842] /Resources << /XObject << /Img ${id + 1} 0 R >> >> /Contents ${id + 2} 0 R`);
      object(id + 1, `/Type /XObject /Subtype /Image /Width ${canvas.width} /Height ${canvas.height} /ColorSpace /DeviceRGB /BitsPerComponent 8 /Filter /DCTDecode`, jpeg);
      object(id + 2, "", new Blob(["q 595 0 0 842 0 0 cm /Img Do Q"]));
    },
    finish() {
      object(2, `/Type /Pages /Count ${pages.length} /Kids [${pages.join(" ")}]`);
      const start = size;
      append(`xref\n0 ${offsets.length}\n0000000000 65535 f \n`);
      for (const offset of offsets.slice(1)) append(`${String(offset).padStart(10, "0")} 00000 n \n`);
      append(`trailer\n<< /Size ${offsets.length} /Root 1 0 R >>\nstartxref\n${start}\n%%EOF\n`);
      return new Blob(parts, { type: "application/pdf" });
    },
  };
}

export function pdfPage() {
  const pdf = pdfDocument();
  const canvas = document.createElement("canvas");
  canvas.width = 1785;
  canvas.height = 2526;
  const ctx = canvas.getContext("2d", { alpha: false });
  ctx.scale(3, 3);
  const ink = "#14233d";
  function text(value, x, top, width, size = 10, color = ink, bold = false, align = "left") {
    ctx.font = `${bold ? 700 : 400} ${size}px sans-serif`;
    ctx.fillStyle = color;
    ctx.textAlign = align;
    ctx.fillText(value, x, top, width);
  }
  function rect(x, top, width, height, color) {
    ctx.fillStyle = color;
    ctx.fillRect(x, top, width, height);
  }
  async function savePage() {
    const jpeg = await new Promise(resolve => canvas.toBlob(resolve, "image/jpeg", 0.94));
    if (!jpeg) throw new Error("Cannot encode report page");
    pdf.addPage(canvas, jpeg);
  }
  return { ctx, text, rect, savePage, finish: pdf.finish };
}

export async function reportPDF(data) {
  const { ctx, text, rect, savePage, finish } = pdfPage();
  const ink = "#14233d";
  const blue = "#2154c5";
  let y;
  let page = 0;
  const widths = [82, 105, 61, 93, 92, 102];
  function cells(values, header) {
    let x = 30;
    values.forEach((value, i) => {
      const width = widths[i];
      text(value, i < 2 ? x + 5 : x + width - 5, y + 15, width - 10, header ? 9 : 10,
        header ? "#ffffff" : ink, header, i < 2 ? "left" : "right");
      x += width;
    });
    y += 23;
  }
  function startPage(summary = false) {
    page++;
    rect(0, 0, 595, 842, "#ffffff");
    rect(0, 0, 595, 6, blue);
    text("AgeUI", 30, 42, 90, 19, blue, true);
    text(data.title, 112, 42, 445, 18, ink, true);
    text(data.period, 30, 66, 535, 11);
    y = 84;
    for (const label of data.filters) {
      text(label, 30, y, 535, 10);
      y += 14;
    }
    data.totals.forEach((value, i) => {
      const x = 30 + i * 135;
      rect(x, y, 130, 53, "#eef3ff");
      text(data.headers[i + 2], x + 8, y + 16, 114, 9);
      text(value, x + 8, y + 39, 114, 15, blue, true);
    });
    y += 72;
    if (!summary) {
      rect(30, y, 535, 23, ink);
      cells(data.headers, true);
    }
    rect(30, 787, 535, 1, "#dce4ef");
    text(data.note, 30, 805, 500, 9);
    text(String(page), 565, 805, 28, 10, blue, true, "right");
  }
  startPage();
  for (const [i, row] of data.rows.entries()) {
    if (y + 23 > 775) {
      await savePage();
      startPage();
    }
    if (i % 2) rect(30, y, 535, 23, "#f4f7fb");
    cells(row, false);
  }
  await savePage();
  if (data.charts?.length) {
    startPage(true);
    data.extra.forEach(([label, value], i) => {
      const x = 30 + i % 3 * 180;
      const top = y + Math.floor(i / 3) * 40;
      text(label, x, top, 168, 9);
      text(value, x, top + 16, 168, 12, blue, true);
    });
    y += Math.ceil(data.extra.length / 3) * 40;
    for (const chart of data.charts) {
      ctx.drawImage(chart, 122, y, 351, 131);
      y += 137;
    }
    await savePage();
  }
  return finish();
}

export async function downloadReport(data) {
  saveFile(await reportPDF(data), data.filename);
}

export function saveFile(blob, filename) {
  const url = URL.createObjectURL(blob);
  const link = document.createElement("a");
  link.href = url;
  link.download = filename;
  link.click();
  setTimeout(() => URL.revokeObjectURL(url), 60000);
}
