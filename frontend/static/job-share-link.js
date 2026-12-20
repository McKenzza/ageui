export function shareToken() {
  const token = location.hash.slice(1);
  return /^[A-Za-z0-9_-]{22}$/.test(token) ? token : "";
}

// Preserve only supported local catalog links across authentication.
export function loginPath() {
  const params = new URLSearchParams(location.search);
  const object = ["queue", "node"].find(key => params.get(key));
  return object ? "/login?" + new URLSearchParams({ [object]: params.get(object) }) : "/login";
}
