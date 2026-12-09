const memoryPowers = ["", "K", "M", "G", "T", "P", "E"];

export function memoryBytes(value) {
  const match = /^(\d+(?:\.\d+)?)\s*([KMGTPE]?)(?:i?B)?$/i.exec(value ?? "");
  if (!match) return undefined;
  const bytes = Number(match[1]) * 1024 ** memoryPowers.indexOf(match[2].toUpperCase());
  return Number.isFinite(bytes) ? bytes : undefined;
}

export function formatMemory(bytes, number) {
  const units = ["B", "KiB", "MiB", "GiB", "TiB", "PiB"];
  let unit = 0;
  while (bytes >= 1024 && unit < units.length - 1) {
    bytes /= 1024;
    unit++;
  }
  return `${number.format(bytes)} ${units[unit]}`;
}
