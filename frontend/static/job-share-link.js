export function shareToken() {
  const token = location.hash.slice(1);
  return /^[A-Za-z0-9_-]{22}$/.test(token) ? token : "";
}

// Only retain supported local destinations across sign-in.
export function localDestination(search) {
  const params = new URLSearchParams(search);
  const object = ["queue", "node"].find(key => params.get(key));
  if (object) return "?" + new URLSearchParams({ [object]: params.get(object) });
  const job = params.get("job");
  const submitted = params.get("submitted");
  if (!/^[1-9]\d{0,14}$/.test(job) || !/^[1-9]\d{0,11}$/.test(submitted)) return "";
  const result = new URLSearchParams({ job, submitted });
  if (params.get("completed") === "1") result.set("completed", "1");
  return "?" + result;
}

export function loginPath() {
  return "/login" + localDestination(location.search);
}
