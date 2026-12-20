// Resolve the profile before calendars or reports compute their initial ranges.
async function loadProfile() {
  try {
    const response = await fetch("/api/profile", { signal: AbortSignal.timeout(4500) });
    if (!response.ok) return;
    const profile = await response.json();
    if (!profile.user) return;
    if (!profile.persistent) {
      profile.startTab = localStorage.getItem(startTabKey(profile)) || "last";
      profile.timezone = localStorage.getItem("ageui.timezone." + profile.user) || "";
    }
    if (profile.timezone) new Intl.DateTimeFormat("en", { timeZone: profile.timezone });
    return profile;
  } catch {
    // The rest of the application remains usable if preferences are unavailable.
  }
}

export function startTabKey({ cluster, user }) {
  return "ageui.startTab." + JSON.stringify([cluster, user]);
}

export const profile = await loadProfile();
export const browserZone = Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC";
export const timeZone = profile?.timezone || browserZone;

export async function saveZone(timezone) {
  if (!profile.persistent) {
    localStorage.setItem("ageui.timezone." + profile.user, timezone);
    return;
  }
  const response = await fetch("/api/profile", {
    method: "POST", body: new URLSearchParams({ user: profile.user, timezone }),
    signal: AbortSignal.timeout(5000),
  });
  if (!response.ok) throw new Error("Profile update failed");
}

export function dateFormat(language, options) {
  return new Intl.DateTimeFormat(language, { ...options, timeZone });
}

const clock = dateFormat("en-GB", {
  year: "numeric", month: "2-digit", day: "2-digit",
  hour: "2-digit", minute: "2-digit", second: "2-digit", hourCycle: "h23",
});

export function wallTime(value) {
  const p = Object.fromEntries(clock.formatToParts(value).map(part => [part.type, part.value]));
  return p.year + "-" + p.month + "-" + p.day + "T" + p.hour + ":" + p.minute + ":" + p.second;
}

// Calendar Date objects carry civil dates only. Resolve each boundary independently
// since a day containing a clock change may be shorter or longer than 24 hours.
export function calendarDate(value = Date.now()) {
  const [year, month, day] = wallTime(value).slice(0, 10).split("-").map(Number);
  return new Date(year, month - 1, day);
}

export function wallSeconds(value, boundary = false) {
  const target = Date.parse(value + "Z");
  if (!Number.isFinite(target)) return NaN;
  const offset = ms => Date.parse(wallTime(ms) + "Z") - ms;
  // Try the earlier offset first for a repeated hour. Reject nonexistent
  // manual times, but advance a skipped midnight to the first valid time.
  const before = target - offset(target - 86400000);
  if (before + offset(before) === target) return before / 1000;
  const after = target - offset(target + 86400000);
  if (after + offset(after) === target) return after / 1000;
  if (!boundary) return NaN;
  let lo = after / 1000, hi = before / 1000;
  while (hi - lo > 1) {
    const mid = Math.floor((lo + hi) / 2);
    if (mid * 1000 + offset(mid * 1000) < target) lo = mid;
    else hi = mid;
  }
  return hi;
}

export function dayStart(date) {
  const day = Date.UTC(date.getFullYear(), date.getMonth(), date.getDate());
  return wallSeconds(new Date(day).toISOString().slice(0, 16), true);
}
