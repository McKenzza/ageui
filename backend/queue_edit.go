package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// A ticket binds the complete definition read by the editor and the exact
// proposed change. Never accept a queue definition or command from the client.
type queueEdit struct {
	AffectedHosts []string `json:"affectedHosts,omitempty"`
	ResourceType  string   `json:"resourceType,omitempty"`
	Queue         string   `json:"queue"`
	Revision      string   `json:"revision"`
	Field         string   `json:"field"`
	Before        string   `json:"before"`
	After         string   `json:"after"`
}

func queueRevision(settings []queueSetting) string {
	data, _ := json.Marshal(settings)
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:])
}

func validQueueEdit(form url.Values) bool {
	for _, field := range []string{"queue", "field", "value", "revision"} {
		if len(form[field]) != 1 {
			return false
		}
	}
	name := form.Get("queue")
	revision := form.Get("revision")
	if len(name) > 255 || !complexNamePattern.MatchString(name) || len(revision) != 64 {
		return false
	}
	if _, err := hex.DecodeString(revision); err != nil {
		return false
	}
	raw := form.Get("value")
	if form.Get("field") == "hostlist" {
		op, name, ok := strings.Cut(raw, "=")
		return ok && (op == "add" || op == "remove") && validHostEntry(name)
	}
	if aclField(form.Get("field")) {
		op, name, ok := strings.Cut(raw, "=")
		return ok && (op == "add" || op == "remove") && validACLName(name)
	}
	if form.Get("field") == "load_thresholds" {
		name, value, ok := strings.Cut(raw, "=")
		return ok && len(name) <= 255 && complexNamePattern.MatchString(name) && len(value) <= 32 && thresholdLiteral.MatchString(value)
	}
	return validQueueNumber(form.Get("field"), raw)
}

func validQueueNumber(field, raw string) bool {
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || strconv.FormatInt(n, 10) != raw {
		return false
	}
	switch field {
	case "seq_no":
		return n >= 0 && n <= 4294967295
	case "slots":
		return n >= 1 && n <= 65535
	case "priority":
		return n >= -20 && n <= 20
	default:
		return false
	}
}

// Reject unrecognized suffixes instead of guessing at inheritance. Only the
// default is sent to -mattr. Host and group entries remain owned by Grid Engine.
var unsignedSetting = regexp.MustCompile(`^[0-9]+(,\s*\[@?[A-Za-z0-9_.-]+=[0-9]+\])*$`)

var prioritySetting = regexp.MustCompile(`^-?[0-9]+(,\s*\[@?[A-Za-z0-9_.-]+=-?[0-9]+\])*$`)

func validQueueSetting(field, value string) bool {
	if aclField(field) {
		_, _, ok := aclDefaults(value)
		return ok
	}
	if field == "load_thresholds" {
		_, _, ok := thresholdDefaults(value)
		return ok
	}
	if field == "priority" {
		return prioritySetting.MatchString(value)
	}
	return unsignedSetting.MatchString(value)
}

func queueSettingValue(settings []queueSetting, field string) string {
	for _, setting := range settings {
		if setting.Name == field {
			return setting.Value
		}
	}
	return ""
}

func (g *gridEngine) applyQueueEdit(ctx context.Context, edit queueEdit, value string) bool {
	run, cancel := context.WithTimeout(ctx, gridEngineTimeout)
	defer cancel()
	operation := "-mattr"
	if edit.Field == "hostlist" {
		op, target, _ := strings.Cut(value, "=")
		operation = "-aattr"
		if op == "remove" {
			operation = "-dattr"
		}
		value = target
	} else if aclField(edit.Field) || edit.Field == "load_thresholds" {
		// Replace the entire list so removal also works. Only the server
		// constructs the override suffix, from the just-verified revision.
		operation = "-rattr"
		value = strings.Join(strings.Fields(edit.After), "")
	}
	cmd := exec.CommandContext(run, filepath.Join(filepath.Dir(g.qstat), "qconf"), operation, "queue", edit.Field, value, edit.Queue)
	cmd.Env = append(g.env[:len(g.env):len(g.env)], "LC_ALL=C")
	run = expectedWrite(run, agentWrite{Expected: edit.Revision})
	if err := g.run(run, cmd); err != nil {
		if errors.Is(err, errAgentUncertain) {
			verify, stop := context.WithTimeout(context.WithoutCancel(ctx), gridEngineTimeout)
			defer stop()
			observed, readErr := g.queueConfig(verify, edit.Queue)
			slog.Warn("agent_queue_edit_outcome_unknown", "read_back", readErr == nil, "matches", readErr == nil && edit.matchesSettings(observed))
		}
		return false
	}
	updated, err := g.queueConfig(ctx, edit.Queue)
	if err != nil {
		return false
	}
	return edit.matchesSettings(updated)
}

func (edit queueEdit) matchesSettings(updated []queueSetting) bool {
	// qconf can wrap the same list at different commas after a length change.
	actual := queueSettingValue(updated, edit.Field)
	if edit.Field == "hostlist" {
		return sameHostEntries(actual, edit.After)
	}
	return validQueueSetting(edit.Field, actual) && strings.Join(strings.Fields(actual), "") == strings.Join(strings.Fields(edit.After), "")
}

