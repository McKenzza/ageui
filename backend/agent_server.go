package main

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"ageui/internal/buildinfo"
	"ageui/internal/gridengine"
	"ageui/internal/monitoring"
)

type gridAgent struct {
	started             time.Time
	recent              []agentFailure
	lease               *collectorLease
	mode                string
	buffer              *metricBuffer
	journal             *accountingJournal
	collector           *agentCollector
	metrics             *agentMetrics
	id, runID           string
	certificate         *x509.Certificate
	probing             sync.Mutex
	root, cell, cluster string
	clients             *gridengine.Installation
	grants              map[string]bool
	policy              *agentWritePolicy
	slots               chan struct{}
	mu                  sync.Mutex
	last                os.FileInfo
	generation          string
}

func serveAgent() error {
	if buildinfo.PrintVersion(os.Args[1:], buildRevision) {
		return nil
	}
	f := flag.NewFlagSet("ageui-agent", flag.ContinueOnError)
	journalSize := f.String("accounting-journal-mib", envDefault("AGEUI_ACCOUNTING_JOURNAL_MIB", "65536"), "Accounting journal SQLite limit in MiB")
	journalDir := f.String("accounting-journal-dir", os.Getenv("AGEUI_ACCOUNTING_JOURNAL_DIR"), "Private directory for persistent accounting records")
	bufferDir := f.String("metric-buffer-dir", os.Getenv("AGEUI_METRIC_BUFFER_DIR"), "Private directory for active agent metrics")
	resolveCollectors := registerCollectors(f)
	var prom monitoring.Config
	prom.Register(f, "127.0.0.1:9093")
	id := f.String("agent-id", os.Getenv("AGEUI_AGENT_ID"), "Stable agent ID (defaults to hostname)")
	addr := f.String("listen", "127.0.0.1:9443", "mTLS listen address")
	root := f.String("sge-root", os.Getenv("SGE_ROOT"), "Grid Engine installation")
	cell := f.String("sge-cell", envDefault("SGE_CELL", "default"), "Grid Engine cell")
	cluster := f.String("cluster-id", "", "Backend metrics cluster ID (defaults to cell)")
	ca := f.String("ca", "", "Dedicated backend client CA PEM")
	cert := f.String("cert", "", "Server certificate PEM")
	key := f.String("key", "", "Server private key PEM")
	identity := f.String("client-name", "", "Required DNS SAN on backend certificates")
	actions := f.String("allow-actions", "", "Exact write actions within --allow-writes")
	queues := f.String("allow-queues", "", "Exact queue names for queue and job writes")
	writes := f.String("allow-writes", "", "Comma-separated optional grants: jobs,queues,roles")
	if err := f.Parse(os.Args[1:]); err != nil {
		return err
	}
	journalMiB, err := strconv.ParseInt(*journalSize, 10, 64)
	if err != nil || journalMiB < 32 || journalMiB > 1<<23 {
		return errors.New("accounting journal limit must be between 32 and 8388608 MiB")
	}
	collection, err := resolveCollectors()
	if err != nil {
		return err
	}
	lease, err := openCollectorLease(collection.mode)
	if err != nil {
		return err
	}
	if lease != nil {
		defer lease.db.Close()
	}
	if err := prom.Resolve(f); err != nil {
		return err
	}
	if f.NArg() != 0 || *identity == "" || *addr == "" || !filepath.IsLocal(*cell) || filepath.Base(*cell) != *cell || *cell == "." {
		return errors.New("invalid agent arguments or missing --client-name")
	}
	if *cluster == "" {
		*cluster = *cell
	}
	agentID, err := resolveAgentID(*id)
	if err != nil {
		return err
	}
	grants := map[string]bool{}
	if *writes != "" {
		for _, grant := range strings.Split(*writes, ",") {
			switch grant {
			case "jobs", "queues", "roles":
				grants[grant] = true
			default:
				return errors.New("unknown agent grant")
			}
		}
	}
	policy, err := parseWritePolicy(grants, *actions, *queues)
	if err != nil {
		return err
	}
	conf, err := agentTLS(*ca, *cert, *key)
	if err != nil {
		return err
	}
	conf.ClientCAs, conf.ClientAuth = conf.RootCAs, tls.RequireAndVerifyClientCert
	conf.VerifyConnection = func(cs tls.ConnectionState) error {
		for _, name := range cs.PeerCertificates[0].DNSNames {
			if name == *identity && !strings.Contains(name, "*") {
				return nil
			}
		}
		return errors.New("unexpected backend identity")
	}
	ctx, cancel := context.WithTimeout(context.Background(), gridEngineTimeout)
	defer cancel()
	clients, err := gridengine.Discover(ctx, *root, *cell)
	if err != nil {
		return err
	}
	leaf, err := x509.ParseCertificate(conf.Certificates[0].Certificate[0])
	if err != nil {
		return err
	}
	handler := &gridAgent{started: time.Now(), id: agentID, runID: rand.Text(), certificate: leaf, root: *root, cell: *cell, cluster: *cluster, clients: clients, grants: grants, policy: policy, slots: make(chan struct{}, 8)}
	listener, err := net.Listen("tcp", *addr)
	if err != nil {
		return err
	}
	defer listener.Close()
	serviceCtx, stop := context.WithCancel(context.Background())
	defer stop()
	handler.lease = lease
	handler.mode = collection.mode
	handler.collector = newCollector(serviceCtx, handler, collection)
	if *journalDir != "" {
		if handler.collector == nil && lease == nil {
			return errors.New("accounting journal requires active collection")
		}
		handler.journal, err = openAccountingJournal(*journalDir, handler, journalMiB)
		if err != nil {
			return err
		}
		defer handler.journal.close()
		if lease == nil {
			handler.journal.start(serviceCtx)
		}
	}
	if *bufferDir != "" {
		if handler.collector == nil && lease == nil {
			return errors.New("metric buffer requires active collection")
		}
		handler.buffer, err = openMetricBuffer(*bufferDir, handler.cluster, handler.cell, handler.id)
		if err != nil {
			return err
		}
		defer handler.buffer.db.Close()
		go handler.buffer.expire(serviceCtx)
	}
	if prom.Enabled {
		if err := handler.startMonitoring(serviceCtx, prom.Listen, &conf.Certificates[0]); err != nil {
			return err
		}
	}
	if lease != nil {
		done := make(chan struct{})
		go func() { defer close(done); handler.coordinate(serviceCtx, collection) }()
		defer func() { stop(); <-done }()
	}
	if handler.collector != nil {
		handler.collector.start()
	}
	if !prom.Enabled && handler.mode == "standby" {
		go handler.watchHealth(serviceCtx)
	}
	server := http.Server{Addr: *addr, Handler: handler, TLSConfig: conf, ReadTimeout: 5 * time.Second, WriteTimeout: 15 * time.Second, IdleTimeout: time.Minute, MaxHeaderBytes: 8192}
	slog.Info("agent listening", "collector_mode", handler.mode, "agent_id", handler.id, "run_id", handler.runID, "address", *addr, "cluster", *cluster, "writes", *writes)
	return server.ServeTLS(listener, "", "")
}

