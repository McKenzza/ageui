package main

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/smtp"
	"net/textproto"
	"syscall"
	"time"
)

// Keep the original error for retry decisions, but never log server replies.
type smtpFailure struct {
	reason string
	err    error
}

func (e *smtpFailure) Error() string { return e.reason }
func (e *smtpFailure) Unwrap() error { return e.err }

func smtpReason(err error) string {
	var dns *net.DNSError
	var network net.Error
	var failure *smtpFailure
	var reply *textproto.Error
	switch {
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &network) && network.Timeout():
		return "timeout"
	case errors.As(err, &dns):
		return "dns_error"
	case errors.Is(err, syscall.ECONNREFUSED):
		return "connection_refused"
	case errors.As(err, &failure) && failure.reason == "tls_error":
		return "tls_error"
	case errors.As(err, &reply) && reply.Code >= 400 && reply.Code < 500:
		return "temporary_failure"
	case errors.As(err, &failure):
		return failure.reason
	case errors.As(err, &reply) && reply.Code >= 500:
		return "permanent_failure"
	default:
		return "connection_error"
	}
}

func (h *providerHealth) smtpStatus(now time.Time) providerState {
	state := h.snapshot().SMTP
	if state.CheckedAt.IsZero() {
		state.Status = "checking"
	} else if now.Sub(state.CheckedAt) > 2*time.Minute {
		state.Status = "stale"
	}
	return state
}

func (a *application) checkSMTP(ctx context.Context) {
	check, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	start := time.Now()
	var expiry int64
	err := a.mailer.withSMTP(check, func(c *smtp.Client) error {
		if info, ok := c.TLSConnectionState(); ok && len(info.PeerCertificates) > 0 {
			expiry = info.PeerCertificates[0].NotAfter.Unix()
		}
		return c.Noop()
	})
	if ctx.Err() != nil {
		return
	}
	elapsed := time.Since(start)
	state := providerState{Status: "available", CheckedAt: time.Now().UTC(), LatencyMS: max(1, elapsed.Milliseconds())}
	if err != nil {
		state.Status = "unavailable"
		if check.Err() != nil {
			err = check.Err()
		}
		a.emailError("probe", smtpReason(err))
		slog.Warn("smtp_check_failed", "reason", smtpReason(err))
	} else if elapsed >= time.Second {
		state.Status = "slow"
	}
	a.providers.install(providerSnapshot{SMTP: state, SMTPExpiry: expiry})
}

func (a *application) watchSMTP(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for ctx.Err() == nil {
		a.checkSMTP(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
