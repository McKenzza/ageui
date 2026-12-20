export function chartPoints(points, step, slots = false) {
  const values = [];
  for (const point of points) {
    const previous = values.at(-1);
    if (previous && point.at - previous.x > step) {
      values.push({ x: previous.x + step, y: null });
    }
    const used = slots ? point.used_slots : point.used;
    const total = slots ? point.total_slots : point.total;
    const y = total > 0 ? Math.min(100, 100 * used / total) : null;
    values.push({ x: point.at, y, used, total, peak: point.peak_percent });
  }
  return values;
}