func (a *gridAgent) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" || r.Header.Get("Content-Type") != "application/json" || !strings.HasPrefix(r.URL.Path, "/v1/") {
		w.WriteHeader(404)
		return
	}
	w.Header().Set(agentProtocolHeader, agentProtocol)
	w.Header().Set("Cache-Control", "no-store")
	if !compatibleAgentProtocol(r.Header) {
		w.WriteHeader(http.StatusUpgradeRequired)
		return
	}
	w.Header().Set(agentRunHeader, a.runID)
	if run := r.Header.Get(agentRunHeader); run != "" && run != a.runID {
		w.WriteHeader(http.StatusConflict)
		return
	}
	op := strings.TrimPrefix(r.URL.Path, "/v1/")
	if op != "live" {
		select {
		case a.slots <- struct{}{}:
			defer func() { <-a.slots }()
		default:
			w.WriteHeader(503)
			return
		}
	}
	var in agentRequest
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, agentRequestLimit))
	d.DisallowUnknownFields()
	if d.Decode(&in) != nil || d.Decode(new(any)) != io.EOF {
		w.WriteHeader(400)
		return
	}
	if in.Cluster != a.cluster || in.Cell != a.cell {
		w.WriteHeader(403)
		return
	}
	if a.metrics != nil && r.TLS != nil && len(r.TLS.VerifiedChains) > 0 && len(r.TLS.PeerCertificates) > 0 {
		a.metrics.peerExpiry.Store(r.TLS.PeerCertificates[0].NotAfter.Unix())
	}
	collector := a.currentCollector()
	if a.lease != nil && collector == nil && op != "live" && op != "health" {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	if collector != nil && (op == "root" || op == "snapshot") {
		w.Header().Set(snapshotHeader, "1")
	}
	if op == "root" && a.buffer != nil {
		w.Header().Set("AgeUI-Metric-Buffer", "1")
	}
	switch op {
	case "metrics", "metrics-ack":
		a.serveBuffer(w, r, op, in.Args)
		return
	case "live":
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"alive":true}`)
		return
	case "snapshot", "refresh":
		a.serveSnapshot(w, op, in)
		return
	case "health":
		a.serveHealth(w, r)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), gridEngineTimeout)
	defer cancel()
	data, err := a.dispatch(ctx, op, in)
	if err != nil {
		if errors.Is(err, errAgentDenied) {
			w.WriteHeader(403)
		} else {
			w.WriteHeader(502)
		}
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", fmt.Sprint(len(data)))
	w.Write(data)
}

var errAgentDenied = errors.New("operation not allowed")

func (a *gridAgent) dispatch(ctx context.Context, name string, in agentRequest) ([]byte, error) {
	if a.journal != nil {
		switch name {
		case "accounting-stat", "accounting-read", "accounting-lines", "accounting-ack":
			return a.journal.request(ctx, name, in)
		}
	}
	switch name {
	case "root":
		return json.Marshal(a.root)
	case "catalog-queues":
		return encodeCatalog(gridengine.ReadQueues(a.root, a.cell))
	case "catalog-nodes":
		return encodeCatalog(gridengine.ReadNodes(a.root, a.cell))
	case "membership":
		return encodeCatalog(gridengine.ReadQueueHostMembership(a.root, a.cell))
	case "accounting-stat", "accounting-read":
		return a.accounting(name, in)
	}
	for _, op := range agentOperations {
		if op.name != name {
			continue
		}
		if !op.valid(in.Args) {
			return nil, errAgentDenied
		}
		if op.grant != "" {
			return a.executeWrite(ctx, op, in)
		}
		args := append(strings.Fields(op.prefix), in.Args...)
		limit := agentMaxOutput
		if op.name == "quotas" {
			limit = quotaOutputLimit
		}
		data, err := a.runClient(ctx, op.name, limit, op.program, args...)
		if err != nil {
			slog.InfoContext(ctx, "agent operation", "operation", name, "cluster", a.cluster, "success", err == nil)
		}
		return data, err
	}
	return nil, errAgentDenied
}

func encodeCatalog(value any, err error) ([]byte, error) {
	if err != nil {
		return nil, err
	}
	return json.Marshal(value)
}
