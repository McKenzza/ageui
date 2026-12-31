package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const agentMaxOutput = 32 << 20

type agentRequest struct {
	Write      *agentWrite `json:",omitempty"`
	Cluster    string
	Cell       string
	Args       []string
	Offset     int64
	Length     int
	Generation string
}

type agentConfig struct{ mode, url, urls, ca, cert, key string }

func (c *agentConfig) register(f *flag.FlagSet) {
	f.StringVar(&c.mode, "gridengine-mode", envDefault("AGEUI_GRIDENGINE_MODE", "local"), "Grid Engine access: local or remote")
	f.StringVar(&c.url, "agent-url", os.Getenv("AGEUI_AGENT_URL"), "HTTPS origin of the Grid Engine agent")
	f.StringVar(&c.urls, "agent-urls", os.Getenv("AGEUI_AGENT_URLS"), "Ordered comma-separated HTTPS agent origins")
	f.StringVar(&c.ca, "agent-ca", os.Getenv("AGEUI_AGENT_CA"), "Agent CA PEM")
	f.StringVar(&c.cert, "agent-cert", os.Getenv("AGEUI_AGENT_CERT"), "Backend mTLS certificate PEM")
	f.StringVar(&c.key, "agent-key", os.Getenv("AGEUI_AGENT_KEY"), "Backend mTLS private key PEM")
}

func envDefault(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}

func (c agentConfig) origins() []string {
	if c.urls == "" {
		return []string{c.url}
	}
	return strings.Split(c.urls, ",")
}

func (c agentConfig) validate() error {
	if c.urls != "" {
		if c.url != "" || len(c.origins()) > 8 || c.mode != "remote" {
			return errors.New("use either --agent-url or --agent-urls (up to eight origins) in remote mode")
		}
		seen := map[string]bool{}
		for _, origin := range c.origins() {
			key := strings.ToLower(strings.TrimSuffix(origin, "/"))
			if seen[key] {
				return errors.New("duplicate agent origin")
			}
			seen[key] = true
			single := c
			single.urls = ""
			single.url = origin
			if err := single.validate(); err != nil {
				return err
			}
		}
		return nil
	}
	if c.mode == "local" && c.url == "" && c.ca == "" && c.cert == "" && c.key == "" {
		return nil
	}
	u, err := url.Parse(c.url)
	if c.mode != "remote" || err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Path != "" && u.Path != "/" || u.ForceQuery || u.RawQuery != "" || u.Fragment != "" || c.ca == "" || c.cert == "" || c.key == "" {
		return errors.New("remote Grid Engine requires --gridengine-mode=remote, HTTPS --agent-url and --agent-ca, --agent-cert, --agent-key")
	}
	return nil
}

func agentTLS(ca, cert, key string) (*tls.Config, error) {
	pair, err := tls.LoadX509KeyPair(cert, key)
	if err != nil {
		return nil, err
	}
	pem, err := os.ReadFile(ca)
	if err != nil {
		return nil, err
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pem) {
		return nil, errors.New("invalid agent CA")
	}
	return &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: pool, Certificates: []tls.Certificate{pair}}, nil
}

type agentClient struct {
	buffered              bool
	http                  *http.Client
	origin, cluster, cell string
	pool                  *agentPool
	runID                 string
}

func newAgentClient(c agentConfig, cluster, cell string) (*agentClient, error) {
	if err := c.validate(); err != nil {
		return nil, err
	}
	conf, err := agentTLS(c.ca, c.cert, c.key)
	if err != nil {
		return nil, err
	}
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: conf, DisableCompression: true, IdleConnTimeout: time.Minute}, Timeout: gridEngineTimeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	origins := c.origins()
	for i, origin := range origins {
		u, _ := url.Parse(origin)
		origins[i] = "https://" + u.Host
	}
	result := &agentClient{http: client, origin: origins[0], cluster: cluster, cell: cell}
	if len(origins) > 1 {
		result.pool = newAgentPool(*result, origins)
	}
	return result, nil
}

func (c *agentClient) call(ctx context.Context, op string, in agentRequest, limit int) ([]byte, error) {
	return c.request(ctx, op, in, limit, nil)
}

