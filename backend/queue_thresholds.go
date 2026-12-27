package main

import (
	"context"
	"errors"
	"net/http"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

var thresholdPatterns = map[string]*regexp.Regexp{
	"INT":    regexp.MustCompile(`^(0|[1-9][0-9]*)$`),
	"DOUBLE": regexp.MustCompile(`^(0|[1-9][0-9]*)(\.[0-9]+)?$`),
	"MEMORY": regexp.MustCompile(`^(0|[1-9][0-9]*)(\.[0-9]+)?[kKmMgGtT]?$`),
	"TIME":   regexp.MustCompile(`^(0|[1-9][0-9]*)(:[0-5][0-9]:[0-5][0-9])?$`),
}

func validThreshold(kind, value string) bool {
	pattern := thresholdPatterns[kind]
	if pattern == nil || len(value) > 32 || !pattern.MatchString(value) {
		return false
	}
	switch kind {
	case "INT":
		_, err := strconv.ParseUint(value, 10, 31)
		return err == nil
	case "TIME":
		hours, _, clock := strings.Cut(value, ":")
		n, err := strconv.ParseUint(hours, 10, 32)
		return err == nil && (!clock || n < (1<<32)/3600)
	}
	return true
}

func (g *gridEngine) thresholdResources(ctx context.Context) (map[string]string, error) {
	ctx, cancel := context.WithTimeout(ctx, gridEngineTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join(filepath.Dir(g.qstat), "qconf"), "-sc")
	cmd.Env = append(g.env[:len(g.env):len(g.env)], "LC_ALL=C")
	var output configOutput
	cmd.Stdout = &output
	if err := g.runCommand(ctx, cmd.Path, cmd.Run); err != nil {
		return nil, err
	}
	resources := map[string]string{}
	for line := range strings.Lines(output.String()) {
		fields := strings.Fields(line)
		if len(fields) == 0 || strings.HasPrefix(fields[0], "#") {
			continue
		}
		if len(resources) >= 4096 || len(fields) < 3 || !complexNamePattern.MatchString(fields[0]) || resources[fields[0]] != "" {
			return nil, errors.New("invalid complex catalog")
		}
		if thresholdPatterns[fields[2]] != nil {
			resources[fields[0]] = fields[2]
		}
	}
	if len(resources) == 0 {
		return nil, errors.New("no numeric resources")
	}
	return resources, nil
}

var thresholdSuffix = regexp.MustCompile(`^(,\s*\[@?[\w.-]+=(NONE|[\w.-]+=[\w.:-]+(,\s*[\w.-]+=[\w.:-]+)*)\])*$`)

// Split only before the first override. Commas also separate resources
// inside both the default and each individual host or group definition.
func thresholdDefaults(raw string) ([]string, string, bool) {
	base, suffix := raw, ""
	if i := strings.IndexByte(raw, '['); i >= 0 {
		j := strings.LastIndexByte(raw[:i], ',')
		if j < 0 || !thresholdSuffix.MatchString(raw[j:]) {
			return nil, "", false
		}
		base, suffix = raw[:j], raw[j:]
	}
	if base == "NONE" {
		return nil, suffix, true
	}
	entries := strings.Split(base, ",")
	seen := map[string]bool{}
	for i, v := range entries {
		entries[i] = strings.TrimSpace(v)
		name, value, ok := strings.Cut(entries[i], "=")
		if !ok || !complexNamePattern.MatchString(name) || seen[name] || !thresholdLiteral.MatchString(value) {
			return nil, "", false
		}
		seen[name] = true
	}
	return entries, suffix, true
}

var thresholdLiteral = regexp.MustCompile(`^[A-Za-z0-9_.:-]+$`)

func (a *application) thresholdChange(w http.ResponseWriter, ctx context.Context, edit *queueEdit, change string) bool {
	name, value, _ := strings.Cut(change, "=")
	resources, err := a.admin.engine.thresholdResources(ctx)
	if err != nil {
		writeError(w, 503, "queue_config_unavailable", "Ресурсы недоступны.")
		return false
	}
	kind := resources[name]
	if kind == "" || value != "NONE" && !validThreshold(kind, value) {
		writeError(w, 400, "invalid_threshold", "Проверьте ресурс и порог нагрузки.")
		return false
	}
	entries, suffix, ok := thresholdDefaults(edit.Before)
	if !ok || len(edit.Before) > 65536 {
		writeError(w, 409, "admin_preview_changed", "Обновите конфигурацию очереди.")
		return false
	}
	result := []string{}
	found := false
	for _, entry := range entries {
		if strings.HasPrefix(entry, name+"=") {
			found = true
			if value != "NONE" {
				result = append(result, change)
			}
		} else {
			result = append(result, entry)
		}
	}
	if !found && value != "NONE" {
		result = append(result, change)
	}
	base := strings.Join(result, ",")
	if base == "" {
		base = "NONE"
	}
	edit.After = base + suffix
	edit.ResourceType = kind
	return true
}