func (a *application) serveQueueEdit(w http.ResponseWriter, r *http.Request, owner string, key [32]byte, prior []byte, authorize func() bool) {
	ctx := r.Context()
	form := r.PostForm
	edit := queueEdit{Queue: form.Get("queue"), Revision: form.Get("revision"), Field: form.Get("field")}
	settings, err := a.admin.engine.queueConfig(ctx, edit.Queue)
	if err != nil {
		writeError(w, 503, "queue_config_unavailable", "Конфигурация очереди недоступна.")
		return
	}
	conflict := func() {
		writeError(w, 409, "admin_preview_changed", "Обновите конфигурацию очереди.")
	}
	if queueRevision(settings) != edit.Revision {
		conflict()
		return
	}
	edit.Before = queueSettingValue(settings, edit.Field)
	value := form.Get("value")
	if edit.Field == "hostlist" {
		if err := a.membershipChange(ctx, &edit, value); err != nil {
			if errors.Is(err, errHostConflict) {
				writeError(w, 409, "queue_host_conflict", "Проверьте состав очереди, задачи, резервы и Drain.")
			} else {
				writeError(w, 503, "admin_snapshot_unavailable", "Состояние узлов недоступно.")
			}
			return
		}
	} else if aclField(edit.Field) {
		if !a.aclChange(w, ctx, &edit, value) {
			return
		}
	} else if edit.Field == "load_thresholds" {
		if !a.thresholdChange(w, ctx, &edit, value) {
			return
		}
	} else {
		if !validQueueSetting(edit.Field, edit.Before) {
			conflict()
			return
		}
		base, _, _ := strings.Cut(edit.Before, ",")
		edit.After = value + edit.Before[len(base):]
	}
	if strings.Join(strings.Fields(edit.After), "") == strings.Join(strings.Fields(edit.Before), "") {
		conflict()
		return
	}
	if edit.Field == "slots" {
		plan, err := a.batchPlan(ctx, batchSpec{Action: "configure-queue", Scope: "queue", Queue: edit.Queue}, "")
		if errors.Is(err, errNoQueueInstances) || errors.Is(err, errQueueTooLarge) {
			conflict()
			return
		}
		if err != nil {
			writeError(w, 503, "admin_snapshot_unavailable", "Состояние очереди недоступно.")
			return
		}
		limit, _ := strconv.Atoi(value)
		if !safeQueueSlots(plan, edit.Before, limit) {
			writeError(w, 409, "admin_slots_conflict", "Проверьте режим Drain, занятые и зарезервированные слоты.")
			return
		}
	}
	data, _ := json.Marshal(edit)
	digest := sha256.Sum256(data)
	if !authorize() {
		return
	}
	if aw, ok := w.(*auditWriter); ok {
		aw.entry.Before = edit.Field + "=" + edit.Before
		aw.entry.After = edit.Field + "=" + edit.After
	}
	if r.URL.Path == adminConfirmPath {
		if !bytes.Equal(prior, digest[:]) {
			conflict()
			return
		}
		ok := a.admin.engine.applyQueueEdit(ctx, edit, value)
		a.limits.securityLog(r).InfoContext(ctx, "queue_config_change", "cluster", a.clusterID, "user", owner, "queue", edit.Queue, "field", edit.Field, "verified", ok)
		if !ok {
			writeError(w, 502, "queue_config_unverified", "Проверьте конфигурацию очереди перед повторной попыткой.")
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	ticket := rand.Text()
	c := adminConfirmation{ticket: sha256.Sum256([]byte(ticket)), snapshot: digest, expires: time.Now().Add(adminConfirmationTTL)}
	if err := a.saveAdminPreview(ctx, key, c); err != nil {
		haUnavailable(w)
		return
	}
	writeJSON(w, 200, struct {
		queueEdit
		Confirmation string `json:"confirmation"`
		Expires      int64  `json:"expires"`
	}{edit, ticket, c.expires.Unix()})
}

func safeQueueSlots(plan batchPreview, setting string, limit int) bool {
	parts := strings.Split(setting, ",")
	overrides := map[string]bool{}
	for _, part := range parts[1:] {
		_, value, _ := strings.Cut(part, "=")
		overrides[strings.TrimSuffix(value, "]")] = true
	}
	for _, item := range plan.Items {
		if item.Status != "batchReady" || len(item.Targets) != 1 {
			return false
		}
		q := item.Targets[0]
		total := strconv.Itoa(*q.Total)
		// Only skip a distinct override reported by both qconf and qhost.
		// A group limit equal to the default is ambiguous, so check it too.
		if total != parts[0] && overrides[total] {
			continue
		}
		if total != parts[0] || q.Reserved == nil || limit < *q.Used || limit-*q.Used < *q.Reserved {
			return false
		}
	}
	return len(plan.Items) > 0
}