func (c *agentClient) request(ctx context.Context, op string, in agentRequest, limit int, headers *http.Header) ([]byte, error) {
	if c.pool != nil {
		return c.pool.request(ctx, op, in, limit, headers)
	}
	in.Cluster, in.Cell = c.cluster, c.cell
	body, err := json.Marshal(in)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.origin+"/v1/"+op, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(agentProtocolHeader, agentProtocol)
	if c.runID != "" {
		req.Header.Set(agentRunHeader, c.runID)
	}
	res, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if c.runID != "" && (res.Header.Get(agentRunHeader) != c.runID || res.Header.Get(agentProtocolHeader) != agentProtocol) {
		return nil, errAgentChanged
	}
	if !compatibleAgentProtocol(res.Header) {
		return nil, errors.New("incompatible agent protocol")
	}
	if headers != nil {
		*headers = res.Header
	}
	if res.StatusCode != 200 {
		return nil, &agentHTTPError{op, res.StatusCode}
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, int64(limit)+1))
	if len(data) > limit {
		return nil, errors.New("agent response too large")
	}
	return data, err
}

func (c *agentClient) get(ctx context.Context, op string, dst any) error {
	data, err := c.call(ctx, op, agentRequest{}, agentMaxOutput)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, dst)
}

func (c *agentClient) command(ctx context.Context, cmd *exec.Cmd) ([]byte, error) {
	op, args, err := agentCommand(filepath.Base(cmd.Path), cmd.Args[1:])
	if err != nil {
		return nil, err
	}
	if !agentRead(op) {
		return c.writeCommand(ctx, op, args)
	}
	return c.call(ctx, op, agentRequest{Args: args}, agentMaxOutput)
}

func (g *gridEngine) run(ctx context.Context, cmd *exec.Cmd) error {
	return g.runCommand(ctx, cmd.Path, func() error {
		if g.remote == nil {
			return cmd.Run()
		}
		data, err := g.remote.command(ctx, cmd)
		if err == nil && cmd.Stdout != nil {
			_, err = cmd.Stdout.Write(data)
		}
		return err
	})
}

func configuredEngine(ctx context.Context, cfg *backendConfig) (*gridEngine, error) {
	if cfg.agent.mode == "local" {
		return newGridEngine(ctx, cfg.sgeRoot, cfg.sgeCell, cfg.api.gridMax)
	}
	c, err := newAgentClient(cfg.agent, cfg.metrics.clusterID, cfg.sgeCell)
	if err != nil {
		return nil, err
	}
	return c.connect(ctx, cfg)
}

func (c *agentClient) connect(ctx context.Context, cfg *backendConfig) (*gridEngine, error) {
	if c.pool != nil {
		route, err := c.pool.start(ctx, cfg.sgeRoot)
		if err != nil {
			return nil, err
		}
		cfg.sgeRoot = c.pool.root
		return &gridEngine{prepared: route.prepared, remote: c, qstat: "/remote/qstat", commands: make(chan struct{}, cfg.api.gridMax)}, nil
	}
	var root string
	var header http.Header
	data, err := c.request(ctx, "root", agentRequest{}, agentMaxOutput, &header)
	if err != nil {
		return nil, err
	}
	if err = json.Unmarshal(data, &root); err != nil {
		return nil, err
	}
	if !filepath.IsAbs(root) || cfg.sgeRoot != "" && filepath.Clean(cfg.sgeRoot) != filepath.Clean(root) {
		return nil, errors.New("agent SGE_ROOT mismatch")
	}
	version := header.Get(snapshotHeader)
	if version != "" && version != "1" {
		return nil, errors.New("incompatible agent snapshot version")
	}
	c.buffered = header.Get("AgeUI-Metric-Buffer") == "1"
	cfg.sgeRoot = root
	return &gridEngine{prepared: version == "1", remote: c, qstat: "/remote/qstat", commands: make(chan struct{}, cfg.api.gridMax)}, nil
}

func (g *gridEngine) catalog(ctx context.Context, root, cell, op string, local func(string, string) ([]string, error)) ([]string, error) {
	if g.remote == nil {
		return local(root, cell)
	}
	var names []string
	err := g.remote.get(ctx, op, &names)
	return names, err
}
