export function activeDurationStart(job) {
  return job.status === "pending" ? job.submitted_at : job.started_at;
}

let language;
let units;

export function formatDuration(seconds) {
  if (!Number.isFinite(seconds) || seconds < 0) return "—";

  const locale = document.documentElement.lang;
  if (locale !== language) {
    language = locale;
    units = ["day", "hour", "minute"].map(unit =>
      new Intl.NumberFormat(locale, { style: "unit", unit, unitDisplay: "narrow" })
    );
  }
  const minutes = Math.floor(seconds / 60);
  const parts = [Math.floor(minutes / 1440), Math.floor(minutes / 60) % 24, minutes % 60];
  const first = parts[0] ? 0 : parts[1] ? 1 : 2;
  return parts.slice(first).map((value, i) => units[first + i].format(value)).join(" ");
}
