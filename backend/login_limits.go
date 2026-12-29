package main

import (
	"crypto/sha256"
	"flag"
	"fmt"
	"maps"
	"net/http"
	"net/netip"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
)

// Bound the number of rate-limit keys even when clients keep changing names.
const maxLoginKeys = 16384

type loginConfig struct {
	perIP, failures, parallel int
	proxies                   []netip.Addr
}

func defaultLoginConfig() loginConfig {
	return loginConfig{perIP: 10, failures: 5, parallel: 20, proxies: []netip.Addr{netip.MustParseAddr("127.0.0.1"), netip.IPv6Loopback()}}
}

func (c *loginConfig) register(flags *flag.FlagSet) func(map[string]bool) error {
	*c = defaultLoginConfig()
	options := []positiveOption{
		{"login-attempts-per-ip", "AGEUI_LOGIN_ATTEMPTS_PER_IP", "Maximum login attempts per IP per minute", &c.perIP},
		{"login-failures-per-user", "AGEUI_LOGIN_FAILURES_PER_USER", "Maximum failed logins per username per minute", &c.failures},
		{"ldap-max-concurrent", "AGEUI_LDAP_MAX_CONCURRENT", "Maximum concurrent LDAP authentications", &c.parallel},
	}
	resolve := registerLimits(flags, options...)
	proxies := flags.String("login-trusted-proxies", "127.0.0.1,::1", "Comma-separated frontend IPs trusted by login and API limits to supply X-Forwarded-For (empty disables trust)")
	return func(explicit map[string]bool) error {
		if err := resolve(explicit); err != nil {
			return err
		}
		if value, ok := os.LookupEnv("AGEUI_LOGIN_TRUSTED_PROXIES"); ok && !explicit["login-trusted-proxies"] {
			*proxies = value
		}
		c.proxies = nil
		if *proxies != "" {
			for _, part := range strings.Split(*proxies, ",") {
				addr, err := netip.ParseAddr(strings.TrimSpace(part))
				if err != nil || addr.Zone() != "" {
					return fmt.Errorf("--login-trusted-proxies requires individual IP addresses")
				}
				c.proxies = append(c.proxies, addr.Unmap())
			}
		}
		return nil
	}
}

func clientIP(r *http.Request, proxies []netip.Addr) netip.Addr {
	remote, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return netip.Addr{}
	}
	peer := remote.Addr().Unmap()
	// The AgeUI frontend replaces incoming forwarded headers with a single address.
	if slices.Contains(proxies, peer) {
		if values := r.Header.Values("X-Forwarded-For"); len(values) == 1 {
			if ip, err := netip.ParseAddr(strings.TrimSpace(values[0])); err == nil && ip.Zone() == "" {
				return ip.Unmap()
			}
		}
	}
	return peer
}

type loginWindow struct {
	until          time.Time
	count, pending int
}

type loginLimiter struct {
	mu          sync.Mutex
	config      loginConfig
	active      int
	nextCleanup time.Time
	ips         map[netip.Addr]loginWindow
	users       map[[32]byte]loginWindow
}

func (l *loginLimiter) begin(r *http.Request, user [32]byte, now time.Time) (time.Duration, string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.ips == nil {
		if l.config.perIP == 0 {
			l.config = defaultLoginConfig()
		}
		l.ips = make(map[netip.Addr]loginWindow)
		l.users = make(map[[32]byte]loginWindow)
	}
	if !now.Before(l.nextCleanup) {
		maps.DeleteFunc(l.ips, func(_ netip.Addr, w loginWindow) bool { return !now.Before(w.until) })
		maps.DeleteFunc(l.users, func(_ [32]byte, w loginWindow) bool { return w.pending == 0 && !now.Before(w.until) })
		l.nextCleanup = now.Add(time.Minute)
	}
	ip := clientIP(r, l.config.proxies)
	address, exists := l.ips[ip]
	if !exists && len(l.ips) >= maxLoginKeys {
		return l.nextCleanup.Sub(now), "capacity"
	}
	if !now.Before(address.until) {
		address = loginWindow{until: now.Add(time.Minute)}
	}
	account, exists := l.users[user]
	if !now.Before(account.until) {
		account.count = 0
	}
	var wait time.Duration
	var scope string
	if address.count >= l.config.perIP {
		wait, scope = address.until.Sub(now), "ip"
	}
	if account.count >= l.config.failures && account.until.Sub(now) > wait {
		wait, scope = account.until.Sub(now), "account"
	}
	if wait > 0 {
		return wait, scope
	}
	if !exists && len(l.users) >= maxLoginKeys {
		return l.nextCleanup.Sub(now), "capacity"
	}
	// Reserve a potential failure before binding so concurrent attempts cannot
	// exceed the account limit. Never queue requests waiting for an LDAP slot.
	if l.active >= l.config.parallel {
		return time.Second, "ldap_concurrency"
	}
	if account.count+account.pending >= l.config.failures {
		return time.Second, "account_pending"
	}
	address.count++
	account.pending++
	l.ips[ip] = address
	l.users[user] = account
	l.active++
	return 0, ""
}

func (l *loginLimiter) finish(user [32]byte, failed bool, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.active--
	account := l.users[user]
	account.pending--
	if !now.Before(account.until) {
		account.count = 0
	}
	if failed {
		if account.count == 0 {
			account.until = now.Add(time.Minute)
		}
		account.count++
	}
	if account.pending == 0 && account.count == 0 {
		delete(l.users, user)
	} else {
		l.users[user] = account
	}
}

func (a *application) limitedLogin(r *http.Request, username, password string, groups memberships) (ok bool, address string, err error, retry time.Duration, scope string) {
	l := &a.logins
	user := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(username))))
	if delay, reason := l.begin(r, user, time.Now()); delay > 0 {
		return false, "", nil, delay, reason
	}
	failed := false
	defer func() { l.finish(user, failed, time.Now()) }()
	if a.ha != nil {
		ip := clientIP(r, l.config.proxies)
		_, delay, reserveErr := a.ha.reserve(r.Context(), "login_ip", ip.String(), l.config.perIP)
		if reserveErr != nil || delay > 0 {
			return false, "", reserveErr, delay, "ip"
		}
		expires, delay, reserveErr := a.ha.reserve(r.Context(), "login_account", string(user[:]), l.config.failures)
		if reserveErr != nil || delay > 0 {
			return false, "", reserveErr, delay, "account"
		}
		defer func() {
			if !failed {
				a.ha.releaseLogin(user, expires)
			}
		}()
	}
	ok, address, err = a.authenticate(username, password, groups)
	failed = err == nil && !ok
	return ok, address, err, 0, ""
}
