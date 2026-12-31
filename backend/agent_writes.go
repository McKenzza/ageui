package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"ageui/internal/gridengine"
	"ageui/internal/logging"
)

// Categories remain the upper bound. An action list narrows the union of
// enabled categories. Multi-action commands require an exact operand.
var writeVariants = map[string][]string{
	"hold": {"u", "o"}, "release": {"u", "o"},
	"job-state":     {"-sj", "-usj", "-rj"},
	"queue-state":   {"-cq", "-sq", "-usq", "-e", "-d"},
	"queue-setting": {"slots", "instance-slots", "seq_no", "priority"},
	"queue-host":    {"-aattr", "-dattr"},
	"queue-list":    {"user_lists", "xuser_lists", "load_thresholds"},
	"role":          {"-am", "-dm", "-ao", "-do"},
	"cancel":        nil, "cancel-tasks": nil, "set-priority": nil,
}

type agentWritePolicy struct {
	actions, queues []string
	gate            chan struct{}
	seen            map[string]int64
}

func parseWritePolicy(grants map[string]bool, actions, queues string) (*agentWritePolicy, error) {
	p := &agentWritePolicy{gate: make(chan struct{}, 1)}
	if actions != "" {
		for _, action := range strings.Split(actions, ",") {
			name, variant, has := strings.Cut(action, ":")
			variants, known := writeVariants[name]
			allowed := slices.ContainsFunc(agentOperations, func(op agentOperation) bool { return op.name == name && op.grant != "" && grants[op.grant] })
			if !known || !allowed || has != (len(variants) > 0) || has && !slices.Contains(variants, variant) {
				return nil, fmt.Errorf("unknown or ungranted agent action %q", action)
			}
			p.actions = append(p.actions, action)
		}
	}
	if queues != "" {
		for _, q := range strings.Split(queues, ",") {
			if len(q) > 255 || !operandPatterns[agentName].MatchString(q) || !grants["queues"] && !grants["jobs"] {
				return nil, errors.New("invalid agent queue restriction")
			}
			p.queues = append(p.queues, q)
		}
	}
	slices.Sort(p.actions)
	p.actions = slices.Compact(p.actions)
	slices.Sort(p.queues)
	p.queues = slices.Compact(p.queues)
	return p, nil
}

func (p *agentWritePolicy) allowsOperation(op agentOperation) bool {
	variants, ok := writeVariants[op.name]
	if !ok {
		return false
	}
	if p == nil || len(p.actions) == 0 {
		return true
	}
	if len(variants) == 0 {
		return slices.Contains(p.actions, op.name)
	}
	for _, v := range variants {
		if slices.Contains(p.actions, op.name+":"+v) {
			return true
		}
	}
	return false
}

func (p *agentWritePolicy) allowsQueue(name string) bool {
	return len(p.queues) == 0 || slices.Contains(p.queues, name)
}

type writeContextKey struct{}
type auditContextKey struct{}
type agentWrite struct {
	ID, Run, RequestID string
	Expires            int64
	Expected           string
	Owner, Tasks       string
	Admin              bool
	Priority           *int
}

