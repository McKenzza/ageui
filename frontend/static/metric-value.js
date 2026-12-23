// Split only formatted metrics. The same punctuation can group thousands in another locale.
const fractions = new Map();
export function metricParts(value, lang = document.documentElement.lang) {
  if (!fractions.has(lang)) {
    const decimal = new Intl.NumberFormat(lang).formatToParts(1.1).find(p => p.type === "decimal").value;
    fractions.set(lang, new RegExp(`(?<=\\d[${decimal}])(\\d+)`, "g"));
  }
  return String(value).split(fractions.get(lang));
}

export function metricValue(value, lang) {
  const parts = metricParts(value, lang);
  if (parts.length === 1) return parts[0];
  const result = document.createElement("span");
  parts.forEach((text, i) => {
    if (i % 2) {
      const digits = document.createElement("span");
      digits.className = "metric-fraction";
      digits.textContent = text;
      result.append(digits);
    } else result.append(text);
  });
  return result;
}
