package main

import (
	"context"
	"encoding/xml"
	"fmt"
	"os/exec"
	"strconv"
)

// qstat -j -xml reports the internal unsigned priority, offset by BASE_PRIORITY.
// Only decode the identity and assigned priority. JAT_prio is a scheduler score.
func (g *gridEngine) assignedPriority(ctx context.Context, p adminJobPlan) (int, error) {
	cmd := exec.CommandContext(ctx, g.qstat, "-xml", "-j", strconv.Itoa(p.ID))
	cmd.Env = g.env
	data, err := g.output(ctx, cmd)
	if err != nil {
		return 0, err
	}
	var result struct {
		Jobs []struct {
			ID        int    `xml:"JB_job_number"`
			Owner     string `xml:"JB_owner"`
			Name      string `xml:"JB_job_name"`
			Submitted string `xml:"JB_submission_time"`
			Priority  *int   `xml:"JB_priority"`
		} `xml:"djob_info>element"`
	}
	if xml.Unmarshal(data, &result) != nil || len(result.Jobs) != 1 {
		return 0, fmt.Errorf("invalid job details")
	}
	j := result.Jobs[0]
	submitted := shareSubmissionTime(p.Submitted)
	if j.ID != p.ID || j.Owner != p.Owner || j.Name != p.Name ||
		submitted == 0 || shareSubmissionTime(j.Submitted) != submitted ||
		j.Priority == nil || *j.Priority < 1 || *j.Priority > 2048 {
		return 0, fmt.Errorf("unverified job priority")
	}
	return *j.Priority - 1024, nil
}

func parsePriority(s string) (int, bool) {
	n, err := strconv.Atoi(s)
	return n, err == nil && strconv.Itoa(n) == s && n >= -1023 && n <= 1024
}
