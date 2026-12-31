package main

import (
	"context"
	"encoding/xml"
	"errors"
	"net/http"
	"path/filepath"
	"strings"

	"ageui/internal/gridengine"
)

const userQuotasPath = "/api/admin/users/quotas"
const quotaOutputLimit = 2 << 20

type quotaLimit struct {
	Resource string `xml:"resource,attr" json:"resource"`
	Used     string `xml:"value,attr" json:"used"`
	Limit    string `xml:"limit,attr" json:"limit"`
}

type quotaRule struct {
	Name    string        `xml:"name,attr" json:"name"`
	Limits  []quotaLimit  `xml:"limit" json:"limits"`
	Filters []quotaFilter `xml:",any" json:"filters"`
}

type quotaFilter struct {
	XMLName xml.Name `json:"-"`
	Kind    string   `xml:"-" json:"kind"`
	Value   string   `xml:",chardata" json:"value"`
}

// Keep scheduler units and scope intact. Usage can be shared by multiple logins.
func parseQuotas(raw []byte) ([]quotaRule, error) {
	var result struct {
		XMLName xml.Name    `xml:"qquota_result"`
		Rules   []quotaRule `xml:"qquota_rule"`
	}
	if err := xml.Unmarshal(raw, &result); err != nil {
		return nil, err
	}
	if result.Rules == nil {
		return []quotaRule{}, nil
	}
	for i := range result.Rules {
		r := &result.Rules[i]
		if r.Name == "" || len(r.Limits) == 0 {
			return nil, errors.New("incomplete quota rule")
		}
		for _, l := range r.Limits {
			if l.Resource == "" || l.Limit == "" {
				return nil, errors.New("incomplete quota limit")
			}
		}
		for j := range r.Filters {
			f := &r.Filters[j]
			f.Kind = f.XMLName.Local
			f.Value = strings.TrimSpace(f.Value)
		}
	}
	return result.Rules, nil
}

func (g *gridEngine) userQuotas(ctx context.Context, name string) ([]quotaRule, error) {
	if !validQuotaUser(name) {
		return nil, errors.New("invalid quota user")
	}
	clients := gridengine.Installation{Bin: filepath.Dir(g.qstat), Env: g.env}
	var data []byte
	err := g.runCommand(ctx, filepath.Join(clients.Bin, "qquota"), func() error {
		var err error
		if g.remote != nil {
			data, err = g.remote.call(ctx, "quotas", agentRequest{Args: []string{name}}, quotaOutputLimit)
		} else {
			data, err = clients.LimitedOutput(ctx, quotaOutputLimit, "qquota", "-xml", "-u", name)
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	return parseQuotas(data)
}

func validQuotaUser(name string) bool {
	return len(name) <= 255 && operandPatterns[agentUser].MatchString(name)
}

func (a *application) serveUserQuotas(w http.ResponseWriter, r *http.Request, owner string) {
	names := r.URL.Query()["name"]
	if len(names) != 1 || !validQuotaUser(names[0]) {
		writeError(w, 400, "invalid_user", "Укажите один логин Grid Engine.")
		return
	}
	name := names[0]
	required := jobsReadOwn
	if owner != name {
		required = jobsReadAll
	}
	for _, p := range []permission{required, queuesRead, nodesRead} {
		if !a.requirePermission(w, r, owner, p) {
			return
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), gridEngineTimeout)
	defer cancel()
	if a.jobEngine != nil {
		rules, err := a.jobEngine.userQuotas(ctx, name)
		if err == nil {
			writeJSON(w, 200, map[string]any{"name": name, "rules": rules})
			return
		}
	}
	writeError(w, 503, "quotas_unavailable", "Квоты Grid Engine недоступны.")
}
