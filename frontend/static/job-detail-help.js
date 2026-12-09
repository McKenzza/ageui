import { t } from "./i18n.js";
import { tooltipLabel } from "./tooltip.js";

const fields = new Map([
  ["job_number", ["jobID", "ID"]],
  ["job_name", ["jobName", "Name"]],
  ["status", ["status", "Status"]],
  ["qname", ["queue", "Queue"]],
  ["hostname", ["node", "Host"]],
  ["slots", ["slots", "Slots"]],
  ["owner", ["jobFieldOwner", "Owner"]],
  ["uid", ["jobFieldUID", "UID"]],
  ["group", ["jobFieldGroup", "Group"]],
  ["gid", ["jobFieldGID", "GID"]],
  ["start_time", ["jobFieldStart", "Start"]],
  ["submission_time", ["jobFieldSubmitted", "Submitted"]],
  ["end_time", ["jobFieldEnd", "End"]],
  ["runtime_seconds", ["historyRuntime", "Runtime"]],
  ["ru_wallclock", ["historyRuntime", "Runtime"]],
  ["submit_cmd", ["jobFieldSubmitCommand", "SubmitCommand"]],
  ["cwd", ["jobFieldDirectory", "Directory"]],
  ["sge_o_workdir", ["jobFieldSubmitDirectory", "SubmitDirectory"]],
  ["sge_o_host", ["jobFieldSubmitHost", "SubmitHost"]],
  ["submit_host", ["jobFieldSubmitHost", "SubmitHost"]],
  ["script_file", ["jobFieldScript", "Script"]],
  ["job_args", ["jobFieldArguments", "Arguments"]],
  ["stdout_path_list", ["jobFieldStdout", "Stdout"]],
  ["stderr_path_list", ["jobFieldStderr", "Stderr"]],
  ["hard resource_list", ["jobFieldHardResources", "HardResources"]],
  ["soft resource_list", ["jobFieldSoftResources", "SoftResources"]],
  ["hard_queue_list", ["jobFieldHardQueues", "HardQueues"]],
  ["soft_queue_list", ["jobFieldSoftQueues", "SoftQueues"]],
  ["usage", ["jobFieldUsage", "Usage"]],
  ["binding", ["jobFieldBinding", "Binding"]],
  ["exec_binding_list", ["jobBindingShow", "Binding"]],
  ["scheduling info", ["jobWaitingTitle", "Scheduling"]],
  ["error reason", ["jobFieldError", "Error"]],
  ["priority", ["jobFieldPriority", "Priority"]],
  ["exit_status", ["historyExit", "Exit"]],
  ["failed", ["historyFailedCode", "Failed"]],
  ["task_number", ["jobFieldTaskNumber", "TaskNumber"]],
  ["ru_utime", ["jobFieldUserCPU", "UserCPU"]],
  ["ru_stime", ["jobFieldSystemCPU", "SystemCPU"]],
  ["ru_maxrss", ["jobFieldMaxRSS", "MaxRSS"]],
  ["cpu", ["jobFieldCPUTime", "CPUTime"]],
  ["mem", ["jobFieldMemoryTime", "MemoryTime"]],
  ["io", ["jobFieldIO", "IO"]],
  ["project", ["jobProject", "Project"]],
  ["department", ["jobDepartment", "Department"]],
  ["account", ["jobAccount", "Account"]],
  ["parallel environment", ["jobRequestedPE", "RequestedPE"]],
  ["requested_pe_slots", ["jobRequestedSlots", "RequestedSlots", "-pe"]],
  ["granted_pe", ["jobGrantedPE", "GrantedPE"]],
  ["granted_slots", ["jobGrantedSlots", "GrantedSlots"]],
  ["job_class", ["jobClass", "JobClass"]],
  ["arid", ["jobReservation", "Reservation"]],
  ["checkpoint_name", ["jobCheckpoint", "Checkpoint"]],
  ["jid_predecessor_list", ["jobPredecessorJobs", "Predecessors"]],
  ["jid_ad_predecessor_list", ["jobPredecessorArrays", "ArrayPredecessors"]],
  ["jid_request_list", ["jobRequestedDependencies", "RequestedDependencies"]],
  ["hold_jid", ["jobRequestedDependencies", "RequestedDependencies"]],
  ["jid_ad_request_list", ["jobRequestedArrayDependencies", "RequestedArrayDependencies"]],
  ["hold_jid_ad", ["jobRequestedArrayDependencies", "RequestedArrayDependencies"]],
]);

export function jobDetailLabel(name) {
  const [, base = name, number] = /^(usage|binding|exec_binding_list|start_time|error reason)\s+(\d+)$/.exec(name) ?? [];
  const field = fields.get(base);
  if (!field) return tooltipLabel(name, name, t("jobFieldHelpFallback"));
  const [label, help, code = name] = field;
  const text = number ? `${t(label)} ${number}` : t(label);
  return tooltipLabel(text, code, t(`jobFieldHelp${help}`));
}
