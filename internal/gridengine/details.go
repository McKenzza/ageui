package gridengine

import (
	"encoding/xml"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

type JobWaitingReason struct {
	Key         string            `json:"key"`
	Count       int               `json:"count,omitempty"`
	Environment string            `json:"environment,omitempty"`
	Values      map[string]string `json:"values,omitempty"`
}

type JobDetailField struct {
	Name           string             `json:"name"`
	Value          string             `json:"value"`
	Timestamp      int64              `json:"timestamp,omitempty"`
	WaitingReasons []JobWaitingReason `json:"waiting_reasons,omitempty"`
}

var jobDetailNames = []string{
	"start_time", "submission_time", "submit_cmd", "owner", "uid", "group", "gid",
	"cwd", "sge_o_workdir", "sge_o_host", "script_file", "job_args",
	"parallel environment", "granted_pe", "granted parallel environment", "granted_slots", "slots",
	"jid_predecessor_list", "jid_ad_predecessor_list", "jid_request_list", "jid_ad_request_list",
	"hold_jid", "hold_jid_ad", "job_class", "job class", "ar", "ar_id", "arid", "advance reservation",
	"checkpoint_name", "checkpoint_name_type", "checkpoint environment", "checkpoint object",
	"hard resource_list", "soft resource_list",
	"hard_queue_list", "soft_queue_list", "usage", "binding", "exec_binding_list",
	"project", "department", "account", "stdout_path_list", "stderr_path_list",
	"scheduling info", "error reason",
}

func ParseJobDetails(output string) []JobDetailField {
	var fields []JobDetailField
	current := -1
	for _, line := range strings.Split(output, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		if line[0] == ' ' || line[0] == '\t' {
			if current >= 0 {
				fields[current].Value += "\n" + strings.TrimSpace(line)
			}
			continue
		}
		current = -1
		name, value, found := strings.Cut(line, ":")
		if !found {
			continue
		}
		name = strings.TrimSpace(name)
		if name == "scheduling_info" {
			name = "scheduling info"
		}
		base := name
		for _, prefix := range []string{"usage", "binding", "exec_binding_list", "start_time", "error reason"} {
			if suffix, ok := strings.CutPrefix(name, prefix+" "); ok {
				if _, err := strconv.Atoi(strings.TrimSpace(suffix)); err == nil {
					base = prefix
				}
			}
		}
		if base != "job_number" && !slices.Contains(jobDetailNames, base) {
			continue
		}
		current = len(fields)
		fields = append(fields, JobDetailField{Name: name, Value: strings.TrimSpace(value)})
	}
	return fields
}

type PriorityDetails struct {
	ID        int    `xml:"JB_job_number"`
	Owner     string `xml:"JB_owner"`
	Name      string `xml:"JB_job_name"`
	Submitted string `xml:"JB_submission_time"`
	Priority  *int   `xml:"JB_priority"`
}

func ParsePriorityDetails(data []byte) (PriorityDetails, error) {
	var result struct {
		Jobs []PriorityDetails `xml:"djob_info>element"`
	}
	if xml.Unmarshal(data, &result) != nil || len(result.Jobs) != 1 {
		return PriorityDetails{}, fmt.Errorf("invalid job details")
	}
	return result.Jobs[0], nil
}