func stateDigest(v any) string {
	data, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func expectedWrite(ctx context.Context, w agentWrite) context.Context {
	return context.WithValue(ctx, writeContextKey{}, w)
}

// The submission timestamp can be absent on running qstat rows. Resolve it
// from the detailed XML on both sides, before hashing the selected rows.
func completeJobIdentity(owner string, rows []job, detail func(int) (gridengine.PriorityDetails, error), priority *int) error {
	if len(rows) == 0 {
		return errAgentDenied
	}
	var d gridengine.PriorityDetails
	for i := range rows {
		row := &rows[i]
		if row.Name == "" || row.Deleting || row.Status == "" || row.Status == "unknown" {
			return errAgentDenied
		}
		if row.SubmissionTime == "" || priority != nil {
			if d.ID == 0 {
				var err error
				d, err = detail(row.ID)
				if err != nil {
					return err
				}
			}
			if d.ID != row.ID || d.Owner != owner || d.Name != row.Name || shareSubmissionTime(d.Submitted) == 0 {
				return errAgentDenied
			}
			if row.SubmissionTime == "" {
				row.SubmissionTime = d.Submitted
				row.SubmittedAt = gridengine.SubmissionTime(d.Submitted)
			}
			if priority != nil && (d.Priority == nil || *d.Priority-1024 != *priority || shareSubmissionTime(row.SubmissionTime) != shareSubmissionTime(d.Submitted)) {
				return errAgentDenied
			}
		}
		if gridengine.SubmissionTime(row.SubmissionTime) == 0 {
			return errAgentDenied
		}
	}
	return nil
}

func (g *gridEngine) prepareJobWrite(ctx context.Context, owner, tasks string, rows []job, before *int) (context.Context, error) {
	if g == nil || g.remote == nil {
		return ctx, nil
	}
	err := completeJobIdentity(owner, rows, func(id int) (gridengine.PriorityDetails, error) {
		data, err := g.remote.call(ctx, "priority", agentRequest{Args: []string{strconv.Itoa(id)}}, agentMaxOutput)
		if err != nil {
			return gridengine.PriorityDetails{}, err
		}
		return gridengine.ParsePriorityDetails(data)
	}, nil)
	if err != nil {
		return ctx, err
	}
	return expectedWrite(ctx, agentWrite{Owner: owner, Tasks: tasks, Admin: g.adminJobActions, Priority: before, Expected: stateDigest(rows)}), nil
}

func (c *agentClient) writeCommand(ctx context.Context, op string, args []string) ([]byte, error) {
	w, ok := ctx.Value(writeContextKey{}).(agentWrite)
	if !ok || w.Expected == "" {
		return nil, errAgentDenied
	}
	if c.pool != nil {
		route := c.pool.current.Load()
		if route == nil || route.blocked.Load() {
			return nil, errNoAgent
		}
		w.Run = route.client.runID
	} else {
		var headers http.Header
		if _, err := c.request(ctx, "root", agentRequest{}, 4096, &headers); err != nil {
			return nil, err
		}
		w.Run = headers.Get(agentRunHeader)
	}
	if w.Run == "" {
		return nil, errAgentDenied
	}
	w.ID = rand.Text()
	w.RequestID, _ = ctx.Value(auditContextKey{}).(string)
	w.Expires = time.Now().Add(30 * time.Second).Unix()
	logger := logging.RequestLogger(ctx).With("operation_id", w.ID, "operation", op, "cluster", c.cluster)
	if w.RequestID != "" {
		logger = logger.With("audit_request_id", w.RequestID)
	}
	logger.InfoContext(ctx, "agent_write_requested")
	data, err := c.call(ctx, op, agentRequest{Args: args, Write: &w}, agentMaxOutput)
	if err != nil && c.pool == nil {
		var status *agentHTTPError
		if !errors.As(err, &status) || status.status >= 500 {
			err = fmt.Errorf("%w: %w", errAgentUncertain, err)
		}
	}
	logger.InfoContext(ctx, "agent_write_result", "success", err == nil, "uncertain", errors.Is(err, errAgentUncertain))
	return data, err
}

func (a *gridAgent) executeWrite(ctx context.Context, op agentOperation, in agentRequest) (out []byte, err error) {
	p, w := a.policy, in.Write
	if p == nil || w == nil || !agentIDPattern.MatchString(w.ID) || len(w.ID) < 26 || w.Run == "" || w.Run != a.runID || w.RequestID != "" && !agentIDPattern.MatchString(w.RequestID) {
		return nil, errAgentDenied
	}
	action := op.name
	if len(writeVariants[op.name]) > 0 {
		variant := in.Args[0]
		if op.name == "queue-setting" && strings.HasPrefix(in.Args[1], "[") {
			variant = "instance-slots"
		}
		action += ":" + variant
	}
	result := "denied"
	defer func() {
		slog.InfoContext(ctx, "agent_write", "operation_id", w.ID, "request_id", w.RequestID, "cluster", a.cluster, "agent", a.id, "action", action, "result", result)
	}()
	if !a.grants[op.grant] || !p.allowsOperation(op) || len(p.actions) > 0 && !slices.Contains(p.actions, action) {
		return nil, errAgentDenied
	}
	// Do not interleave verification and execution of two agent writes.
	select {
	case p.gate <- struct{}{}:
		defer func() { <-p.gate }()
	case <-ctx.Done():
		return nil, errAgentDenied
	}
	now := time.Now().Unix()
	if w.Expires <= now || w.Expires > now+60 || len(w.Expected) != 64 {
		return nil, errAgentDenied
	}
	if p.seen == nil {
		p.seen = map[string]int64{}
	}
	for id, expires := range p.seen {
		if expires <= now {
			delete(p.seen, id)
		}
	}
	if len(p.seen) >= 4096 || p.seen[w.ID] != 0 {
		return nil, errAgentDenied
	}
	p.seen[w.ID] = w.Expires
	if !a.verifyWrite(ctx, op, in.Args, w) || ctx.Err() != nil || time.Now().Unix() >= w.Expires {
		return nil, errAgentDenied
	}
	args := append(strings.Fields(op.prefix), in.Args...)
	result = "failed"
	out, err = a.runClient(ctx, op.name, agentMaxOutput, op.program, args...)
	if err == nil {
		result = "success"
	}
	return out, err
}

func (a *gridAgent) verifyWrite(ctx context.Context, op agentOperation, args []string, w *agentWrite) bool {
	switch op.grant {
	case "jobs":
		return a.verifyJobWrite(ctx, op, args, w)
	case "queues":
		return a.verifyQueueWrite(ctx, op, args, w)
	case "roles":
		return a.verifyRoleWrite(ctx, args[1], w.Expected)
	}
	return false
}

func (a *gridAgent) readForWrite(ctx context.Context, name string, args ...string) ([]byte, error) {
	return a.dispatch(ctx, name, agentRequest{Args: args})
}

func (a *gridAgent) verifyJobWrite(ctx context.Context, op agentOperation, args []string, w *agentWrite) bool {
	if !operandPatterns[agentUser+"|[*]"].MatchString(w.Owner) || w.Owner == "*" || !validTaskSelection(w.Tasks) {
		return false
	}
	target := args[0]
	if op.name != "cancel" && op.name != "cancel-tasks" {
		target = args[1]
	}
	number, tasks, _ := strings.Cut(target, ".")
	if op.name == "cancel-tasks" {
		tasks = args[2]
	}
	if tasks != w.Tasks && !(tasks == "" && w.Tasks == "all") {
		return false
	}
	id, _ := strconv.Atoi(number)
	raw, err := a.readForWrite(ctx, "jobs", w.Owner)
	if err != nil {
		return false
	}
	jobs, err := gridengine.ParseJobs(raw, w.Admin)
	if err != nil {
		return false
	}
	if slices.ContainsFunc(jobs[w.Owner], func(j job) bool { return j.Status == "held" }) {
		for _, filter := range []string{"hu", "ho"} {
			if filter == "ho" && !w.Admin {
				continue
			}
			raw, err = a.readForWrite(ctx, "holds", w.Owner, "-s", filter)
			if err != nil {
				return false
			}
			held, err := gridengine.ParseJobs(raw, false)
			if err != nil {
				return false
			}
			applyHolds(jobs, held, filter)
		}
	}
	rows, _ := selectedJobs(jobs[w.Owner], id, w.Tasks)
	for _, row := range rows {
		if len(a.policy.queues) > 0 && (row.Queue == nil || !a.policy.allowsQueue(*row.Queue)) {
			return false
		}
	}
	if (op.name == "set-priority") != (w.Priority != nil) {
		return false
	}
	err = completeJobIdentity(w.Owner, rows, func(int) (gridengine.PriorityDetails, error) {
		data, err := a.readForWrite(ctx, "priority", number)
		if err != nil {
			return gridengine.PriorityDetails{}, err
		}
		return gridengine.ParsePriorityDetails(data)
	}, w.Priority)
	return err == nil && stateDigest(rows) == w.Expected
}

func (a *gridAgent) verifyQueueWrite(ctx context.Context, op agentOperation, args []string, w *agentWrite) bool {
	if op.name == "queue-state" || op.name == "queue-setting" && strings.HasPrefix(args[1], "[") {
		names := strings.Split(args[1], ",")
		if op.name == "queue-setting" {
			host, _, _ := strings.Cut(args[1][1:], "=")
			names = []string{args[2] + "@" + host}
		}
		for _, name := range names {
			q, _, _ := strings.Cut(name, "@")
			if !a.policy.allowsQueue(q) {
				return false
			}
		}
		raw, err := a.readForWrite(ctx, "allocations")
		if err != nil {
			return false
		}
		nodes, err := gridengine.ParseNodeStatus(raw, nil)
		if err != nil {
			return false
		}
		byName := map[string]nodeQueue{}
		for _, node := range nodes {
			for _, q := range node.Queues {
				q.Name += "@" + node.Name
				if _, found := byName[q.Name]; found {
					return false
				}
				byName[q.Name] = q
			}
		}
		targets := make([]nodeQueue, 0, len(names))
		for _, name := range names {
			q, ok := byName[name]
			if !ok || q.State == nil || q.Used == nil || q.Total == nil {
				return false
			}
			targets = append(targets, q)
			delete(byName, name)
		}
		return stateDigest(targets) == w.Expected
	}
	name := args[len(args)-1]
	if !a.policy.allowsQueue(name) {
		return false
	}
	data, err := a.readForWrite(ctx, "queue", name)
	if err != nil {
		return false
	}
	settings, err := gridengine.ParseQueueConfig(name, string(data))
	return err == nil && queueRevision(settings) == w.Expected
}

func (a *gridAgent) verifyRoleWrite(ctx context.Context, target, expected string) bool {
	var membership gridMembership
	for _, name := range []string{"managers", "operators"} {
		raw, err := a.readForWrite(ctx, name)
		if err != nil {
			return false
		}
		for line := range strings.Lines(string(raw)) {
			user := strings.TrimSpace(line)
			if user == "" {
				continue
			}
			if !oidcUsername.MatchString(user) {
				return false
			}
			if user == target {
				if name == "managers" {
					membership.Manager = true
				} else {
					membership.Operator = true
				}
			}
		}
	}
	return stateDigest(membership) == expected
}
