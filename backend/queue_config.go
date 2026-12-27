package main

import (
	"context"
	"errors"
	"net/http"
	"os/exec"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

type queueSetting struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type configOutput struct{ strings.Builder }

func (b *configOutput) Write(p []byte) (int, error) {
	if b.Len()+len(p) > 1<<20 {
		return 0, errors.New("queue configuration too large")
	}
	return b.Builder.Write(p)
}

// Preserve unknown attributes, command arguments, and the order of overrides.
func parseQueueConfig(name, raw string) ([]queueSetting, error) {
	invalid := errors.New("invalid queue configuration")
	if !utf8.ValidString(raw) || strings.ContainsRune(raw, 0) {
		return nil, invalid
	}
	seen := map[string]bool{}
	var settings []queueSetting
	var line strings.Builder
	for part := range strings.Lines(raw) {
		part = strings.TrimSpace(part)
		if part == "" || strings.HasPrefix(part, "#") {
			continue
		}
		text, more := strings.CutSuffix(part, "\\")
		line.WriteString(text)
		if more {
			line.WriteByte(' ')
			continue
		}
		field := line.String()
		line.Reset()
		i := strings.IndexAny(field, " \t")
		if i < 1 || len(settings) >= 1024 {
			return nil, invalid
		}
		key, value := field[:i], strings.TrimSpace(field[i:])
		if !complexNamePattern.MatchString(key) || seen[key] || value == "" || key == "qname" && value != name {
			return nil, invalid
		}
		seen[key] = true
		settings = append(settings, queueSetting{key, value})
	}
	if line.Len() != 0 || !seen["qname"] || !seen["hostlist"] {
		return nil, invalid
	}
	return settings, nil
}

func (g *gridEngine) queueConfig(ctx context.Context, name string) ([]queueSetting, error) {
	ctx, cancel := context.WithTimeout(ctx, gridEngineTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join(filepath.Dir(g.qstat), "qconf"), "-sq", name)
	cmd.Env = append(g.env[:len(g.env):len(g.env)], "LC_ALL=C")
	var output configOutput
	cmd.Stdout = &output
	if err := g.runCommand(ctx, cmd.Path, cmd.Run); err != nil {
		return nil, err
	}
	return parseQueueConfig(name, output.String())
}

func (a *application) serveQueueConfig(w http.ResponseWriter, r *http.Request, owner, token string) {
	w.Header().Set("Cache-Control", "no-store")
	if a.admin == nil {
		permissionResult(w, false, nil)
		return
	}
	query := r.URL.Query()
	name := query.Get("queue")
	if len(query) != 1 || len(query["queue"]) != 1 || len(name) > 255 || !complexNamePattern.MatchString(name) {
		writeError(w, 400, "invalid_queue", "Некорректное имя очереди.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*gridEngineTimeout)
	defer cancel()
	r = r.WithContext(ctx)
	var ac access
	if !a.authorizeAdmin(w, r, owner, token, false, &ac) {
		return
	}
	settings, err := a.admin.engine.queueConfig(ctx, name)
	if err != nil {
		writeError(w, 503, "queue_config_unavailable", "Конфигурация очереди недоступна.")
		return
	}
	var resources map[string]string
	var lists, hosts []string
	if a.admin.queueChanges && ac.roles&managerMask != 0 && ac.can(queuesConfigure) {
		// Leave time for the final permission check if optional catalogs stall.
		catalogCtx, stop := context.WithTimeout(ctx, gridEngineTimeout/2)
		defer stop()
		if _, _, ok := thresholdDefaults(queueSettingValue(settings, "load_thresholds")); ok {
			resources, _ = a.admin.engine.thresholdResources(catalogCtx)
		}
		if hasQueueACLs(settings) {
			lists, _ = a.admin.engine.queueACLs(catalogCtx)
		}
		if _, ok := hostEntries(queueSettingValue(settings, "hostlist")); ok {
			hosts, _ = a.admin.engine.hostCatalog(catalogCtx)
		}
	}
	if !a.authorizeAdmin(w, r, owner, token, false, &ac) {
		return
	}
	if ac.roles&managerMask == 0 || !ac.can(queuesConfigure) {
		resources = nil
		lists = nil
		hosts = nil
	}
	writeJSON(w, 200, struct {
		HostEntries []string          `json:"hostEntries,omitempty"`
		AccessLists []string          `json:"accessLists,omitempty"`
		Resources   map[string]string `json:"thresholdResources,omitempty"`
		Queue       string            `json:"queue"`
		Settings    []queueSetting    `json:"settings"`
		Revision    string            `json:"revision"`
	}{hosts, lists, resources, name, settings, queueRevision(settings)})
}

func (g *gridEngine) queueCatalog(ctx context.Context, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, gridEngineTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join(filepath.Dir(g.qstat), "qconf"), args...)
	cmd.Env = append(g.env[:len(g.env):len(g.env)], "LC_ALL=C")
	var output configOutput
	cmd.Stdout = &output
	if err := g.runCommand(ctx, cmd.Path, cmd.Run); err != nil {
		return "", err
	}
	return output.String(), nil
}
