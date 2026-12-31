package main

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"ageui/internal/buildinfo"
)

const (
	agentProtocol       = "1"
	agentProtocolHeader = "AgeUI-Agent-Protocol"
	agentProbeTimeout   = 3 * time.Second
	agentRequestLimit   = 128 << 10
)

var agentIDPattern = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,127}$`)

func resolveAgentID(id string) (string, error) {
	if id == "" {
		host, err := os.Hostname()
		if err != nil {
			return "", err
		}
		id = host
	}
	if !agentIDPattern.MatchString(id) {
		return "", errors.New("invalid agent ID, set --agent-id")
	}
	return id, nil
}

// The original v1 implementations sent no version header.
func compatibleAgentProtocol(h http.Header) bool {
	values := h.Values(agentProtocolHeader)
	return len(values) == 0 || len(values) == 1 && values[0] == agentProtocol
}

type agentLimits struct {
	Concurrent      int `json:"concurrent"`
	RequestBytes    int `json:"request_bytes"`
	OutputBytes     int `json:"output_bytes"`
	AccountingBytes int `json:"accounting_bytes"`
	CommandSeconds  int `json:"command_seconds"`
	ProbeSeconds    int `json:"probe_seconds"`
}

type agentHealth struct {
	WriteActions  []string                     `json:"write_actions,omitempty"`
	WriteQueues   []string                     `json:"write_queues,omitempty"`
	Buffer        *bufferStatus                `json:"buffer,omitempty"`
	Uptime        int64                        `json:"uptime_seconds,omitempty"`
	Sources       map[string]agentSourceStatus `json:"sources,omitempty"`
	Errors        []agentFailure               `json:"errors,omitempty"`
	Coordinated   bool                         `json:"coordinated,omitempty"`
	Mode          string                       `json:"collector_mode"`
	Intervals     map[string]float64           `json:"interval_seconds,omitempty"`
	ID            string                       `json:"agent_id"`
	RunID         string                       `json:"run_id"`
	Version       string                       `json:"version"`
	Protocol      string                       `json:"protocol"`
	Cluster       string                       `json:"cluster"`
	Cell          string                       `json:"cell"`
	ClientVersion string                       `json:"client_version"`
	Operations    []string                     `json:"operations"`
	Limits        agentLimits                  `json:"limits"`
	Alive         bool                         `json:"alive"`
	Ready         bool                         `json:"ready"`
	Qmaster       bool                         `json:"qmaster"`
	Clients       map[string]bool              `json:"clients"`
	Configuration bool                         `json:"configuration"`
	Accounting    string                       `json:"accounting"`
	ServerExpires time.Time                    `json:"server_expires"`
	ClientExpires time.Time                    `json:"client_expires"`
	ExpiringSoon  bool                         `json:"expiring_soon"`
}

// Only the loaded certificates matter until the next process restart.
func (a *gridAgent) probe(ctx context.Context, peer *x509.Certificate) agentHealth {
	h := agentHealth{
		ID: a.id, RunID: a.runID, Version: buildinfo.ID(buildRevision), Protocol: agentProtocol,
		Cluster: a.cluster, Cell: a.cell, Alive: true,
		Limits: agentLimits{
			Concurrent: cap(a.slots), RequestBytes: agentRequestLimit,
			OutputBytes: agentMaxOutput, AccountingBytes: agentChunk,
			CommandSeconds: int(gridEngineTimeout / time.Second), ProbeSeconds: int(agentProbeTimeout / time.Second),
		},
		Clients:       map[string]bool{},
		Operations:    []string{"live", "health", "root", "catalog-queues", "catalog-nodes", "membership", "accounting-stat", "accounting-read"},
		ServerExpires: a.certificate.NotAfter.UTC(),
	}
	h.Mode = a.mode
	if a.policy != nil {
		h.WriteActions = a.policy.actions
		h.WriteQueues = a.policy.queues
	}
	collector := a.currentCollector()
	if a.lease != nil {
		h.Coordinated = true
		h.Mode = "standby"
		if collector != nil {
			h.Mode = "active"
		}
	}
	if collector != nil {
		h.Operations = append(h.Operations, "snapshot", "refresh")
		h.Intervals = map[string]float64{}
		for name, s := range collector.sources {
			h.Intervals[name] = s.interval.Seconds()
		}
	}
	now := time.Now()
	a.addDiagnostics(&h, now)
	soon := now.Add(30 * 24 * time.Hour)
	h.ExpiringSoon = h.ServerExpires.Before(soon)
	valid := now.Before(h.ServerExpires) && !now.Before(a.certificate.NotBefore)
	// Background checks have no requesting backend certificate.
	if peer != nil {
		h.ClientExpires = peer.NotAfter.UTC()
		h.ExpiringSoon = h.ExpiringSoon || h.ClientExpires.Before(soon)
		valid = valid && now.Before(h.ClientExpires) && !now.Before(peer.NotBefore)
	}
	for _, op := range agentOperations {
		if op.grant != "" && (!a.grants[op.grant] || !a.policy.allowsOperation(op)) {
			continue
		}
		if _, ok := h.Clients[op.program]; !ok {
			_, err := exec.LookPath(filepath.Join(a.clients.Bin, op.program))
			if err != nil && op.name == "quotas" {
				continue
			}
			h.Clients[op.program] = err == nil
			valid = valid && h.Clients[op.program]
		}
		h.Operations = append(h.Operations, op.name)
	}
	slices.Sort(h.Operations)
	common := filepath.Join(a.root, a.cell, "common")
	h.Configuration = readableAgentFile(filepath.Join(common, "bootstrap"), true) == nil
	err := readableAgentFile(filepath.Join(common, "accounting"), false)
	switch {
	case err == nil:
		h.Accounting = "readable"
	case errors.Is(err, os.ErrNotExist):
		h.Accounting = "absent"
	default:
		h.Accounting = "unavailable"
	}
	if h.Clients["qstat"] {
		versionCtx, cancel := context.WithTimeout(ctx, time.Second)
		data, versionErr := a.runClient(versionCtx, "probe-version", 64<<10, "qstat", "-help")
		cancel()
		first, _, _ := strings.Cut(strings.TrimSpace(string(data)), "\n")
		if versionErr == nil && len(first) <= 128 && strings.ContainsAny(first, "0123456789") {
			h.ClientVersion = first
		}
	}
	if h.Clients["qconf"] {
		// A read-only round trip, independent of job count and accounting activity.
		masterCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
		_, err := a.runClient(masterCtx, "probe-qmaster", 1<<20, "qconf", "-sm")
		cancel()
		h.Qmaster = err == nil
	}
	h.Ready = valid && h.Configuration && h.Accounting != "unavailable" && h.Qmaster
	return h
}

func readableAgentFile(path string, nonempty bool) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || nonempty && info.Size() == 0 {
		return errors.New("invalid agent file")
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	return f.Close()
}

func (a *gridAgent) serveHealth(w http.ResponseWriter, r *http.Request) {
	if r.TLS == nil || len(r.TLS.VerifiedChains) == 0 || len(r.TLS.PeerCertificates) == 0 || a.certificate == nil {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	if !a.probing.TryLock() {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), agentProbeTimeout)
	defer cancel()
	result := make(chan agentHealth, 1)
	peer := r.TLS.PeerCertificates[0]
	// A stalled filesystem call cannot be canceled. Keep the probe lock until
	// the worker returns so repeated checks cannot accumulate blocked workers.
	go func() {
		defer a.probing.Unlock()
		result <- a.probe(ctx, peer)
	}()
	select {
	case h := <-result:
		if ctx.Err() != nil {
			w.WriteHeader(http.StatusGatewayTimeout)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(h)
	case <-ctx.Done():
		w.WriteHeader(http.StatusGatewayTimeout)
	}
}
