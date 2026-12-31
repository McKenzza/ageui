package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAgentWritePolicy(t *testing.T) {
	grants := map[string]bool{"jobs": true, "queues": true, "roles": true}
	for _, bad := range []string{"unknown", "cancel,", "queue-state", "queue-state:-rj", "role:-du", "jobs", "hold:*", "cancel:", "jobs:*"} {
		if _, err := parseWritePolicy(grants, bad, ""); err == nil {
			t.Fatal(bad)
		}
	}
	for _, bad := range []string{"*", "a.q@host", "a.q,", "-q", "a.q, other"} {
		if _, err := parseWritePolicy(grants, "", bad); err == nil {
			t.Fatal(bad)
		}
	}
	if _, err := parseWritePolicy(nil, "cancel", ""); err == nil {
		t.Fatal("action enabled its category")
	}
	p, err := parseWritePolicy(grants, "", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, op := range agentOperations {
		if op.grant != "" && !p.allowsOperation(op) {
			t.Fatal("legacy grant missing", op.name)
		}
	}
	if p.allowsOperation(agentOperation{name: "new-write", grant: "jobs"}) {
		t.Fatal("unknown operation allowed")
	}
}

const writeJobXML = `<job_info><queue_info><job_list state="running"><JB_job_number>42</JB_job_number><JB_owner>alice</JB_owner><JB_name>run</JB_name><JB_submission_time>1700000000</JB_submission_time><JAT_start_time>2026-03-01T10:00:00Z</JAT_start_time><state>r</state><queue_name>compute.q@node.example</queue_name></job_list></queue_info></job_info>`

func writeFixtureAgent(t *testing.T) (*gridAgent, func(string, string), func() string) {
	t.Helper()
	a, write := probeFixture(t)
	a.grants = map[string]bool{"jobs": true, "queues": true, "roles": true}
	p, err := parseWritePolicy(a.grants, "cancel,queue-setting:slots,queue-state:-d,role:-ao", "compute.q")
	if err != nil {
		t.Fatal(err)
	}
	a.policy = p
	path := filepath.Join(a.root, "calls")
	a.clients.Env = append(os.Environ(), "BASE="+a.root)
	write("jobs", writeJobXML)
	write("bin/qstat", "#!/bin/sh\ncat \"$BASE/jobs\"\n")
	write("bin/qdel", "#!/bin/sh\necho \"$*\" >> \"$BASE/calls\"\n")
	write("bin/qmod", "#!/bin/sh\necho \"$*\" >> \"$BASE/calls\"\n")
	write("config", "qname compute.q\nhostlist node.example\nslots 4\n")
	write("bin/qconf", `#!/bin/sh
case "$1" in
 -sq) cat "$BASE/config" ;;
 -mattr) echo "$*" >> "$BASE/calls"; sed -i "s/^slots .*/slots $4/" "$BASE/config" ;;
 -sm) echo admin ;;
 -so) echo other ;;
 *) echo "$*" >> "$BASE/calls" ;;
esac
`)
	write("queues", "compute.q")
	write("bin/qhost", `#!/bin/sh
echo '<qhost><host name="node.example">'
for q in $(cat "$BASE/queues"); do
  echo "<queue name=\"$q\">"
  echo '<queuevalue name="slots_used">3</queuevalue><queuevalue name="slots">4</queuevalue><queuevalue name="state_string"></queuevalue></queue>'
done
echo '</host></qhost>'
`)
	return a, write, func() string { raw, _ := os.ReadFile(path); return string(raw) }
}

func writeJobContext(t *testing.T, g *gridEngine) context.Context {
	t.Helper()
	ctx := context.WithValue(t.Context(), auditContextKey{}, "audit-id")
	jobs, err := g.jobsFor(ctx, "alice")
	if err != nil {
		t.Fatal(err)
	}
	ctx, err = g.prepareJobWrite(ctx, "alice", "", jobs["alice"], nil)
	if err != nil {
		t.Fatal(err)
	}
	return ctx
}

func TestAgentWriteJobRecheck(t *testing.T) {
	a, write, calls := writeFixtureAgent(t)
	g := &gridEngine{remote: snapshotClient(t, a), qstat: "/remote/qstat"}
	ctx := writeJobContext(t, g)
	for _, changed := range []string{"", strings.Replace(writeJobXML, "alice", "bob", 1), strings.Replace(writeJobXML, "42", "43", 1), strings.Replace(writeJobXML, "1700000000", "1700000001", 1), strings.Replace(writeJobXML, ">r<", ">s<", 1), strings.Replace(writeJobXML, "compute.q", "other.q", 1)} {
		write("jobs", changed)
		if err := g.changeJob(ctx, "cancel", 42, ""); err == nil {
			t.Fatal("accepted changed job")
		}
	}
	ctxOther := writeJobContext(t, g)
	if err := g.changeJob(ctxOther, "cancel", 42, ""); err == nil {
		t.Fatal("queue policy bypass")
	}
	write("jobs", writeJobXML)
	if err := g.changeJob(ctx, "hold", 42, ""); err == nil {
		t.Fatal("ungranted action")
	}
	if err := g.changeJob(ctx, "cancel", 42, ""); err != nil || calls() != "42\n" {
		t.Fatal(calls(), err)
	}
}

func TestAgentWriteQueueAndRole(t *testing.T) {
	a, write, calls := writeFixtureAgent(t)
	g := &gridEngine{remote: snapshotClient(t, a), qstat: "/remote/qstat"}
	ctx := t.Context()
	settings, err := g.queueConfig(ctx, "compute.q")
	if err != nil {
		t.Fatal(err)
	}
	edit := queueEdit{Queue: "compute.q", Revision: queueRevision(settings), Field: "slots", After: "8"}
	write("config", "qname compute.q\nhostlist node.example\nslots 9\n")
	if g.applyQueueEdit(ctx, edit, "8") {
		t.Fatal("accepted stale definition")
	}
	write("config", "qname compute.q\nhostlist node.example\nslots 4\n")
	if !g.applyQueueEdit(ctx, edit, "8") {
		t.Fatal("queue edit rejected")
	}
	nodes, err := g.drainNodes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := planForNode(nodes, "node.example")
	if err != nil || len(plan.Targets) != 1 {
		t.Fatal(err)
	}
	plan.Action = "enable-queues"
	if g.changeNodeQueues(ctx, plan) == nil {
		t.Fatal("ungranted variant")
	}
	plan.Action = "disable-queues"
	if err = g.changeNodeQueues(ctx, plan); err != nil {
		t.Fatal(err)
	}
	write("queues", "compute.q private.q")
	nodes, err = g.drainNodes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	plan, err = planForNode(nodes, "node.example")
	if err != nil || len(plan.Targets) != 2 {
		t.Fatal("missing mixed queue fixture", err)
	}
	plan.Action = "disable-queues"
	if g.changeNodeQueues(ctx, plan) == nil {
		t.Fatal("mixed target list")
	}
	role := expectedWrite(ctx, agentWrite{Expected: stateDigest(gridMembership{})})
	if _, err = g.remote.writeCommand(role, "role", []string{"-am", "alice"}); err == nil {
		t.Fatal("manager grant")
	}
	if _, err = g.remote.writeCommand(role, "role", []string{"-ao", "other"}); err == nil {
		t.Fatal("stale role")
	}
	if _, err = g.remote.writeCommand(role, "role", []string{"-ao", "alice"}); err != nil {
		t.Fatal(err)
	}
	if calls() != "-mattr queue slots 8 compute.q\n-d compute.q@node.example\n-ao alice\n" {
		t.Fatal(calls())
	}
}

func TestAgentWriteReplayAndLostResponse(t *testing.T) {
	a, _, calls := writeFixtureAgent(t)
	observed := make(chan agentRequest, 1)
	g := &gridEngine{qstat: "/remote/qstat", remote: snapshotClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/cancel" {
			a.ServeHTTP(w, r)
			return
		}
		var in agentRequest
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			t.Error(err)
			return
		}
		if _, err := a.dispatch(r.Context(), "cancel", in); err != nil {
			t.Error(err)
		}
		observed <- in
		panic(http.ErrAbortHandler)
	}))}
	ctx := writeJobContext(t, g)
	if err := g.changeJob(ctx, "cancel", 42, ""); !errors.Is(err, errAgentUncertain) {
		t.Fatal(err)
	}
	in := <-observed
	if in.Write == nil || in.Write.RequestID != "audit-id" || in.Write.ID == "" {
		t.Fatal("missing audit link")
	}
	deny := func(op string) {
		if _, err := a.dispatch(ctx, op, in); !errors.Is(err, errAgentDenied) {
			t.Fatal(op, err)
		}
	}
	deny("cancel")
	deny("unknown")
	in.Write.ID = rand.Text()
	in.Write.Run = "another"
	deny("cancel")
	in.Write.Run = a.runID
	in.Write.Expires = time.Now().Unix() - 1
	deny("cancel")
	in.Write = nil
	deny("cancel")
	if calls() != "42\n" {
		t.Fatal(calls())
	}
}

