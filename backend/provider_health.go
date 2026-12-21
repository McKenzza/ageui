package main

import (
	"context"
	"sync"
	"time"
)

type providerState struct {
	Status    string    `json:"status"`
	CheckedAt time.Time `json:"checked_at,omitzero"`
	LatencyMS int64     `json:"latency_ms"`
}
type providerSnapshot struct {
	LDAP, OIDC, SMTP providerState
	SMTPExpiry       int64
}

type providerHealth struct {
	ldap, oidc func(context.Context) error
	mu         sync.RWMutex
	current    providerSnapshot
}

func (h *providerHealth) probes() map[string]func(context.Context) error {
	p := make(map[string]func(context.Context) error)
	if h.ldap != nil {
		p["ldap"] = h.ldap
	}
	if h.oidc != nil {
		p["oidc"] = h.oidc
	}
	return p
}

func (h *providerHealth) snapshot() providerSnapshot {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.current
}

func (h *providerHealth) install(s providerSnapshot) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if s.SMTP.CheckedAt.After(h.current.SMTP.CheckedAt) {
		h.current.SMTP, h.current.SMTPExpiry = s.SMTP, s.SMTPExpiry
	}
	if s.LDAP.CheckedAt.After(h.current.LDAP.CheckedAt) {
		h.current.LDAP = s.LDAP
	}
	if s.OIDC.CheckedAt.After(h.current.OIDC.CheckedAt) {
		h.current.OIDC = s.OIDC
	}
}

func (h *providerHealth) status(now time.Time) map[string]providerState {
	s := h.snapshot()
	result := map[string]providerState{}
	for name := range h.probes() {
		state := s.LDAP
		if name == "oidc" {
			state = s.OIDC
		}
		if state.CheckedAt.IsZero() {
			state.Status = "checking"
		} else if now.Sub(state.CheckedAt) > 2*time.Minute {
			state.Status = "stale"
		}
		result[name] = state
	}
	return result
}

func (a *application) watchProvider(ctx context.Context, name string, probe func(context.Context) error) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for ctx.Err() == nil {
		start := time.Now()
		check, cancel := context.WithTimeout(ctx, 5*time.Second)
		err := probe(check)
		if err == nil {
			err = check.Err()
		}
		cancel()
		if ctx.Err() != nil {
			return
		}
		a.recordProvider(ctx, name, time.Now(), time.Since(start), err)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (a *application) recordProvider(ctx context.Context, name string, at time.Time, elapsed time.Duration, err error) {
	state := providerState{Status: "available", CheckedAt: at.UTC(), LatencyMS: max(1, elapsed.Milliseconds())}
	kind := "auth_recovered"
	if err != nil {
		state.Status, kind = "unavailable", "auth_failed"
		if a.monitor != nil {
			a.monitor.providerErrors.WithLabelValues(name).Inc()
		}
	} else if elapsed >= time.Second {
		state.Status, kind = "slow", "auth_slow"
	}
	h := &a.providers
	h.mu.Lock()
	dest, object := &h.current.LDAP, "LDAP"
	if name == "oidc" {
		dest, object = &h.current.OIDC, "SSO"
	}
	previous := dest.Status
	*dest = state
	h.mu.Unlock()
	if previous == state.Status || previous == "" && state.Status == "available" {
		return
	}
	a.events.mu.Lock()
	defer a.events.mu.Unlock()
	a.events.appendEvents(ctx, []clusterEvent{{Kind: kind, Object: object, Source: "auth", At: state.CheckedAt}})
}
