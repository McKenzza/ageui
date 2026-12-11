export function shareToken() {
  const token = location.hash.slice(1);
  return /^[A-Za-z0-9_-]{22}$/.test(token) ? token : "";
}