func TestAgentWriteRunningSubmission(t *testing.T) {
	a, write, calls := writeFixtureAgent(t)
	g := &gridEngine{remote: snapshotClient(t, a), qstat: "/remote/qstat"}
	write("jobs", strings.Replace(writeJobXML, "<JB_submission_time>1700000000</JB_submission_time>", "", 1))
	write("bin/qstat", `#!/bin/sh
if [ "$2" = "-j" ]; then cat "$BASE/detail"; else cat "$BASE/jobs"; fi
`)
	const detail = "<detailed_job_info><djob_info><element><JB_job_number>42</JB_job_number><JB_owner>alice</JB_owner><JB_job_name>run</JB_job_name><JB_submission_time>1700000000</JB_submission_time></element></djob_info></detailed_job_info>"
	write("detail", detail)
	ctx := writeJobContext(t, g)
	for _, stale := range []string{"", strings.Replace(detail, "1700000000", "1700000001", 1)} {
		write("detail", stale)
		if g.changeJob(ctx, "cancel", 42, "") == nil || calls() != "" {
			t.Fatal("unverified submission")
		}
	}
	write("detail", detail)
	if err := g.changeJob(ctx, "cancel", 42, ""); err != nil || calls() != "42\n" {
		t.Fatal(err, calls())
	}
}
