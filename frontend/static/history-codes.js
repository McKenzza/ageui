import { attachTooltip } from "./tooltip.js";
import { t } from "./i18n.js";

const exitCodes = new Map([
  [1, ["error", "exitCodeError"]],
  [2, ["warning", "exitCodeUsage"]],
  [124, ["warning", "exitCodeTimeout"]],
  [125, ["warning", "exitCodeTimeoutFailed"]],
  [126, ["warning", "exitCodeCannotExecute"]],
  [127, ["warning", "exitCodeNotFound"]],
]);

const signals = new Map([
  [129, ["signal", "SIGHUP"]],
  [130, ["signal", "SIGINT"]],
  [131, ["signal", "SIGQUIT"]],
  [132, ["error", "SIGILL"]],
  [134, ["error", "SIGABRT"]],
  [135, ["error", "SIGBUS"]],
  [136, ["error", "SIGFPE"]],
  [137, ["error", "SIGKILL"]],
  [138, ["signal", "SIGUSR1"]],
  [139, ["error", "SIGSEGV"]],
  [141, ["signal", "SIGPIPE"]],
  [143, ["signal", "SIGTERM"]],
  [152, ["error", "SIGXCPU"]],
  [153, ["error", "SIGXFSZ"]],
]);

const schedulerCodes = new Map([
  [0, ["neutral", "schedulerNoFailure"]],
  ...[1, 3, 4, 5, 6, 7, 8, 9, 10, 11].map(code => [code, ["warning", "schedulerStartup"]]),
  ...[12, 13, 14, 15, 16].map(code => [code, ["warning", "schedulerCleanup"]]),
  [17, ["signal", "schedulerSignal"]],
  [19, ["warning", "schedulerMissingExit"]],
  ...[24, 25, 30].map(code => [code, ["signal", "schedulerRescheduled"]]),
  [26, ["warning", "schedulerOutput"]],
  [27, ["warning", "schedulerShell"]],
  [28, ["warning", "schedulerDirectory"]],
  [37, ["error", "schedulerMasterLimit"]],
  [44, ["error", "schedulerRuntimeLimit"]],
  [45, ["error", "schedulerCPULimit"]],
  [46, ["error", "schedulerVirtualMemory"]],
  [47, ["error", "schedulerResidentMemory"]],
  [48, ["signal", "schedulerForcedDeletion"]],
  [49, ["error", "schedulerRetryLimit"]],
  ...[50, 51, 53].map(code => [code, ["warning", "schedulerContainer"]]),
  [52, ["error", "schedulerCgroupMemory"]],
  ...[100, 101, 102, 103].map(code => [code, ["error", "schedulerExecution"]]),
]);

function badge(code, tone, explanation, label) {
  const element = document.createElement("span");
  element.className = `history-code history-code-${tone}`;
  element.textContent = String(code);
  const heading = `${t(label)} · ${code}`;
  element.tabIndex = 0;
  element.setAttribute("role", "img");
  element.setAttribute("aria-label", `${heading}. ${explanation}`);
  attachTooltip(element, { label: heading, content: explanation, tone });
  return element;
}

function exitInfo(code, failed) {
  const exitBadge = (tone, explanation) => [tone, explanation];
  if (failed === 48) return exitBadge("neutral", t("exitCodeUndefined"));
  if (code === 0) return exitBadge(failed === 0 ? "success" : "neutral", t(failed === 0 ? "exitCodeSuccess" : "exitCodeZeroWithFailure"));

  const signal = signals.get(code);
  if (signal) return exitBadge(signal[0], t("exitCodeSignal", { signal: signal[1] }));
  const [tone, key] = exitCodes.get(code) ?? ["neutral", "exitCodeUnknown"];
  return exitBadge(tone, t(key));
}

export function exitCodeBadge(code, failed) {
  return badge(code, ...exitInfo(code, failed), "historyExit");
}

export function completionText(code, failed) {
  return [exitInfo(code, failed)[1], t(schedulerCodes.get(failed)?.[1] ?? "schedulerUnknown")];
}

export function schedulerCodeBadge(code) {
  const [tone, key] = schedulerCodes.get(code) ?? ["neutral", "schedulerUnknown"];
  return badge(code, tone, t(key), "historyFailedCode");
}
