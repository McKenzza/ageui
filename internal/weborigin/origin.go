package weborigin

import (
	"fmt"
	"net/url"
	"strings"
)

// Parse accepts a public HTTP(S) origin and returns its browser form.
func Parse(value string) (origin string, secure bool, err error) {
	endpoint, err := url.Parse(value)
	if err != nil || (endpoint.Scheme != "http" && endpoint.Scheme != "https") ||
		endpoint.Hostname() == "" || endpoint.User != nil || value != endpoint.Scheme+"://"+endpoint.Host {
		return "", false, fmt.Errorf("browser origin must be an HTTP(S) URL with only a host and optional port, without a trailing slash")
	}
	host := strings.ToLower(endpoint.Host)
	secure = endpoint.Scheme == "https"
	if port := endpoint.Port(); secure && port == "443" || !secure && port == "80" {
		host = strings.TrimSuffix(host, ":"+port)
	}
	return endpoint.Scheme + "://" + host, secure, nil
}
