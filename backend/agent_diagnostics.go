package main

import (
	"context"
	"encoding/json"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// Private diagnostics include only collector metadata and bounded error codes.
// Never retain command arguments, output or snapshot payloads here.
type agentFailure struct {
	Operation string `json:"operation"`
	At        int64  `json:"at"`
}

type agentSourceStatus struct {
	Sequence  uint64 `json:"sequence"`
	Collected int64  `json:"collected_at,omitempty"`
	Duration  int64  `json:"duration_ms"`
	Stale     bool   `json:"stale"`
}

func (a *gridAgent) recordFailure(operation string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.recent = slices.DeleteFunc(a.recent, func(item agentFailure) bool { return item.Operation == operation })
	a.recent = append(a.recent, agentFailure{operation, time.Now().Unix()})
	if len(a.recent) > 5 {
		a.recent = a.recent[1:]
	}
}

func (a *gridAgent) addDiagnostics(h *agentHealth, now time.Time) {
	if !a.started.IsZero() {
		h.Uptime = int64(now.Sub(a.started).Seconds())
	}
	a.mu.Lock()
	h.Errors = slices.Clone(a.recent)
	a.mu.Unlock()
	collector := a.currentCollector()
	if collector == nil {
		return
	}
	if a.buffer != nil {
		h.Buffer = a.buffer.status()
	}
	h.Sources = map[string]agentSourceStatus{}
	for name, s := range collector.sources {
		snap := s.read(now)
		row := agentSourceStatus{Sequence: snap.Sequence, Duration: snap.DurationMS, Stale: snap.Stale}
		if snap.Sequence > 0 {
			row.Collected = snap.Collected.Unix()
		}
		h.Sources[name] = row
	}
}

type agentReport struct {
	Instance     string         `json:"instance"`
	Agents       []agentSummary `json:"agents"`
	SwitchAt     int64          `json:"switch_at,omitempty"`
	SwitchReason string         `json:"switch_reason,omitempty"`
}

type agentSummary struct {
	LastIssue   string        `json:"last_issue,omitempty"`
	LastIssueAt int64         `json:"last_issue_at,omitempty"`
	Origin      string        `json:"origin"`
	Selected    bool          `json:"selected"`
	Checked     int64         `json:"checked_at"`
	Success     int64         `json:"last_success,omitempty"`
	Issue       string        `json:"issue,omitempty"`
	Details     *agentDetails `json:"details,omitempty"`
}

type agentDetails struct {
	WriteActions  []string                     `json:"write_actions,omitempty"`
	WriteQueues   []string                     `json:"write_queues,omitempty"`
	ClientVersion string                       `json:"client_version,omitempty"`
	ID            string                       `json:"id"`
	Mode          string                       `json:"mode"`
	Version       string                       `json:"version"`
	Protocol      string                       `json:"protocol"`
	Cluster       string                       `json:"cluster"`
	Cell          string                       `json:"cell"`
	Ready         bool                         `json:"ready"`
	Qmaster       bool                         `json:"qmaster"`
	Buffer        *bufferStatus                `json:"buffer,omitempty"`
	Uptime        int64                        `json:"uptime_seconds"`
	Accounting    string                       `json:"accounting"`
	ServerExpires int64                        `json:"server_expires,omitempty"`
	ClientExpires int64                        `json:"client_expires,omitempty"`
	Reads         []string                     `json:"reads"`
	Writes        []string                     `json:"writes"`
	Intervals     map[string]float64           `json:"intervals"`
	Sources       map[string]agentSourceStatus `json:"sources"`
	Errors        []agentFailure               `json:"errors"`
}

// qstat -help may include arbitrary text. Expose only a version number.
var gridVersionNumber = regexp.MustCompile(`\b[0-9]{1,4}(?:\.[0-9]{1,4}){1,3}\b`)

func safeAgentDetails(c *agentClient, h agentHealth) *agentDetails {
	if h.Cluster != c.cluster || h.Cell != c.cell || h.Protocol != agentProtocol || !agentIDPattern.MatchString(h.ID) {
		return nil
	}
	d := &agentDetails{ID: h.ID, Cluster: c.cluster, Cell: c.cell, Protocol: agentProtocol, Ready: h.Ready, Qmaster: h.Qmaster, Buffer: h.Buffer, Uptime: h.Uptime, Intervals: map[string]float64{}, Sources: map[string]agentSourceStatus{}}
	d.ClientVersion = gridVersionNumber.FindString(h.ClientVersion)
	if agentIDPattern.MatchString(h.Version) {
		d.Version = h.Version
	}
	switch h.Mode {
	case "passive", "active", "standby":
		d.Mode = h.Mode
	}
	switch h.Accounting {
	case "readable", "absent", "unavailable":
		d.Accounting = h.Accounting
	}
	if !h.ServerExpires.IsZero() {
		d.ServerExpires = h.ServerExpires.Unix()
	}
	if !h.ClientExpires.IsZero() {
		d.ClientExpires = h.ClientExpires.Unix()
	}
	allowed := []string{"probe-version", "probe-qmaster", "queue-names", "live", "health", "root", "catalog-queues", "catalog-nodes", "membership", "accounting-stat", "accounting-read", "snapshot", "refresh"}
	for _, name := range allowed {
		if slices.Contains(h.Operations, name) {
			d.Reads = append(d.Reads, name)
		}
	}
	grants := map[string]bool{}
	for _, op := range agentOperations {
		allowed = append(allowed, op.name)
		if !slices.Contains(h.Operations, op.name) {
			continue
		}
		if op.grant == "" {
			d.Reads = append(d.Reads, op.name)
		} else {
			grants[op.grant] = true
			d.Writes = append(d.Writes, op.name)
		}
	}
	if p, err := parseWritePolicy(grants, strings.Join(h.WriteActions, ","), strings.Join(h.WriteQueues, ",")); err == nil {
		d.WriteActions = p.actions
		d.WriteQueues = p.queues
	}
	for name := range collectionDefaults {
		if interval := h.Intervals[name]; interval > 0 {
			d.Intervals[name] = interval
		}
		if src, ok := h.Sources[name]; ok {
			d.Sources[name] = src
		}
	}
	for i := len(h.Errors) - 1; i >= 0 && len(d.Errors) < 5; i-- {
		e := h.Errors[i]
		if e.Operation == "metrics" || slices.Contains(allowed, e.Operation) || collectionDefaults[e.Operation] != 0 {
			d.Errors = append(d.Errors, e)
		}
	}
	return d
}

func (row *agentSummary) remember(previous agentSummary) {
	row.LastIssue, row.LastIssueAt = previous.LastIssue, previous.LastIssueAt
	row.Success = previous.Success
	if row.Issue == "" {
		row.Success = row.Checked
	} else {
		row.LastIssue, row.LastIssueAt = row.Issue, row.Checked
	}
}

func (p *agentPool) incompatibility(v *agentCandidate) string {
	if p.root != "" && v.root != p.root {
		return "root"
	}
	if p.operations != nil && !slices.Equal(p.operations, v.operations) {
		return "permissions"
	}
	return ""
}

// Called under the selection gate. UI requests only load the immutable report.
func (p *agentPool) publishReport(candidates []*agentCandidate, previous *agentRoute, failed bool) {
	old, route := p.report.Load(), p.current.Load()
	now := time.Now().Unix()
	report := &agentReport{Instance: instanceID, Agents: make([]agentSummary, len(candidates))}
	if old != nil {
		report.SwitchAt, report.SwitchReason = old.SwitchAt, old.SwitchReason
	}
	if previous != nil && route != nil && previous != route {
		report.SwitchAt = now
		switch {
		case failed:
			report.SwitchReason = "read"
		case route.index < previous.index:
			report.SwitchReason = "recovery"
		case route.index == previous.index:
			report.SwitchReason = "restart"
		default:
			report.SwitchReason = "health"
		}
	}
	for i, v := range candidates {
		row := &report.Agents[i]
		row.Origin = p.clients[i].origin
		row.Selected = route != nil && route.index == i && !route.blocked.Load()
		row.Checked = now
		var prior agentSummary
		if old != nil {
			prior = old.Agents[i]
		}
		if v == nil {
			row.Issue = "read"
			row.remember(prior)
			continue
		}
		row.Issue = v.issue
		if row.Issue == "" && !(v.health.Coordinated && v.health.Mode == "standby") {
			row.Issue = p.incompatibility(v)
		}
		if row.Issue != "scope" && row.Issue != "protocol" {
			row.Details = safeAgentDetails(&v.client, v.health)
		}
		row.remember(prior)
	}
	p.report.Store(report)
}

type singleAgentView struct {
	mu   sync.Mutex
	last *agentReport
}

func (s *singleAgentView) read(ctx context.Context, c *agentClient) *agentReport {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().Unix()
	row := agentSummary{Origin: c.origin, Selected: true, Checked: now}
	var prev agentSummary
	if s.last != nil {
		prev = s.last.Agents[0]
		if now-prev.Checked < 15 {
			return s.last
		}

	}
	probe, cancel := context.WithTimeout(ctx, agentProbeTimeout+time.Second)
	defer cancel()
	var h agentHealth
	raw, err := c.call(probe, "health", agentRequest{}, 128<<10)
	switch {
	case err != nil:
		row.Issue = "offline"
	case json.Unmarshal(raw, &h) != nil || h.Protocol != agentProtocol:
		row.Issue = "protocol"
	case h.Cell != c.cell || h.Cluster != c.cluster:
		row.Issue = "scope"
	default:
		row.Details = safeAgentDetails(c, h)
		if row.Details == nil {
			row.Issue = "protocol"
		} else if !h.Ready {
			row.Issue = "unready"
		}
	}
	row.remember(prev)
	report := &agentReport{Instance: instanceID, Agents: []agentSummary{row}}
	if ctx.Err() == nil {
		s.last = report
	}
	return report
}

func (a *application) serveAgents(w http.ResponseWriter, r *http.Request) {
	c := a.accounting.remote
	switch {
	case c == nil:
		writeJSON(w, 200, agentReport{Instance: instanceID, Agents: []agentSummary{}})
	case c.pool != nil:
		writeJSON(w, 200, c.pool.report.Load())
	default:
		writeJSON(w, 200, a.agentView.read(r.Context(), c))
	}
}
