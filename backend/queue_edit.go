package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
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
	Queue    string `json:"queue"`
	Revision string `json:"revision"`
	Field    string `json:"field"`
	Before   string `json:"before"`
	After    string `json:"after"`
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
	switch form.Get("field") {
	case "seq_no":
		raw := form.Get("value")
		n, err := strconv.ParseUint(raw, 10, 32)
		return err == nil && strconv.FormatUint(n, 10) == raw
	default:
		return false
	}
}

// Reject unrecognized suffixes instead of guessing at inheritance. Only the
// default is sent to -mattr. Host and group entries remain owned by Grid Engine.
var sequenceSetting = regexp.MustCompile(`^[0-9]+(,\s*\[@?[A-Za-z0-9_.-]+=[0-9]+\])*$`)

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
	cmd := exec.CommandContext(run, filepath.Join(filepath.Dir(g.qstat), "qconf"), "-mattr", "queue", edit.Field, value, edit.Queue)
	cmd.Env = append(g.env[:len(g.env):len(g.env)], "LC_ALL=C")
	if err := g.runCommand(run, cmd.Path, cmd.Run); err != nil {
		return false
	}
	updated, err := g.queueConfig(ctx, edit.Queue)
	if err != nil {
		return false
	}
	// qconf can wrap the same list at different commas after a length change.
	actual := queueSettingValue(updated, edit.Field)
	return sequenceSetting.MatchString(actual) && strings.Join(strings.Fields(actual), "") == strings.Join(strings.Fields(edit.After), "")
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
	if !sequenceSetting.MatchString(edit.Before) {
		conflict()
		return
	}
	value := form.Get("value")
	base, _, _ := strings.Cut(edit.Before, ",")
	edit.After = value + edit.Before[len(base):]
	if edit.After == edit.Before {
		conflict()
		return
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
