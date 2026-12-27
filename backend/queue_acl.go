package main

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"
)

func aclField(field string) bool { return field == "user_lists" || field == "xuser_lists" }

func hasQueueACLs(settings []queueSetting) bool {
	found := false
	for _, row := range settings {
		if !aclField(row.Name) {
			continue
		}
		if _, _, ok := aclDefaults(row.Value); !ok {
			return false
		}
		found = true
	}
	return found
}

func validACLName(name string) bool {
	return len(name) <= 255 && !strings.EqualFold(name, "NONE") && complexNamePattern.MatchString(name)
}

// Only list names are needed. Never fetch the individual members.
func (g *gridEngine) queueACLs(ctx context.Context) ([]string, error) {
	raw, err := g.queueCatalog(ctx, "-sul")
	if err != nil {
		return nil, err
	}
	var names []string
	seen := map[string]bool{}
	for line := range strings.Lines(raw) {
		name := strings.TrimSpace(line)
		if name == "" {
			continue
		}
		if !validACLName(name) || seen[name] || len(names) >= 4096 {
			return nil, errors.New("invalid ACL catalog")
		}
		seen[name] = true
		names = append(names, name)
	}
	slices.Sort(names)
	return names, nil
}

var aclOverride = regexp.MustCompile(`^,\s*\[(@?[\w.-]+)=([^\[\]]+)\]`)

func aclNames(raw string) ([]string, bool) {
	if raw == "NONE" {
		return nil, true
	}
	names := strings.Split(raw, ",")
	seen := map[string]bool{}
	for i, entry := range names {
		name := strings.TrimSpace(entry)
		if !validACLName(name) || seen[name] {
			return nil, false
		}
		names[i] = name
		seen[name] = true
	}
	return names, true
}

func aclDefaults(raw string) ([]string, string, bool) {
	if len(raw) > 65536 {
		return nil, "", false
	}
	base, suffix := raw, ""
	if i := strings.IndexByte(raw, '['); i >= 0 {
		j := strings.LastIndexByte(raw[:i], ',')
		if j < 0 {
			return nil, "", false
		}
		base, suffix = raw[:j], raw[j:]
	}
	seen := map[string]bool{}
	for rest := suffix; rest != ""; {
		parts := aclOverride.FindStringSubmatch(rest)
		if parts == nil || seen[parts[1]] {
			return nil, "", false
		}
		if _, ok := aclNames(parts[2]); !ok {
			return nil, "", false
		}
		seen[parts[1]] = true
		rest = rest[len(parts[0]):]
	}
	names, ok := aclNames(base)
	return names, suffix, ok
}

func (a *application) aclChange(w http.ResponseWriter, ctx context.Context, edit *queueEdit, change string) bool {
	op, name, _ := strings.Cut(change, "=")
	catalog, err := a.admin.engine.queueACLs(ctx)
	if err != nil {
		writeError(w, 503, "queue_config_unavailable", "Списки доступа недоступны.")
		return false
	}
	names, suffix, ok := aclDefaults(edit.Before)
	index := slices.Index(names, name)
	unchanged := (op == "add" && index >= 0) || (op == "remove" && index < 0)
	if !ok || unchanged || !slices.Contains(catalog, name) {
		writeError(w, 409, "admin_preview_changed", "Обновите конфигурацию очереди.")
		return false
	}
	if op == "add" {
		names = append(names, name)
	} else {
		names = slices.Delete(names, index, index+1)
	}
	base := strings.Join(names, ",")
	if base == "" {
		base = "NONE"
	}
	edit.After = base + suffix
	if len(edit.After) > 65536 {
		writeError(w, 413, "queue_selection_too_large", "Список доступа слишком велик.")
		return false
	}
	return true
}
