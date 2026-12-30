package main

import (
	"context"
	"fmt"
	"net/http"
	"os/exec"
	"slices"
	"strconv"
	"strings"

	"ageui/internal/gridengine"
	"ageui/internal/logging"
)

type jobDetailField = gridengine.JobDetailField

func (g *gridEngine) jobDetails(ctx context.Context, id int) ([]jobDetailField, error) {
	query := exec.CommandContext(ctx, g.qstat, "-j", strconv.Itoa(id))
	query.Env = append(g.env[:len(g.env):len(g.env)], "LC_ALL=C")
	output, err := g.output(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("run Grid Engine qstat -j: %w", err)
	}
	return gridengine.ParseJobDetails(string(output)), nil
}

func (a *application) serveJobDetails(w http.ResponseWriter, r *http.Request, token, owner, rawID string) {
	id, err := strconv.Atoi(rawID)
	jobs, _, _, _ := a.jobs.forOwner(owner)
	if err != nil || id <= 0 || !slices.ContainsFunc(jobs, func(job job) bool { return job.ID == id }) {
		if err == nil && id > 0 {
			a.jobNotVisible(r, int64(id), "details")
		}
		writeError(w, http.StatusNotFound, "job_not_found", "Задание не найдено.")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), gridEngineTimeout)
	defer cancel()
	fields, err := a.jobDetails(ctx, id)
	if err != nil {
		if r.Context().Err() == nil {
			logging.RequestLogger(r.Context()).WarnContext(r.Context(), "grid_engine_job_details_failed",
				"timeout", ctx.Err() == context.DeadlineExceeded)
		}
		writeError(w, http.StatusBadGateway, "job_details_unavailable", "Не удалось получить сведения о задании.")
		return
	}

	// The snapshot can outlive a job. Verify the live record before exposing any fields.
	if !verifiedJobDetails(fields, owner, id) {
		a.jobNotVisible(r, int64(id), "details")
		writeError(w, http.StatusNotFound, "job_not_found", "Задание не найдено.")
		return
	}
	if !a.sessionValid(w, r, token) {
		return
	}
	fields = slices.DeleteFunc(fields, func(field jobDetailField) bool {
		return field.Name == "job_number" || field.Value == ""
	})
	for i := range fields {
		if fields[i].Name == "submission_time" || fields[i].Name == "start_time" || strings.HasPrefix(fields[i].Name, "start_time ") {
			fields[i].Timestamp = shareSubmissionTime(fields[i].Value)
		}
		if fields[i].Name == "scheduling info" {
			fields[i].WaitingReasons = summarizeJobWaiting(schedulingInfo(fields), false)
		}
	}
	if a.shares != nil {
		w.Header().Set("X-AgeUI-Job-Sharing", "true")
	}
	writeJSON(w, http.StatusOK, fields)
}

func verifiedJobDetails(fields []jobDetailField, owner string, id int) bool {
	var owners, ids int
	var liveOwner, liveID string
	for _, field := range fields {
		switch field.Name {
		case "owner":
			owners++
			liveOwner = field.Value
		case "job_number":
			ids++
			liveID = field.Value
		}
	}
	return owners == 1 && ids == 1 && liveOwner == owner && liveID == strconv.Itoa(id)
}
