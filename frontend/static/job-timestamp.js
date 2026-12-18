import { timeZone } from "./time-zone.js";
const formatters = new Map();
const months = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];

function qstatTimestamp(value) {
  const numeric = /^(\d{1,2})\/(\d{1,2})\/(\d{4})\s+(\d{2}:\d{2}:\d{2}(?:\.\d+)?)$/.exec(value);
  if (numeric) {
    const [, month, day, year, time] = numeric;
    return `${year}-${month.padStart(2, "0")}-${day.padStart(2, "0")}T${time}Z`;
  }

  const textual = /^(?:[A-Za-z]{3}\s+)?([A-Za-z]{3})\s+(\d{1,2})\s+(\d{2}:\d{2}:\d{2})\s+(\d{4})$/.exec(value);
  if (textual) {
    const [, month, day, time, year] = textual;
    const index = months.indexOf(month);
    if (index !== -1) return `${year}-${String(index + 1).padStart(2, "0")}-${day.padStart(2, "0")}T${time}Z`;
  }

  const iso = /^(\d{4}-\d{2}-\d{2})[T ](\d{2}:\d{2}:\d{2}(?:\.\d+)?)(Z|[+-]\d{2}:?\d{2})?$/.exec(value);
  return iso ? `${iso[1]}T${iso[2]}${iso[3] ?? "Z"}` : undefined;
}

function timestampFormatter(language, timeZone) {
  const key = `${language}/${timeZone ?? "local"}`;
  if (!formatters.has(key)) {
    const options = language === "ru" ? {
      day: "2-digit", month: "long", year: "numeric",
      hour: "2-digit", minute: "2-digit", second: "2-digit", hourCycle: "h23",
    } : { dateStyle: "medium", timeStyle: "medium" };
    formatters.set(key, new Intl.DateTimeFormat(language, { ...options, timeZone }));
  }
  return formatters.get(key);
}

export function formatJobTimestamp(value) {
  if (value == null || value === "") return "";
  if (typeof value === "number" && !(value > 0 && value < 253402300800)) return "";
  const language = document.documentElement.lang;
  const raw = typeof value === "string" ? value.trim() : "";
  const input = typeof value === "number" ? value * 1000 : qstatTimestamp(raw);
  if (input === undefined) return raw;
  const date = new Date(input);
  if (!Number.isFinite(date.getTime())) return raw;

  // A scheduler timestamp without an offset already expresses local wall-clock time.
  const hasOffset = typeof value === "number" || /(?:Z|[+-]\d{2}:?\d{2})$/.test(raw);
  const formatter = timestampFormatter(language, hasOffset ? timeZone : "UTC");
  if (language === "ru") {
    const parts = Object.fromEntries(formatter.formatToParts(date).map(({ type, value }) => [type, value]));
    return `${parts.day} ${parts.month} ${parts.year} ${parts.hour}:${parts.minute}:${parts.second}`;
  }
  return formatter.format(date);
}
