let gridOperator = false, gridAttempts = 0;
let mappings = [];
let blockChange;
let matrixValue = "default";
let customValue, assignedRole = false;
const capture = new URLSearchParams(location.search).get("capture");
if (capture) localStorage.setItem("ageui.language", new URLSearchParams(location.search).get("lang"));
let systemRequests = 0;
const ownActivityOnly = location.search.includes("view=administration");
let usageResult, usageSignal, quotaResult, quotaSignal;
let activityFailure = false, activitySignal;
const systemTest = location.search.endsWith("system");
const usersCapture = capture === "users" || capture === "user-list";
const agentsTest = location.search.endsWith("agents");
let agentScenario = "multi";
const auditTest = agentsTest || systemTest || usersCapture || location.search.endsWith("audit");
const adminCheck = location.search.endsWith("admin-check") || capture === "maintenance";
if ((adminCheck || auditTest) && !capture && innerWidth < 500) {
  localStorage.setItem("ageui.language", "ru");
  localStorage.setItem("ageui.theme", "dark");
}
let announcementSeen = false, announcementSaved;
let auditQuery, userChange, staleUser = false;
if ((auditTest || adminCheck) && !capture) localStorage.setItem("ageui.timezone.alice", "America/New_York");
let maintenanceRows = [];
let drainActive = false;
let adminAttempts = 0;
let queueSequence = "10";
const batchReport = { id:"example", action:"enable-queues", queue:"compute.q", started:1798281000,
  results:{"n1.example.org":"auditSuccess","n2.example.org":"adminUncertain"}, finished:true };
let trendSample = 0;
const historyRequests = [];
const searchRequests = [];
let feedRequests = 0;
let completeArchiveCount;
const archiveFixture = new URLSearchParams(location.search).get("test") === "archive";
const jobActionRequests = [];
const operatorJobs = location.search.endsWith("operator-jobs");
let jobBatchApplied = false;
const jobBatchReport = {id:"job-1", scope:"jobs", action:"hold-job", started:1798281000, finished:true, results:{"92.1-3":"auditSuccess","93":"jobBatchSkipped"}};
let arrayApplied = "";
let operatorCancelled = false;
let operatorHeld = false, operatorSuspended = false, rescheduled = false;
let firstJobHeld = false;
let shareExpires = 0;
let lastJobCancelled = false;
let queueHostConfigUnavailable = false;
const queueHistoryRequests = [];
const sparkRequests = [];
const executionQueries = [];
// Harmless markup must remain literal Grid Engine text, even without CSP.
const gridText = '<b title="a&b">GE</b>';
const job = {
  id: 42, name: "Long-job-name-".repeat(12) + gridText, queue: "compute.q", node: "node1.example.org",
  submission_time: 1700000000, end_time: 1700000200, failed: 0, exit_status: 0,
};

const localFavorites = location.search.includes("local-");
const filterSets = JSON.parse(sessionStorage.getItem("test-sets") || "{}");
const fixtureFavorites = JSON.parse(sessionStorage.getItem("test-favorites") || '{"node":[],"queue":[]}');
if (location.search.endsWith("shortcuts")) {
  fixtureFavorites.node = ["node2.example.org"];
  fixtureFavorites.queue = ["compute.q"];
  filterSets.history = { revision: 1, items: [{name:"Build", values: { q:["verify"], queue:["comp"], range:["week"] }}] };
  filterSets.nodes = { revision: 1, items: [{name:"Build", values: { search:["node2"] }}] };
}
const localDensity = location.search.endsWith("local-density");
let compact = false;
const fixtureZone = location.search.endsWith("overview") ? "Asia/Kathmandu" : sessionStorage.getItem("profile-fixture") || "";
let sessions = ["current", "second", "third"].map((id, i) => ({
  id, current: i === 0, device: ["Chrome · Linux", "Safari · iPhone", "Firefox · Windows"][i],
  ip: "192.0.2." + (10+i), method: i === 1 ? "ldap" : "oidc",
  started: "2026-03-01T08:00:00Z", last: "2026-03-01T10:00:00Z", expires: "2026-03-02T08:00:00Z",
}));
let adminSessions = sessions.map(item => ({ ...item, id: "bob-" + item.id, current: false }));
const inboxItems = [
  { id: 9, category: "jobs", severity: "info", job: 41, kind: "cancel-job", created: 1700100000, read: true, details: { name: "test", reason: "<b>maintenance</b>" } },
  { id: 8, category: "manager", severity: "warning", kind: "tls", created: 1700100000, read: true, details: { expiry: 1700200000 } },
  { id: 7, category: "admin", severity: "recovery", kind: "qhost", created: 1700100000, read: true, details: { since: 1700099800 } },
  { id: 6, category: "data", severity: "info", kind: "import_complete", created: 1700100000, read: true },
  { id: 5, category: "jobs", severity: "info", kind: "succeeded", created: 1700100000, read: true,
    details: { count: 2, members: [10, 11].map(job => ({ category: "jobs", job, kind: "succeeded", submitted: 1700000000, details: {name: "task"} })) } },
  { id: 4, category: "node", severity: "warning", kind: "load_alarm", created: 1700100000, read: true, details: { name: "node1.example.org", related: "compute.q", change: "- → a" } },
  { id: 3, category: "queue", severity: "recovery", kind: "queue_changed", created: 1700100000, read: true, details: { name: "compute.q", related: "node1.example.org", change: "d → -", started: 1700099900, ended: 1700100000 } },
  { id: 2, category: "jobs", severity: "error", job: 42, submitted: 1700000000, kind: "hold", created: 1700100000 },
  { id: 1, category: "sessions", severity: "info", kind: "revoked", created: 1700000000 },
];
let jobWatch = { inbox: capture === "jobs", email: false };
let permissionRevision = "first";
let permissionLoads = 0;
const realFetch = window.fetch.bind(window);
window.fetch = async (input, options) => {
  if (String(input).startsWith("/vendor/pdfkit/") || input === "/ageui-mark.svg") return realFetch(input, options);
  const { pathname, searchParams } = new URL(input, location.origin);
  switch (pathname) {
    case "/api/auth/status":
      return Response.json({ ldap: { status: "available", checked_at: "2026-03-01T10:00:00Z", latency_ms: 21 }, oidc: { status: "slow" } });
    case "/api/job-watches": {
      if (searchParams.has("ids")) {
        const ids = searchParams.get("ids").split(",");
        const subscriptions = ids.includes("36") && (jobWatch.inbox || jobWatch.email) ? [[36,1700000000]] : [];
        if (ids.includes("35")) subscriptions.push([35, 100]); // Previous submission with a reused ID.
        return Response.json(subscriptions);
      }
      if (searchParams.get("id") !== "36" || searchParams.get("submitted") !== "1700000000") return new Response(null, {status:404});
      if (options?.method === "POST") jobWatch = { inbox: options.body.get("inbox") === "1", email: options.body.get("email") === "1" };
      return Response.json(jobWatch);
    }
    case "/api/announcements":
      if (options?.method === "POST") announcementSeen = JSON.parse(options.body).action === "ack";
      return Response.json([{title:"Cluster maintenance",body:"<b>Check</b>",revision:"one",starts:1,ends:4102444800,level:"error",require:true,banner:true,acknowledged:announcementSeen ? 10 : 0}]);
    case "/api/admin/sessions":
      if (options?.method === "POST") {
        const target = options.body.get("target");
        if (options.body.get("name") !== "bob" || options.body.get("current") !== "current") return new Response(null, {status:400});
        adminSessions = adminSessions.filter(item => target !== "others" && target !== item.id);
        return new Response(null, {status:204});
      }
      if (searchParams.get("name") === "alice") return Response.json({current:"current", sessions:[]});
      if (searchParams.get("name") !== "bob") return new Response(null, {status:400});
      return Response.json({current:"current", sessions:adminSessions});
    case "/api/admin/role-mappings":
      if (options?.method === "POST") {
        const rule = JSON.parse(options.body);
        mappings = rule.delete ? [] : [{ ...rule, id: "1" }];
        return new Response(null, {status:204});
      }
      return Response.json(mappings);
    case "/api/admin/roles":
      if (options?.method === "POST") {
        const input = JSON.parse(options.body);
        if (input.role !== "reviewer") return new Response(null, {status:400});
        if (input.action === "create") customValue = "default";
        else {
          if (input.name !== "bob" || input.revision !== "preview" || input.action !== (assignedRole ? "remove" : "assign")) {
            return new Response(null, {status:409});
          }
          assignedRole = !assignedRole;
        }
        return new Response(null, {status:204});
      }
      return Response.json({ name:searchParams.get("name"), role:searchParams.get("role"),
        action:assignedRole ? "remove" : "assign", revision:"preview", changes:{"nodes.read":assignedRole} });
    case "/api/admin/permissions":
      if (searchParams.get("role") === "reviewer") {
        return Response.json({members:12, affected:7, gains:{}, losses:{"nodes.read":7}});
      }
      if (options?.method === "POST") {
        const rule = JSON.parse(options.body);
        if (rule.role === "reviewer" && rule.previous === customValue && rule.permission === "nodes.read") {
          customValue = rule.value;
          return new Response(null, {status:204});
        }
        if (rule.previous !== matrixValue || rule.permission !== "nodes.read" || rule.role !== "user") return new Response(null, {status:409});
        matrixValue = rule.value;
        return new Response(null, {status:204});
      }
      return Response.json({"nodes.read": {user:matrixValue, manager:"allow", operator:"default", administrator:"deny", reviewer:customValue}});
    case "/api/admin/users/block":
      blockChange = JSON.parse(options.body);
      return new Response(null, {status:204});
    case "/api/admin/users/quotas": {
      quotaSignal = options.signal;
      if (quotaResult) return quotaResult;
      return Response.json({ name:searchParams.get("name"), rules:[
        { name:"team/1", filters:[{kind:"queues",value:"all.q"},{kind:"hosts",value:"n1.example.org"}],
          limits:[{resource:"slots",used:"1",limit:"5"},{resource:"h_vmem",used:"1.5G",limit:"10G"}] },
        { name:"lab/2", filters:null, limits:[{resource:"gpu",used:"0",limit:"2"}] },
      ] });
    }
    case "/api/admin/users/usage": {
      usageSignal = options.signal;
      if (usageResult) return usageResult;
      const name = searchParams.get("name");
      if (searchParams.get("timezone") !== "America/New_York" || !searchParams.get("from") ||
          searchParams.get("until") <= searchParams.get("from")) return new Response(null, {status:400});
      return Response.json({ name, executions:3, cpu_seconds:7200, runtime_seconds:3600, slot_seconds:14400, peak_vmem_bytes:1048576 });
    }
    case "/api/admin/users/activity": {
      activitySignal = options.signal;
      const name = searchParams.get("name");
      if (activityFailure) return new Response(null, {status:503});
      const updatedAt = "2026-01-02T12:34:56Z";
      if (name === "alice" && !capture) return Response.json({ name, updatedAt, counts:{}, slots:0, queues:[], nodes:[] });
      return Response.json({ name, updatedAt, stale: !capture,
        counts:{running:5, pending:3, held:1, suspended:2, error:1}, slots:28,
        queues:["batch.q","compute.q"], nodes:["n1.example.net","n1.example.org"] });
    }
    case "/api/admin/users":
      if (options?.method === "POST") {
        userChange = JSON.parse(options.body);
        return new Response(null, {status:204});
      }
      if (searchParams.has("permissions")) {
        const active = !!userChange && userChange.action !== "revoke";
        return Response.json({ name: "bob", grid: "manager", active, revision: staleUser ? "old" : userChange?.action === "extend" ? "43" : "42",
          permissions: { "nodes.manage": true, "admin.audit.read": active, "history.read.own": !active },
          reasons: { "nodes.manage": "manager", "admin.audit.read": "administrator", "history.read.own": active ? "denied" : "user" },
          changes: { "admin.audit.read": !active, "history.read.own": active }
        });
      }
      return Response.json({gridRoleActions:true, customRoles:customValue ? ["reviewer"] : [], users: [
        {name:"alice", grid:"manager", gridManager:true, configured:true, signIns:[
          {at:"2026-01-02T12:34:56Z",method:"oidc"}, {at:"2026-01-01T10:00:00Z",method:"ldap"}]},
        {name:"bob", blocked:blockChange?.action === "block", blockedUntil:blockChange?.until, blockRevision:blockChange ? "1" : "0", grid:"manager", gridManager:true, gridOperator, registered:true, customRoles:assignedRole ? ["reviewer"] : [], active:!!userChange && userChange.action !== "revoke",
          customGrants:assignedRole ? [{role:"reviewer", grantedBy:"alice", grantedAt:"2026-01-02T12:00:00Z"}] : [],
          mappedRoles:[{source:"ldap.memberOf",name:"support",roles:["operator"]}],
          grantedAt:userChange ? "2026-01-01T00:00:00Z" : null, grantedBy:"alice",
          expires:userChange?.action === "grant" ? "2098-01-01T00:00:00Z" : userChange?.term,
          revision:userChange?.action === "extend" ? "43" : "42"}
      ].filter(user => user.name.includes(searchParams.get("q")) &&
        (!searchParams.get("state") || !!user.blocked === (searchParams.get("state") === "blocked")) &&
        (!searchParams.get("gridRole") || searchParams.get("gridRole") === user.grid))});
    case "/api/admin/announcements":
      if (options?.method === "POST") announcementSaved = JSON.parse(options.body);
      return Response.json([]);
    case "/api/notifications": {
      if (options?.method === "POST") {
        for (const item of inboxItems) {
          if (item.id === Number(options.body.get("id")) || item.id <= Number(options.body.get("through"))) item.read = true;
        }
        return new Response(null, { status: 204 });
      }
      const unread = inboxItems.filter(item => !item.read);
      const items = inboxItems.filter(item => !searchParams.get("category") || item.category === searchParams.get("category"));
      return Response.json({ items, unread: unread.length, latest: unread[0]?.id });
    }
    case "/api/profile/sessions":
      if (options?.method === "POST") {
        if (options.body.get("current") !== "current") return new Response(null, {status:400});
        const target = options.body.get("target");
        sessions = sessions.filter(item => item.current || (target !== "others" && target !== item.id));
        return new Response(null, { status: 204 });
      }
      return Response.json(sessions);
    case "/api/profile/email/status":
      return Response.json({ status: "available", checked_at: "2026-03-01T10:00:00Z", latency_ms: 24 });
    case "/api/profile/email/test":
      return new Response(null, { status: options.method === "POST" && String(options.body) === "user=alice" ? 204 : 400 });
    case "/api/admin/agents": {
      if (agentScenario === "denied") return new Response(null, {status:403});
      if (agentScenario === "local") return Response.json({instance:"api-01", agents:[]});
      const now = Math.floor(Date.now()/1000);
      const intervals = {jobs:30,nodes:60,usage:60,roles:60,queues:300,groups:300,resources:300};
      const sources = Object.fromEntries(Object.keys(intervals).map((key,i) => [key, {
        sequence: 725-i*57, collected_at:now-(i===1?150:12+i), duration_ms:32+i, stale:i===1,
      }]));
      const details = {id:"compute-01",mode:"active",cluster:"research",cell:"default",version:"1.2.0",protocol:"1",client_version:"8.1.9",
        qmaster:true, ready:true, buffer:{bytes:268435456,limit:1073741824,lost:3}, uptime_seconds:98420, accounting:"readable",server_expires:now+86400*12,
        client_expires:now+86400*80,reads:["jobs","nodes","usage","roles","snapshot","accounting-read"],
        writes:["hold","release","cancel"],write_actions:["hold:u","release:u","cancel"],write_queues:["compute.q","build.q"],intervals,sources,errors:[{operation:"nodes",at:now-22}]};
      const agents = [{origin:"https://primary.example.org:9443",selected:true,checked_at:now,last_success:now,details}];
      if (agentScenario==="multi") agents.push(
        {origin:"https://backup.example.org:9443",checked_at:now,last_success:now,details:{...details,buffer:undefined,id:"compute-02",mode:"standby",intervals:{},sources:{},errors:[]}},
        {origin:"https://reserve.example.org:9443",checked_at:now,last_success:now-300,issue:"offline",last_issue:"offline",last_issue_at:now});
      return Response.json({instance:"api-01",agents,switch_at:now-1500,switch_reason:"recovery"});
    }
    case "/api/admin/system":
      systemRequests++;
      return Response.json({instance:"api-01", instances:["leader","standby"].map((role,i) => ({
        id:"api-0"+(i+1), role, seen:"2026-03-01T10:00:00Z", ready:true, build:"v1.0"
      })), providers:{ldap:{status:"available", checked_at:"2026-03-01T10:00:00Z", latency_ms:18},
        smtp:{status:"unavailable"}}, sample:{at:"2026-03-01T10:00:00Z", metrics:{
        db_up:{history:1}, db_connections_in_use:{history:3}, db_connections_max:{history:20},
        grid_engine_snapshot_stale:{jobs:0,nodes:1}, grid_engine_command_duration_seconds:{qstat:.124},
        auth_sessions_active:{"":12}, http_rate:{"":5}, history_import_ready:{"":1}, history_import_progress_percent:{"":100}
      }}});
    case "/api/admin/audit": {
      auditQuery = searchParams;
      const user = searchParams.get("user");
      if (user === "error") return new Response(null, {status:503});
      if (user === "slow") await new Promise(resolve => setTimeout(resolve, 100));
      const entries = [
        ["alice", "hold", "18452", "success", "204", "pending", "held"],
        ["bob", "check-node.confirm", "node01.example.org", "denied", "admin_preview_changed"],
        ["alice", "check-node.preview", "node01.example.org", "success", "200"],
        ["alice", "cancel", "18451", "failed", "job_action_failed", "running"],
        ["bob", "resume", "18450", "success", "204", "held", "pending"],
      ].map(([user, action, object, result, reason, before, after], i) => ({
        user, action, object, result, reason, before, after, role: "operator", method: "ldap",
        time: 1798281000 - 120*i, ip: "192.0.2.10", requestId: "a1b2c3d4e5f67890123456789012345" + i,
      }));
      if (searchParams.has("cursor")) return Response.json({entries: entries.slice(-1)});
      return Response.json({entries: entries.filter(e => !user || e.user === user), next: user ? undefined : "5"});
    }
    case "/api/admin/batches": return Response.json(searchParams.get("scope") === "jobs" ? [jobBatchReport, {...jobBatchReport, id:"older"}] : [batchReport]);
    case "/api/admin/maintenance":
      if (options?.method === "POST") {
        const item = JSON.parse(options.body);
        if (item.action === "save") {
          maintenanceRows = [{ ...item, id: "window", revision: "v1", state: "planned", changed: item.warn, owner: "alice", actor: "alice" }];
        } else {
          const row = maintenanceRows[0];
          if (item.id !== row.id || item.revision !== row.revision) return new Response(null, {status:409});
          if (item.action === "extend") {
            row.end = item.end;
            row.revision = "extended";
          } else {
            if (!item.confirm) return new Response(null, {status:400});
            row.state = "active";
            row.retryPending = item.action === "start";
            row.revision = item.action;
            if (row.retryPending) return new Response(null, {status:502});
          }
        }
        return Response.json(true);
      }
      return Response.json(maintenanceRows);
    case "/api/admin/drain":
      return Response.json(drainActive ? {id:"run1", owner:"alice", reason:"repair", started:1798281000,
        progress:{checked:Date.now()/1000, jobs:2, slots:3, disabled:true}} : null);
    case "/api/admin/actions/preview": {
      const action = options.body.get("action");
      if (options.body.get("user") === "guest" && action === "add-manager") {
        return Response.json({action, user:"guest", before:{manager:false, operator:false},
          after:{manager:true, operator:false}, confirmation:"guest-ticket"});
      }
      if (options.body.get("user") === "bob" && action === (gridOperator ? "remove-operator" : "add-operator")) {
        return Response.json({ action, user:"bob", before:{manager:true, operator:gridOperator},
          after:{manager:true, operator:!gridOperator}, confirmation:"role-ticket" });
      }
      if (operatorJobs && options.body.get("batch") === "jobs" && options.body.getAll("job").join() === "92.1-3,93") {
        return Response.json({confirmation:"bulk-ticket", items:[
          {target:"92.1-3", state:"batchReady", plan:{action,id:92,tasks:"1-3",owner:"bob",name:"operator test",status:"pending",submission_time:"2026-12-10T12:00:00"}},
          {target:"93",state:"jobBatchSkipped",plan:{action,id:93}}
        ]});
      }
      if (operatorJobs && options.body.get("id") === "92") {
        const tasks = options.body.get("tasks");
        return Response.json({...Object.fromEntries(options.body),id:92,status:"pending",task_count:tasks === "all" ? 3 : 2,confirmation:"job-ticket"});
      }
      if (operatorJobs && action === "job-priority") return Response.json({priority:0});
      if (operatorJobs && action === "set-job-priority" && options.body.get("before")==="0" && options.body.get("after")==="-5")
        return Response.json({...Object.fromEntries(options.body),id:91,status:"pending",before:0,after:-5,confirmation:"job-ticket"});
      if (operatorJobs && options.body.get("id") === "93") {
        if (!options.body.get("start_time") || options.body.has("submission_time")) return new Response(null,{status:400});
        return Response.json({...Object.fromEntries(options.body),id:93,queue:"compute.q",node:"n1.example.org",status:operatorSuspended ? "suspended" : "running",confirmation:"job-ticket"});
      }
      if (operatorJobs) return Response.json({...Object.fromEntries(options.body),id:91,status:operatorHeld ? "held" : "pending",confirmation:"job-ticket"});
      if (action === "configure-queue") {
        if (options.body.get("field") === "hostlist") {
          const add = options.body.get("value") === "add=@gpu";
          return Response.json({queue:"compute.q",field:"hostlist",revision:"a".repeat(64),before:"n1.example.org",after:add ? "n1.example.org @gpu" : "NONE",affectedHosts:[add ? "n2.example.org" : "n1.example.org"],confirmation:"host-test"});
        }
        if (["user_lists","xuser_lists"].includes(options.body.get("field"))) {
          const field = options.body.get("field");
          const suffix = ",[@gpu=engineering,research]";
          const allow = field === "user_lists";
          const after = {"add=research":"engineering,research"+suffix,"remove=engineering":"NONE"+suffix,"add=guests":"guests"}[options.body.get("value")];
          return Response.json({queue:"compute.q",field,revision:"a".repeat(64),before:allow ? "engineering"+suffix : "NONE",after,confirmation:"acl-test"});
        }
        if (options.body.get("field") === "load_thresholds") {
          const value = options.body.get("value");
          const next = {"np_load_avg=NONE":"NONE","np_load_avg=2":"np_load_avg=2","mem_free=4G":"np_load_avg=1.5,mem_free=4G"}[value];
          if (!next) return new Response(null,{status:400});
          const suffix = ",[@gpu=np_load_avg=2,mem_free=4G]";
          return Response.json({queue:"compute.q",field:"load_thresholds",resourceType:value.startsWith("mem_free") ? "MEMORY" : "DOUBLE",revision:"a".repeat(64),before:"np_load_avg=1.5"+suffix,after:next+suffix,confirmation:"threshold-test"});
        }
        if (options.body.get("value") === "13") return new Response(null,{status:409});
        if (options.body.get("queue") !== "compute.q" || options.body.get("field") !== "seq_no" ||
            options.body.get("value") !== "12" || options.body.get("revision") !== "a".repeat(64)) return new Response(null,{status:400});
        return Response.json({queue:"compute.q",field:"seq_no",revision:"a".repeat(64),before:"10,[@gpu=20]",after:"12,[@gpu=20]",confirmation:"edit-test"});
      }
      if (options.body.has("scope")) {
        const scope = options.body.get("scope");
        const nodes = scope === "queue" ? ["n1.example.org", "n2.example.org"] : options.body.getAll("node");
        if (options.body.get("queue") !== "compute.q" || action !== "enable-queues" || (scope === "queue" && options.body.has("node"))) return new Response(null,{status:400});
        return Response.json({scope, action, queue:"compute.q", nodes, affected:16, capacity:32, confirmation:"queue-" + scope,
          items:nodes.map(node => ({node, status:node.startsWith("n1") ? "batchReady" : "batchDrainConflict", jobs:0,
            targets:[{name:"compute.q@"+node,total_slots:16,used_slots:0,state:"d"}]}))});
      }
      if (options.body.has("batch")) {
        const nodes = options.body.getAll("node");
        if (nodes.join() !== "n1.example.org,n2.example.org" || options.body.get("queue") !== "compute.q") return new Response(null,{status:400});
        return Response.json({action, nodes, queue:"compute.q", confirmation:"batch-test", capacity:64, affected:32,
          items:nodes.map(node => ({node, status:"batchReady", jobs:1, targets:[{name:"compute.q@"+node,total_slots:16,used_slots:1}]}))});
      }
      if (action === "set-queue-slots" && options.body.get("slots") === "8" && options.body.getAll("queue").join() === "batch.q")
        return Response.json({action, slots:8, node:"n1.example.org", confirmation:"slots-test",
          targets:[{name:"batch.q@n1.example.org",used_slots:3,reserved_slots:1,total_slots:16}]});
      if (action === "clear-queue-errors" && options.body.getAll("queue").join() === "failed.q")
        return Response.json({action, node:"n1.example.org", confirmation:"clear-test",
          targets:[{name:"failed.q@n1.example.org",used_slots:0,total_slots:16,state:"dsE"}]});
      if (["suspend-queues", "resume-queues"].includes(action)) {
        const name = options.body.get("queue") + "@n1.example.org";
        return Response.json({action, node:"n1.example.org", confirmation:"execution-test",
          targets:[{name,used_slots:3,total_slots:16,state:action === "resume-queues" ? "ds" : ""}],
          impact:{[name]:{count:2,jobs:["31.2"]}}});
      }
      if (options.body.get("action") === "cancel-drain" && drainActive)
        return Response.json({action:"cancel-drain", drainId:"run1", node:"n1.example.org", confirmation:"cancel-test", targets:[]});
      if (options.body.get("action") === "drain" && options.body.get("reason") === "repair")
        return Response.json({action:"drain", node:"n1.example.org", confirmation:"drain-test",
          targets:[{name:"batch.q@n1.example.org",used_slots:3,total_slots:16}]});
      if (options.body.get("action") === "enable-queues" && options.body.getAll("queue").join() === "compute.q") {
        return Response.json({action:"enable-queues", node:"n1.example.org", confirmation:"enable-test",
          targets:[{name:"compute.q@n1.example.org",used_slots:3,total_slots:16,state:"d"}]});
      }
      if (options.method !== "POST" || options.body.get("action") !== "check-node" || options.body.get("node") !== "n1.example.org") return new Response(null, {status:400});
      return Response.json({ node: "n1.example.org", confirmation: "example", targets: [{name:"compute.q@n1.example.org", used_slots:3, total_slots:16, state:"d"}] });
    }
    case "/api/admin/actions/confirm":
      if (options.body.get("user") === "guest" && options.body.get("confirmation") === "guest-ticket") {
        gridAttempts++;
        return new Response(null, {status:502});
      }
      if (options.body.get("user") === "bob" && options.body.get("confirmation") === "role-ticket" &&
          options.body.get("action") === (gridOperator ? "remove-operator" : "add-operator")) {
        gridOperator = !gridOperator;
        return new Response(null, {status:204});
      }
      if (operatorJobs && options.body.get("confirmation") === "bulk-ticket" && options.body.getAll("job").join() === "92.1-3,93") {
        jobBatchApplied = true;
        return Response.json({...jobBatchReport,finished:false,results:{"92.1-3":"batchReady","93":"jobBatchSkipped"}},{status:202});
      }
      if (operatorJobs && options.body.get("confirmation") === "job-ticket" && options.body.get("owner") === "bob") {
        if (options.body.get("id") === "92") arrayApplied = options.body.get("tasks");
        else if (options.body.get("action") === "cancel-job") operatorCancelled = options.body.get("reason") === "maintenance" && options.body.get("id") === "93";
        else if (options.body.get("id") === "93" && options.body.get("action") === "reschedule-job") rescheduled = true;
        else if (options.body.get("id") === "93") operatorSuspended = options.body.get("action") === "suspend-job";
        else operatorHeld = options.body.get("action") === "hold-job";
        return new Response(null,{status:204});
      }
      if (options.body.get("action") === "configure-queue" && options.body.get("confirmation") === "edit-test" &&
          options.body.get("field") === "seq_no" && options.body.get("value") === "12" && options.body.get("revision") === "a".repeat(64)) {
        queueSequence = "12";
        return new Response(null,{status:204});
      }
      if (options.body.get("confirmation") === "queue-instance" && options.body.get("scope") === "instance" &&
          options.body.get("node") === "n1.example.org" && options.body.get("queue") === "compute.q") return new Response(null,{status:204});
      if (options.body.get("confirmation") === "batch-test" && options.body.getAll("node").length === 2 &&
          options.body.get("queue") === "compute.q" && options.body.get("batch") === "1") return Response.json(batchReport,{status:202});
      if (options.body.get("confirmation") === "slots-test" && options.body.get("action") === "set-queue-slots" &&
          options.body.get("slots") === "8" && options.body.getAll("queue").join() === "batch.q") return new Response(null, {status:204});
      if (options.body.get("confirmation") === "clear-test" && options.body.get("action") === "clear-queue-errors" &&
          options.body.getAll("queue").join() === "failed.q") return new Response(null, {status:204});
      if (options.body.get("confirmation") === "execution-test") return new Response(null, {status:204});
      if (options.body.get("confirmation") === "cancel-test") {
        drainActive = false;
        return new Response(null, {status:204});
      }
      if (options.body.get("confirmation") === "drain-test") {
        drainActive = true;
        return new Response(null, {status:204});
      }
      if (options.body.get("action") === "enable-queues" && options.body.get("confirmation") === "enable-test" &&
          options.body.getAll("queue").join() === "compute.q") return new Response(null, {status:204});
      if (options.body.get("confirmation") !== "example") return new Response(null, {status:400});
      return new Response(null, {status: ++adminAttempts === 1 ? 409 : 204});
    case "/api/profile":
      if (location.search.endsWith("denied-admin")) return Response.json({ user: "alice", permissions: { "jobs.read.own": true } });
      if (operatorJobs) return Response.json({user:"alice",role:"operator",adminJobCancel:true,adminJobBatch:true,allowClusterJobs:true,permissions:{"jobs.read.own":true,"jobs.read.all":true,"jobs.manage.all":true,"jobs.manage.own":true}});
      if (adminCheck || auditTest) return Response.json({user:"alice", announcements:auditTest,timezone:"America/New_York",role:adminCheck ? "manager" : "operator", adminActions:true, queueConfigEdit:adminCheck, queueConfig:adminCheck || auditTest, queueState:adminCheck, adminBatch:adminCheck || auditTest, adminJobBatch:auditTest, adminDrain:adminCheck, adminQueueActions:adminCheck, adminQueueExecution:adminCheck, adminQueueSlots:adminCheck, adminQueueClear:adminCheck, permissions: {
        "history.read.own":true, "history.read.all":auditTest && !ownActivityOnly,
        "jobs.read.all":auditTest && !ownActivityOnly, "jobs.manage.all":auditTest, "nodes.manage":adminCheck || auditTest, "queues.manage":adminCheck, "queues.configure":adminCheck,
        "admin.open":true, "admin.sessions.manage":auditTest, "admin.roles.manage":auditTest, "admin.users.manage":auditTest, "admin.system.read":auditTest, "admin.announcements.manage":auditTest || adminCheck, "notifications.own":auditTest && !capture, "admin.audit.read":auditTest, "nodes.read":true, "queues.read":true, "jobs.read.own":true,
      }});
      if (location.search.endsWith("revocation")) {
        const revoked = !!sessionStorage.getItem("revoked");
        return Response.json({ user: "alice", persistent: true, startTab: "nodes",
          permissions: { "jobs.read.own": !revoked, "jobs.read.all": !revoked, "nodes.read": !revoked,
            "history.read.own": true, "history.read.all": revoked } });
      }
      if (options?.method === "POST") {
        if (options.body.get("user") !== "alice") return new Response(null, {status:400});
        if (options.body.has("inboxNotifications")) {
          sessionStorage.setItem("fixture-inbox", options.body.get("inboxNotifications"));
          return new Response(null, {status:204});
        }
        if (options.body.has("notifications")) {
          sessionStorage.setItem("fixture-notifications", options.body.get("notifications"));
          return new Response(null, {status:204});
        }
        if (options.body.has("layout")) {
          if (localFavorites) return new Response(null, {status:503});
          sessionStorage.setItem("fixture-layout", options.body.get("layout"));
          return new Response(null, {status:204});
        }
        if (options.body.has("startTab")) {
          if (localFavorites) return new Response(null, {status:503});
          sessionStorage.setItem("fixture-tab", options.body.get("startTab"));
          return new Response(null, {status:204});
        }
        if (options.body.has("compact")) {
          if (localDensity) return new Response(null, {status:503});
          compact = options.body.get("compact") === "1";
          return new Response(null, {status:204});
        }
        if (options.body.has("filters")) {
          const scope = options.body.get("scope");
          const revision = filterSets[scope]?.revision ?? 0;
          if (localFavorites || revision !== Number(options.body.get("revision"))) return new Response(null, {status:409});
          filterSets[scope] = { revision: revision + 1, items: JSON.parse(options.body.get("filters")) };
          sessionStorage.setItem("test-sets", JSON.stringify(filterSets));
          return new Response(null, {status:204});
        }
        if (options.body.has("favorite")) {
          if (localFavorites) return new Response(null, {status:503});
          const kind = options.body.get("kind");
          const name = options.body.get("name");
          const saved = new Set(fixtureFavorites[kind]);
          if (options.body.get("favorite") === "1") saved.add(name);
          else saved.delete(name);
          fixtureFavorites[kind] = [...saved];
          sessionStorage.setItem("test-favorites", JSON.stringify(fixtureFavorites));
          return new Response(null, {status:204});
        }
        sessionStorage.setItem("profile-fixture", options.body.get("timezone"));
      }
      if (new URLSearchParams(location.search).get("test") === "permissions") {
        permissionLoads++;
        if (capture) {
          const allowed = ["jobs.read.own", "jobs.manage.own", "jobs.share.own", "jobs.share.resolve", "jobs.watch.own",
            "history.read.own", "reports.read.own", "search.read", "nodes.read", "queues.read", "events.read",
            "metrics.read", "profile.own", "sessions.own", "notifications.own"];
          return Response.json({user: "alice", role: "user", permissionsRevision: permissionRevision,
            permissions: Object.fromEntries(allowed.map(key => [key, true]))});
        }
        const admin = permissionRevision === "first";
        return Response.json({user: "alice", role: "user", ageuiAdmin: admin, permissionsRevision: permissionRevision,
          permissions: { "admin.open": admin, "jobs.read.own": true, "unknown": true, "nodes.read": "true" }});
      }
      const serviceGrants = location.search.endsWith("inbox") ? {permissions: {
        "jobs.read.own": true, "notifications.own": true, "notifications.data": true,
        "notifications.infrastructure": true, "notifications.certificates": true, "admin.open": true,
      }} : {};
      const directAdmin = capture === "settings" || /test=(zone|inbox)$/.test(location.search);
      return Response.json({ ...serviceGrants, user: "alice", ageuiAdmin: directAdmin,
        directRoles: directAdmin ? ["administrator"] : [],
        mappedRoles: directAdmin ? [{source:"oidc.groups", name:"support", roles:["reviewer"]}] : [],
        role: capture === "settings" || location.search.endsWith("inbox") ? "manager" : location.search.endsWith("layout") ? "operator" : "user", allowClusterJobs: location.search.endsWith("job-scope"), inboxNotifications: JSON.parse(sessionStorage.getItem("fixture-inbox")) || {failed:true}, notifications: JSON.parse(sessionStorage.getItem("fixture-notifications")) || {}, profileEmail: "alice@example.org", email: fixtureZone || location.search.endsWith("watch") ? { address: "alice@example.org", source: "oidc" } : undefined, authMethod: "oidc", authProvider: "Keycloak", logoutMode: "optional", layout: JSON.parse(sessionStorage.getItem("fixture-layout")), startTab: sessionStorage.getItem("fixture-tab") || "last", timezone: fixtureZone, persistent: !localFavorites && !localDensity, compact, filterSets, favorites: fixtureFavorites });
    case "/api/events":
      if (location.search.endsWith("overview") && !searchParams.has("view")) {
        feedRequests++;
        const entry = (kind, object, seconds) => ({ kind, object, source: "qhost",
          at: new Date(Date.now() - seconds * 1000).toISOString() });
        return Response.json([
          entry("node_reachable", "restored.example.org", 5),
          entry("poll_recovered", "qstat", 10),
          entry("poll_failed", "qhost", 20),
          { ...entry("slots_changed", "node1.example.org", 25), before: "12", after: "16" },
          entry("node_unreachable", "restored.example.org", 30),
          entry("poll_failed", "qstat", 40),
          entry("node_unreachable", "node2.example.org", 60),
        ]);
      }
      if (!location.search && searchParams.has("view")) {
        const at = new Date((Math.floor(Number(searchParams.get("to")) / 60) * 60 - 120) * 1000).toISOString();
        return Response.json({ events: [
          { at, object: "compute.q@node1.example.org", kind: "queue_slots_changed", before: "12", after: "16" },
          { at, object: "compute.q-long@node1", kind: "queue_removed" },
          { at, object: "node1", kind: "node_missing" },
        ] });
      }
      if (location.search.endsWith("comparison") && searchParams.has("view")) {
        const latest = Math.floor(Number(searchParams.get("to")) / 60) * 60 - 60;
        const at = offset => new Date((latest - offset) * 1000).toISOString();
        return Response.json({ events: [
          { at: at(0), object: "node1.example.org", kind: "node_reachable" },
          { at: at(300), object: "compute.q@node1", kind: "queue_changed", after: "a" },
          { at: at(301), object: "node1.example.org", kind: "node_unreachable" },
          { at: at(550), object: "node1.other.org", kind: "node_missing" },
        ] });
      }
      if (searchParams.has("node")) {
        if (searchParams.get("node") === "missing") return new Response(null, {status:503});
        return Response.json([{ at: new Date(1700000120000).toISOString(), kind: "node_unreachable", object: "node2.example.org" }]);
      }
      const queueCapacity = { queue_slots_before: 100, queue_slots_after: 96 };
      const slotTime = new Date(Date.now() - 120000).toISOString();
      const entries = [{
        kind: "queue_added", at: new Date().toISOString(), object: gridText + "&node=other#part", source: gridText,
      }, {
        kind: "queue_changed", at: new Date(Date.now() - 60000).toISOString(), object: "batch@event-host",
        source: "qhost", after: "a", context: { jobs: 17, used_slots: 24, total_slots: 32, load: 21 },
      }, {
        kind: "node_unreachable", at: new Date().toISOString(), object: "event-host", source: "qhost",
      }, {
        kind: "queue_slots_changed", context: queueCapacity, at: slotTime, object: "compute.q@node1", before: "12", after: "16",
      }, {
        kind: "slots_changed", at: slotTime, object: "node1", before: "20", after: "24",
      }, {
        kind: "queue_slots_changed", context: queueCapacity, at: slotTime, object: "compute.q@node2.example.org", before: "8", after: "4",
      }, {
        kind: "queue_changed", at: slotTime, object: "gpu.q@node4", before: "a", source: "qhost",
      }, {
        kind: "queue_changed", at: slotTime, object: "gpu.q@node5", after: "au", source: "qhost",
      }, {
        kind: "node_reachable", at: slotTime, object: "node3", source: "qhost", after: "60",
      }, {
        kind: "node_unreachable", at: new Date(Date.parse(slotTime) - 60000).toISOString(), object: "node3", source: "qhost",
      }, ...[["a", ""], ["au", "a"], ["", "au"]].map(([before, after], i) => ({
        kind: "queue_changed", object: "batch@node6", source: "qhost", before, after,
        at: new Date(Date.parse(slotTime) - (i + 2) * 60000).toISOString(),
      })), {
        kind: "queue_changed", object: "other@node6", source: "qhost", after: "a",
        at: new Date(Date.parse(slotTime) - 300000).toISOString(),
      }, {
        kind: "poll_recovered", object: "qstat", source: "qstat", at: slotTime, after: "3723",
      }];
      if (location.search.endsWith("card-events")) {
        entries.push(
          { kind: "queue_added", at: slotTime, object: "compute.q-long", source: "qhost" },
          { kind: "queue_changed", at: slotTime, object: "compute.q@node8", after: "a", source: "qhost" },
          { kind: "node_added", at: slotTime, object: "node1.other.org", source: "qhost" },
          { kind: "node_returned", at: slotTime, object: "node1.example.org", source: "qhost" },
        );
      }
      if (!searchParams.has("view")) {
        feedRequests++;
        return Response.json(entries);
      }
      if (searchParams.has("cursor")) return Response.json({ events: [
        { at: new Date(Date.now() - 86400000).toISOString(), object: "older-node", kind: "node_missing", source: "qhost" },
      ] });
      return Response.json({ events: entries, next_cursor: "older" });
    case "/api/jobs":
    case "/api/jobs/refresh":
      if (operatorJobs && searchParams.get("scope") === "all") {
        const job = {id:91,owner:"bob",name:"operator test",status:operatorHeld ? "held" : "pending",submission_time:"2026-12-10T12:00:00",operator_hold:operatorHeld,slots:1};
        const running = {id:93,owner:"bob",name:"render",status:operatorSuspended ? "suspended" : "running",start_time:"2026-12-10T12:05:00",queue:"compute.q",node:"n1.example.org",can_reschedule:!operatorSuspended,execution_action:operatorSuspended ? "resume-job" : "suspend-job",slots:4};
        return Response.json([job,{...job,id:92,tasks:"1-3"},running,{...running,id:94,status:"suspended",execution_action:undefined},{...running,id:95,tasks:"1"}],{headers:{"X-AgeUI-Username":"alice"}});
      }
      if (searchParams.get("scope") === "all") {
        return Response.json([
          { id: 33, owner: "alice", name: "waiting job", status: "pending", submitted_at: Math.floor(Date.now()/1000) - 3600, slots: 4, user_hold: false },
          ...Array.from({ length: 300 }, (_, i) => ({
            id: 100 + i, owner: "user" + i, name: "test", status: "pending", slots: 1,
            queue: "queue" + i, node: "node" + i,
          })),
          { id: 52, owner: "bob", name: "cluster batch".repeat(12), status: "running", slots: 8, queue: "batch.q" },
        ], { headers: { "X-AgeUI-Username": "alice" } });
      }
      return Response.json([
        ...(location.search.endsWith("job-scope") ? Array.from({ length: 19 }, (_, i) =>
          ({ id: 200 + i, name: "personal " + i, status: "pending", slots: 1 })) : []),
        { ...(operatorJobs ? {tasks:"2-8:2",submission_time:"2026-12-10T12:00:00"} : {}), id: 33, name: "waiting job", status: firstJobHeld ? "held" : "pending", slots: 4, user_hold: firstJobHeld },
        { id: 34, name: "unknown wait " + gridText, status: "pending", slots: 2, user_hold: false },
        { id: 35, name: "memory wait", status: "pending", submitted_at: Math.floor(Date.now()/1000) - 7200, slots: 1, user_hold: false },
        { id: 36, name: "running in compute", status: "running", on_hold: true, slots: 2, queue: "compute.q", node: "node1.example.org" },
        { id: 37, name: "suspended in batch", status: "suspended", slots: 1, queue: "batch.q", node: "node2.example.org" },
        ...(lastJobCancelled ? [] : [{ id: 38, name: "render error", status: "error", slots: 1, queue: "render.q", node: "node3.example.org" }]),
      ], { headers: { "X-AgeUI-Username": "alice", "X-AgeUI-Cluster-Active-Jobs": "437" } });
    case "/api/jobs/33/actions":
    case "/api/jobs/38/actions": {
      const request = JSON.parse(options.body);
      jobActionRequests.push({ pathname, method: options.method, ...request });
      if (pathname === "/api/jobs/33/actions") firstJobHeld = request.action === "hold";
      else if (request.action === "cancel") lastJobCancelled = true;
      return new Response(null, { status: 204 });
    }
    case "/api/jobs/33":
      return Response.json([{ name: "scheduling info", value: [
        'queue instance "compute.q@node1" dropped because it is full',
        'queue instance "compute.q@node1" dropped because it is full',
        'queue instance "compute.q@node2" dropped because it is full',
        'unrecognized scheduler message ' + gridText,
        'Job is in hold state',
      ].join("\n"), waiting_reasons: [{ key: "jobWaitingHold" }, { key: "jobWaitingSlots", count: 2 }] },
      { name: "jid_predecessor_list", value: "30, 31, 30" },
      { name: "jid_ad_predecessor_list", value: "32" },
      { name: "jid_request_list", value: "submit-*" }]);
    case "/api/jobs/34":
      return Response.json([]);
    case "/api/jobs/35":
      return Response.json([{ name: "scheduling info", value: [
        'queue instance "compute.q@node1" dropped because it is full',
        'queue instance "compute.q@node2" dropped because host slots are full',
        'All queues dropped because of overload or full',
        '(-l hostname=node-c04,m_mem_free=1500G,versionOS=8|7) cannot run at host "node-c04" because',
        'it offers only hc:m_mem_free=515.747G',
      ].join("\n"), waiting_reasons: [{
        key: "jobWaitingHostMemory",
        values: { host: "node-c04", resource: "m_mem_free", requested: "1500G", available: "515.747G" },
      }] }, { name: "hard resource_list", value: "h_vmem=64G,m_mem_free=1500G" },
      { name: "parallel environment", value: "mpi range: 8-32" }]);
    case "/api/jobs/36":
      return Response.json([
        { name: "script_file", value: "/work/alice/run job.sh" },
        { name: "submit_cmd", value: 'qsub -q compute.q "run job.sh"' },
        { name: "usage 1", value: "cpu=12, mem=3G" },
        { name: "project", value: "simulation" }, { name: "department", value: "eda" }, { name: "account", value: "cost-12" },
        { name: "parallel environment", value: "threads range: 2-4" }, { name: "granted_pe", value: "threads" },
        { name: "job class", value: "eda.large" }, { name: "ar_id", value: "19" }, { name: "checkpoint_name", value: "ckpt" },
        { name: "submission_time", value: "12/09/2026 09:35:47.038", timestamp: location.search.endsWith("watch") ? 1700000000 : undefined },
        { name: "start_time", value: "2026-12-09T09:35:47.271" },
        { name: "start_time 2", value: "Wed Dec  9 10:15:32 2026" },
        { name: "binding", value: "set linear:2" },
        { name: "exec_binding_list 1", value: "node2.example.org=NSCTtCTT" },
        { name: "binding 1", value: "node1=0,1:1,0" },
      ], {headers: {"X-AgeUI-Job-Sharing": "true"}});
    case "/api/queues":
      return Response.json(["compute.q"]);
    case "/api/nodes/topology":
      if (searchParams.get("name") === "node1") return Response.json({ cpu: "SCTTCTTSCTTCTT", numa: "[SCTTCTT][SCTTCTT]" });
      if (searchParams.get("name") === "node1.example.org") {
        const socket = "S" + "CTT".repeat(23);
        const bound = "S" + Array.from({ length: 23 }, (_, core) => core === 0 || core === 10 ? "ctt" : "CTT").join("");
        return Response.json({ cpu: socket + socket, in_use: bound + socket, numa: `[${socket}][${socket}]` });
      }
      if (searchParams.get("name") === "node2.example.org") return Response.json({ cpu: "SCTTCTT", in_use: "SCTTCTT" });
      return Response.json({ code: "node_topology_unavailable" }, { status: 404 });
    case "/api/nodes/status":
      if (adminCheck) return Response.json({nodes:[{name:"n1.example.org",queues:[{name:"compute.q",state:"d"},{name:"batch.q",state:""},{name:"manual.q",state:"ds"},{name:"auto.q",state:"S"},{name:"failed.q",state:"dsE"}]},{name:"n2.example.org",queues:[{name:"compute.q",state:"d"}]}]});
      if (location.search.endsWith("grouping")) {
        const node = (name, architecture, version, queues) => ({
          name, architecture, cpu_percent: 60, memory_used: "2G", memory_total: "4G",
          extra_resources: version ? { versionOS: { value: version }, gpu: { value: "2" } } : {},
          queues: queues.map(([name, used]) => ({ name, used_slots: used, total_slots: 10, state: "" })),
        });
        return Response.json({ updated_at: new Date().toISOString(), extra_complexes: ["gpu", "versionOS"],
          nodes: [node("node1", "x86", "10", [["a.q", 3], ["b.q", 8]]),
            node("node2", "arm", "9", [["a.q", 4]]), node("node3", "arm", null, [])] });
      }
      if (location.search.endsWith("trends")) {
        return Response.json({
          updated_at: new Date(1700000000000 + trendSample * 60000).toISOString(),
          stale: trendSample === 3,
          nodes: [{
            name: "host.example.org", processors: 8, load: trendSample ? "1.25" : "2",
            cpu_percent: trendSample === 3 ? 90 : trendSample ? 52 : 40, memory_total: "10G", memory_used: trendSample ? "2G" : "3G",
            complexes: { swap_used: trendSample ? "1G" : "0G", swap_total: "4G" },
            queues: [{ name: "a.q", state: "", used_slots: 1, total_slots: 4 },
              { name: "b.q", state: "", used_slots: trendSample ? 3 : 1, total_slots: 4 }],
          }],
        });
      }
      if (location.search.endsWith("sparklines")) {
        return Response.json({ updated_at: new Date().toISOString(),
          nodes: Array.from({ length: 60 }, (_, i) => ({
            name: "host-" + String(i).padStart(2, "0"), queues: [], processors: 32, cpu_percent: 50,
            memory_used: "1G", memory_total: "4G",
          })),
        });
      }
      return Response.json({
        updated_at: "2026-12-08T10:00:00Z", stale: false, extra_complexes: ["gpu", "license_eda", "missing_complex"],
        nodes: [{
          name: "node1.example.org", architecture: "lx-amd64", processors: 128, load: "12.4", cpu_percent: 31.25,
          memory_used: "508.3G", memory_total: "1T", m_mem_free: { value: "515.747G", scope: "hc" },
          complexes: { m_core: "64", m_gpu: "2", m_cache_l3: "96M", m_numa_nodes: "2",
            m_mem_total_n7: "512G", m_mem_used_n7: "384G", m_mem_free_n7: "128G", m_mem_free_n0: "387.7G",
            docker_version: "27.3.1", docker_images: "linux:latest " + gridText, swap_rsvd: "12M", swap_rate: "0",
            np_load_short: "0.12", load_short: "15.36", mem_free: "515.7G", swap_free: "52G", np_load_avg: "0.097", swap_used: "2G", swap_total: "8G" },
          extra_resources: { gpu: { value: "2", scope: "hc" }, license_eda: { value: "3/10", scope: "gc" } },
          queues: [
            { name: "compute.q@node1.example.org", state: "du", used_slots: 8, reserved_slots: 0, total_slots: 32 },
            { name: "draining.q", state: "d", used_slots: 3, reserved_slots: 0, total_slots: 0 },
            { name: "render.q", state: "d", used_slots: 0, reserved_slots: 0, total_slots: 0 },
          ],
        }, {
          name: "node2.example.org", architecture: "lx-arm64", processors: 64, cpu_percent: 0, load: "80.126",
          memory_used: "480G", memory_total: "900G", m_mem_free: { value: "1T" },
          complexes: { swap_used: "3.8G", swap_total: "4G" },
          extra_resources: { gpu: { value: "12", scope: "hc" } },
          queues: [{ name: "batch.q", state: "", used_slots: 0, total_slots: 16 }],
        }, {
          name: "node3.example.org", queues: [],
        }],
      });
    case "/api/queues/config":
      return Response.json({queue:searchParams.get("queue"), revision:"a".repeat(64), hostEntries:["@gpu","n1.example.org"], accessLists:["engineering","guests","research"], thresholdResources:{np_load_avg:"DOUBLE",mem_free:"MEMORY"}, settings:[
        {name:"seq_no",value:queueSequence+",[@gpu=20]"},
        {name:"priority",value:"-5"},
        {name:"qname",value:"compute.q"}, {name:"slots",value:"8, [@compute=16],[n1.example.org=32]"},
        {name:"load_thresholds",value:"np_load_avg=1.5,[@gpu=np_load_avg=2,mem_free=4G]"},
        {name:"hostlist",value:"n1.example.org"}, {name:"user_lists",value:"engineering,[@gpu=engineering,research]"}, {name:"xuser_lists",value:"NONE"}, {name:"prolog",value:"<b>literal</b>"},
      ]});
    case "/api/queues/hosts":
      if (!queueHostConfigUnavailable && searchParams.get("queue") === "compute.q") {
        return Response.json({
          hosts: ["node1.example.org", "node12.example.org", "node2.example.org"], complete: true,
          parameters: { qtype: "BATCH INTERACTIVE", pe_list: "threads", h_rt: "24:00:00,[node2.example.org=48:00:00]",
            h_vmem: "64G", h_cpu: "INFINITY", seq_no: "0", priority: "-10", h_stack: "32M",
            complex_values: "slots=32 " + gridText, load_thresholds: "np_load_avg=1.75,[node2=1.5]" },
        });
      }
      return new Response(null, { status: 404 });
    case "/api/metrics/history": {
      const query = new URLSearchParams(options?.body ?? searchParams);
      if (query.get("kind") === "node" && !query.has("view")) {
        if (query.get("name") === "node6") {
          const end = Number(query.get("to")) - 1;
          return Response.json({ samples: [-180, -120, -60, 0].map(offset => ({
            sampled_at: end + offset, data: { cpu_percent: 95, memory_used_bytes: 3, memory_total_bytes: 4 },
          })) });
        }
        if (query.get("name") === "event-host") {
          const center = Number(query.get("to")) - 901;
          return Response.json({ samples: [-120, -60, 0].map(offset => ({
            sampled_at: center + offset, data: { cpu_percent: 91, memory_used_bytes: 8, memory_total_bytes: 10 },
          })) });
        }
        executionQueries.push(query);
        if (query.get("name") === "missing") return Response.json({ samples: [] });
        return Response.json({ samples: [0, 60, 120].map((offset, i) => ({
          sampled_at: 1700000100 + offset,
          data: { processors: 2, swap_used_bytes: 90, swap_total_bytes: 100, cpu_percent: 5 + i * 30, load: 2 + i, memory_used_bytes: 4096, memory_total_bytes: 8192,
            queues: [{name:"compute.q", used_slots: i + 1, total_slots: 3}] },
        })) });
      }
      if (query.get("kind") === "node" && query.get("mode") === "separate" &&
          query.get("to") - query.get("from") === 3600) {
        sparkRequests.push(query);
        const end = Number(query.get("to"));
        return Response.json({ step_seconds: 60, series: query.getAll("name").map(name => ({
          name, points: name === "host-01" ? [] : [300, 240, 60].map(offset => ({
            at: end - offset, used: query.get("view") === "node_cpu" ? ({ 300: 0, 240: 70, 60: 90 })[offset] : 25, total: 100,
          })),
        })) });
      }
      queueHistoryRequests.push(query);
      const step = 60;
      const latest = Math.floor(Number(query.get("to")) / step) * step - step;
      const names = query.getAll("name");
      if (query.get("view") === "queue_jobs") {
        const selected = query.get("mode") === "separate" ? names : [""];
        return Response.json({ step_seconds: step, series: selected.map(name => ({ name,
          points: Array.from({ length: 60 }, (_, i) => ({
            at: latest - (59 - i) * step, jobs: 150, peak_jobs: 155, used_slots: 300, average_slots: 2, samples: 1,
          })),
        })) });
      }
      if (location.search.endsWith("comparison") && query.get("mode") === "separate") {
        return Response.json({ step_seconds: 300, series: [
          { name: "node1.example.org", points: [
            { at: latest - 600, used: 10, total: 100, samples: 1 },
            { at: latest - 300, used: 60, total: 100, samples: 3, peak_percent: 95 },
            { at: latest, used: 80, total: 100, samples: 1 },
          ] },
          { name: "node2.example.org", points: [{ at: latest, used: 0, total: 100, samples: 1 }] },
        ] });
      }
      if (query.get("mode") === "separate") {
        const ram = query.get("view") === "node_ram";
        const values = {
          "compute.q": [10, 20], "compute.q-idle": [0, 20],
          "node1.example.org": ram ? [512, 1024] : [40, 128],
          "node2.example.org": ram ? [256, 1024] : [0, 64],
        };
        const scale = ram ? 1024 ** 3 : 1;
        const series = names.filter(name => values[name] || name.startsWith("extra-")).map(name => {
          const [used, total] = values[name] ?? [3, 10];
          return { name, points: [{
            at: latest, used: used * scale, total: total * scale, samples: 1, peak_percent: 80,
          }] };
        });
        return Response.json({ step_seconds: step, series });
      }
      if (query.get("kind") === "node") {
        const node1 = names.includes("node1.example.org");
        const node2 = names.includes("node2.example.org");
        const ram = query.get("view") === "node_ram";
        const used = ram ? (Number(node1) * 512 + Number(node2) * 256) * 1024 ** 3 : Number(node1) * 40;
        const total = ram ? (Number(node1) * 1024 + Number(node2) * 1024) * 1024 ** 3
          : Number(node1) * 128 + Number(node2) * 64;
        return Response.json({ step_seconds: step, points: [{ at: latest, used, total, samples: 1 }] });
      }
      const hasCompute = names.includes("compute.q");
      const total = 20 * names.filter(name => name !== "unavailable.q").length;
      return Response.json({ step_seconds: step, points: [
        { at: latest - 2 * step, used_slots: hasCompute ? 10 : 0, total_slots: total, samples: 1 },
        { at: latest, used_slots: hasCompute ? 18 : 0, total_slots: total, samples: 1 },
      ] });
    }
    case "/api/queues/usage":
      return Response.json({
        slot_snapshot: { updated_at: "2026-12-08T10:00:00Z", stale: true },
        catalog_available: false,
        queues: [
          { name: "unavailable.q", slots: null, jobs: null },
          {
            name: "compute.q", slots: { used_slots: 10, total_slots: 20, available_slots: 8, reserved_slots: 2 },
            updated_at: "2026-12-08T10:00:00Z", stale: true,
            jobs: { count: 4, average_slots: 2.5 },
            memory: { used_bytes: 8 * 1024 ** 3, total_bytes: 16 * 1024 ** 3, reported_hosts: 2, total_hosts: 3, stale: true },
            cpu: { used_processors: 40, total_processors: 128, reported_hosts: 1, total_hosts: 3, stale: true },
          },
          { name: "compute.q-idle", slots: { used_slots: 0, total_slots: 20, available_slots: 15 }, jobs: { count: 0, average_slots: null } },
        ],
      });
    case "/api/jobs/history/import":
      return archiveFixture ? Response.json({ state: "importing", percent: 62 }) : new Response(null, { status: 404 });
    case "/api/jobs/history/report":
      if (searchParams.get("timezone") !== document.querySelector("#report-zone").textContent) return new Response(null, {status:400});
      if (archiveFixture && searchParams.get("from") === "2026-01-01" && searchParams.get("group") === "week" && searchParams.get("analytics") === "1") {
        const totals = { slot_hours: 4.125, cpu_efficiency_pct: 50, wait_p95_seconds: 91 };
        return Response.json({ totals, rows: [{ period: "2025-12-29", jobs: 1, queue: "compute.q", executions: 2, runtime_seconds: 3600, cpu_seconds: 7200, stats: totals }] });
      }
      if (archiveFixture && searchParams.get("from") === "2026-01-02") return new Response(null, { status: 429 });
      if (archiveFixture && searchParams.get("from") === "2026-01-03") return new Response(null, { status: 504 });
      if (archiveFixture && searchParams.get("group") === "month" && searchParams.getAll("queue_is").join() === "compute.q,batch.q" && searchParams.get("node_is") === "node1.example.org" && searchParams.get("from") === "2026-01-01" && searchParams.get("until") === "2026-02-01") {
        return Response.json([{ month: "2026-01", jobs: 1, queue: "compute.q", executions: 2, runtime_seconds: 3600, cpu_seconds: 7200 }]);
      }
      return new Response(null, { status: 400 });
    case "/api/search": {
      searchRequests.push({ searchParams, signal: options.signal });
      if (searchParams.get("q") === "slow") await new Promise(resolve => setTimeout(resolve, 600));
      return Response.json({ jobs: searchParams.get("q") === "42" ? [job] : [], snapshot_cursor: "archive:234:0" });
    }
    case "/api/jobs/history": {
      if (searchParams.get("options") === "years") {
        return Response.json({ years: searchParams.get("scope") === "all" ? [2022, 2023, 2024, 2026] : [2022, 2024, 2026] });
      }
      if (searchParams.has("options")) {
        return Response.json({
          queue: ["compute.q", "batch.q"], node: ["node1.example.org", "node10.example.org"],
          owner: searchParams.get("scope") === "all" ? ["alice", "bob", ...Array.from({ length: 20 }, (_, i) => "user" + i)] : [],
        });
      }
      historyRequests.push(searchParams);
      if (searchParams.get("pagination") === "timeline") {
        return Response.json({ timeline: {
          "2026-12-13": { successful: searchParams.has("node_is") ? 1 : 19, failed: 0 },
          "2026-12-14": { successful: 0, failed: 3 },
        } });
      }
      if (searchParams.get("scope") === "all") {
        const owner = searchParams.get("owner_is") || "";
        const jobs = ["alice", "bob"].filter(name => name.includes(owner))
          .map(name => ({ ...job, owner: name, name: name + " task" }));
        return Response.json({ jobs, snapshot_cursor: "cluster", total_pages: 1, outcomes: { successful: jobs.length, failed: 0 } });
      }
      if (searchParams.get("pagination") === "count") {
        return Response.json({ total_jobs: 123, truncated: true, jobs: [] });
      }
      if (archiveFixture) {
        if (searchParams.get("pagination") === "summary") {
          return new Promise(resolve => {
            completeArchiveCount = () => resolve(Response.json({ total_pages: 2, last_cursor: "last-page", outcomes: { successful: 19, failed: 3 } }));
          });
        }
        const cursor = searchParams.get("cursor");
        const second = cursor === "next-page" || cursor === "last-page" || searchParams.get("page") === "2";
        return Response.json({
          archive_import: { state: "ready", percent: 100, updated_at: "2026-12-14T10:00:00Z" },
          jobs: [{ ...job, id: second ? 41 : 42 }],
          snapshot_cursor: "archive-snapshot",
          cursor_pagination: true,
          total_pages: 0,
          next_cursor: second ? undefined : "next-page",
          previous_cursor: second ? "previous-page" : undefined,
        });
      }
      const older = searchParams.get("older") === "1";
      const expanded = older || searchParams.get("cursor") === "expanded";
      const selectedPage = Number(searchParams.get("page") ?? "1");
      return Response.json({
        jobs: [{ ...job, id: 43 - selectedPage }],
        page_cursor: "current",
        snapshot_cursor: expanded ? "expanded" : "initial",
        total_pages: expanded ? 3 : 1,
        truncated: !expanded,
      });
    }
    case "/api/job-shares":
      if (options.method === "GET") {
        return shareExpires ? Response.json({ expires_at: shareExpires, link_id: "fixture-link" }) : new Response(null, { status: 204 });
      }
      if (options.method === "DELETE") {
        shareExpires = 0;
        return new Response(null, { status: 204 });
      }
      const share = JSON.parse(options.body);
      if (share.submission_time !== String(job.submission_time) || share.include_submit_cmd !== true) {
        return new Response(null, { status: 400 });
      }
      shareExpires = Math.floor(Date.now() / 1000) + 86400;
      return Response.json({ token: "A".repeat(22), expires_at: shareExpires, link_id: "fixture-link" }, { status: 201 });
    case "/api/jobs/history/42": {
      const fields = [
        { name: "submit_cmd", value: "qsub -v URI=a:b test.sh" },
        { name: "cpu", value: "24.000" }, { name: "mem", value: "2.5" },
        { name: "cwd", value: "/work/alice/" + gridText }, { name: "project", value: "simulation" }, { name: "department", value: "NONE" },
        { name: "granted_pe", value: "mpi" }, { name: "slots", value: "16" }, { name: "arid", value: "19" },
        { name: "start_time", value: "2026-12-08T10:00:00Z" },
      ];
      const records = [{ node: "node2.example.org", queue: "compute.q", cpu_seconds: 24, record_number: 1, start_time: 1700000100, end_time: 1700000200, failed: 0, exit_status: 0, runtime_seconds: 100 }];
      return Response.json(searchParams.get("records") === "1" ? { fields, records } : fields,
        { headers: { "X-AgeUI-Job-Sharing": "true" } });
    }
    default:
      return new Response(null, { status: 404 });
  }
};

window.addEventListener("load", async () => {
  const get = selector => document.querySelector(selector);
  const assert = (condition, message) => {
    if (!condition) throw new Error(message);
  };
  const waitFor = async (predicate, message) => {
    for (let attempt = 0; attempt < 40; attempt++) {
      if (predicate()) return;
      await new Promise(resolve => setTimeout(resolve, 10));
    }
    throw new Error(message);
  };
  function checkZoom(chart, onZoom) {
    const { canvas, width, height, chartArea } = chart;
    const { min, max } = chart.scales.x;
    const controls = canvas.parentElement.nextElementSibling;
    const reset = controls.querySelector("button");
    if (mobile) assert(getComputedStyle(controls).display === "none", "mouse hint on mobile");
    const count = queueHistoryRequests.length;
    function pointer(type, fraction) {
      const rect = canvas.getBoundingClientRect();
      canvas.dispatchEvent(new PointerEvent(type, {
        pointerId: 7, pointerType: "mouse", button: 0,
        clientX: rect.left + (chartArea.left + chartArea.width * fraction) * rect.width / width,
        clientY: rect.top + (chartArea.top + chartArea.height / 2) * rect.height / height,
      }));
    }
    pointer("pointerdown", .25);
    pointer("pointermove", .7);
    pointer("pointercancel", .7);
    assert(reset.hidden && chart.scales.x.min === min, "cancel changed zoom");
    for (const [start, end] of [[.2, .8], [.8, .2]]) {
      pointer("pointerdown", start);
      pointer("pointermove", end);
      pointer("pointerup", end);
      assert(!reset.hidden && chart.scales.x.min > min && chart.scales.x.max < max, "time zoom failed");
      assert(getComputedStyle(controls).display !== "none", "zoom reset controls hidden");
      onZoom?.();
      if (start < end) reset.click();
      else pointer("dblclick", .5);
      assert(reset.hidden && chart.scales.x.min === min && chart.scales.x.max === max, "zoom reset failed");
    }
    assert(queueHistoryRequests.length === count, "zoom requested new history");
  }
  function checkUsageBands(chart) {
    const ticks = chart.scales.y.ticks.map(tick => tick.value);
    assert(chart.isPluginEnabled("usageBands") && ticks.includes(70) && ticks.includes(90),
      "missing utilization bands or threshold labels");
  }
  function checkTooltip(button, container = document.body) {
    button.dispatchEvent(new PointerEvent("pointerenter"));
    const tip = container.querySelector(":scope > .table-tooltip:not([hidden])");
    assert(!button.hasAttribute("title") && tip?.textContent === button.getAttribute("aria-label"),
      "missing styled tooltip for " + button.outerHTML.slice(0, 100));
    assert(getComputedStyle(tip).pointerEvents === "none", "tooltip captures pointer");
    button.dispatchEvent(new PointerEvent("pointerleave"));
    assert(tip.hidden, "tooltip stayed visible after pointer left");
    button.dispatchEvent(new FocusEvent("focus"));
    assert(!tip.hidden, "tooltip missing on focus");
    button.dispatchEvent(new FocusEvent("blur"));
    assert(tip.hidden, "tooltip stayed visible after blur");
  }
  const mobile = matchMedia("(max-width: 40rem)").matches;
  const assertMobileFilters = (paired, fullWidth) => {
    if (!mobile) return;
    const bounds = selector => get(selector).getBoundingClientRect();
    const [left, right] = paired.map(bounds);
    const close = (a, b) => Math.abs(a - b) <= 1;
    assert(close(left.width, right.width) && close(left.top, right.top) && close(left.height, right.height),
      `mobile filters ${paired.join(" and ")} are not aligned`);
    for (const selector of fullWidth) {
      const field = bounds(selector);
      assert(close(field.left, left.left) && close(field.right, right.right) && close(field.height, left.height),
        `mobile filter ${selector} does not span the grid at the common height`);
    }
  };
  const page = () => get("#history-page-input").getAttribute("aria-label");
  const assertGridText = selector => {
    const element = get(selector);
    assert(element.textContent.includes(gridText) && !element.querySelector('b[title="a&b"]'),
      selector + " did not preserve Grid Engine markup as literal text");
  };
  function clickBackdrop(dialog) {
    const rect = dialog.getBoundingClientRect();
    const inside = { clientX: rect.left + 4, clientY: rect.top + 4, bubbles: true };
    const outside = { clientX: 1, clientY: 1, bubbles: true };
    dialog.dispatchEvent(new PointerEvent("pointerdown", inside));
    dialog.dispatchEvent(new MouseEvent("click", inside));
    assert(dialog.open, "dialog padding dismissed dialog");
    dialog.dispatchEvent(new PointerEvent("pointerdown", inside));
    dialog.dispatchEvent(new MouseEvent("click", outside));
    assert(dialog.open, "drag dismissed dialog");
    dialog.dispatchEvent(new PointerEvent("pointerdown", outside));
    dialog.dispatchEvent(new MouseEvent("click", outside));
  }
  const trigger = () => get("#history-rows .job-details-trigger");
  try {
    await waitFor(() => !get("#open-settings").hidden, "jobs did not finish loading");
    if (location.search.endsWith("denied-admin")) {
      assert(get("#administration-panel").hidden && !get("#access-denied").hidden &&
        get('[data-open-panel="administration"]').hidden && !auditQuery, "restricted administration");
      document.body.dataset.browserResult = "passed";
      return;
    }
    if (auditTest) {
      if (!capture) {
        await waitFor(() => get("#announcement-banner button"), "announcement missing");
        assert(!get("#announcement-banner b"), "announcement HTML rendered");
        get("#announcement-banner button").click();
        await waitFor(() => announcementSeen && get("#announcement-banner").hidden, "announcement still visible");
      }
      const page = get("#administration-panel");
      const direct = new URLSearchParams(location.search).has("view");
      if (!direct) {
        get("#open-settings").click();
        get('[data-open-panel="administration"]').click();
      }
      assert(!get("#settings").open && !page.hidden && page.closest("main") &&
        get(".topbar").offsetWidth && new URLSearchParams(location.search).get("view") === "administration" &&
        !get('.cluster-nav [aria-pressed="true"]'), "administration page navigation");
      if (matchMedia("(min-width: 72rem)").matches) {
        const heading = get("#administration-heading");
        const bounds = heading.getBoundingClientRect();
        const nav = get("#admin-nav").getBoundingClientRect();
        assert(bounds.right <= nav.left && bounds.top < nav.bottom && bounds.bottom > nav.top &&
          bounds.height <= parseFloat(getComputedStyle(heading).lineHeight) + 1, "administration heading beside tabs");
      }
      assert(get("#admin-maintenance").hidden, "maintenance tab without Drain");
      if (agentsTest) {
        if (innerWidth < 500) {
          if (document.documentElement.dataset.theme !== "dark") get(".theme-toggle").click();
          assert(document.documentElement.dataset.theme === "dark", "mobile agents dark theme");
        }
        get("#admin-agents").click();
        await waitFor(() => get("#agent-list .agent-selected"), "selected agent missing");
        assert(get("#agent-list .agent-bad") && get("#agent-list .agent-warn"), "missing outage or stale snapshot");
        get("#agent-list summary").click();
        await document.fonts.ready;
        assert(get("#agent-list summary").textContent.includes("25") && get("#agent-list .agent-body").textContent.includes("MiB"), "buffer usage");
        assert(get("#agent-list .agent-body").textContent.includes("release:u") && get("#agent-list .agent-body").textContent.includes("build.q"), "write restrictions");
        assert(get("#agent-list .agent-sources").textContent.includes("#725"), "collector details");
        assert(page.scrollWidth <= page.clientWidth + 1, "agent overflow");
        if (capture) { await realFetch("/capture-ready"); return; }
        for (const lang of ["en","ru","es","sr","hi","zh"]) {
          get('.language-options button[lang="'+lang+'"]').click();
          assert(document.documentElement.lang === lang && get("#agent-list details[open]") &&
            page.scrollWidth <= page.clientWidth + 1, "agent layout " + lang);
        }
        const refresh = get("#agent-status > button");
        agentScenario = "single";
        refresh.click();
        await waitFor(() => document.querySelectorAll("#agent-list details").length === 1, "single agent");
        assert(get("#agent-list details[open]"), "lost expanded agent");
        agentScenario = "local";
        refresh.click();
        await waitFor(() => get("#agent-list p"), "local agent mode");
        agentScenario = "denied";
        refresh.click();
        await waitFor(() => !get("#agent-list").children.length, "revoked access");
        document.body.dataset.browserResult = "passed";
        return;
      }
      if (systemTest) {
        get("#admin-system").click();
        await waitFor(() => get("#system-grid").textContent.includes("qstat"), "system status missing");
        await document.fonts.ready;
        assert(get("#system-grid [data-state=unavailable]") && get("#system-grid [data-state=stale]"), "missing alerts");
        const refresh = get("#system-status > button");
        assert(refresh.ariaLabel && refresh.querySelector(".icon-sync") && !refresh.textContent.trim() &&
          refresh.getBoundingClientRect().right === get("#system-status").getBoundingClientRect().right,
          "system refresh icon and alignment");
        const before = systemRequests;
        refresh.click();
        await waitFor(() => systemRequests > before, "manual system refresh");
        assert(page.scrollWidth <= page.clientWidth + 1, "system overflow");
        if (capture) { await realFetch("/capture-ready"); return; }
      }
      if (!capture || usersCapture) {
        get("#admin-users").click();
        await waitFor(() => get(".user-row"), "user registry");
        const registry = get(".user-search");
        assert(get(".user-row").textContent.includes("2026") && !get(".user-sign-ins"), "compact registry");
        if (capture === "user-list") {
          await document.fonts.ready;
          await realFetch("/capture-ready");
          return;
        }
        registry.elements.state.value = "blocked";
        registry.elements.state.dispatchEvent(new Event("change", { bubbles: true }));
        const loadingUsers = get('#user-admin [role="status"]').textContent;
        await waitFor(() => get('#user-admin [role="status"]').textContent !== loadingUsers, "blocked filter");
        assert(!get(".user-row") && !get(".user-list details"), "unexpected blocked users");
        registry.querySelector('[type="reset"]').click();
        await waitFor(() => get(".user-row") && !registry.elements.state.value, "reset users");
        if (matchMedia("(min-width: 72rem)").matches) {
          assert(get("#user-admin").getBoundingClientRect().left === get("#admin-nav").getBoundingClientRect().left,
            "user registry below tabs");
        }

        assert(get("#role-matrix").hidden && !get("#role-matrix button"), "roles loaded on users tab");
        get(".user-row").click();
        const userDialog = get("#user-details");
        const userContent = get("#user-details-content");
        const closeUser = get("#user-details .job-details-header button");
        assert(userDialog.matches(":modal") && !registry.hidden && get(".user-row") &&
          !get(".account-block") && !get(".user-term"), "modal for protected administrator");
        assert(get("#user-details-heading").textContent === "alice" && !get("#user-details nav") &&
          userContent.querySelectorAll(":scope > section h3").length === 4, "user card sections");
        const refreshSessions = get(".user-sessions-header button");
        await waitFor(() => !refreshSessions.disabled, "load user sessions");
        for (const [button, icon] of [[closeUser, "close"], [refreshSessions, "sync"]]) {
          assert(button.ariaLabel && !button.textContent.trim() && button.querySelector(".icon-" + icon + '[aria-hidden="true"]'),
            "user dialog icon " + icon);
          if (!capture) {
            button.focus();
            assert(userDialog.querySelector(".table-tooltip:not([hidden])")?.textContent === button.ariaLabel, "icon tooltip " + icon);
            button.blur();
            assert(!userDialog.querySelector(".table-tooltip:not([hidden])"), "tooltip on blur " + icon);
          }
        }
        refreshSessions.click();
        assert(refreshSessions.disabled && userDialog.open, "refresh sessions in place");
        await waitFor(() => !refreshSessions.disabled, "session refresh completed");
        await waitFor(() => get(".user-activity .activity-metrics"), "activity loaded");
        if (!capture) {
          assert([...userContent.querySelectorAll(".user-activity .activity-metrics dd")].every(cell => cell.textContent === "0"), "empty user activity");
          activityFailure = true;
          document.dispatchEvent(new Event("jobsupdated"));
          await waitFor(() => !get(".user-activity .activity-metrics") && get(".user-activity .settings-action").disabled, "unavailable activity");
          activityFailure = false;
          get(".user-activity .icon-button").click();
          await waitFor(() => get(".user-activity .activity-metrics"), "activity retry");
        }
        const latest = get(".user-sign-ins time");
        assert(latest.dateTime === "2026-01-02T12:34:56Z" && latest.textContent.includes("OIDC"), "last sign-in");
        get(".user-sign-ins summary").click();
        assert(get(".user-sign-ins li time").textContent.includes("LDAP") &&
          page.scrollWidth <= page.clientWidth + 1, "previous sign-ins");
        if (!capture) assert(get(".user-sign-ins p").textContent.includes("America/New_York"), "sign-in time zone");
        if (capture) {
          await document.fonts.ready;
          await realFetch("/capture-ready");
          return;
        }
        assert(userContent.scrollWidth <= userContent.clientWidth + 1, "user dialog overflow");
        document.dispatchEvent(new Event("jobsupdated"));
        const pendingActivity = activitySignal;
        assert(!pendingActivity.aborted && get(".user-activity .icon-button").disabled, "refresh in progress");
        if (innerWidth > 640) clickBackdrop(userDialog);
        else closeUser.click();
        assert(!userDialog.open && document.activeElement === get(".user-row"), "return focus to user");
        document.dispatchEvent(new Event("jobsupdated"));
        assert(pendingActivity.aborted && activitySignal === pendingActivity, "stop activity requests on close");
        get(".user-row").click();
        userDialog.dispatchEvent(new Event("cancel", {cancelable:true}));
        assert(!userDialog.open && !get(".user-access"), "cancel user dialog");
        get("#admin-roles").click();
        assert(get("#user-admin").hidden && !get("#role-matrix").hidden, "roles tab visibility");
        await waitFor(() => get(".matrix-rule select"), "matrix missing");
        get(".role-mappings summary").click();
        await waitFor(() => get(".role-mappings form"), "mapping form");
        const confirmMapping = window.confirm;
        window.confirm = () => true;
        get(".role-mappings input").value = "cn=ops,dc=example";
        get(".role-mappings input[type=checkbox]").click();
        get(".role-mappings button").click();
        await waitFor(() => get(".role-mappings form + form"), "mapping save");
        assert(mappings[0].source === "ldap.memberOf" && mappings[0].roles[0] === "user", "mapping payload");
        assert(page.scrollWidth <= page.clientWidth + 1, "mapping overflow");
        get(".role-mappings form + form button[type=button]").click();
        await waitFor(() => !get(".role-mappings form + form"), "mapping delete");
        window.confirm = confirmMapping;
        const rule = get(".matrix-rule select");
        rule.value = "deny";
        rule.dispatchEvent(new Event("change"));
        const originalConfirm = window.confirm;
        window.confirm = text => text.includes("→");
        get(".matrix-rule button").click();
        window.confirm = originalConfirm;
        await waitFor(() => matrixValue === "deny" && get(".matrix-rule select")?.value === "deny", "matrix save");
        assert(page.scrollWidth <= page.clientWidth + 1, "matrix overflow");
        const staleRule = get(".matrix-rule select");
        matrixValue = "allow";
        staleRule.value = "default";
        staleRule.dispatchEvent(new Event("change"));
        window.confirm = () => true;
        get(".matrix-rule button").click();
        window.confirm = originalConfirm;
        await waitFor(() => get(".matrix-rule select")?.value === "allow" &&
          get('#role-matrix [role="status"]').textContent, "matrix conflict");
        assert(matrixValue === "allow", "stale rule overwritten");
        get(".create-role input").value = "reviewer";
        get(".create-role button").click();
        await waitFor(() => get("#role-matrix select")?.value === "reviewer", "create custom role");
        const custom = get(".matrix-rule select");
        assert(custom.value === "default", "custom override default");
        custom.value = "deny";
        custom.dispatchEvent(new Event("change"));
        window.confirm = text => text.includes("12") && text.includes("7");
        get(".matrix-rule button").click();
        await waitFor(() => customValue === "deny" && get(".matrix-rule select")?.value === "deny", "custom override");
        window.confirm = originalConfirm;
        get("#admin-users").click();
        assert(get("#role-matrix").hidden && !get("#user-admin").hidden, "users tab visibility");
        registry.elements.gridRole.value = "manager";
        get("#user-admin input").value = "bob";
        get("#user-admin form").requestSubmit();
        await waitFor(() => get(".user-row strong")?.textContent === "bob", "user search");
        get(".user-row").click();
        assert(userDialog.open && get(".user-access") && get(".user-sessions") && get(".account-block"),
          "all user sections available together");
        if (ownActivityOnly) assert(!get(".user-activity") && !get(".user-usage") && !get(".user-quotas"), "foreign activity without job access");
        else {
          await waitFor(() => get(".activity-stale"), "stale job snapshot warning");
          const activity = get(".user-activity");
          assert(activity.textContent.includes("n1.example.net") && activity.textContent.includes("n1.example.org") &&
            activity.textContent.includes("batch.q") && activity.querySelector("dd").textContent === "5" &&
            activity.querySelector("dl").textContent.includes("28"), "assigned nodes, queues and slots");
        }
        assert(get(".user-sign-ins p").textContent && !get(".user-sign-ins time"), "no sign-in records");
        assert(page.scrollWidth <= page.clientWidth + 1, "users overflow");
        const activeCards = () => document.querySelectorAll(".user-sessions .session-card");
        await waitFor(() => activeCards().length === 3, "missing admin sessions");
        assert(activeCards()[0].textContent.includes("Chrome") && activeCards()[0].textContent.includes("192.0.2.10") &&
          page.scrollWidth <= page.clientWidth + 1, "admin session layout");
        const actions = activeCards()[0].querySelector(".session-actions");
        actions.querySelector("button").click();
        assert(actions.textContent.includes("bob"), "session confirmation missing login");
        actions.querySelector("button").click();
        assert(adminSessions.length === 3, "cancel revoked session");
        actions.querySelector("button").click();
        actions.querySelector(".end-session").click();
        await waitFor(() => activeCards().length === 2 && adminSessions[0].id === "bob-second", "single revoke");
        get(".user-sessions ul > .session-actions button").click();
        get(".user-sessions ul > .session-actions .end-session").click();
        await waitFor(() => !adminSessions.length && get('.user-sessions [role="status"]').textContent ===
          (document.documentElement.lang === "ru" ? "Нет активных сессий." : "No active sessions."), "bulk revoke");
        get(".user-permissions summary").click();
        await waitFor(() => get('.user-permissions [data-permission="nodes.manage"] .icon-check-circle'), "effective permissions");
        assert(get('.user-permissions [data-permission="nodes.manage"] small').textContent.includes("Grid Engine") &&
          get('.user-permissions [data-permission="admin.audit.read"] .icon-times-circle'), "target permissions and source");
        assert(page.scrollWidth <= page.clientWidth + 1, "permission card overflow");
        const preview = get("#user-preview");
        async function previewUser(count, cancel = false) {
          await waitFor(() => preview.open, "user preview");
          assert(preview.querySelectorAll("li").length === count && preview.scrollWidth <= preview.clientWidth + 1, "permission changes");
          const inCard = userDialog.open;
          preview.querySelector(cancel ? "button" : "button:last-child").click();
          if (inCard) {
            assert(userDialog.open, "preview closed the user card");
            await waitFor(() => !userContent.inert, "user card update");
          }
        }
        assert(get('[data-grid-action="remove-manager"]') && !get('[data-grid-action="add-manager"]'), "manager membership");
        for (const enabled of [true, false]) {
          const button = get(enabled ? '[data-grid-action="add-operator"]' : '[data-grid-action="remove-operator"]');
          button.click();
          await waitFor(() => preview.open && preview.textContent.includes("bob") && preview.textContent.includes("→"), "grid role preview");
          await previewUser(0, true);
          assert(gridOperator !== enabled, "cancel changed membership");
          button.click();
          await previewUser(0);
          await waitFor(() => gridOperator === enabled && get('[data-grid-action="remove-manager"]'), "preserve manager after operator edit");
          assert(page.scrollWidth <= page.clientWidth + 1, "grid membership overflow");
        }
        for (const assigned of [true, false]) {
          get(".custom-role button").click();
          await previewUser(1, true);
          assert(assignedRole !== assigned, "role changed on cancel");
          get(".custom-role button").click();
          await previewUser(1);
          await waitFor(() => assignedRole === assigned && get(".custom-role button"), "custom role assignment");
          const grant = get(".user-grant")?.textContent || "";
          assert((grant.includes("reviewer") && grant.includes("alice") && grant.includes("2026")) === assigned, "direct grant details");
          assert(get(".user-access").textContent.includes("LDAP · memberOf · support"), "session role source");
          assert(get(".user-memberships").textContent.includes("reviewer") === assigned, "custom role badge");
        }
        const term = get(".user-term select");
        assert(term.value === "1h" && term.options.length === 6, "grant duration options");
        term.value = "7d";
        staleUser = true;
        get(".user-term button").click();
        const userStatus = get('#user-details > [role="status"]');
        const loading = userStatus.textContent;
        await waitFor(() => userStatus.textContent && userStatus.textContent !== loading, "stale assignment");
        assert(!preview.open && !userChange, "no stale preview");
        staleUser = false;
        get(".user-term button").click();
        await previewUser(2, true);
        assert(!userChange, "cancel preview without grant");
        get(".user-term button").click();
        await previewUser(2);
        await waitFor(() => userChange?.action === "grant" && get(".user-term button"), "grant admin");
        assert(userChange.term === "7d", "grant duration");
        const extend = get(".user-term select");
        assert(extend.options.length === 5, "finite extensions");
        extend.value = "custom";
        extend.dispatchEvent(new Event("change"));
        const until = get(".user-term input");
        assert(until.offsetWidth && page.scrollWidth <= page.clientWidth + 1, "custom term layout");
        until.value = "2097-01-01T12:00";
        get(".user-term button").click();
        assert(!until.validity.valid && userChange.action === "grant", "reject shorter access");
        until.value = "2099-01-01T12:00";
        until.dispatchEvent(new Event("input"));
        get(".user-term button").click();
        await previewUser(0);
        await waitFor(() => userChange?.action === "extend" && get(".user-term button"), "extend admin");
        assert(userChange.term === "2099-01-01T17:00:00.000Z", "profile zone expiration");
        get(".user-access > button").click();
        await previewUser(2);
        await waitFor(() => userChange?.action === "revoke" && userChange.revision === "43", "revoke admin");
        await waitFor(() => get(".user-term"), "roles after revocation");
        await waitFor(() => get(".account-block"), "account block controls");
        for (const action of ["block", "unblock"]) {
          get(".account-block summary").click();
          const reason = get(".account-block input");
          reason.value = "access review";
          if (action === "block") {
            const end = get('.account-block input[type="datetime-local"]');
            end.value = "2001-01-01T12:00";
            get(".account-block button").click();
            assert(!end.validity.valid && !preview.open, "reject past block deadline");
            if (innerWidth < 500) {
              end.value = "2099-01-01T12:00";
              end.dispatchEvent(new Event("input"));
            } else {
              const term = get(".account-block select");
              term.value = "permanent";
              term.dispatchEvent(new Event("change"));
            }
          }
          assert(page.scrollWidth <= page.clientWidth + 1, "account block overflow");
          get(".account-block button").click();
          await previewUser(0);
          await waitFor(() => blockChange?.action === action && get(".account-block") &&
            !!get(".blocked-account") === (action === "block"), action);
          const deadline = action === "block" && innerWidth < 500 ? "2099-01-01T17:00:00.000Z" : undefined;
          assert(blockChange.until === deadline, "block deadline in profile time zone");
          assert(blockChange.reason === "access review" && blockChange.name === "bob", "block target");
        }
        assert(userContent.scrollWidth <= userContent.clientWidth + 1, "editable user overflow");
        closeUser.click();
        assert(registry.elements.gridRole.value === "manager" && registry.querySelector("input").value === "bob" &&
          document.activeElement === get(".user-row"), "return to filtered users");
        registry.elements.gridRole.value = "";
        get("#user-admin input").value = "guest";
        get("#user-admin form").requestSubmit();
        await waitFor(() => get("#user-admin summary")?.textContent.includes("guest"), "manual Grid Engine login");
        get("#user-admin summary").click();
        get('[data-grid-action="add-manager"]').click();
        await previewUser(0);
        await waitFor(() => get('#user-admin > [role="status"]').textContent.includes("Grid Engine") && gridAttempts === 1, "unverified change warning");
        assert(!preview.open && !get('[data-grid-action="remove-manager"]'), "unverified role must not be shown as granted");
        get("#admin-announcements").click();
        const refresh = get(".ann-toolbar .icon-button");
        const toolbar = get(".ann-toolbar").getBoundingClientRect();
        const bounds = refresh.getBoundingClientRect();
        assert(refresh.ariaLabel && refresh.querySelector(".icon-sync") && !refresh.textContent &&
          bounds.right === toolbar.right && bounds.left > get(".ann-toolbar select").getBoundingClientRect().right,
          "announcement refresh icon and spacing");
        refresh.focus();
        refresh.click();
        assert(document.activeElement === get(".ann-toolbar .icon-button"), "announcement refresh focus");
        get("#announcement-admin button").click();
        const form = get(".ann-form");
        const dates = get("#ann-calendar");
        if (matchMedia("(min-width: 72rem)").matches) {
          assert(dates.offsetWidth && dates.getBoundingClientRect().right <= get("#admin-nav").getBoundingClientRect().left, "announcement calendar sidebar");
        } else {
          assert(!dates.offsetWidth, "announcement dates collapsed");
          get('[aria-controls="ann-calendar"]').click();
        }
        for (const selector of ["[data-calendar-reset]", "[data-calendar-preset]", "[data-calendar-grid] button"]) {
          const button = dates.querySelector(selector);
          const reference = get("#audit-calendar " + selector);
          assert(getComputedStyle(button).margin === getComputedStyle(reference).margin, "announcement calendar spacing " + selector);
        }
        const times = form.querySelectorAll("input[type=datetime-local]");
        const end = times[1].value;
        dates.querySelector('[data-calendar-preset="today"]').click();
        assert(dates.offsetWidth && times[0].value.slice(0, 10) === times[1].value.slice(0, 10), "announcement dates");
        times[1].value = end;
        times[1].dispatchEvent(new Event("change"));
        form.querySelector("input").value = "Notice";
        form.querySelector("textarea").value = "Hello";
        form.querySelector(":scope > div:last-child > button:first-child").click();
        assert(form.querySelector(".ann-card").textContent.includes("Hello"), "announcement preview");
        assert(page.scrollWidth <= page.clientWidth + 1, "announcement overflow");
        form.querySelector(":scope > div:last-child > button:last-child").click();
        await waitFor(() => announcementSaved?.title === "Notice", "announcement save");
      }
      get("#admin-audit").click();
      await waitFor(() => get("#audit-list summary"), "audit missing");
      get("#audit-list summary").click();
      assert(get("#audit-list details[open] dd").textContent === "192.0.2.10", "audit details");
      await document.fonts.ready;
      assert(page.scrollWidth <= page.clientWidth + 1, "audit overflow");
      if (capture) {
        await realFetch("/capture-ready");
        return;
      }
      for (const [trigger, dialog, count] of [["job-batch-history", "job-batch", 2], ["batch-history", "node-batch", 1]]) {
        const button = get("#audit #" + trigger);
        assert(button.offsetWidth, "missing audit report button");
        button.click();
        const modal = get("#" + dialog);
        await waitFor(() => modal.open && modal.querySelectorAll(".batch-reports details").length === count, "batch history in audit");
        modal.querySelector('button[type="button"]').click();
      }
      const form = get("#audit-filters");
      const reset = form.querySelector(".filter-reset");
      assert(reset.querySelector(".icon-eraser") && reset.ariaLabel && reset.ariaDisabled === "true", "audit eraser");
      form.elements.user.value = "bob";
      form.elements.user.dispatchEvent(new Event("input", { bubbles: true }));
      await waitFor(() => auditQuery.get("user") === "bob", "audit live search");
      form.elements.result.value = "success";
      form.elements.result.dispatchEvent(new Event("change", { bubbles: true }));
      await waitFor(() => auditQuery.get("result") === "success", "audit result filter");
      reset.click();
      await waitFor(() => !auditQuery.has("user") && !auditQuery.has("result"), "audit clear fields");
      const calendar = get("#audit-calendar");
      const toggle = get("#audit-calendar-toggle");
      if (matchMedia("(min-width: 72rem)").matches) {
        const tabs = get("#admin-nav").getBoundingClientRect();
        const results = get("#audit-results").getBoundingClientRect();
        const menu = get("#audit-batches").getBoundingClientRect();
        assert(calendar.getBoundingClientRect().right <= tabs.left && menu.right <= tabs.left &&
          menu.bottom <= calendar.getBoundingClientRect().top, "audit menu and calendar sidebar");
        assert(results.left === tabs.left && results.right === tabs.right && results.top >= tabs.bottom,
          "audit results below tabs");
      }
      if (toggle.offsetWidth) {
        assert(!calendar.offsetWidth, "mobile calendar starts collapsed");
        toggle.click();
      }
      assert(calendar.offsetWidth && !auditQuery.has("from") && !auditQuery.has("to"), "audit initial range");
      assert(page.scrollWidth <= page.clientWidth + 1, "audit calendar overflow");
      const search = getComputedStyle(get("#job-name-search"));
      for (const field of [form.elements.user, form.elements.object, get("#queue-edit [name=proposed]"),
          get(".queue-config-tools input"), get("#drain-reason input"), get("#queue-slots input"), get("#node-batch input")]) {
        const style = getComputedStyle(field);
        for (const prop of ["backgroundColor", "color", "borderRadius", "borderTopColor", "paddingLeft"]) {
          assert(style[prop] === search[prop], "admin field " + field.name + " " + prop);
        }
      }
      const filter = value => { form.elements.user.value = value; form.requestSubmit(); };
      const count = () => document.querySelectorAll("#audit-list details").length;
      calendar.querySelector('[data-calendar-preset="week"]').click();
      await waitFor(() => count() === 5 && auditQuery.has("from") && auditQuery.has("to"), "audit preset");
      calendar.querySelector("[data-calendar-reset]").click();
      await waitFor(() => count() === 5 && !auditQuery.has("from") && !auditQuery.has("to"), "clear audit dates");
      for (const [selector, value] of [["[data-calendar-year]", "2026"], ["[data-calendar-month]", "2"]]) {
        const select = calendar.querySelector(selector);
        select.value = value;
        select.dispatchEvent(new Event("change"));
      }
      const day = n => calendar.querySelectorAll("[data-calendar-grid] button")[n-1].click();
      day(8);
      const start = Date.parse("2026-03-08T05:00:00Z") / 1000;
      await waitFor(() => count() === 5 && Number(auditQuery.get("from")) === start &&
        Number(auditQuery.get("to")) === start + 23*3600, "audit DST day in profile timezone");
      day(10);
      await waitFor(() => count() === 5 && Number(auditQuery.get("to")) === start + 71*3600, "inclusive audit end date");
      if (toggle.offsetWidth) {
        toggle.click();
        assert(get("#audit-calendar-status").offsetWidth, "mobile range remains visible");
      }
      get('#audit [data-i18n="historyNext"]').click();
      await waitFor(() => count() === 1, "audit pagination");
      assert(Number(auditQuery.get("from")) === start && auditQuery.has("cursor"), "audit pagination lost dates");
      get('#audit [data-i18n="historyPrevious"]').click();
      await waitFor(() => count() === 5, "audit previous");
      filter("slow");
      filter("bob");
      await new Promise(resolve => setTimeout(resolve, 150));
      assert(count() === 2, "stale audit result");
      filter("missing");
      await waitFor(() => get("#audit [data-key=auditEmpty]"), "audit empty");
      filter("error");
      await waitFor(() => get("#audit [data-key=auditFailed]"), "audit error");
      const { profile: auditProfile } = await import("/time-zone.js");
      for (const field of ["object", "user"]) {
        get("#admin-users").click();
        await waitFor(() => get('.user-row[data-user="bob"]'), "audit user row");
        const row = get('.user-row[data-user="bob"]');
        auditProfile.permissions["admin.audit.read"] = false;
        row.click();
        assert(!get(".user-audit"), "audit navigation without permission");
        get("#user-details").dispatchEvent(new Event("cancel", {cancelable:true}));
        auditProfile.permissions["admin.audit.read"] = true;
        row.click();
        get('[data-audit-field="' + field + '"]').click();
        await waitFor(() => !get("#user-details").open && !get("#audit").hidden &&
          auditQuery.get(field) === "bob", "open audit by " + field);
        assert(document.activeElement === form.elements[field] && form.elements[field].value === "bob",
          "focus selected audit filter");
        assert(field === "object" ? auditQuery.size === 2 && auditQuery.get("objectType") === "user" :
          auditQuery.size === 1, "clear old audit filters and restrict target type");
      }
      reset.click();
      await waitFor(() => reset.ariaDisabled === "true" && count() === 5 && !auditQuery.has("from") && !auditQuery.has("to"), "audit reset");
      get("#admin-users").click();
      await waitFor(() => get(".user-row"), "return to registry");
      const login = ownActivityOnly ? "alice" : "bob";
      get('.user-row[data-user="' + login + '"]').click();
      await waitFor(() => get(".user-activity .settings-action:enabled"), "open activity jobs");
      assert(!quotaSignal && !usageSignal, "quotas or usage requested before opening");
      get(".user-quotas summary").click();
      await waitFor(() => get(".quota-rule"), "load quotas");
      const quotaStatus = get(".user-quotas [role=status]");
      const refreshQuotas = get(".user-quotas button");
      assert([...document.querySelectorAll(".quota-rule dd")].map(el => el.textContent).join(",") ===
        "1 / 5,1.5G / 10G,0 / 2" && get(".quota-rule small").textContent.includes("hosts=n1.example.org"), "quota values and scope");
      quotaResult = Response.json({ name:login, rules:[] });
      refreshQuotas.click();
      assert(refreshQuotas.disabled && !get(".quota-rule"), "clear quotas on refresh");
      await waitFor(() => !refreshQuotas.disabled, "empty quotas");
      const emptyQuotas = quotaStatus.textContent;
      quotaResult = new Response(null, {status:503});
      refreshQuotas.click();
      await waitFor(() => !refreshQuotas.disabled, "quota failure");
      assert(emptyQuotas && quotaStatus.textContent && quotaStatus.textContent !== emptyQuotas && !get(".quota-rule"), "unavailable quotas");
      quotaResult = null;
      refreshQuotas.click();
      await waitFor(() => get(".quota-rule"), "retry quotas");
      get(".user-usage summary").click();
      assert(!usageSignal, "usage requested before submitting the period");
      const showUsage = get(".user-usage button");
      const usageStatus = get(".user-usage [role=status]");
      usageResult = new Response(null, {status:503});
      showUsage.click();
      const loading = usageStatus.textContent;
      await waitFor(() => usageStatus.textContent && usageStatus.textContent !== loading, "usage unavailable");
      const failedUsage = usageStatus.textContent;
      usageResult = Response.json({ name:login, executions:0 });
      showUsage.click();
      await waitFor(() => usageStatus.textContent && ![loading, failedUsage].includes(usageStatus.textContent), "empty usage");
      assert(!get(".user-usage dd"), "empty usage has no metrics");
      usageResult = null;
      showUsage.click();
      get(".user-usage input").dispatchEvent(new Event("input", { bubbles:true }));
      assert(usageSignal.aborted && !usageStatus.textContent, "cancel pending usage");
      showUsage.click();
      await waitFor(() => get(".user-usage dd"), "user usage");
      const usageContent = get("#user-details-content");
      assert(usageContent.scrollWidth <= usageContent.clientWidth + 1, "usage overflow");
      assert([...document.querySelectorAll(".user-usage dd")].map(el => el.textContent).join(" ").replace(/\s/g, " ") === "3 2 1 4 1 MiB", "usage units");
      get(".user-usage input").dispatchEvent(new Event("input", { bubbles:true }));
      assert(!get(".user-usage dd"), "usage cleared on period change");
      get(".user-activity .settings-action").click();
      await waitFor(() => !get("#user-details").open && !get("#active-jobs-view").hidden, "activity navigation");
      assert(quotaSignal.aborted, "quota request released when leaving card");
      if (ownActivityOnly) assert(get("#job-scope").hidden && get("#jobs").rows.length > 0, "own jobs");
      else {
        await waitFor(() => get('#job-owner-filter input[value="bob"]:checked'), "owner filter");
        assert(get("#jobs").rows.length === 1 && get("#jobs .job-cell-jobFieldOwner .job-cell-value").textContent === "bob", "only selected owner");
      }
      assert(page.hidden && !get("#my-jobs-view").hidden && count() === 0 &&
        !new URLSearchParams(location.search).has("view"), "audit not cleared");
      document.body.dataset.browserResult = "passed";
      return;
    }
    if (capture && !adminCheck) {
      if (capture === "settings" || capture === "permissions") {
        get("#open-settings").click();
        if (capture === "permissions") {
          get('[data-open-panel="permissions"]').click();
          await waitFor(() => !get("#permissions-list").hidden && permissionLoads >= 2, "permissions missing");
        }
      } else if (capture === "history") {
        get("#show-job-history").click();
        await waitFor(() => get("#history-rows").children.length > 0, "history missing");
      } else if (capture === "jobs") {
        await waitFor(() => get('#jobs [data-watch-id="36"][data-active="true"]'), "subscription missing");
      } else {
        get('.cluster-nav [aria-controls="' + capture + '-view"]').click();
        await waitFor(() => !get("#" + capture + "-view").hidden, "view missing");
      }
      await document.fonts.ready;
      await realFetch("/capture-ready");
      return;
    }
    if (adminCheck) {
      if (!capture) {
        get('.cluster-nav [aria-controls="queues-view"]').click();
        await waitFor(() => get('[data-queue="compute.q"].queue-usage-name'), "config queue");
        get('[data-queue="compute.q"].queue-usage-name').click();
        assert(!get("#manage-queue").hidden, "queue administration shortcut missing");
        get("#manage-queue").click();
        const queuePicker = get("#admin-queue-name");
        assert(!get("#settings").open && !get("#administration-panel").hidden && !get("#queue-details").open && queuePicker.value === "compute.q" &&
          get("#admin-queues").getAttribute("aria-current") === "true", "wrong queue administration page");
        const state = get("#queue-state");
        assert(!state.hidden && state.open, "missing queue controls");
        const {target, operation} = state.querySelector("form").elements;
        const submitState = state.querySelector('[type="submit"]');
        assert(submitState.disabled && !operation.querySelector('[value="drain"], [value="set-queue-slots"]'), "unsafe queue defaults");
        target.value = "*";
        operation.value = "enable-queues";
        operation.dispatchEvent(new Event("change"));
        submitState.click();
        await waitFor(() => state.querySelectorAll("li").length === 2, "queue-wide preview");
        assert(target.disabled && submitState.textContent.includes("(1)") && state.scrollWidth <= state.clientWidth+1, "queue-wide scope");
        queuePicker.value = "compute.q-idle";
        queuePicker.dispatchEvent(new Event("change"));
        assert(queuePicker.value && !target.disabled && !target.value && !operation.value &&
          !state.querySelector("li") && submitState.disabled, "preview survived queue switch");
        queuePicker.value = "compute.q";
        queuePicker.dispatchEvent(new Event("change"));
        operation.value = "enable-queues";
        await waitFor(() => target.querySelector('[value="n1.example.org"]'), "queue host choices");
        target.value = "n1.example.org";
        target.dispatchEvent(new Event("change"));
        submitState.click();
        await waitFor(() => state.querySelectorAll("li").length === 1 && !submitState.disabled, "instance preview");
        submitState.click();
        await waitFor(() => !target.disabled && !operation.value && !state.querySelector("li"), "instance confirmation");
        state.open = false;
        const config = get("#queue-config");
        assert(!config.hidden, "configuration not available");
        config.open = true;
        await waitFor(() => config.querySelectorAll("dt").length === 9, "configuration rows");
        assert(!config.querySelector("b") && config.textContent.includes("<b>literal</b>"), "unsafe config markup");
        const editor = get("#queue-edit");
        assert(!editor.hidden, "queue editor unavailable");
        editor.open = true;
        const editForm = editor.querySelector("form");
        const editButton = editForm.querySelector('[type="submit"]');
        const proposed = editForm.elements.proposed;
        assert(editButton.disabled && proposed.value === "10" && editForm.elements.field.options.length === 7, "queue field allowlist");
        const {field,resource,removeThreshold} = editForm.elements;
        const {listAction,listEntry} = editForm.elements;
        for (const [action,entry,host] of [["add","@gpu","n2.example.org"],["remove","n1.example.org","n1.example.org"]]) {
          field.value = "hostlist";
          field.dispatchEvent(new Event("change"));
          listAction.value = action;
          listAction.dispatchEvent(new Event("change"));
          assert(editButton.disabled && listEntry.options.length === 2, "host choice");
          listEntry.value = entry;
          listEntry.dispatchEvent(new Event("change"));
          editButton.click();
          await waitFor(() => editButton.dataset.i18n === "queueEditApply", "membership preview");
          const impact = editor.querySelector(".queue-host-impact");
          assert(!impact.hidden && impact.textContent.includes(host) && listEntry.disabled && editor.scrollWidth <= editor.clientWidth + 1, "instance impact");
          editForm.querySelector('[type="button"]').click();
          assert(impact.hidden && !impact.querySelector("code").textContent, "stale host preview");
        }
        for (const [key,action,name,next] of [["user_lists","add","research","engineering,research"],["user_lists","remove","engineering","NONE"],["xuser_lists","add","guests","guests"]]) {
          field.value = key;
          field.dispatchEvent(new Event("change"));
          listAction.value = action;
          listAction.dispatchEvent(new Event("change"));
          assert(editButton.disabled && proposed.disabled && !listEntry.value && !editor.querySelector(".queue-list-hint").hidden, "explicit ACL choice");
          listEntry.value = name;
          listEntry.dispatchEvent(new Event("change"));
          editButton.click();
          await waitFor(() => editButton.dataset.i18n === "queueEditApply", "ACL preview");
          assert(editor.querySelectorAll("mark")[1].textContent === next && listEntry.disabled && listAction.disabled && editor.scrollWidth <= editor.clientWidth + 1, "ACL diff");
          editForm.querySelector('[type="button"]').click();
        }
        field.value = "load_thresholds";
        field.dispatchEvent(new Event("change"));
        assert(resource.value === "np_load_avg" && proposed.value === "1.5" && editButton.disabled, "threshold default");
        for (const [name,value,next] of [["np_load_avg","","NONE"],["np_load_avg","2","np_load_avg=2"],["mem_free","4G","np_load_avg=1.5,mem_free=4G"]]) {
          resource.value = name;
          resource.dispatchEvent(new Event("change"));
          if (!value) removeThreshold.click();
          else {
            proposed.value = value;
            proposed.dispatchEvent(new Event("input"));
          }
          editButton.click();
          await waitFor(() => editButton.dataset.i18n === "queueEditApply", "threshold preview");
          assert(editor.querySelectorAll("mark")[1].textContent === next && resource.disabled && editor.scrollWidth <= editor.clientWidth + 1, "threshold diff");
          editForm.querySelector('[type="button"]').click();
        }
        for (const [name, current, invalid, valid] of [["slots","8","0","65535"], ["priority","-5","21","-20"], ["seq_no","10","-1","12"]]) {
          editForm.elements.field.value = name;
          editForm.elements.field.dispatchEvent(new Event("change"));
          assert(proposed.value === current && editButton.disabled, name + " default");
          for (const value of [invalid,valid]) {
            proposed.value = value;
            proposed.dispatchEvent(new Event("input"));
            assert(editButton.disabled === (value === invalid), name + " bounds");
          }
        }
        proposed.value = "12";
        proposed.dispatchEvent(new Event("input"));
        for (const apply of [false,true]) {
          editButton.click();
          await waitFor(() => editButton.dataset.i18n === "queueEditApply", "config diff");
          assert(proposed.disabled && [...editor.querySelectorAll(".queue-diff > div:not([hidden]) code")].map(el => el.textContent).join("|") === "10,[@gpu=20]|12,[@gpu=20]", "overrides lost");
          assert(editor.scrollWidth <= editor.clientWidth + 1, "edit overflow");
          if (!apply) {
            editForm.querySelector('[type="button"]').click();
            assert(!proposed.disabled && queueSequence === "10", "edit cancellation");
          } else editButton.click();
        }
        await waitFor(() => queueSequence === "12" && proposed.value === "12" && !editor.open, "configuration reload");
        editor.open = true;
        proposed.value = "13";
        proposed.dispatchEvent(new Event("input"));
        editButton.click();
        await waitFor(() => editor.querySelector('[role="status"]').dataset.i18n === "queueEditStale", "stale queue edit");
        assert(proposed.disabled && editButton.disabled && !get("#queue-config .queue-config-tools button").disabled, "stale edit unlocked");
        get("#queue-config .queue-config-tools button").click();
        await waitFor(() => !editor.hidden && proposed.value === "12" && !proposed.disabled, "editor refresh");
        config.querySelector("input[type=checkbox]").click();
        assert(config.querySelectorAll("dt").length === 4 && config.textContent.includes("@gpu"), "group overrides");
        const search = config.querySelector("input[type=search]");
        search.value = "n1.example.org";
        search.dispatchEvent(new Event("input"));
        assert(config.querySelectorAll("dt").length === 1 && config.textContent.includes("32"), "override filter");
        assert(config.scrollWidth <= config.clientWidth + 1, "configuration overflow");
        get('.cluster-nav [aria-controls="nodes-view"]').click();
        await waitFor(() => document.querySelectorAll(".node-card-select").length === 2, "batch nodes");
        const grouping = get("#node-group-by");
        grouping.value = "queue";
        grouping.dispatchEvent(new Event("change"));
        const groupCheck = [...document.querySelectorAll(".node-group-heading input")].find(input => input.getAttribute("aria-label").includes("compute.q"));
        groupCheck.click();
        assert(document.querySelectorAll("#node-chips button").length === 2, "batch group selection");
        grouping.value = "";
        grouping.dispatchEvent(new Event("change"));
        assert(!get("#batch-open").hidden, "batch unavailable");
        get("#batch-open").click();
        const batch = get("#node-batch");
        const fields = batch.querySelector("form").elements;
        fields.action.value = "enable-queues";
        fields.action.dispatchEvent(new Event("change"));
        fields.queue.value = "compute.q";
        const run = batch.querySelector('[type="submit"]');
        run.click();
        await waitFor(() => batch.querySelectorAll("li").length === 2, "batch preview");
        assert(batch.querySelector(".batch-plan p") && batch.scrollWidth <= batch.clientWidth + 1, "batch warning and layout");
        run.click();
        await waitFor(() => batch.querySelector(".batch-reports button"), "batch report");
        batch.querySelector(".batch-reports button").click();
        assert(batch.querySelector("details p").textContent === "n2.example.org" && !fields.action.disabled, "retry scope");
        batch.close();
      }
      if (innerWidth > 500 && !capture) {
        get('.cluster-nav [aria-controls="nodes-view"]').click();
        await waitFor(() => get('.node-card-trigger[data-node-name="n1.example.org"]'), "admin node missing");
        get('.node-card-trigger[data-node-name="n1.example.org"]').click();
        assert(!get("#manage-node").hidden, "queue controls missing");
        get("#manage-node").click();
      } else {
        get("#open-settings").click();
        get('[data-open-panel="administration"]').click();
      }
      const form = get("#admin-check");
      const submit = form.querySelector('[type="submit"]');
      const status = form.querySelector('[role="status"]');
      await waitFor(() => !form.hidden && !submit.disabled, "node selection");
      assert(get("#admin-users").hidden && get("#admin-roles").hidden, "user administration without permissions");
      const calendar = get("#maintenance");
      const calendarTab = get("#admin-maintenance");
      assert(calendar.hidden && !calendarTab.hidden, "maintenance tab unavailable");
      if (capture === "admin-check") {
        calendarTab.click();
        assert(form.hidden && !calendar.hidden && calendarTab.getAttribute("aria-current") === "true", "maintenance tab selection");
        await waitFor(() => calendar.querySelector(".maintenance-days button"), "maintenance dates");
      } else {
        const nowSeconds = Math.floor(Date.now() / 1000);
        const sample = (state, node, from, to, queue = "compute.q") => ({
          id: state + node, state, title: "SRV-42", owner: "alice", actor: "alice", body: "BIOS",
          node, queues: [queue], warn: nowSeconds - 86400, drain: nowSeconds + from * 3600,
          start: nowSeconds + from * 3600 + 300, end: nowSeconds + to * 3600, changed: nowSeconds
        });
        maintenanceRows = [sample("active", "n1.example.org", -8, 8), sample("planned", "n2.example.org", 0, 30, "gpu.q"),
          sample("active", "n3.example.org", -40, -2), sample("failed", "n4.example.org", -1, 2),
          sample("done", "n2.example.org", -96, -86), sample("cancelled", "n1.example.org", -56, -50)];
        maintenanceRows[0].targets = [
          {node:"n1.example.org", queues:["compute.q"], progress:{checked:nowSeconds, jobs:2, slots:8, disabled:true}},
          {node:"n5.example.org", queues:["gpu.q"], restored:true}
        ];
        calendarTab.click();
        assert(form.hidden && !calendar.hidden && calendarTab.getAttribute("aria-current") === "true", "maintenance tab selection");
        await waitFor(() => calendar.querySelector(".maintenance-days button"), "maintenance dates");
        const tracks = () => [...calendar.querySelectorAll(".maintenance-track")];
        assert(tracks().length === 3 && tracks().some(b => b.dataset.phase === "overdue"), "resource timelines");
        assert(calendar.querySelectorAll('.maintenance-days [aria-current] [data-phase]').length >= 3, "mixed statuses");
        const todayButton = () => calendar.querySelector('.maintenance-days [aria-current]');
        todayButton().click();
        assert(calendar.querySelectorAll(".maintenance-axis small").length === 4, "day timeline");
        if (capture === "maintenance") {
          await document.fonts.ready;
          if (calendar.clientWidth < 500) calendar.querySelector(".maintenance-tools button:nth-of-type(4)").click();
          await new Promise(resolve => setTimeout(resolve, 300));
          window.scrollTo(0, 0);
          await realFetch("/capture-ready");
          return;
        }
        assert(calendar.scrollWidth <= calendar.clientWidth + 1, "timeline overflow");
        tracks()[0].click();
        assert(document.activeElement.matches('article[data-phase="active"]'), "timeline card focus");
        const filterQueue = calendar.querySelectorAll(".maintenance-tools select")[1];
        filterQueue.value = "gpu.q";
        filterQueue.dispatchEvent(new Event("change"));
        assert(tracks().length === 1 && tracks()[0].textContent.includes("n2.example.org"), "queue timeline filter");
        const resetQueue = calendar.querySelectorAll(".maintenance-tools select")[1];
        resetQueue.value = "";
        resetQueue.dispatchEvent(new Event("change"));
        const statusFilter = calendar.querySelector('[data-filter="state"]');
        statusFilter.value = "overdue";
        statusFilter.dispatchEvent(new Event("change"));
        assert(tracks().length === 1 && tracks()[0].dataset.phase === "overdue", "overdue timeline filter");
        const clearState = calendar.querySelector('[data-filter="state"]');
        clearState.value = "";
        clearState.dispatchEvent(new Event("change"));
        const startDST = Date.parse("2026-03-08T05:00:00Z") / 1000;
        maintenanceRows = Array.from({length: 9}, (_, i) => ({
          ...sample("planned", "node" + i + ".example.org", 0, 23), drain: startDST, end: startDST + 23 * 3600,
          targets: [{node: "node" + i + ".example.org", queues: ["compute.q"]}]
        }));
        calendar.querySelector(".maintenance-tools button:nth-of-type(3)").click();
        await waitFor(() => !calendar.querySelector('[role="status"]').textContent, "DST windows");
        const march = calendar.querySelector("input[type=month]");
        march.value = "2026-03";
        march.dispatchEvent(new Event("change"));
        assert(!calendar.querySelector('[data-date="2026-03-09"] [data-phase]'), "exclusive end at midnight");
        calendar.querySelector('[data-date="2026-03-08"]').click();
        assert(tracks().length === 8 && tracks()[0].querySelector("i").style.width === "100%", "DST day coverage");
        calendar.querySelector(".maintenance-pages button:last-child").click();
        assert(tracks().length === 1 && document.activeElement === tracks()[0], "timeline page focus");
        maintenanceRows = [];
        calendar.querySelector(".maintenance-tools button:nth-of-type(3)").click();
        await waitFor(() => !tracks().length && !calendar.querySelector("article"), "timeline reset");
        calendar.querySelector(".maintenance-tools button").click();
      }
      calendar.querySelector(".maintenance-tools button:nth-of-type(2)").click();
      assert(calendar.querySelectorAll("input[type=datetime-local]").length === 4, "maintenance dates missing");
      assert(calendar.scrollWidth <= calendar.clientWidth + 1, "calendar overflow");
      const shiftWindow = () => {
        for (const input of [...calendar.querySelectorAll("input[type=datetime-local]")].slice(1)) {
          input.value = new Date(Date.parse(input.value + "Z") + 3 * 86400000).toISOString().slice(0, 16);
          input.dispatchEvent(new Event("input"));
        }
      };
      assert(calendar.querySelectorAll(".maintenance-reminders input:disabled").length === 2, "short notice");
      shiftWindow();
      for (const check of calendar.querySelectorAll(".maintenance-reminders input")) check.click();
      calendar.querySelector(".maintenance-targets > button").click();
      calendar.querySelector("fieldset input").click();
      assert(calendar.querySelectorAll(".maintenance-targets fieldset").length === 2, "maintenance group");
      calendar.querySelector('form input[type="text"]').value = "Service";
      calendar.querySelector("textarea").value = "Test";
      calendar.querySelector("form button[type=submit]").click();
      await waitFor(() => calendar.querySelector("article")?.textContent.includes("Service"), "maintenance saved");
      assert(maintenanceRows[0].reminders.join() === "1440,60", "maintenance reminders");
      calendar.querySelector("article button").click();
      assert(calendar.querySelectorAll(".maintenance-reminders input:checked").length === 2, "edit reminders");
      calendar.querySelector("form").lastElementChild.click();
      assert(maintenanceRows[0].targets[0].partial && !maintenanceRows[0].targets[0].queues.includes("compute.q") && maintenanceRows[0].targets[1].node === "n2.example.org" && maintenanceRows[0].drain > Date.now()/1000, "maintenance request");
      calendar.querySelector(".maintenance-tools button:nth-of-type(4)").click();
      assert(calendar.querySelectorAll(".maintenance-days button").length === 7, "maintenance week");
      calendar.querySelector(".maintenance-tools button:nth-of-type(2)").click();
      shiftWindow();
      calendar.querySelector('form input[type="text"]').value = "Overlap";
      calendar.querySelector("textarea").value = "Conflict";
      calendar.querySelector("form button[type=submit]").click();
      assert(calendar.querySelector('[role="status"]').textContent.includes("Service") && maintenanceRows[0].title === "Service", "maintenance conflict");
      calendar.querySelector("form").lastElementChild.click();
      calendar.querySelector(".maintenance-tools button").click();
      const maintenanceAction = action => calendar.querySelector('[data-maintenance-action="' + action + '"]');
      const confirmWindow = window.confirm;
      window.confirm = () => false;
      maintenanceAction("start").click();
      assert(maintenanceRows[0].state === "planned", "unconfirmed start");
      window.confirm = text => text.includes("n2.example.org") && text.includes("compute.q");
      maintenanceAction("start").click();
      await waitFor(() => maintenanceAction("retry"), "uncertain drain missing");
      maintenanceAction("retry").click();
      await waitFor(() => maintenanceRows[0].revision === "retry" && !maintenanceAction("retry"), "retry failed");
      maintenanceAction("extend").click();
      const extension = calendar.querySelector(".maintenance-extend");
      const oldEnd = maintenanceRows[0].end;
      assert(!extension.hidden && calendar.scrollWidth <= calendar.clientWidth + 1, "extension layout");
      extension.querySelector('[type="submit"]').click();
      await waitFor(() => maintenanceRows[0].end > oldEnd && maintenanceAction("extend") && !maintenanceAction("extend").hidden, "extension failed");
      window.confirm = confirmWindow;
      calendar.querySelectorAll("article p button")[1].click();
      await waitFor(() => calendar.hidden && !form.hidden && !submit.disabled &&
        form.elements.node.value === "n2.example.org" && get("#admin-nodes").getAttribute("aria-current") === "true", "return to node");
      form.elements.node.value = "n1.example.org";
      form.elements.node.dispatchEvent(new Event("change"));
      for (const result of ["cancel", "adminChanged", "adminVerified"]) {
        submit.click();
        await waitFor(() => form.querySelector("li")?.textContent.includes("compute.q@n1.example.org"), "missing target");
        assert(form.scrollWidth <= form.clientWidth + 1 && form.elements.node.disabled, "preview layout");
        const page = get("#administration-panel");
        assert(page.scrollWidth <= page.clientWidth + 1, "administration page overflow");
        if (result === "cancel") form.querySelector('[type="button"]').click();
        else {
          submit.click();
          submit.click();
          await waitFor(() => status.dataset.i18n === result, "confirmation " + result);
        }
        assert(!form.querySelector("li") && !form.elements.node.disabled, "stale preview");
      }
      assert(adminAttempts === 2, "duplicate confirmation");
      const action = form.elements.operation;
      action.value = "enable-queues";
      action.dispatchEvent(new Event("change"));
      assert(submit.disabled && !get("#queue-controls").hidden, "empty selection");
      assert(form.querySelector('input[value="batch.q"]').disabled, "already enabled queue selectable");
      form.querySelector('input[value="compute.q"]').click();
      submit.click();
      await waitFor(() => status.dataset.i18n === "adminChangeTargets", "queue preview");
      assert(action.disabled && form.querySelector("fieldset").disabled && form.querySelectorAll("li").length === 1, "unlocked selection");
      assert(get("#administration-panel").scrollWidth <= get("#administration-panel").clientWidth + 1, "queue preview overflow");
      if (capture) { await document.fonts.ready; await realFetch("/capture-ready"); return; }
      submit.click();
      await waitFor(() => status.dataset.i18n === "adminSubmitted", "queue confirmation");
      assert(action.value === "check-node" && !form.querySelector("li"), "stale queue selection");
      for (const [value, name, key] of [["suspend-queues","batch.q","adminSuspend"],["resume-queues","manual.q","adminResume"]]) {
        action.value = value;
        action.dispatchEvent(new Event("change"));
        assert(form.querySelector('input[value="auto.q"]').disabled, "automatic suspension selectable");
        assert(form.querySelector('input[value="manual.q"]').disabled === (value === "suspend-queues"), "manual state");
        form.querySelector('input[value="' + name + '"]').click();
        submit.click();
        await waitFor(() => submit.dataset.i18n === key, "queue execution preview");
        assert(status.dataset.i18n === key + "Hint" && form.querySelector("li").textContent.includes("#31.2 …"), "job impact");
        assert(form.scrollWidth <= form.clientWidth + 1, "execution preview overflow");
        submit.click();
        await waitFor(() => status.dataset.i18n === "adminSubmitted", "execution confirmation");
      }
      assert(!action.querySelector('[value="clear-queue-errors"]').disabled, "clear errors unavailable");
      action.value = "set-queue-slots";
      action.dispatchEvent(new Event("change"));
      form.querySelector('input[value="batch.q"]').click();
      assert(submit.disabled, "empty slots");
      form.elements.slots.value = "8";
      form.elements.slots.dispatchEvent(new Event("input"));
      submit.click();
      await waitFor(() => submit.dataset.i18n === "adminSetSlots", "slots preview");
      assert(form.elements.slots.disabled && form.querySelector("li").textContent.includes("16 → 8 · 3 + 1"), "slot diff");
      assert(form.scrollWidth <= form.clientWidth + 1, "slots overflow");
      submit.click();
      await waitFor(() => status.dataset.i18n === "adminSubmitted", "slots confirmation");
      action.value = "clear-queue-errors";
      action.dispatchEvent(new Event("change"));
      assert(submit.disabled && form.querySelector('input[value="batch.q"]').disabled, "healthy queue selectable");
      form.querySelector('input[value="failed.q"]').click();
      submit.click();
      await waitFor(() => submit.dataset.i18n === "adminClearErrors", "clear errors preview");
      assert(status.dataset.i18n === "adminClearErrorsHint" && form.querySelector("li").textContent.includes("dsE"), "missing E warning");
      assert(form.scrollWidth <= form.clientWidth + 1, "clear errors preview overflow");
      submit.click();
      await waitFor(() => status.dataset.i18n === "adminSubmitted", "clear errors confirmation");
      await waitFor(() => !action.querySelector('[value="drain"]').disabled, "drain available");
      action.value = "drain";
      action.dispatchEvent(new Event("change"));
      assert(submit.disabled, "missing reason");
      form.elements.reason.value = "repair";
      form.elements.reason.dispatchEvent(new Event("input"));
      submit.click();
      await waitFor(() => submit.dataset.i18n === "drainStart", "drain preview");
      assert(form.elements.reason.disabled, "reason unlocked");
      submit.click();
      await waitFor(() => get("#drain-status").textContent.includes("repair"), "drain progress");
      assert(!action.querySelector('[value="cancel-drain"]').disabled && form.scrollWidth <= form.clientWidth + 1, "drain layout");
      assert(action.querySelector('[value="resume-queues"]').disabled, "resume during drain");
      assert(action.querySelector('[value="clear-queue-errors"]').disabled, "clear errors during drain");
      action.value = "cancel-drain";
      action.dispatchEvent(new Event("change"));
      submit.click();
      await waitFor(() => status.dataset.i18n === "drainNoChanges", "empty cancellation preview");
      submit.click();
      await waitFor(() => !drainActive && get("#drain-status").hidden, "drain cancelled");
      document.body.dataset.browserResult = "passed";
      return;
    }
    if (location.search.endsWith("revocation")) {
      if (!sessionStorage.getItem("revoked")) {
        assert(!get("#nodes-view").hidden && !get("#job-scope").hidden && get("#history-scope").hidden, "initial scopes");
        get("#open-settings").click();
        sessionStorage.setItem("revoked", "1");
        const { refreshPermissions } = await import("/permissions.js");
        await refreshPermissions();
        return;
      }
      assert(get("#nodes-view").hidden && !get("#access-denied").hidden && !get("#overview-view").hidden, "restricted startup fallback");
      get('[aria-controls="my-jobs-view"]').click();
      assert(!get("#job-history").hidden && !get("#history-scope").hidden && get("#show-active-jobs").hidden, "history-only scope");
      assert(!get("#jobs").childElementCount && !get("#settings").open && get("#history-report").hidden, "stale job data");
      document.body.dataset.browserResult = "passed";
      return;
    }
    if (location.search.endsWith("permissions")) {
      for (const id of ["nodes", "queues", "events", "reports"]) {
        const tab = get('.cluster-nav [aria-controls="' + id + '-view"]');
        assert(tab.hidden && !tab.getClientRects().length && !document.querySelector('#mobile-more [data-target="' + id + '-view"]'), "restricted navigation " + id);
        assert(!document.querySelector('[data-start-tab="' + id + '"]'), "restricted startup " + id);
      }
      assert(get("#open-search").hidden && get("#show-job-history").hidden && get("#job-scope").hidden, "restricted job controls");
      assert(!document.querySelector("#jobs .job-action-button, #jobs .job-row-watch, #jobs .job-row-share"), "job controls without permission");
      get('[aria-controls="overview-view"]').click();
      assert(!get("#overview-day").getClientRects().length && !get(".overview-cluster-jobs").getClientRects().length, "restricted overview counters");
      assert(get("#overview-queues").hidden && get("#overview-today").hidden, "restricted overview");
      const { can, checkPermissions } = await import("/permissions.js");
      const button = get('[data-open-panel="permissions"]');
      const admin = get('[data-open-panel="administration"]');
      get("#open-settings").click();
      button.click();
      await waitFor(() => permissionLoads >= 2 && !get("#permissions-list").hidden, "permissions missing");
      const panel = get("#permissions-panel");
      assert(!panel.hidden && panel.scrollWidth <= panel.clientWidth + 1, "permission panel overflow");
      assert(panel.querySelectorAll("[data-permission]").length === 33 && panel.querySelectorAll(".icon-clock").length === 1 &&
        panel.querySelector('[data-permission="admin.users.manage"] .icon-times-circle') &&
        panel.querySelector('[data-permission="jobs.manage.all"] .icon-times-circle') &&
        panel.querySelector('[data-permission="queues.configure"] .icon-times-circle') &&
        panel.querySelector('[data-permission="queues.manage"] .icon-times-circle') &&
        panel.querySelector('[data-permission="admin.audit.read"] .icon-times-circle'),
        "incomplete permission groups");
      assert(!panel.textContent.includes("permission.") && can("jobs.read.own") && can("admin.open") &&
        !can("unknown") && !can("nodes.read") && !can("toString"), "incorrect granted permissions");
      const checkRevision = () => checkPermissions(new Response(null, {headers: {"X-AgeUI-Permissions-Revision":permissionRevision}}));
      checkRevision();
      assert(permissionLoads === 2, "unchanged revision triggered reload");
      permissionRevision = "second";
      checkRevision();
      await waitFor(() => !can("admin.open") && admin.hidden, "admin not revoked");
      assert(panel.querySelector('[data-permission="admin.open"] .icon-times-circle'), "revoked access still shown");
      permissionRevision = "first";
      checkPermissions(new Response(null, {status:403}));
      await waitFor(() => can("admin.open") && !admin.hidden, "permissions not refreshed after denial");
      get("#permissions-panel [data-back-settings]").click();
      assert(panel.hidden && document.activeElement === button, "permissions back");
      admin.click();
      assert(!get("#administration-panel").hidden, "granted administration");
      permissionRevision = "second";
      checkRevision();
      await waitFor(() => get("#administration-panel").hidden && !get("#access-denied").hidden, "open administration not revoked");
      document.body.dataset.browserResult = "passed";
      return;
    }
    if (location.search.endsWith("traffic")) {
      const counter = get("#api-traffic");
      const path = "/api/traffic-test?q=1";
      const format = (n, unit) => new Intl.NumberFormat(document.documentElement.lang, { style: "unit", unit }).format(n);
      for (let i = 1; i <= 2; i++) {
        const response = await realFetch(path, { method: "POST", body: "тест" });
        await response.text();
        await waitFor(() => counter.querySelector("[data-received]").textContent === "↓ " + format(i * 1.5, "kilobyte"),
          "missing download size: " + counter.textContent);
        assert(counter.querySelector("[data-sent]").textContent === "↑ " + format(i * (path.length + 8), "byte"),
          "incorrect request size: " + counter.textContent);
      }
      assert(counter.checkVisibility() && counter.getBoundingClientRect().right <= innerWidth, "traffic counter overflow");
      counter.focus();
      assert(get(".table-tooltip").textContent.includes("Since page load"), "missing traffic explanation");
      const latency = get("#api-latency");
      const entry = performance.getEntriesByName(location.origin + path).at(-1);
      const ms = new Intl.NumberFormat(document.documentElement.lang, {
        style: "unit", unit: "millisecond", maximumFractionDigits: 0,
      }).format(entry.responseStart - entry.requestStart);
      assert(latency.checkVisibility() && latency.textContent === "↔ " + ms &&
        latency.getBoundingClientRect().right <= innerWidth, "incorrect API latency");
      latency.focus();
      assert(get(".table-tooltip").textContent.includes("first response byte"), "missing latency explanation");
      document.body.dataset.browserResult = "passed";
      return;
    }
    if (location.search.endsWith("watch")) {
      const bell = get("#job-watch-trigger");
      const form = get("#job-watch");
      const watchDialog = get("#job-watch-dialog");
      const rowBell = () => get('#jobs [data-watch-id="36"]');
      const open = async (shortcut = false) => {
        const row = rowBell().closest("tr");
        assert(row.querySelector(".job-direct-action[data-action=cancel]") && !row.querySelector(".job-actions-trigger"), "single action should be direct");
        assert(get('#jobs [data-job-id="33"].job-actions-trigger'), "multiple commands require menu");
        (shortcut ? rowBell() : row.querySelector(".job-details-trigger")).click();
        if (shortcut) {
          await waitFor(() => watchDialog.open && !form.hidden, "watch dialog missing");
          assert(!get("#job-details").open && watchDialog.contains(form), "watch opened job card");
          assert(watchDialog.textContent.includes("#36") && form.scrollWidth <= form.clientWidth, "watch dialog layout");
          return;
        }
        await waitFor(() => !bell.hidden, "watch missing");
        const centerY = element => {
          const rect = element.getBoundingClientRect();
          return rect.top + rect.height / 2;
        };
        const close = bell.parentElement.querySelector('[type="submit"]');
        const icon = bell.querySelector(bell.dataset.active === "true" ? "span" : "svg");
        assert(Math.abs(centerY(icon) - centerY(close)) <= 1, "watch icon is off center");
        bell.click();
        assert(!form.hidden && form.scrollWidth <= form.clientWidth, "watch panel overflow");
      };
      rowBell().click();
      watchDialog.querySelector(".job-details-header button").click();
      await waitFor(() => !watchDialog.open && document.activeElement === rowBell(), "watch dismissal");
      await open(true);
      assert(form.elements.inbox.checked && !form.elements.email.checked, "default channel");
      form.elements.email.click();
      form.querySelector('[type="submit"]').click();
      await waitFor(() => !watchDialog.open && rowBell().dataset.active === "true", "subscribe");
      assert(!get("#job-details").open && rowBell().dataset.active === "true", "row watch not activated");
      const size = get("#jobs-limit");
      size.value = "10";
      size.dispatchEvent(new Event("change"));
      await waitFor(() => rowBell()?.dataset.active === "true", "row subscription not restored");
      await open();
      assert(form.elements.inbox.checked && form.elements.email.checked, "watch not restored");
      form.querySelector('[type="button"]').click();
      await waitFor(() => form.hidden && bell.dataset.active === "false", "cancel");
      assert(!jobWatch.inbox && !jobWatch.email && rowBell().dataset.active === "false", "channels not cleared");
      get("#job-details").close();
      rowBell().closest("tr").querySelector(".job-row-share").click();
      await waitFor(() => get("#job-share").open && !get("#job-share-create").disabled, "share shortcut");
      assert(!get("#job-details").open && get("#job-share").textContent.includes("#36"), "share should open directly");
      assert(!shareExpires, "share shortcut created a link without confirmation");
      get("#job-share .job-details-header button").click();
      await waitFor(() => !get("#job-share").open && document.activeElement.matches(".job-row-share"), "share did not return to table");
      assert(get('#jobs [data-watch-id="35"]').dataset.active === "false", "subscription from a previous submission");
      document.body.dataset.browserResult = "passed";
      return;
    }
    if (operatorJobs) {
      assert(get("#job-batch-bar").hidden, "no operator batch for personal jobs");
      const ownAction = get('#jobs [data-job-id="33"][data-action="hold"]');
      ownAction.closest(".job-actions").querySelector("button").click();
      ownAction.click();
      const ownPicker = get("#job-task-selection");
      const ownTask = ownPicker.querySelector('[name="tasks"]');
      ownTask.value = "4";
      ownTask.dispatchEvent(new Event("input"));
      ownPicker.querySelector('[type="submit"]').click();
      assert(ownPicker.open && ownPicker.textContent.includes("33.4") && !jobActionRequests.length, "own task preview");
      ownPicker.querySelector('[type="submit"]').click();
      await waitFor(() => jobActionRequests[0]?.tasks === "4" && get('#jobs [data-action="resume"]'), "own task hold");
      get('[data-job-scope="all"]').click();
      const selector = '#jobs [data-action="set-job-priority"]';
      await waitFor(() => get(selector), "priority menu");
      assert(document.querySelectorAll(selector).length === 1, "priority scope");
      assert(get("#job-batch-bar").hidden && get("#job-batch-open").disabled, "empty job selection");
      get('[data-batch-id="92"]').click();
      assert(!get("#job-batch-bar").offsetWidth && get("#job-batch-open").disabled, "single job selection");
      const second = get('[data-batch-id="93"]');
      second.click();
      assert(get("#job-batch-open").offsetWidth && !get("#job-batch-open").disabled, "multiple job selection");
      second.click();
      assert(get("#job-batch-bar").hidden && get("#job-batch-open").disabled, "back to one job");
      second.click();
      get("#job-batch-open").click();
      const bulk = get("#job-batch");
      const send = bulk.querySelector('[type="submit"]');
      const operation = bulk.querySelector("select");
      operation.value = "cancel-job";
      operation.dispatchEvent(new Event("change"));
      assert(!bulk.querySelector("input").disabled && !bulk.querySelector("form").checkValidity(), "bulk reason required");
      operation.value = "hold-job";
      operation.dispatchEvent(new Event("change"));
      send.click();
      await waitFor(() => bulk.querySelectorAll("li").length === 2 && !send.disabled, "bulk job preview");
      assert(!jobBatchApplied && bulk.textContent.includes("92.1-3") && bulk.scrollWidth <= bulk.clientWidth + 1, "bulk targets");
      send.click();
      await waitFor(() => jobBatchApplied && bulk.querySelector("summary")?.textContent.includes("2/2"), "bulk job results");
      assert(bulk.textContent.includes("#93") && bulk.querySelectorAll("details").length === 1 && get("#job-batch-open").disabled, "bulk skipped result");
      bulk.querySelector('[type="button"]').click();
      assert(!get("#jobs-screen #job-batch-history") && !get("#report-older"), "history outside audit");
      for (const spec of ["1-3:2","all"]) {
        const hold = get('#jobs [data-job-id="92"][data-action="hold-job"]');
        hold.closest(".job-actions").querySelector("button").click();
        hold.click();
        const picker = get("#job-task-selection");
        const input = picker.querySelector('[name="tasks"]');
        const submit = picker.querySelector('[type="submit"]');
        assert(picker.open && submit.disabled && !input.disabled && picker.textContent.includes("92.1-3"), "array scope is explicit");
        input.value = "1,93";
        input.dispatchEvent(new Event("input"));
        assert(submit.disabled, "unsafe range");
        if (spec === "all") picker.querySelector('[name="entire"]').click();
        else {
          input.value = spec;
          input.dispatchEvent(new Event("input"));
        }
        assert(!submit.disabled && picker.scrollWidth <= picker.clientWidth + 1, "task selector");
        submit.click();
        const apply = get('#job-operator-confirmation [type="submit"]');
        await waitFor(() => !apply.disabled, "preview array");
        assert(arrayApplied !== spec && get(".job-operator-target").textContent.includes(spec === "all" ? "Entire array" : spec), "array preview");
        apply.click();
        await waitFor(() => arrayApplied === spec && !get("#job-operator-confirmation").open, "apply array");
      }
      get(selector).closest(".job-actions").querySelector("button").click();
      get(selector).click();
      await waitFor(() => get("#job-priority input").value === "0", "read assigned priority");
      const field = get("#job-priority input");
      assert(get("#job-details").open && get("#job-priority button").disabled, "unchanged priority");
      field.value = "-5";
      field.dispatchEvent(new Event("input"));
      get("#job-priority button").click();
      await waitFor(() => get('#job-operator-confirmation[open] [type="submit"]:enabled'), "preview priority");
      assert(get(".job-operator-target").textContent.includes("0 → -5"), "priority diff");
      get('#job-operator-confirmation [type="submit"]').click();
      await waitFor(() => !get("#job-details").open, "priority confirmation");
      for (const action of ["hold-job","release-job","suspend-job","resume-job","reschedule-job"]) {
        const execution = action === "suspend-job" || action === "resume-job" || action === "reschedule-job";
        const command = '#jobs [data-job-id="' + (execution ? 93 : 91) + '"][data-action="' + action + '"]';
        await waitFor(() => get(command), "operator job action "+action);
        assert(get("#jobs").querySelectorAll(".job-actions-trigger").length === 4 && !get('#jobs [data-action="cancel"]'), "foreign action scope");
        if (operatorSuspended) assert(!get('#jobs [data-action="reschedule-job"]'), "suspended job cannot be rescheduled");
        const trigger = get(command).closest(".job-actions").querySelector(".job-actions-trigger");
        trigger.click();
        await waitFor(() => get(".job-actions-menu:popover-open"), "open job actions");
        const button = get(command);
        assert(button.getBoundingClientRect().right <= innerWidth, "action clipped");
        button.click();
        const dialog = get("#job-operator-confirmation");
        const apply = dialog.querySelector('[type="submit"]');
        await waitFor(() => dialog.open && !apply.disabled, "preview for operator " + action);
        assert(dialog.textContent.includes("bob") && dialog.textContent.includes(execution ? "compute.q@n1.example.org" : "91") && dialog.scrollWidth <= dialog.clientWidth + 1, "operator target");
        if (action === "reschedule-job") assert(!rescheduled && dialog.querySelector('.job-operator-hint[data-i18n="jobOperatorRescheduleHint"]').textContent, "reschedule warning before confirmation");
        apply.click();
        await waitFor(() => !dialog.open && (action === "reschedule-job" ? rescheduled : execution ? operatorSuspended === (action === "suspend-job") : operatorHeld === (action === "hold-job")), "apply operator action");
      }
      const cancel = get('#jobs [data-action="cancel-job"][data-job-id="93"]');
      assert(document.querySelectorAll('#jobs [data-action="cancel-job"]').length === 4, "cancel scope");
      cancel.closest(".job-actions").querySelector("button").click();
      cancel.click();
      const reason = get("#job-cancel-reason input");
      const submit = get('#job-operator-confirmation [type="submit"]');
      reason.value = "   ";
      reason.dispatchEvent(new Event("input"));
      assert(!reason.disabled && submit.disabled && !operatorCancelled, "reason required");
      reason.value = " maintenance ";
      reason.dispatchEvent(new Event("input"));
      submit.click();
      await waitFor(() => reason.disabled && !submit.disabled, "cancel preview");
      assert(!operatorCancelled && get(".job-operator-target").textContent.includes("maintenance"), "reason preview");
      submit.click();
      await waitFor(() => operatorCancelled && !get("#job-operator-confirmation").open, "cancel with reason");
      document.body.dataset.browserResult = "passed";
      return;
    }
    if (location.search.endsWith("job-scope")) {
      const own = get('[data-job-scope="own"]');
      const all = get('[data-job-scope="all"]');
      assert(!get("#job-scope").hidden && own.getAttribute("aria-pressed") === "true", "own jobs default");
      assert(get("#jobs-heading").textContent === get('[data-i18n="jobsTab"]').textContent, "jobs title");
      const activeInput = get("#jobs-page-input");
      const activeSize = get("#jobs-limit");
      const jobs = await import("/jobs.js");
      assert(get("#jobs").rows.length === 20 && activeInput.max === "2", "personal job pages");
      get("#jobs-next").click();
      assert(activeInput.value === "2" && get("#jobs").rows.length === 5 && get("#jobs-next").disabled, "personal last page");
      const wait = get("#jobs .job-cell-historyRuntime .job-wait-time");
      assert(wait?.querySelector(".icon-clock") && wait.textContent.includes("2h"), "personal waiting time");
      assert(get("#jobs tr:last-child .job-cell-historyRuntime .job-cell-value").textContent === "—", "missing submission time");
      await jobs.refreshJobs();
      assert(activeInput.value === "2" && get("#jobs").rows.length === 5, "refresh lost current page");
      get("#job-name-search").value = "personal";
      get("#job-name-search").dispatchEvent(new Event("input"));
      get("#show-job-history").click();
      get('.cluster-nav [aria-controls="overview-view"]').click();
      get(".overview-cluster-jobs").click();
      await waitFor(() => all.getAttribute("aria-pressed") === "true", "overview cluster shortcut");
      assert(!get("#my-jobs-view").hidden && !get("#active-jobs-view").hidden &&
        !get("#job-name-search").value, "cluster shortcut retained history or filters");
      assert(activeInput.value === "1" && activeInput.max === "16" && get("#jobs").rows.length === 20 &&
        get("#jobs tr:first-child").textContent.includes("user299"), "first cluster page");
      get("#jobs-last").click();
      assert(activeInput.value === "16" && get("#jobs").rows.length === 2, "cluster last page");
      assert(get("#jobs tr:last-child .job-wait-time")?.textContent.includes("1h"), "cluster waiting time");
      const foreign = get("#jobs tr:first-child");
      assert(foreign.querySelector(".job-cell-jobFieldOwner .job-cell-value").textContent === "bob" &&
        !foreign.querySelector("button") && get("#jobs tr:last-child .job-details-trigger"), "foreign job controls");
      assert(get('[data-job-status="running"] strong').textContent === "1", "cluster counter");
      assert(new URLSearchParams(sessionStorage.getItem("ageui.filters")).get("jobs-scope") === "all", "scope preference");
      const name = foreign.querySelector(".job-name");
      assert(name && name.textContent === "cluster batch".repeat(12), "foreign name");
      if (innerWidth > 640) {
        assert(name.scrollWidth > name.clientWidth, "long name clipped");
        name.dispatchEvent(new PointerEvent("pointerenter"));
        assert(get(".table-tooltip:not([hidden])")?.textContent.includes(name.textContent), "full job name tooltip");
        name.dispatchEvent(new PointerEvent("pointerleave"));
      }
      get("#jobs-previous").click();
      assert(activeInput.value === "15", "previous page");
      get("#jobs-first").click();
      assert(activeInput.value === "1" && get("#jobs-previous").disabled, "first page");
      activeSize.value = "50";
      activeSize.dispatchEvent(new Event("change"));
      assert(activeInput.max === "7" && get("#jobs").rows.length === 50, "active page size");
      activeInput.value = "5";
      activeInput.form.requestSubmit();
      assert(get("#jobs tr:first-child").textContent.includes("user99"), "jump to active page");
      const picker = get("#job-owner-filter");
      picker.open = true;
      const search = picker.querySelector('input[type="search"]');
      function findOwner(value) {
        search.value = value;
        search.dispatchEvent(new Event("input", { bubbles: true }));
      }
      findOwner("OB");
      assert(picker.querySelectorAll("label:not([hidden])").length === 1, "owner substring");
      get('#job-owner-filter input[value="bob"]').click();
      assert(get("#jobs").rows.length === 1 && get("#jobs").textContent.includes("bob") &&
        get('[data-job-status="pending"] strong').textContent === "0", "owner selection");
      findOwner("USER299");
      const extra = get('#job-owner-filter input[value="user299"]');
      extra.click();
      assert(get("#jobs").rows.length === 2 && !extra.parentElement.hidden, "keep previous selection");
      findOwner("no-such-owner");
      assert(picker.querySelectorAll("label:not([hidden])").length === 0, "empty owner search");
      picker.querySelector(".filter-search-clear").click();
      assert(!search.value && get("#jobs").rows.length === 2 && getComputedStyle(extra.parentElement).order === "-1" &&
        picker.querySelector(".picker-count").textContent.includes("302"), "clear query and pin owners");
      picker.open = false;
      get("#reset-job-filters").click();
      assert(get("#jobs").rows.length === 50 && activeInput.value === "1" && activeInput.max === "7", "reset owner");
      get('#job-owner-filter input[value="bob"]').click();
      assert(jobs.allJobs.length === 1 && jobs.countOwnQueueJobs("batch.q") === 0, "private view leaked foreign rows");
      jobs.showOwnStatus("pending");
      assert(get("#job-owner-filter").hidden && get("#jobs").rows.length === 1 && own.getAttribute("aria-pressed") === "true" && !get("#jobs .job-cell-jobFieldOwner") &&
        !get("#jobs").textContent.includes("cluster batch"), "overview shortcut should return to own jobs");
      get("#show-job-history").click();
      const historyOwner = get("#history-owner-filter");
      const historyYears = () => Array.from(get("#history-calendar [data-calendar-year]").options, o => o.value).join();
      await waitFor(() => historyYears() === "2022,2024,2026", "personal calendar years");
      assert(historyOwner.hidden && !get("#history-scope").hidden, "personal history default");
      get('[data-history-scope="all"]').click();
      await waitFor(() => get("#history-rows").rows.length === 2, "cluster history");
      await waitFor(() => historyYears() === "2022,2023,2024,2026", "cluster calendar years");
      assert(!historyOwner.hidden && get("#history-report").hidden &&
        get("#history-rows tr:first-child .job-details-trigger") &&
        !get("#history-rows tr:last-child button"), "history permissions");
      get("#history-charts summary").click();
      const lastSeries = () => historyRequests.filter(params => params.get("pagination") === "timeline").at(-1);
      await waitFor(() => lastSeries()?.get("scope") === "all", "missing cluster chart");
      historyOwner.querySelector("summary").click();
      await waitFor(() => historyOwner.querySelector('input[type="search"]'), "history owner search");
      const ownerSearch = historyOwner.querySelector('input[type="search"]');
      ownerSearch.value = "OB";
      ownerSearch.dispatchEvent(new Event("input", { bubbles: true }));
      assert(historyOwner.querySelectorAll("label:not([hidden])").length === 1, "search history owners");
      historyOwner.querySelector('input[value="bob"]').click();
      await waitFor(() => get("#history-rows").rows.length === 1 &&
        get("#history-rows").textContent.includes("bob task"), "history owner filter");
      await waitFor(() => lastSeries()?.get("owner_is") === "bob", "chart lost owner filter");
      get('[data-history-scope="own"]').click();
      await waitFor(() => historyYears() === "2022,2024,2026", "cluster years remained in personal history");
      await waitFor(() => get("#history-rows .job-details-trigger"), "return to personal history");
      await waitFor(() => lastSeries() && !lastSeries().has("scope") && !lastSeries().has("owner_is"),
        "personal chart kept cluster filters");
      assert(historyOwner.hidden && !get("#history-report").hidden &&
        !historyRequests.at(-1).has("owner_is") && !historyRequests.at(-1).has("scope"), "personal history request");
      document.body.dataset.browserResult = "passed";
      return;
    }
    assert(get("#history-scope").hidden && get("#history-owner-filter").hidden, "history scope without permission");
    assert(get("#job-scope").hidden, "scope switch shown without permission");
    if (/test=(inbox|layout|local-layout|overview|zone)$/.test(location.search)) {
      get("#open-settings").click();
      const admin = get('[data-open-panel="administration"]');
      assert(get("#profile-admin-role").hidden === !/test=(zone|inbox)$/.test(location.search), "AgeUI administrator badge");
      assert(!get("#profile-grid-role").hidden && get("#profile-role").textContent, "Grid Engine role badge");
      const sources = document.querySelectorAll("#profile-role-sources .profile-role");
      if (get("#profile-admin-role").hidden) assert(!sources.length, "unexpected role sources");
      else {
        assert(sources.length === 2 && sources[0].textContent.endsWith(" · " + get("#profile-admin-role span").textContent) &&
          sources[1].textContent === "oidc.groups · support · reviewer", "role source badges");
      }
      assert(admin.hidden === location.search.endsWith("overview"), "administration role visibility");
      if (!admin.hidden) {
        admin.click();
        assert(!get("#administration-panel").hidden, "administration panel");
        assert(!get("#settings").open, "settings still open");
        history.back();
        await waitFor(() => get("#administration-panel").hidden, "administration back");
        get("#open-settings").click();
      }
      get("#settings [data-close-settings]").click();
    }
    if (location.search.endsWith("inbox")) {
      await waitFor(() => get("#inbox-count").textContent === "2", "inbox count");
      get("#open-inbox").click();
      await waitFor(() => get("#inbox-list article button"), "inbox open");
      assert(document.querySelectorAll("#inbox-list h3").length === 2, "date groups");
      assert(get('#inbox-list a[href*="job=42"]'), "job link");
      assert(get('#inbox-list a[href*="node=node1.example.org"]').textContent === "node1", "node link");
      assert(get('#inbox-list a[href*="queue=compute.q"]') && get('#inbox-list [data-level="recovery"]'), "queue link");
      assert(get(".job-cancel-note").textContent.includes("<b>maintenance</b>") && !get(".job-cancel-note b"), "owner cancellation reason");
      get("#inbox-list summary").click();
      assert(get("#inbox-list details").open && get("#inbox-list details").querySelectorAll("a").length === 2, "batch links");
      assert(get("#inbox-list").textContent.includes("00:01:40"), "recovery duration");
      assert(!get("#inbox-list").textContent.includes(".example.org"), "short node labels");
      assert(get("#inbox").scrollWidth <= get("#inbox").clientWidth, "inbox overflow");
      get("#inbox-list article button").click();
      await waitFor(() => get("#inbox-count").textContent === "1", "mark one");
      const category = get("#inbox-filters select[name=category]");
      for (const [value, text] of [["manager", "AgeUI HTTPS"], ["admin", "qhost"], ["data", "Job history import completed"]]) {
        category.value = value;
        assert(category.value === value, "system filter " + value);
        category.dispatchEvent(new Event("change", { bubbles: true }));
        await waitFor(() => document.querySelectorAll("#inbox-list article").length === 1 && get("#inbox-list").textContent.includes(text), value);
      }
      category.value = "sessions";
      category.dispatchEvent(new Event("change", { bubbles: true }));
      await waitFor(() => document.querySelectorAll("#inbox-list article").length === 1 && get("#inbox-list article button"), "category");
      get("#inbox-all").click();
      await waitFor(() => get("#inbox-count").hidden, "mark all");
      get("#inbox-close").click();
      assert(!get("#inbox").open, "inbox close");
      get("#open-settings").click();
      get('[data-open-panel="inbox-settings"]').click();
      const panel = get("#delivery-channels");
      const inboxToggle = name => panel.querySelector(`[data-channel="inboxNotifications"][name="${name}"]`);
      assert(panel.querySelectorAll('[data-channel="notifications"]:disabled').length === 19 && !get("#channel-hint").hidden, "email unavailable");
      assert(panel.scrollWidth <= panel.clientWidth + 1, "channels overflow");
      assert(!panel.hidden && panel.querySelectorAll("input:checked").length === 4 && inboxToggle("failed").checked, "default channels");
      assert(inboxToggle("serviceData").checked && inboxToggle("serviceInfrastructure").checked && inboxToggle("serviceCertificates").checked, "service defaults");
      inboxToggle("serviceCertificates").click();
      await waitFor(() => JSON.parse(sessionStorage.getItem("fixture-inbox"))?.serviceCertificates === false, "disable certificate notifications");
      inboxToggle("failed").click();
      await waitFor(() => JSON.parse(sessionStorage.getItem("fixture-inbox"))?.failed === false, "disable failures");
      inboxToggle("waitMinutes").click();
      await waitFor(() => JSON.parse(sessionStorage.getItem("fixture-inbox"))?.waitMinutes === 30, "enable waiting");
      inboxToggle("favoriteNodeSlots").click();
      await waitFor(() => JSON.parse(sessionStorage.getItem("fixture-inbox"))?.favoriteNodeSlots, "enable slot notifications");
      assert(!sessionStorage.getItem("fixture-notifications"), "email preferences changed");
      document.body.dataset.browserResult = "passed";
      return;
    }
    if (location.search.endsWith("notification")) {
      await waitFor(() => get("#job-details").open && get("#job-report").children.length, "email link did not open the completed job");
      assert(!location.search.includes("job="), "job link retained");
      const categories = get("#inbox-filters select[name=category]");
      assert(categories.querySelector('[value="jobs"]'), "personal category missing");
      for (const value of ["data", "admin", "manager"]) {
        assert(!categories.querySelector(`[value="${value}"]`), "system category shown to regular user");
      }
      document.body.dataset.browserResult = "passed";
      return;
    }
    if (location.search.endsWith("layout")) {
      const open = () => {
        get("#open-settings").click();
        get('[data-open-panel="layout"]').click();
      };
      const save = async () => {
        get('#profile-layout [type="submit"]').click();
        await waitFor(() => get("#layout-panel").hidden, "layout save failed");
        get("[data-close-settings]").click();
      };
      const option = (group, value) => get('#profile-layout [name="' + group + '"][value="' + value + '"]');
      const visible = () => [...document.querySelectorAll(".cluster-nav button")].filter(b => b.offsetWidth);
      if (!sessionStorage.getItem("layout-saved")) {
        get('[aria-controls="overview-view"]').click();
        open();
        assert(option("mobile","reports").disabled, "allowed more than four primary tabs");
        for (const key of ["summary","load","problems","recent","queues"]) option("overview",key).click();
        assert(option("overview","jobs").disabled, "allowed empty overview");
        option("mobile","jobs").click();
        option("mobile","nodes").click();
        option("mobile","events").click();
        await save();
        assert(get("#overview-jobs").offsetWidth === get(".overview-details").offsetWidth, "empty overview column");
        sessionStorage.setItem("layout-saved", "1");
        location.reload();
        return;
      }
      assert(!get("#overview-view").hidden && get("#overview-jobs").offsetWidth &&
        !get(".overview-activity").offsetWidth && !get("#cluster-load").offsetWidth &&
        !get(".overview-cards").offsetWidth, "layout not restored");
      assert(visible().length === (mobile ? 4 : 6), "wrong primary tab count");
      if (mobile) {
        get("#open-more").click();
        assert(!get('#mobile-more [data-target="events-view"]'), "primary duplicated in more");
        get('#mobile-more [data-target="nodes-view"]').click();
        assert(!get("#nodes-view").hidden, "secondary tab unavailable");
      }
      open();
      get('#profile-layout [type="button"]').click();
      await save();
      assert(!document.querySelector("[data-block][hidden]") && visible().length === (mobile ? 5 : 6), "defaults not restored");
      document.body.dataset.browserResult = "passed";
      return;
    }
    if (location.search.endsWith("start-tab")) {
      const phase = sessionStorage.getItem("start-phase");
      const choose = async tab => {
        get("#open-settings").click();
        get('[data-open-panel="start-tab"]').click();
        assert(document.querySelectorAll("[data-start-tab]").length === 7, "missing start options");
        get('[data-start-tab="' + tab + '"]').click();
        await waitFor(() => get("#start-tab-panel").hidden, "start tab not saved");
        get("[data-close-settings]").click();
      };
      if (!phase) {
        await choose("nodes");
        assert(get("#nodes-view").hidden, "preference changed the current view");
        get('[aria-controls="queues-view"]').click();
        sessionStorage.setItem("start-phase", "fixed");
        location.reload();
        return;
      }
      if (phase === "fixed") {
        assert(!get("#nodes-view").hidden && get("#current-start-tab").textContent === "Nodes", "wrong preferred tab");
        await choose("last");
        get('[aria-controls="queues-view"]').click();
        sessionStorage.setItem("start-phase", "last");
        location.reload();
        return;
      }
      assert(!get("#queues-view").hidden && get("#current-start-tab").textContent === "Last opened", "last tab not restored");
      document.body.dataset.browserResult = "passed";
      return;
    }
    if (location.search.endsWith("advanced")) {
      get("#open-search").click();
      const field = get("#search-query");
      const type = value => {
        field.value = value;
        field.dispatchEvent(new Event("input"));
      };
      const keys = () => [...document.querySelectorAll("#search-results [data-key]")].map(row => row.dataset.key);
      const expect = (query, expected) => {
        type(query);
        assert(keys().join() === expected, query + " returned " + keys());
      };
      const enter = () => field.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true }));
      get("#search-actions").click();
      assert(keys().join() === "actions/overview,actions/nodes,actions/events,actions/reports,actions/theme,actions/refresh,actions/reset,actions/settings" && field.value === ">", "missing quick actions");
      expect(">not-a-command", "");
      enter();
      assert(get("#global-search").open, "unknown command closed search");
      const action = name => {
        if (!get("#global-search").open) get("#open-search").click();
        expect(">" + name, "actions/" + name);
        enter();
        assert(!get("#global-search").open, "command did not close search");
      };
      const jobSearch = get("#job-name-search");
      jobSearch.value = "memory";
      jobSearch.dispatchEvent(new Event("input", { bubbles: true }));
      action("reset");
      assert(!jobSearch.value, "job filter not reset");
      const originalTheme = document.documentElement.dataset.theme;
      action("theme");
      assert(document.documentElement.dataset.theme !== originalTheme, "theme not changed");
      action("theme");
      action("settings");
      assert(get("#settings").open, "settings did not open");
      get("[data-close-settings]").click();
      for (const tab of ["nodes", "reports", "events"]) {
        action(tab);
        assert(!get("#" + tab + "-view").hidden, "command navigation failed " + tab);
      }
      get("#events-object").value = "test";
      action("reset");
      assert(!get("#events-object").value, "events filter not reset");
      await waitFor(() => feedRequests > 0, "events not loaded");
      const previousRequests = feedRequests;
      action("refresh");
      await waitFor(() => feedRequests > previousRequests, "events not refreshed");
      get('[aria-controls="my-jobs-view"]').click();
      get("#open-search").click();
      type("node:");
      await waitFor(() => keys().length === 3, "missing nodes");
      expect("problem:jobs", "jobs/38//");
      expect("problem:waiting", "jobs/35//");
      expect("problem:queue compute", "queues/compute.q");
      assert(get("#search-results small").textContent.includes("du"), "queue state missing");
      expect("problem:", "jobs/38//,jobs/35//,jobs/36//,nodes/node1.example.org,nodes/node2.example.org,queues/compute.q,queues/draining.q,queues/render.q");
      expect("problem:cpu", "");
      expect("problem:ram", "");
      expect("problem:swap", "nodes/node2.example.org");
      expect("problem:load queue:batch.q", "nodes/node2.example.org");
      expect("problem:offline", "nodes/node1.example.org");
      expect("problem:slots", "");
      expect("problem:held", "jobs/36//");
      expect("problem:cpu queue:compute.q", "");
      get("#problem-limits").open = true;
      get("#problem-limits [name=cpu]").value = "30";
      get('#problem-limits [type="submit"]').click();
      expect("problem:cpu queue:compute.q", "nodes/node1.example.org");
      expect("problem:cpu queue:batch.q", "");
      get('#problem-limits [type="reset"]').click();
      expect("problem:cpu", "");
      expect("node:node[1-2]", "nodes/node1.example.org,nodes/node2.example.org");
      expect("node:node* cpu:0..31.25", "nodes/node1.example.org,nodes/node2.example.org");
      expect("queue:compute.q,unavailable.q", "queues/unavailable.q,queues/compute.q");
      expect("!status:running", "jobs/33//,jobs/34//,jobs/35//,jobs/37//,jobs/38//");
      expect("problem:unknown", "");
      assert(get("#search-tokens .invalid"), "unknown diagnosis accepted");
      const { problemResults } = await import("/search-query.js");
      const hot = { name: "hot", cpu_percent: 90, memory_used: "9G", memory_total: "10G",
        queues: [{name:"test.q@hot", state:"a"}] };
      const cool = { name: "cool", cpu_percent: 89.99, memory_used: "8G", memory_total: "10G",
        queues: [{name:"test.q@cool", state:"E"}, {name:"good.q", state:""}] };
      const jobs = [{status:"pending", submitted_at:100}, {status:"pending", submitted_at:101},
        {status:"pending", submitted_at:100, on_hold:true}, {status:"pending", submitted_at:100, deleting:true}];
      const diag = problemResults("", jobs, [hot,cool], [], 3700);
      assert(diag.jobs.length === 2 && diag.jobs[0].minutes === 60 && diag.jobs[1].held, "waiting threshold");
      assert(diag.nodes.length === 1 && diag.nodes[0].metrics.length === 2, "usage thresholds");
      assert(diag.queues.length === 1 && diag.queues[0].instances.length === 2 && diag.queues[0].instances[0].state === "E", "queue grouping");
      expect("node:ndoe1", "nodes/node1.example.org");
      expect("node:node9", "");
      expect("job:memroy", "jobs/35//");
      expect("job:3355", "");
      expect("queue:cmopute.q", "queues/compute.q");
      expect("node:тщву2", "nodes/node2.example.org");
      expect(">tehme", "actions/theme");
      expect("node:node2", "nodes/node2.example.org");
      assert(get("#search-results mark")?.textContent === "node2" && get("#search-results strong").textContent.includes("1"), "highlight or count");
      let copied;
      Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText: async value => { copied = value; } } });
      get(".search-copy").click();
      assert(copied === "node2.example.org" && get("#global-search").open, "copy opened node");
      get("#search-pin").click();
      type("");
      assert(get('[data-key="recentQueries/0"]'), "missing query history");
      assert(get("#search-clear-queries").getClientRects().length, "clear searches hidden");
      get("#search-clear-queries").click();
      assert(!get('[data-key="recentQueries/0"]'), "history not cleared");
      get('[data-key="pinnedQueries/0"]').click();
      assert(field.value === "node:node2", "pin not restored");
      get("#search-pin").click();
      type("job:33");
      get(".search-copy").click();
      assert(copied === "33", "job ID not copied");
      await waitFor(() => get(".search-copy[data-copied]"), "missing clipboard confirmation");
      Object.defineProperty(navigator, "clipboard", { configurable: true, value: undefined });
      const originalCopy = document.execCommand;
      let selection;
      document.execCommand = command => {
        const area = document.activeElement;
        if (command !== "copy" || !area.matches("#global-search textarea")) return false;
        selection = area.value.slice(area.selectionStart, area.selectionEnd);
        return true;
      };
      field.focus();
      get(".search-copy").click();
      await waitFor(() => selection === "33" && get(".search-copy[data-copied]"), "HTTP fallback failed");
      assert(!get(".clipboard-selection") && document.activeElement === field, "fallback lost focus or left a field");
      document.execCommand = () => false;
      get(".search-copy").click();
      await waitFor(() => get("#search-status input"), "missing manual fallback");
      const manual = get("#search-status input");
      assert(manual.value === "33" && manual.selectionStart === 0 && manual.selectionEnd === 2 &&
        !get(".search-copy[data-copied]"), "incorrect manual copy state");
      document.execCommand = originalCopy;
      delete navigator.clipboard;
      expect("node: queue:batch.q free:>=16 mem_free:>=256G cpu:<50", "nodes/node2.example.org");
      expect("node:free", "nodes/node2.example.org");
      expect("node:down", "nodes/node1.example.org");
      expect("node:limited", "nodes/node3.example.org");
      expect("free:>16", "");
      expect("cpu:>=30% ram:<50 swap:25 la:<=13 arch:lx-amd64 ram_total:>=1T", "nodes/node1.example.org");
      expect("gpu:>=12", "nodes/node2.example.org");
      expect("cpu:0", "nodes/node2.example.org");
      expect("swap:>90", "nodes/node2.example.org");
      expect("status:Eqw", "jobs/38//");
      expect("job: status:running slots:>=2 queue:compute.q", "jobs/36//");
      expect("job:memory status:pending", "jobs/35//");
      expect("queue:batch", "");
      expect("queue:unavailable.q", "queues/unavailable.q");
      expect("cpu:>bad", "");
      assert(get("#search-tokens .invalid"), "invalid condition not explained");
      type("status:running slots:>10");
      get("#search-tokens button:last-child").click();
      assert(keys()[0] === "jobs/36//", "chip removal failed");
      checkTooltip(get("#search-help"), get("#global-search"));
      get("#search-help").click();
      assert(field.value === "?", "help did not open");
      get("#search-help").click();
      assert(field.value === "status:running", "lost query on help toggle");
      type("sta");
      field.dispatchEvent(new KeyboardEvent("keydown", {key:"Tab", bubbles:true}));
      assert(field.value === "status:", "Tab did not complete prefix");
      type("?");
      assert(get(".search-example") && get(".search-fields").textContent.includes("gpu:"), "missing help");
      const { freeSlots, parseSearch } = await import("/search-query.js");
      const node = { queues: [
        {name:"a.q", state:"", total_slots:16, used_slots:3, reserved_slots:4},
        {name:"b.q", state:"", total_slots:16, used_slots:5},
        {name:"bad.q", state:"d", total_slots:100, used_slots:0},
      ], extra_resources:{ versionOS:{value:"8"}, ram:{value:"2T"} } };
      assert(freeSlots(node) === 11 && freeSlots(node,"a.q") === 9 && freeSlots(node,"a.q",true) == null,
        "queue capacity double counted or stale");
      const parsed = parseSearch("versionOS:8 extra.ram:>=1T", "all", ["versionOS","ram"], false);
      assert(!parsed.invalid && parsed.matches(node), "configured complexes not matched");
      const mask = parseSearch("node:node-c[01-10]", "all", [], false);
      assert(mask.matches({name:"node-c01.local"}) && mask.matches({name:"node-c10"}) &&
        !mask.matches({name:"node-c1"}) && !mask.matches({name:"node-c11"}), "padded node interval");
      for (const bad of ["cpu:90..70", "ram:..60", "node:n[9-2]", "queue:a,,b", "problem:failed days:0"]) {
        assert(parseSearch(bad,"all",[],false).invalid, "invalid expression accepted " + bad);
      }
      const full = {queues:[{state:"",used_slots:1,reserved_slots:1,total_slots:2}]};
      assert(problemResults("slots", [], [full,node], []).nodes.length === 1, "slot reservation or free instance ignored");
      assert(!searchRequests.length, "local conditions queried history");
      type("history: result:error days:7 queue:batch.q node:node2");
      await waitFor(() => searchRequests.length, "no filtered query");
      const params = searchRequests[0].searchParams;
      assert(params.get("result") === "error" && params.get("days") === "7" && params.get("queue") === "batch.q" &&
        params.get("node") === "node2" && !params.get("q"), "bad history filters");
      type("problem:failed days:7");
      await waitFor(() => searchRequests.length === 2, "missing failed job query");
      assert(searchRequests[1].searchParams.get("result") === "error" &&
        searchRequests[1].searchParams.get("days") === "7", "failed job filters");
      type("event:error node:node3 days:7");
      const eventRows = () => [...document.querySelectorAll('#search-results [data-key^="events/"]:not(.search-more)')];
      await waitFor(() => eventRows().length, "no event results");
      assert(eventRows().length === 1 && eventRows()[0].querySelector('[data-level="error"]'), "grouped error");
      type("event:active node:node3");
      assert(!eventRows().length, "recovered node still active");
      type("event:load queue:batch node:node6");
      assert(eventRows().length === 1, "alarm transitions not grouped");
      type("event:older-node");
      get("#search-results .search-more").click();
      await waitFor(() => eventRows().length, "older events not loaded");
      type("event:node1");
      eventRows()[0].click();
      assert(get("#events-feed details[open]"), "incident not expanded");
      assert(!get("#events-view").hidden && get("#events-object").value === "node1", "event navigation");
      document.body.dataset.browserResult = "passed";
      return;
    }
    if (location.search.endsWith("shortcuts")) {
      const open = () => get("#open-search").click();
      const entry = name => get('[data-key="' + name + '"]');
      const recentJob = () => get('[data-key^="history/42/"]');
      if (sessionStorage.getItem("test-recent-reload")) {
        open();
        await waitFor(recentJob, "recent job lost on reload");
        get('[data-scope="recent"]').click();
        get("#search-clear-recent").click();
        assert(!recentJob() && !sessionStorage.getItem("ageui.recentViews"), "recent list not cleared");
        get('[data-scope="favorites"]').click();
        await waitFor(() => entry("queues/compute.q"), "clearing recent erased favorites");
        document.body.dataset.browserResult = "passed";
        return;
      }
      get("#show-job-history").click();
      await waitFor(trigger, "missing history row");
      trigger().click();
      await waitFor(() => get("#job-details-status").textContent === "", "card load failed");
      get("#job-details").close();
      get("#show-active-jobs").click();
      open();
      await waitFor(() => entry("nodes/node2.example.org") && entry("queues/compute.q"), "missing favorites");
      assert(recentJob() && entry("filters/history/Build") && entry("filters/nodes/Build"), "missing shortcuts");
      assert(!searchRequests.length, "empty query searched archive");
      recentJob().click();
      await waitFor(() => get("#job-details").open && !get("#job-details-status").textContent, "history shortcut failed");
      get("#job-details").close();
      open();
      get('[data-scope="recent"]').click();
      assert(document.querySelectorAll('[data-key^="history/"]').length === 1, "duplicate history item");
      get('[data-scope="filters"]').click();
      const field = get("#search-query");
      field.value = "bUi";
      field.dispatchEvent(new Event("input"));
      entry("filters/nodes/Build").click();
      assert(!get("#nodes-view").hidden && get("#node-name-search").value === "node2", "node filter failed");
      await waitFor(() => get(".node-card-trigger"), "filtered node missing");
      get(".node-card-trigger").click();
      get("#node-details").close();
      open();
      get('[data-scope="recent"]').click();
      await waitFor(() => entry("nodes/node2.example.org"), "missing recent node");
      get('[data-scope="all"]').click();
      entry("filters/history/Build").click();
      await waitFor(() => historyRequests.at(-1)?.get("q") === "verify" && historyRequests.at(-1)?.get("queue") === "comp", "history lost saved text filters");
      assert(!get("#my-jobs-view").hidden && !get("#job-history").hidden && !searchRequests.length, "wrong target or extra query");
      sessionStorage.setItem("test-recent-reload", "1");
      location.reload();
      return;
    }
    if (location.search.endsWith("search")) {
      const field = get("#search-query");
      const type = value => {
        field.value = value;
        field.dispatchEvent(new Event("input"));
      };
      const key = value => field.dispatchEvent(new KeyboardEvent("keydown", { key: value, bubbles: true }));
      const row = value => get('[data-key="' + value + '"]');
      const open = () => get("#open-search").click();
      const close = async kind => {
        const card = get("#" + kind + "-details");
        assert(card.open && !get("#global-search").open, "wrong dialog " + kind);
        if (card.getBoundingClientRect().left > 1) {
          clickBackdrop(card);
          assert(!card.open, "backdrop did not close " + kind);
        } else {
          card.close();
        }
        await new Promise(resolve => setTimeout(resolve, 40));
      };
      get("#my-jobs-view").style.minHeight = "1600px";
      window.scrollTo(0, 250);
      const oldPosition = window.scrollY;
      get("#job-name-search").value = "unrelated";
      get("#job-name-search").dispatchEvent(new Event("input"));
      document.dispatchEvent(new KeyboardEvent("keydown", { code: "KeyK", ctrlKey: true }));
      assert(get("#global-search").open && document.activeElement === field, "search shortcut failed");
      type("wait");
      key("ArrowDown");
      assert(get("#search-results [aria-selected=true]").textContent.includes("34"), "search arrow selection");
      key("ArrowUp");
      key("Enter");
      await close("job");
      open();
      type("node1.EXAMPLE.org");
      await waitFor(() => row("nodes/node1.example.org"), "missing FQDN match");
      row("nodes/node1.example.org").click();
      await close("node");
      open();
      get('[data-scope="queues"]').click();
      type("compute.q");
      await waitFor(() => row("queues/compute.q"), "missing queue match");
      assert(!get('[data-key^="jobs/"]'), "scope ignored");
      row("queues/compute.q").click();
      await close("queue");
      open();
      type("slow");
      await waitFor(() => searchRequests.length, "no history lookup");
      type("4");
      type("42");
      await waitFor(() => get('[data-key^="history/"]'), "history match missing");
      await new Promise(resolve => setTimeout(resolve, 320));
      assert(searchRequests.length === 2 && searchRequests[0].signal.aborted &&
        get('[data-key^="history/"]') && !get("#search-results b"), "debounce, cancellation or literal text failed");
      key("Enter");
      await close("job");
      open();
      type("build");
      get("#search-range").click();
      await waitFor(() => searchRequests.at(-1).searchParams.get("range") === "all", "missing full archive search");
      get("#search-close .icon-close").click();
      assert(!get("#global-search").open, "close icon did not dismiss search");
      open();
      key("Escape");
      assert(!get("#global-search").open, "Escape did not dismiss search");
      open();
      clickBackdrop(get("#global-search"));
      assert(!get("#global-search").open, "backdrop did not dismiss search");
      assert(!get("#my-jobs-view").hidden && get("#job-name-search").value === "unrelated", "search changed filters or tab");
      assert(oldPosition > 0 && window.scrollY === oldPosition, "search moved the page " + oldPosition + " to " + window.scrollY);
      document.body.dataset.browserResult = "passed";
      return;
    }
    if (location.search.endsWith("sets")) {
      const reload = sessionStorage.getItem("test-sets-reload");
      for (const [scope, selector] of Object.entries({
        jobs: "#job-name-search", history: "#history-filters [name=q]", nodes: "#node-name-search",
        queues: "#queue-sort-by", events: "#events-object", reports: "#report-form [name=q]",
      })) {
        if (scope === "history") get("#show-job-history").click();
        else get('[aria-controls="' + (scope === "jobs" ? "my-jobs" : scope) + '-view"]').click();
        const field = get(selector);
        const [defaultValue, savedValue, updatedValue] = scope === "queues"
          ? ["name", "usage", "job_count"] : ["", scope, "updated"];
        const menu = get("#" + scope + "-filter-sets");
        const open = () => get('[aria-controls="' + menu.id + '"]').click();
        const row = () => menu.querySelector(".filter-set-row");
        const submit = () => menu.querySelector(":scope > button").click();
        if (!reload) {
          if (scope === "nodes") {
            await waitFor(() => get('#node-sort-by option[value="extra:gpu"]'), "missing node complex");
            get("#node-sort-by").value = "extra:gpu";
            get("#node-architecture-filter").value = "lx-arm64";
          }
          field.value = savedValue;
          field.dispatchEvent(new Event(scope === "queues" ? "change" : "input", { bubbles: true }));
          if (scope === "history") get('#history-calendar [data-calendar-preset="week"]').click();
          open();
          assert(!row(), "sets not scoped to tab");
          submit();
          menu.querySelector("input").value = "<b>demo</b>";
          submit();
          await waitFor(row, "filter set save failed " + scope);
          assert(!row().querySelector("b"), "name rendered as HTML");
          row().firstChild.click();
          await waitFor(() => row().firstChild.getAttribute("aria-pressed") === "true", "default not set");
          menu.hidePopover();
          field.value = defaultValue;
          get("#open-search").click();
          get('[data-scope="filters"]').click();
          const item = get('[data-key="filters/' + scope + '/<b>demo</b>"]');
          assert(item && !item.querySelector("b"), "new filter missing or markup rendered");
          item.click();
          assert(field.value === savedValue, "search did not apply " + scope);
          const bookmark = get('[aria-controls="' + menu.id + '"]');
          const eraser = bookmark.nextElementSibling;
          assert(bookmark.querySelector("svg path") && bookmark.hasAttribute("data-filter-active"), "missing active bookmark " + scope);
          checkTooltip(bookmark);
          eraser.click();
          await Promise.resolve();
          assert(field.value === defaultValue && !bookmark.hasAttribute("data-filter-active"), "eraser kept saved filter " + scope);
          if (scope === "history") assert(get('#history-calendar [data-calendar-preset="days30"]').getAttribute("aria-pressed") === "true", "saved dates not reset");
          if (scope === "nodes") assert(get("#node-sort-by").value === "name", "saved sort not reset");
          open();
          checkTooltip(row().firstChild, menu);
          assert(row().firstChild.getAttribute("aria-pressed") === "true", "reset removed default " + scope);
          row().children[1].click();
          assert(field.value === savedValue, "filter lost after reset " + scope);
          open();
          row().children[1].click();
          await Promise.resolve();
          assert(field.value === defaultValue && !bookmark.hasAttribute("data-filter-active"), "filter toggle failed " + scope);
        } else {
          assert(field.value === savedValue, "missing default " + scope);
          if (scope === "nodes") {
            assert(get("#node-sort-by").value === "extra:gpu" && get("#node-architecture-filter").value === "lx-arm64",
              "dynamic options lost on reload");
          }
          field.value = defaultValue;
          field.dispatchEvent(new Event(scope === "queues" ? "change" : "input", { bubbles: true }));
          if (scope === "history") get('#history-calendar [data-calendar-preset="today"]').click();
          open();
          row().children[1].click();
          assert(field.value === savedValue, "saved filter not applied " + scope);
          if (scope === "history") assert(get('#history-calendar [data-calendar-preset="week"]').getAttribute("aria-pressed") === "true", "relative dates lost");
          open();
          row().lastChild.click();
          submit();
          menu.querySelector("input").value = "renamed";
          submit();
          await waitFor(() => row()?.textContent.includes("renamed"), "rename failed");
          menu.hidePopover();
          field.value = updatedValue;
          open();
          row().lastChild.click();
          menu.querySelectorAll("button")[1].click();
          submit();
          await waitFor(row, "update failed");
          field.value = defaultValue;
          row().children[1].click();
          assert(field.value === updatedValue, "updated values not restored");
          open();
          row().lastChild.click();
          menu.querySelectorAll("button")[2].click();
          submit();
          await waitFor(() => !menu.hasAttribute("aria-busy") && !row(), "delete failed");
          menu.hidePopover();
          if (scope === "nodes") {
            const clear = get("#reset-node-filters");
            clear.click();
            get("#node-sort-order").value = "desc";
            get("#node-sort-order").dispatchEvent(new Event("change", { bubbles: true }));
            open();
            submit();
            menu.querySelector("input").value = "Sort only";
            submit();
            await waitFor(row, "sort-only set not saved");
            menu.hidePopover();
            assert(clear.getAttribute("aria-disabled") === "false", "sort-only reset disabled");
            clear.click();
            await Promise.resolve();
            assert(get("#node-sort-order").value === "asc" && clear.getAttribute("aria-disabled") === "true", "sort-only reset failed");
          }
        }
      }
      if (!reload) {
        sessionStorage.removeItem("ageui.filters");
        sessionStorage.setItem("test-sets-reload", "1");
        location.reload();
        return;
      }
      document.body.dataset.browserResult = "passed";
      return;
    }
    if (location.search.includes("favorites")) {
      const reload = sessionStorage.getItem("test-pins-reload");
      for (const [kind, name] of [["node", "node2.example.org"], ["queue", "unavailable.q"]]) {
        const panel = "#" + kind + "s-view";
        get('[aria-controls="' + kind + 's-view"]').click();
        const star = () => document.querySelector(panel + ' [data-favorite="' + name + '"]');
        const first = () => get(panel + " [data-favorite]").dataset.favorite;
        await waitFor(star, "missing favorite control");
        star().focus();
        assert(!star().title && get(".table-tooltip:not([hidden])")?.textContent ===
          star().getAttribute("aria-label").split(" · ")[0], "missing favorite tooltip");
        if (!reload) {
          star().click();
          await waitFor(() => first() === name && star().getAttribute("aria-pressed") === "true", "favorite not pinned");
          assert(!get("#" + kind + "-details").open && !get(".node-card-select").checked, "pin opened details or selected card");
          const sort = get("#" + kind + "-sort-order");
          sort.value = "desc";
          sort.dispatchEvent(new Event("change", { bubbles: true }));
          assert(first() === name, "descending order displaced a favorite");
        } else {
          assert(first() === name && star().getAttribute("aria-pressed") === "true", "favorite lost on refresh");
          if (kind === "queue") {
            get('#queues-view input[value="compute.q"]').click();
          } else {
            const search = get("#node-name-search");
            search.value = "no-matches";
            search.dispatchEvent(new Event("input"));
          }
          assert(!star(), "pinned object ignored filter");
          get("#reset-" + kind + "-filters").click();
          assert(first() === name, "reset cleared favorites");
          star().click();
          await waitFor(() => star().getAttribute("aria-pressed") === "false", "could not unpin");
        }
      }
      if (!reload) {
        sessionStorage.setItem("test-pins-reload", "1");
        location.reload();
        return;
      }
      document.body.dataset.browserResult = "passed";
      return;
    }
    if (location.search.endsWith("card-events")) {
      const openQueue = async () => {
        get('[aria-controls="queues-view"]').click();
        await waitFor(() => get('[data-queue="compute.q"].queue-usage-name'), "queue missing");
        get('[data-queue="compute.q"].queue-usage-name').click();
        await waitFor(() => get("#queue-details-nodes button"), "queue node missing");
      };
      const objects = () => [...document.querySelectorAll("#events-feed code a")].map(link => link.textContent).sort().join();
      const scope = get("#events-node-selection");
      get("#events-type").value = "poll";
      get("#events-object").value = "old";
      get("#events-active").checked = true;
      await openQueue();
      get("#queue-details-events").click();
      await waitFor(() => get("#events-feed details"), "queue events missing");
      assert(!get("#queue-details").open && !get("#events-view").hidden && !scope.hidden &&
        scope.textContent.includes("compute.q") && objects() === "compute.q,node8", "incorrect queue scope: " + objects());
      await openQueue();
      get("#queue-details-nodes button").click();
      get("#node-details-events").click();
      assert(!get("#queue-details").open && !get("#node-details").open && !get("#events-view").hidden &&
        scope.textContent.includes("node1") && objects() === "node1,node1" &&
        get('#events-feed a[href="/?node=node1.example.org"]'), "incorrect nested node scope: " + objects());
      scope.click();
      assert(scope.hidden && objects().includes("compute.q-long"), "object scope did not clear");
      document.body.dataset.browserResult = "passed";
      return;
    }
    if (location.search.endsWith("queue-load")) {
      const original = window.fetch;
      let revision = 0;
      window.fetch = async (input, options) => {
        if (!String(input).startsWith("/api/queues/usage")) return original(input, options);
        revision++;
        return Response.json({
          slot_snapshot: { updated_at: new Date(1700000000000 + revision * 60000).toISOString(), stale: revision > 2 },
          queues: ["idle", "batch.q", "compute.q", "short", "long", "missing"].map((name, i) => ({
            name, slots: i === 5 ? null : { used_slots: [0, 7, 8 + revision, 3, 5][i], total_slots: 10,
              available_slots: 0, reserved_slots: 1 }, jobs: { count: i },
          })),
        });
      };
      get('[aria-controls="overview-view"]').click();
      const names = () => document.querySelectorAll("#queue-load-list .load-name");
      const refresh = get("#overview-refresh");
      await waitFor(() => names().length && !refresh.disabled, "queue comparison missing");
      assert(names().length === 5 && names()[0].textContent === "compute.q" &&
        get(".load-history .usage-meter").dataset.usage === "high" && get(".load-reserved") &&
        !document.querySelector(".load-history .node-trend"), "ranking, thresholds or initial trend");
      get("#more-queues").click();
      assert(names().length === 6 && names()[5].parentElement.querySelector("strong").textContent === "—" &&
        get("#overview-view").scrollWidth <= innerWidth, "unknown queue or overflow");
      refresh.click();
      await waitFor(() => !refresh.disabled && document.querySelector(".load-history .node-trend"), "missing trend");
      names()[0].click();
      assert(get("#queue-details").open, "queue card missing");
      get("#queue-details").close();
      get(".load-history").click();
      await waitFor(() => get("#utilization-history").open && queueHistoryRequests.some(q =>
        q.get("view") === "queue_slots" && q.getAll("name").join() === "compute.q"), "wrong history scope");
      get("#utilization-history .job-details-header button").click();
      refresh.click();
      await waitFor(() => !refresh.disabled && !document.querySelector(".load-history .node-trend"), "stale trend");
      get("#more-queues").click();
      assert(names().length === 5, "collapse failed");
      get("#overview-all-queues").click();
      assert(!get("#queues-view").hidden, "queues shortcut failed");
      document.body.dataset.browserResult = "passed";
      return;
    }
    if (location.search.endsWith("overview")) {
      get("#open-settings").click();
      assert(get("#profile-auth").textContent.includes("Keycloak (OIDC)"), "missing authentication method");
      assert(!get("#profile-email").hidden && get("#profile-email bdi").textContent === "alice@example.org" &&
        get("#profile-auth").nextElementSibling.contains(get("#profile-email")), "missing profile email below sign-in method");
      assert(!get('[data-open-panel="email"]').hidden, "email hidden");
      get('[data-open-panel="email"]').click();
      await waitFor(() => get("#smtp-dot").dataset.status === "available", "missing SMTP status");
      assert(get("#smtp-latency").textContent.includes("24") && get("#smtp-dot").getAttribute("aria-description").includes("24"), "SMTP status details");
      assert(get("#email-address").textContent.includes("alice@example.org (OIDC)"), "email address");
      get("#test-email").click();
      await waitFor(() => get("#email-status").textContent.includes("SMTP"), "test message");
      get("#email-panel [data-back-settings]").click();
      get('[data-open-panel="inbox-settings"]').click();
      const emailToggle = name => get(`[data-channel="notifications"][name="${name}"]`);
      const emailPrefs = () => JSON.parse(sessionStorage.getItem("fixture-notifications"));
      const waitToggle = emailToggle("waitMinutes");
      assert(!waitToggle.disabled && !emailToggle("failed").checked, "email opt in");
      waitToggle.click();
      await waitFor(() => emailPrefs()?.waitMinutes === 30, "waiting notification");
      const minutes = waitToggle.closest("td").querySelector("input[type=number]");
      minutes.value = "60";
      minutes.dispatchEvent(new Event("change", { bubbles: true }));
      await waitFor(() => emailPrefs()?.waitMinutes === 60, "email threshold");
      for (const name of ["held", "suspended", "resumed", "actions", "favoriteQueueState"]) {
        emailToggle(name).click();
        await waitFor(() => emailPrefs()?.[name], "email " + name);
      }
      waitToggle.click();
      await waitFor(() => emailPrefs()?.waitMinutes === 0, "unsubscribe");
      assert(!sessionStorage.getItem("fixture-inbox") && get('[data-channel="inboxNotifications"][name="failed"]').checked, "inbox unchanged");
      get("#inbox-settings-panel [data-back-settings]").click();
      get('[data-open-panel="sessions"]').click();
      const sessionCards = () => document.querySelectorAll(".session-card");
      await waitFor(() => sessionCards().length === 3, "missing sessions");
      assert(!sessionCards()[0].querySelector("button") && get(".session-current") &&
        get("#sessions-panel").scrollWidth <= get("#sessions-panel").clientWidth + 1, "session layout");
      sessionCards()[1].querySelector("button").click();
      sessionCards()[1].querySelector("button").click();
      assert(sessions.length === 3, "cancel revoked session");
      sessionCards()[1].querySelector("button").click();
      sessionCards()[1].querySelector(".end-session").click();
      await waitFor(() => sessionCards().length === 2, "individual revoke");
      get("#session-list > .session-actions button").click();
      get("#session-list > .session-actions .end-session").click();
      await waitFor(() => sessionCards().length === 1, "bulk revoke");
      assert(!get("#session-list button"), "unexpected revoke control");
      get("#sessions-panel [data-back-settings]").click();
      assert(!sessionCards().length, "retained session details");
      get("#open-logout").click();
      assert(!get("#forget-option").hidden && !get("#forget-me").checked &&
        get("#forget-details").textContent.includes("Keycloak"), "unexpected logout options");
      get("#forget-me").click();
      get("#cancel-logout").click();
      get("#open-logout").click();
      assert(!get("#forget-me").checked, "remembered logout choice");
      get("#cancel-logout").click();
      get("#settings").close();
      const ldap = get('footer [data-auth-provider="ldap"]');
      ldap.focus();
      const tooltip = get(".table-tooltip:not([hidden])");
      assert(ldap.dataset.status === "available" && tooltip.textContent.includes("LDAP") &&
        tooltip.textContent.includes("21 ms") && tooltip.textContent.includes(new Intl.DateTimeFormat(document.documentElement.lang, {timeZone:fixtureZone, timeStyle:"medium"}).format(new Date("2026-03-01T10:00:00Z"))), "provider status tooltip");
      ldap.blur();
      assert(tooltip.hidden, "provider tooltip did not close");
      const tab = get('[aria-controls="overview-view"]');
      const refresh = get("#overview-refresh");
      const card = key => get('[data-summary="' + key + '"]');
      tab.click();
      await waitFor(() => !refresh.disabled && card("cpu").querySelector("meter"), "overview missing");
      assert(!get("#overview-view").hidden && document.title === "Overview · AgeUI", "wrong overview title");
      await waitFor(() => get("#overview-today strong").textContent === "123", "today total missing");
      assert(get(".overview-cluster-jobs").disabled && get("#cluster-active-jobs").textContent === "437" &&
        get("#cluster-active-jobs").getBoundingClientRect().bottom < get("#overview-jobs h3").getBoundingClientRect().top,
        "missing cluster count above personal jobs");
      const daily = historyRequests.find(q => q.get("pagination") === "count");
      const from = Number(daily.get("ended_from")), until = Number(daily.get("ended_before"));
      assert(from <= Date.now()/1000 && until > Date.now()/1000 && (from + 20700) % 86400 === 0 &&
        until - from === 86400 && !get("#overview-today-note").hidden &&
        get("#overview-day").textContent.includes(fixtureZone), "incorrect profile day or partial history");
      const pendingJobs = get('#overview-active [data-i18n="pending"]').parentElement;
      assert(pendingJobs.querySelector("strong").textContent === "3" &&
        get('#overview-active [data-i18n="running"]').nextElementSibling.textContent === "1",
        "incorrect active job counts");
      assert(card("nodes").querySelector("strong").textContent === "3" &&
        [...card("nodes").querySelectorAll(".overview-count > span")].every(item => item.textContent.endsWith("1")),
        "node availability mismatch");
      assert(card("cpu").querySelector("strong").textContent === "20.8%" &&
        card("ram").querySelector("strong").textContent === "51.4%" &&
        card("slots").querySelector("strong").textContent === "25%", "incorrect cluster totals");
      for (const key of ["cpu", "ram"]) {
        assert(card(key).querySelector("strong .metric-fraction") &&
          !card(key).querySelector(".overview-count .metric-fraction"), "only percentages should shrink decimals: " + key);
      }
      assert(!card("cpu").querySelector("small").hidden && !card("slots").querySelector("small").hidden &&
        get("#overview-queues-status").classList.contains("overview-stale"), "missing coverage or stale status");
      assert(get("#overview-view").scrollWidth <= innerWidth && card("cpu").offsetTop === card("nodes").offsetTop &&
        (card("ram").offsetTop > card("cpu").offsetTop) === mobile, "incorrect overview grid");
      const problems = get("#overview-problems");
      const recent = get("#overview-recent");
      await waitFor(() => recent.childElementCount === 5 && problems.textContent.includes("qhost"),
        "overview activity missing");
      assert(!problems.textContent.includes("restored") && !problems.textContent.includes("qstat") &&
        !problems.textContent.includes("unreachable") && problems.textContent.includes("SWAP 95%") &&
        problems.textContent.includes("LA 80") && problems.textContent.includes("node2") &&
        recent.textContent.includes("12 → 16") && !recent.textContent.includes(".example.org"),
        "recovery, snapshot diagnostics or short name mismatch: " + problems.textContent);
      assert(recent.scrollWidth <= recent.clientWidth && problems.scrollWidth <= problems.clientWidth,
        "overview activity overflow");
      const loadChart = () => window.Chart.getChart(get("#cluster-plot canvas"));
      await waitFor(loadChart, "cluster load missing");
      if (!mobile) {
        const name = get("#current-user");
        const originalName = name.textContent;
        name.textContent = "long.username.".repeat(5);
        const account = get("#open-settings").getBoundingClientRect();
        const nav = get(".cluster-nav").getBoundingClientRect();
        assert(account.top >= nav.top && account.bottom <= nav.bottom && account.right <= innerWidth,
          "desktop account wrapped");
        name.textContent = originalName;
        const counts = [...card("nodes").querySelectorAll(".overview-count b")];
        assert(counts.length === 3 && counts.every(count => count.offsetTop === counts[0].offsetTop),
          "node counts misaligned");
        const jobsTile = get("#overview-jobs");
        const chartTile = get("#cluster-load");
        assert(jobsTile.offsetLeft < chartTile.offsetLeft && jobsTile.offsetHeight === chartTile.offsetHeight,
          "misaligned overview tiles");
        const todayTop = () => get("#overview-today").getBoundingClientRect().top;
        const before = todayTop();
        chartTile.style.minHeight = (chartTile.offsetHeight + 150) + "px";
        assert(Math.abs(todayTop() - before - 150) <= 1 && pendingJobs.offsetHeight < 60,
          "today did not follow the bottom of the jobs tile");
        chartTile.style.removeProperty("min-height");
      }
      const extra = Array.from({length: 30}, () => problems.firstElementChild.cloneNode(true));
      problems.append(...extra);
      assert(problems.scrollHeight > problems.clientHeight && getComputedStyle(problems).overflowY === "auto",
        "long problem list expanded the page");
      for (const item of extra) item.remove();
      const graph = loadChart();
      const lines = graph.data.datasets;
      assert(lines.length === 3 && lines[0].label === "CPU" && lines[1].label === "RAM" &&
        lines[2].label === "Slots" && Math.abs(lines[0].data[0].y - 100 * 40 / 192) < .001 &&
        lines[1].data[0].y === 37.5 && lines[2].data.map(point => point.y).join() === "25,,45",
        "incorrect percentages or gap");
      assert(graph.scales.x.max - graph.scales.x.min === 86400 &&
        queueHistoryRequests.slice(-3).every(q => Number(q.get("to")) === graph.scales.x.max &&
          Number(q.get("from")) === graph.scales.x.min), "mismatched cluster history intervals");
      checkUsageBands(graph);
      checkZoom(graph);
      graph.options.plugins.legend.onClick(null, {datasetIndex: 1}, graph.legend);
      assert(!graph.isDatasetVisible(1), "cluster legend toggle failed");
      const period = get("#cluster-period");
      period.value = "21600";
      period.dispatchEvent(new Event("change"));
      await waitFor(() => loadChart() && loadChart() !== graph, "period change failed");
      assert(!loadChart().isDatasetVisible(1) && loadChart().scales.x.max - loadChart().scales.x.min === 21600,
        "changed period lost visibility or time range");
      for (const [key, view] of [["cpu","node_cpu"], ["ram","node_ram"], ["slots","queue_slots"]]) {
        card(key).click();
        await waitFor(() => queueHistoryRequests.at(-1)?.get("view") === view, "missing cluster chart " + key);
        assert(queueHistoryRequests.at(-1).getAll("name").length === 3, "chart scope");
        get("#utilization-history .job-details-header button").click();
      }
      const fetchMetrics = window.fetch;
      window.fetch = (input, options) => input === "/api/metrics/history" && options.body.get("view") === "node_ram"
        ? Promise.resolve(new Response(null, {status:503})) : fetchMetrics(input, options);
      period.value = "604800";
      period.dispatchEvent(new Event("change"));
      await waitFor(() => loadChart()?.data.datasets.length === 2, "one failed metric blocked other series");
      assert(get("#cluster-load-status").textContent.includes("RAM"), "missing partial history warning");
      window.fetch = (input, options) => input === "/api/metrics/history"
        ? Promise.resolve(Response.json({code:"metrics_disabled"}, {status:503})) : fetchMetrics(input, options);
      period.value = "86400";
      period.dispatchEvent(new Event("change"));
      await waitFor(() => get("#cluster-load-status").textContent.includes("disabled"), "disabled history not handled");
      assert(get("#cluster-plot").hidden && !card("nodes").disabled, "disabled metrics blocked overview");
      window.fetch = fetchMetrics;
      period.dispatchEvent(new Event("change"));
      await waitFor(loadChart, "cluster load did not recover");
      card("nodes").click();
      assert(!loadChart() && !get("#cluster-load .chart-zoom"), "cluster chart leaked on exit");
      assert(!get("#nodes-view").hidden, "nodes did not open");
      get("#node-name-search").value = "node1";
      get("#node-name-search").dispatchEvent(new Event("input"));
      tab.click();
      assert(card("nodes").querySelector("strong").textContent === "3", "catalog filter leaked into overview");
      const originalFetch = window.fetch;
      window.fetch = async (input, options) => {
        if (input === "/api/events") return new Response(null, {status:503});
        if (String(input).includes("pagination=count")) return new Response(null, {status:503});
        if (input === "/api/nodes/status") return new Response(null, {status:503});
        if (String(input).startsWith("/api/queues/usage")) return Response.json({
          slot_snapshot: { updated_at: "2026-12-08T10:01:00Z", stale: false },
          queues: [{name:"compute.q", slots:{ used_slots:12, total_slots:20 }}],
        });
        return originalFetch(input, options);
      };
      refresh.click();
      await waitFor(() => !refresh.disabled, "overview refresh stuck");
      await waitFor(() => get("#recent-note").textContent.includes("Could not load") &&
        !problems.textContent.includes("qhost"), "stale feed shown as live problems");
      assert(get("#overview-today strong").textContent === "—" && !get("#overview-today-note").hidden &&
        pendingJobs.querySelector("strong").textContent === "3", "history failure affected active jobs or showed zero");
      assert(card("cpu").querySelector("strong").textContent === "20.8%" &&
        get("#overview-nodes-status").classList.contains("overview-stale") &&
        card("slots").querySelector("strong").textContent === "60%", "partial refresh lost data");
      window.fetch = originalFetch;
      refresh.click();
      await waitFor(() => !refresh.disabled && !get("#overview-nodes-status").classList.contains("overview-stale"),
        "stale state not cleared on recovery");
      await waitFor(() => get("#overview-today strong").textContent === "123", "count did not recover");
      await waitFor(() => !get("#recent-note").textContent && problems.textContent.includes("qhost"),
        "event feed did not recover");
      [...problems.children].find(button => button.textContent.includes("SWAP")).click();
      assert(get("#node-details").open, "metric problem did not open node");
      get("#node-details").close();
      [...problems.children].find(button => button.textContent.includes("qhost")).click();
      assert(!get("#events-view").hidden && get("#events-feed details[open]") &&
        get("#events-object").value === "qhost", "problem did not open incident");
      tab.click();
      recent.firstElementChild.click();
      assert(get("#events-object").value === "restored.example.org" &&
        get("#events-feed details[open]"), "recent event shortcut failed");
      tab.click();
      get("#all-events").click();
      assert(!get("#events-view").hidden && !get("#events-object").value && !get("#events-active").checked,
        "all events shortcut retained filters");
      tab.click();
      for (const [status, count] of [["held", 0], ["suspended", 1], ["unknown", 0]]) {
        const button = get('#overview-active [data-i18n="' + status + '"]').parentElement;
        assert(button.offsetHeight && button.querySelector("strong").textContent === String(count), "missing " + status);
        button.click();
        assert(!get("#active-jobs-view").hidden && get('[data-job-status="' + status + '"]').getAttribute("aria-pressed") === "true" &&
          document.querySelectorAll("#jobs tr").length === count, "wrong shortcut for " + status);
        tab.click();
      }
      pendingJobs.click();
      assert(!get("#my-jobs-view").hidden && !get("#active-jobs-view").hidden &&
        get('[data-job-status="pending"]').getAttribute("aria-pressed") === "true" &&
        document.querySelectorAll("#jobs tr").length === 3, "pending jobs shortcut failed");
      tab.click();
      get("#overview-today").click();
      await waitFor(() => !get("#job-history").hidden && historyRequests.some(q =>
        q.get("pagination") === "cursor" && Number(q.get("ended_from")) === from &&
        Number(q.get("ended_before")) === until), "today shortcut and count use different dates");
      document.body.dataset.browserResult = "passed";
      return;
    }
    if (location.search.endsWith("mobile-more")) {
      const open = get("#open-more");
      const menu = get("#mobile-more");
      open.focus();
      open.click();
      assert(menu.matches(":modal") && menu.scrollWidth <= menu.clientWidth, "more menu missing or overflowing");
      clickBackdrop(menu);
      assert(!menu.open && document.activeElement === open, "more backdrop or focus");
      for (const view of ["events", "reports"]) {
        open.click();
        const item = menu.querySelector('[data-target="' + view + '-view"]');
        item.click();
        assert(!menu.open && !get("#" + view + "-view").hidden &&
          get(".mobile-view-title").textContent === item.textContent.trim(), "wrong secondary view");
        open.click();
        assert(menu.querySelector('[aria-current="page"]') === item, "missing current view");
        menu.querySelector(".settings-action").click();
      }
      open.click();
      menu.querySelector('[data-target="settings"]').click();
      assert(!menu.open && get("#settings").open, "settings did not open from more");
      get("[data-close-settings]").click();
      get('[aria-controls="nodes-view"]').click();
      assert(!menu.querySelector("[aria-current]") && !get("#nodes-view").hidden, "secondary selection leaked");
      document.body.dataset.browserResult = "passed";
      return;
    }
    if (location.search.endsWith("density")) {
      const toggle = get("#compact-mode");
      const changeDensity = async enabled => {
        get("#open-settings").click();
        toggle.click();
        await waitFor(() => !toggle.disabled, "density update timed out");
        assert(toggle.checked === enabled && document.documentElement.classList.contains("compact") === enabled,
          "density switch did not apply");
        assert(localDensity ? localStorage.getItem('ageui.compact.[null,"alice"]') === (enabled ? "1" : "0") :
          compact === enabled, "density not saved");
        get("[data-close-settings]").click();
      };
      await waitFor(() => get("#jobs tr"), "missing job row");
      const job = get("#jobs tr");
      const jobHeight = job.offsetHeight;
      await changeDensity(true);
      assert(job.offsetHeight < jobHeight, "job row height did not change");
      await changeDensity(false);
      get('[aria-controls="nodes-view"]').click();
      await waitFor(() => get(".node-card"), "missing node card");
      const card = get(".node-card");
      const height = card.offsetHeight;
      const meters = card.querySelectorAll("meter").length;
      await changeDensity(true);
      assert(card.offsetHeight < height && card.querySelectorAll("meter").length === meters &&
        card.scrollWidth <= card.clientWidth, "compact card size or readings");
      get('[data-node-view="table"]').click();
      const row = get(".node-table tbody tr");
      const compactHeight = row.offsetHeight;
      await changeDensity(false);
      assert(row.offsetHeight > compactHeight, "table height did not change");
      get('[aria-controls="queues-view"]').click();
      await waitFor(() => get(".queue-usage"), "queue missing");
      const queue = get(".queue-usage");
      const queueHeight = queue.offsetHeight;
      await changeDensity(true);
      assert(queue.offsetHeight < queueHeight, "queue height did not change");
      document.body.dataset.browserResult = "passed";
      return;
    }
    if (location.search.endsWith("comparison")) {
      get('[aria-controls="nodes-view"]').click();
      await waitFor(() => get(".node-card"), "comparison fixture missing");
      get("#open-settings").click();
      const openThresholds = get('[data-open-panel="thresholds"]');
      openThresholds.click();
      const form = get("#usage-thresholds");
      const { warning, critical } = form.elements;
      assert(warning.value === "70" && critical.value === "90", "wrong threshold defaults");
      warning.value = "90";
      form.requestSubmit();
      assert(!form.querySelector('[role="alert"]').hidden, "equal thresholds accepted");
      warning.value = "5";
      critical.value = "40";
      form.requestSubmit();
      assert(JSON.parse(localStorage.getItem("ageui.thresholds.alice")).critical === 40, "thresholds not saved");
      get("[data-close-settings]").click();
      for (const meter of document.querySelectorAll(".node-card meter")) {
        const ratio = meter.value / meter.max;
        assert(meter.dataset.usage === (ratio >= .4 ? "high" : ratio >= .05 ? "medium" : "low"), "stale meter");
      }
      get("#node-select-all").click();
      for (const view of ["node_cpu", "node_ram"]) {
        get(`[data-compare="${view}"]`).click();
        const comparison = get("#node-comparison");
        await waitFor(() => comparison.querySelectorAll("tbody tr").length === 3, "missing comparison rows");
        const axis = window.Chart.getChart(get("#utilization-history-plot canvas")).scales.y;
        assert(axis.ticks.some(tick => tick.value === 5) && axis.ticks.some(tick => tick.value === 40) &&
          comparison.querySelector("tbody td[data-usage=high]"), "custom chart thresholds missing");
        const markers = () => document.querySelectorAll(".chart-event-marker");
        await waitFor(() => markers().length === 2, "wrong event filter");
        assert(markers()[0].dataset.level === "error" && markers()[0].textContent === "2" &&
          markers()[0].ariaLabel.includes("compute.q@node1") &&
          [...markers()].every(marker => !marker.ariaLabel.includes(".example.org")), "wrong event group or full hostname");
        get("#chart-events-toggle").click();
        assert(!markers().length, "events still visible");
        get("#chart-events-toggle").click();
        const values = index => [...comparison.querySelectorAll("tbody tr")[index].cells]
          .slice(1, 4).map(cell => cell.textContent).join();
        const table = comparison.querySelector("table");
        assert(values(0) === "54%,95%,80%" && values(1) === "0%,0%,0%" && values(2) === "—,—,—",
          "incorrect weighted mean, peak, zero or missing history");
        assert(table.textContent.includes("508.3G / 1T") && table.textContent.includes("11 / 32") &&
          table.querySelector("thead").textContent.includes(view === "node_cpu" ? "CPU ·" : "RAM ·"), "snapshot or heading missing");
        assert(comparison.closest("dialog").scrollWidth <= innerWidth, "comparison overflow");
        checkZoom(window.Chart.getChart(get("#utilization-history-plot canvas")), () => {
          assert(markers().length === 1, "events outside zoom window");
          assert(values(0) === "60%,95%,60%" && values(1) === "—,—,—", "zoom did not update comparison");
        });
        assert(values(0) === "54%,95%,80%", "zoom reset lost average");
        get("#utilization-history .job-details-header button").click();
        assert(!markers().length, "event markers leaked on close");
        assert(comparison.hidden && !comparison.childElementCount, "comparison leaked on close");
      }
      get("#open-settings").click();
      openThresholds.click();
      form.querySelector('button[type="button"]').click();
      form.requestSubmit();
      assert(get("#current-thresholds").textContent === "70% / 90%", "default thresholds not restored");
      document.body.dataset.browserResult = "passed";
      return;
    }
    if (location.search.endsWith("grouping")) {
      get('[aria-controls="nodes-view"]').click();
      await waitFor(() => get(".node-card"), "grouping fixture missing");
      const picker = get("#node-group-by");
      const group = value => {
        picker.value = value;
        picker.dispatchEvent(new Event("change", { bubbles: true }));
      };
      const headings = () => [...document.querySelectorAll("[data-node-group]")];
      const names = () => [...document.querySelectorAll(".node-card-trigger")].map(b => b.dataset.nodeName).join();
      if (sessionStorage.getItem("test-grouping")) {
        assert(picker.value === "extra:versionOS" && headings().length === 3, "grouping lost on reload");
        group("");
        assert(!headings().length && names() === "node1,node2,node3", "ungroup failed");
        document.body.dataset.browserResult = "passed";
        return;
      }
      assert(!headings().length, "grouping should be optional");
      group("queue");
      assert(headings().length === 3 && names() === "node1,node2,node1,node3", "queue membership or missing group");
      const copies = [...document.querySelectorAll('[data-node-name="node1"]')].map(b => b.closest(".node-card"));
      assert(copies.map(card => card.querySelector(".node-card-slots meter").value).join() === "3,8", "incorrect queue slots");
      copies[1].querySelector(".node-card-select").click();
      assert(document.querySelectorAll(".node-card-select:checked").length === 2 &&
        get("#node-selected-slots").textContent.includes("11 / 20"), "repeated node counted twice");
      get('[data-node-name="node3"]').dispatchEvent(new MouseEvent("click", { shiftKey: true }));
      assert(!get('[data-node-name="node2"]').closest(".node-card").querySelector("input").checked, "wrong range anchor");
      headings()[0].click();
      assert(names() === "node1,node3", "collapse failed");
      get('[data-node-view="table"]').click();
      assert(get(".node-table .node-group-heading th").colSpan === 8 && names() === "node1,node3", "table lost groups");
      headings()[0].click();
      get('[data-node-view="heatmap"]').click();
      group("status");
      assert(headings().length === 2 && names() === "node3,node1,node2", "status grouping failed");
      group("architecture");
      assert(names() === "node2,node3,node1", "architecture grouping failed");
      group("extra:gpu");
      assert(headings().length === 2, "complex grouping failed");
      assert([...get("#node-group-complexes").children].every(option => option.value === "extra:" + option.text),
        "grouping must preserve configured complex names");
      group("extra:versionOS");
      assert(names() === "node2,node1,node3" && document.documentElement.scrollWidth <= innerWidth, "numeric complex order or layout");
      sessionStorage.setItem("test-grouping", "1");
      location.reload();
      return;
    }
    if (location.search.endsWith("trends")) {
      const { searchCatalog } = await import("/cluster-views.js");
      get('[aria-controls="nodes-view"]').click();
      await waitFor(() => get(".node-card"), "missing trend fixture");
      const time = Date.now();
      let polls = 0;
      const refresh = async sample => {
        trendSample = sample;
        const now = time + ++polls * 90000;
        Date.now = () => now;
        await searchCatalog("nodes");
      };
      assert(!get(".node-trend"), "trend on first load");
      await refresh(1);
      const arrow = selector => get(selector + " .node-trend")?.textContent;
      assert(arrow('[data-spark="node_cpu"]') === "↑" && arrow('[data-spark="node_ram"]') === "↓" &&
        arrow(".node-slot-percent") === "↑" && arrow(".node-card-load") === "↓", "incorrect trends");
      checkTooltip(get('[data-spark="node_cpu"] .node-trend'));
      await refresh(1);
      assert(arrow('[data-spark="node_cpu"]') === "↑", "duplicate poll erased comparison");
      get('[data-node-view="table"]').click();
      assert(arrow(".node-table td:nth-child(7)") === "↑", "table swap trend missing");
      get('[data-node-view="heatmap"]').click();
      assert(arrow(".node-heatmap") === "↑", "heatmap lost trend");
      get('[data-node-view="cards"]').click();
      get('#node-queue-filter input[value="a.q"]').click();
      assert(!arrow(".node-slot-percent") && arrow(".node-card-load") === "↓", "queue filter changed baseline");
      await refresh(2);
      assert(!get(".node-trend"), "unchanged metrics have arrows");
      await refresh(3);
      assert(!get(".node-trend"), "stale snapshot has arrows");
      document.body.dataset.browserResult = "passed";
      return;
    }
    if (location.search.endsWith("sparklines")) {
      // Chrome's virtual clock can advance without painting a frame after scrolling.
      // Deliver intersections from actual card bounds at each test viewport.
      let updateViewport;
      window.IntersectionObserver = class {
        targets = new Set();
        constructor(callback) {
          updateViewport = () => callback([...this.targets].map(target => {
            const rect = target.getBoundingClientRect();
            return { target, isIntersecting: rect.bottom > 0 && rect.top < innerHeight };
          }), this);
        }
        observe(target) { this.targets.add(target); }
        disconnect() { this.targets.clear(); }
        takeRecords() { return []; }
      };
      get('[aria-controls="nodes-view"]').click();
      await waitFor(() => get(".node-card"), "node cards missing");
      updateViewport();
      await waitFor(() => get(".node-card .node-spark path"), "visible node history missing");
      const cards = document.querySelectorAll(".node-card");
      assert(cards[0].querySelector('[data-spark="node_ram"]').firstElementChild.textContent === "RAM" &&
        cards[0].querySelector('[data-spark="node_ram"] .node-reading').textContent.replace(/\s/g, "") === "25%" &&
        cards[0].querySelector(".node-ram-amount").textContent === "1G / 4G", "RAM percentage or usage missing");
      assert([...cards[0].querySelectorAll(".node-spark")].every(spark => !spark.textContent &&
        spark.querySelector(".spark-area").getAttribute("d").split("Z").length === 3), "sparkline fill crossed gaps");
      for (const graph of cards[0].querySelectorAll(".node-spark")) {
        const bounds = graph.getBoundingClientRect();
        const bar = graph.nextElementSibling.getBoundingClientRect();
        assert(bounds.bottom === bar.top && bounds.width === bar.width, "graph and utilization bar are misaligned");
      }
      const cpuGraph = cards[0].querySelector('[data-spark="node_cpu"] .node-spark');
      const stops = [...cpuGraph.querySelectorAll("stop")];
      assert(stops.map(stop => stop.dataset.usage).join() === "low,low,medium,medium,high" &&
        new Set(stops.map(stop => getComputedStyle(stop).stopColor)).size === 3, "missing CPU threshold colors");
      assert(cpuGraph.querySelector(".spark-area").getAttribute("fill") ===
        cpuGraph.querySelector(".spark-line").getAttribute("stroke"), "threshold colors differ between fill and line");
      const line = metric => cards[0].querySelector(`[data-spark="node_${metric}"] .spark-line`).getAttribute("d");
      assert(line("cpu").includes("L") && line("cpu").split("M").length === 3 &&
        line("cpu") !== line("ram"), "incorrect sparkline values or gaps");
      assert(!cards[1].querySelector(".node-spark") && cards[1].querySelector("meter"), "empty history affected meters");
      assert(sparkRequests.every(q => q.getAll("name").length <= 12 && !q.getAll("name").includes("host-59")) &&
        sparkRequests.some(q => q.getAll("name").length > 1), "node history was not batched by visibility");
      cards[59].scrollIntoView({ behavior: "instant" });
      updateViewport();
      await waitFor(() => cards[59].querySelector(".node-spark"), "scrolled node history missing");
      const toggle = get("#node-sparklines");
      assert(toggle.checked, "mini charts disabled by default");
      toggle.click();
      assert(!get(".node-spark") && get(".node-card meter"), "hiding charts affected meters");
      assert(new URLSearchParams(sessionStorage.getItem("ageui.filters")).get(toggle.id) === "off",
        "mini chart preference not saved");
      toggle.click();
      get(".node-card").scrollIntoView({ behavior: "instant" });
      updateViewport();
      await waitFor(() => get(".node-card .node-spark"), "mini charts did not return");
      get('[data-node-view="table"]').click();
      assert(!get(".node-spark"), "table contains sparklines");
      document.body.dataset.browserResult = "passed";
      return;
    }
    if (["selection", "mobile-views"].includes(new URLSearchParams(location.search).get("test"))) {
      get('[aria-controls="nodes-view"]').click();
      await waitFor(() => get(".node-card"), "node selection fixture missing");
      if (mobile) {
        const heading = get("#node-overview-ram");
        const original = heading.textContent;
        heading.replaceChildren("RAM", document.createElement("br"), "utilization");
        const cpu = get("#node-cpu-history-trigger").getBoundingClientRect();
        const ram = get("#node-ram-history-trigger").getBoundingClientRect();
        assert(cpu.height > 0 && cpu.top === ram.top && cpu.bottom === ram.bottom, "misaligned node charts");
        heading.textContent = original;
      }
      const cards = () => [...document.querySelectorAll(".node-card-trigger")];
      const checked = () => document.querySelectorAll(".node-card-select:checked").length;
      for (const button of document.querySelectorAll("[data-node-view]")) checkTooltip(button);
      const only = get("#node-only-selected");
      if (!sessionStorage.getItem("test-node-selection")) {
        cards()[0].dispatchEvent(new MouseEvent("click", { ctrlKey: true }));
        cards()[2].dispatchEvent(new MouseEvent("click", { shiftKey: true }));
        assert(checked() === 3 && !get("#node-details").open, "range selection failed");
        get('[data-node-view="table"]').click();
        assert(document.documentElement.scrollWidth <= innerWidth, "table overflow");
        assert(checked() === 3 && get(".node-table tbody").rows.length === 3, "table lost selection");
        get('[data-node-sort="cpu_percent"]').click();
        assert(cards()[0].dataset.nodeName.startsWith("node2"), "ascending CPU sort failed");
        get('[data-node-sort="cpu_percent"]').click();
        assert(get("#node-sort-order").value === "desc" && cards()[0].dataset.nodeName.startsWith("node1"), "descending CPU sort failed");
        get('[data-node-sort="name"]').click();
        get('[data-node-view="heatmap"]').click();
        assert(checked() === 3 && get('.node-heatmap [data-heat="down"]'), "heatmap lost selection or availability");
        const size = get("#node-heat-size");
        size.value = "small";
        size.dispatchEvent(new Event("change"));
        assert(get(".node-heatmap").dataset.size === "small", "heatmap size failed");
        const metric = get("#node-heat-metric");
        metric.value = "swap_utilization";
        metric.dispatchEvent(new Event("change"));
        assert(get('.node-heatmap [data-heat="high"]') && get('.node-heatmap [data-heat="missing"]'), "swap heat levels missing");
        cards()[1].click();
        assert(get("#node-details").open, "heatmap details failed");
        get("#node-details").close();
        get('[data-node-view="cards"]').click();
        assert(checked() === 3, "cards lost selection");
        get("#node-selection [data-clear-nodes]").click();
        const search = get("#node-name-search");
        search.value = "node1, node2.example.org";
        search.dispatchEvent(new Event("input"));
        assert(cards().length === 2 && !get("#node-name-menu").hidden, "comma search failed");
        get("#node-select-all").click();
        assert(checked() === 2 && get("#node-selected-slots").textContent.includes("11 / 48"), "selection summary failed");
        get('[data-node-view="heatmap"]').click();
        assert(cards().length === 2 && checked() === 2, "heatmap lost filters");
        only.click();
        assert(!search.value && cards().length === 2, "show only selected failed");
        sessionStorage.setItem("test-node-selection", "1");
        location.reload();
        return;
      }
      assert(get('.node-heatmap[data-size="small"]') && get("#node-heat-metric").value === "swap_utilization", "heatmap settings lost on reload");
      get('[data-node-view="cards"]').click();
      assert(only.checked && checked() === 2 && cards().length === 2, "node selection lost on reload");
      if (location.search.endsWith("mobile-views")) {
        assert(document.documentElement.scrollWidth <= innerWidth, "node views overflow");
        document.body.dataset.browserResult = "passed";
        return;
      }
      get('[data-compare="node_cpu"]').click();
      await waitFor(() => window.Chart.getChart(get("#utilization-history-plot canvas"))?.data.datasets.length === 2,
        "comparison did not use both nodes");
      const canvas = get("#utilization-history-plot canvas");
      clickBackdrop(get("#utilization-history"));
      assert(!get("#utilization-history").open && !window.Chart.getChart(canvas) &&
        document.activeElement === get('[data-compare="node_cpu"]'), "chart backdrop did not clean up or restore focus");
      only.click();
      get(".node-card-select").click();
      get("#node-name-toggle").click();
      const selectedLabel = get("#node-name-menu input:checked").parentElement;
      assert(selectedLabel.textContent === "node2" && !selectedLabel.hasAttribute("title"), "node picker label not shortened");
      assert(checked() === 1 && get("#node-name-menu input:checked").value === "node2.example.org", "node picker out of sync");
      get("#node-events").click();
      await waitFor(() => document.querySelector("#events-feed details"), "selected node events missing");
      assert(!get("#events-node-selection").hidden && get("#events-feed").textContent.includes("node2") &&
        !get("#events-feed").textContent.includes("node3"), "event node filter failed");
      get('[aria-controls="nodes-view"]').click();
      get("#reset-node-filters").click();
      assert(!checked() && get("#node-selection").hidden, "selection reset failed");
      document.body.dataset.browserResult = "passed";
      return;
    }
    if (new URLSearchParams(location.search).get("test") === "zone") {
      get("#open-settings").click();
      const trigger = get('[data-open-panel="timezone"]');
      trigger.click();
      const search = get("#timezone-panel input");
      assert(document.activeElement === search && get('#profile-timezone [value="Europe/Moscow"]'), "time zone picker missing");
      if (!fixtureZone) {
        search.value = "no-such-zone";
        search.dispatchEvent(new Event("input"));
        assert(!get("#timezone-panel .language-empty").hidden, "no empty state");
        get("#timezone-panel [data-back-settings]").click();
        assert(document.activeElement === trigger, "time zone back button lost focus");
        trigger.click();
        assert(!search.value, "time zone search was not reset");
        search.value = "new york";
        search.dispatchEvent(new Event("input"));
        const matches = document.querySelectorAll("#profile-timezone li:not([hidden]) button");
        assert(matches.length === 1 && matches[0].value === "America/New_York", "time zone filter failed");
        matches[0].click();
        return;
      }
      assert(get('#profile-timezone [aria-current="true"]').value === "America/New_York" &&
        get("#report-zone").textContent === fixtureZone, "profile zone not restored for reports");
      const clock = await import("/time-zone.js");
      assert(clock.wallTime(Date.UTC(2026, 2, 8, 4)) === "2026-03-07T23:00:00" &&
        clock.dayStart(new Date(2026, 2, 9)) - clock.dayStart(new Date(2026, 2, 8)) === 23 * 3600 &&
        Number.isNaN(clock.wallSeconds("2026-03-08T02:30")) &&
        clock.wallSeconds("2026-11-01T01:30") === Date.UTC(2026, 10, 1, 5, 30) / 1000, "profile time zone or DST handling failed");
      document.body.dataset.browserResult = "passed";
      return;
    }
    const linked = new URLSearchParams(location.search);
    if (sessionStorage.getItem("test-linked-tab-reload")) {
      sessionStorage.removeItem("test-linked-tab-reload");
      assert(!get("#events-view").hidden && !get("#node-details").open && !get("#queue-details").open,
        "reload reopened the linked card instead of restoring the selected tab");
      document.body.dataset.browserResult = "passed";
      return;
    }
    if (linked.has("queue") || linked.has("node")) {
      const kind = linked.has("queue") ? "queue" : "node";
      await waitFor(() => get(`#${kind}-details`).open, `linked ${kind} card did not open`);
      const expected = kind === "queue" ? "compute.q" : "node1";
      assert(get(`#${kind}-details-heading`).textContent === expected, `wrong linked ${kind} card opened`);
      assert(document.title === (kind === "queue" ? "Queues · AgeUI" : "Nodes · AgeUI"),
        "deep link did not set the browser tab title");
      get(`#${kind}-details .job-details-header button[type=submit]`).click();
      get('[aria-controls="events-view"]').click();
      await waitFor(() => document.querySelector("#events-feed code a"), "event object did not render");
      assertGridText("#events-feed code a");
      assertGridText("#events-feed details p");
      const target = new URL(get("#events-feed code a").href);
      assert(target.origin === location.origin && target.pathname === "/" && !target.hash &&
        target.searchParams.size === 1 && target.searchParams.get("queue") === gridText + "&node=other#part",
        "event queue name changed the link destination or parameters");
      const objects = [...document.querySelectorAll("#events-feed code")].map(link => link.textContent);
      assert(objects.includes("node1") && objects.filter(name => name === "compute.q").length === 1 &&
        get('#events-feed code a[href="/?node=node1"]').closest("li").querySelector("details ul li").textContent.includes("compute.q · 12 → 16"),
        "missing queue summary or host details");
      const typeFilter = get("#events-type");
      typeFilter.value = "queue";
      typeFilter.dispatchEvent(new Event("change"));
      const queueRow = get('#events-feed code a[href="/?queue=compute.q"]').closest("li");
      assert(queueRow.querySelector("code").textContent === "compute.q" &&
        queueRow.querySelector("summary").textContent.includes("100 → 96") &&
        queueRow.querySelector("p").textContent.includes("100 → 96 (-4)") &&
        queueRow.querySelectorAll("details li").length === 2 &&
        queueRow.querySelector('a[href="/?node=node2.example.org"]').textContent === "node2",
        "queue totals or per-node breakdown incorrect");
      assert(!document.querySelector('#events-feed code a[href="/?node=event-host"]') &&
        !get("#events-feed").textContent.includes(" @ "), "host alarm in queue filter");
      typeFilter.value = "node";
      typeFilter.dispatchEvent(new Event("change"));
      const hostLink = get('#events-feed code a[href="/?node=event-host"]');
      assert(hostLink.textContent === "event-host" &&
        hostLink.closest("li").querySelector('details a[href="/?queue=batch"]') &&
        !document.querySelector('#events-feed code a[href="/?queue=compute.q"]'), "alarm should link to the host with the queue in details");
      typeFilter.value = "";
      typeFilter.dispatchEvent(new Event("change"));
      const codes = [...document.querySelectorAll("#events-feed details p")].map(p => p.textContent);
      assert(codes.includes("a → - · qhost") && codes.includes("- → au · qhost"), "missing queue state transitions");
      assert(codes.includes("1 hr 2 min 3 sec · qstat"), "incorrect ungrouped recovery duration");
      const levels = [...document.querySelectorAll("#events-feed summary .event-indicator")].map(icon => icon.dataset.level);
      assert(["info", "warning", "error", "recovery"].every(level => levels.includes(level)), "missing event levels");
      for (const icon of document.querySelectorAll("#events-feed summary .event-indicator")) {
        const glyph = getComputedStyle(icon, "::before");
        assert(glyph.fontFamily.includes("Semantic UI Icons") && glyph.content !== "none" && icon.getAttribute("aria-label") && !icon.title,
          "event indicator missing Semantic UI glyph or label");
      }
      const chain = get('#events-feed code a[href="/?node=node6"]').closest("li");
      assert(objects.filter(name => name === "node6").length === 2 &&
        chain.querySelector("summary").textContent.includes("0 hr 2 min 0 sec") &&
        chain.querySelectorAll(".event-start").length === 2 &&
        chain.textContent.includes("- → au → a → -") && chain.querySelector(".event-load"),
        "intermediate queue state lost or separate queue merged");
      const grouped = chain.querySelector("details");
      grouped.open = true;
      grouped.dispatchEvent(new Event("toggle"));
      await waitFor(() => grouped.querySelector("canvas") && window.Chart.getChart(grouped.querySelector("canvas")),
        "grouped event chart missing");
      const incidentChart = window.Chart.getChart(grouped.querySelector("canvas"));
      const end = Date.parse(chain.querySelector("time").dateTime) / 1000;
      const markers = grouped.querySelectorAll(".event-markers span");
      assert(incidentChart.scales.x.min === end - 120 && incidentChart.scales.x.max === end &&
        incidentChart.data.datasets[0].data.length === 3 && markers.length === 3 &&
        markers[0].textContent.includes("- → au") && markers[1].textContent.includes("au → a") &&
        markers[2].textContent.includes("a → -") && markers[2].classList.contains("recovery"),
        "incorrect grouped chart limits or transition markers");
      checkZoom(incidentChart);
      grouped.open = false;
      const recovery = get("#events-feed .event-start").closest("details");
      assert(recovery.querySelector('.event-start [data-level="error"]') && recovery.querySelector(".event-load") &&
        recovery.querySelector("summary").textContent.includes("0 hr 1 min 0 sec") && objects.filter(name => name === "node3").length === 1 &&
        objects.includes("event-host"), "incorrect incident grouping");
      get("#events-group").click();
      assert(!document.querySelector(".event-start") &&
        document.querySelectorAll('#events-feed code a[href="/?node=node6"]').length === 4 &&
        [...document.querySelectorAll("#events-feed code a")].filter(link => link.textContent === "node3").length === 2,
        "separate incident entries not restored");
      get("#events-group").click();
      const alarm = get("#events-feed .event-load").closest("details");
      assert(!alarm.querySelector("canvas"), "event graph loaded before expansion");
      alarm.open = true;
      alarm.dispatchEvent(new Event("toggle"));
      await waitFor(() => alarm.querySelector("canvas") && window.Chart.getChart(alarm.querySelector("canvas")), "event chart not rendered");
      const graph = window.Chart.getChart(alarm.querySelector("canvas"));
      checkUsageBands(graph);
      assert(graph.data.datasets[0].data[0].y === 91 && graph.data.datasets[1].data[0].y === 80 &&
        alarm.querySelector("dd").textContent === "17" && alarm.querySelector(".event-markers .outage"),
        "incorrect node context or missing outage marker");
      alarm.open = false;
      alarm.dispatchEvent(new Event("toggle"));
      assert(!graph.canvas && !alarm.querySelector("canvas"), "event chart was retained after closing");
      const updated = new URLSearchParams(location.search);
      assert(!updated.has("queue") && !updated.has("node") && updated.get("source") === "events",
        "switching tabs did not clear the deep link while preserving other parameters");
      sessionStorage.setItem("test-linked-tab-reload", kind);
      location.reload();
      return;
    }
    if (archiveFixture) {
      const footer = get("#history-archive-footer");
      await waitFor(() => footer.dataset.state === "loading" && footer.getAttribute("aria-label").includes("62%"),
        "archive progress did not render");
      const lastRefresh = get("#last-refresh");
      const refresh = get("#refresh-jobs");
      assert(footer.checkVisibility() && footer.querySelector(".icon-archive") &&
        !footer.textContent.trim() && !lastRefresh.textContent.trim() && !refresh.textContent.trim() &&
        footer.nextElementSibling === lastRefresh.parentElement && lastRefresh.nextElementSibling === refresh,
        "footer should show archive and time icons before the refresh button");
      get('[aria-controls="queues-view"]').click();
      assert(!lastRefresh.checkVisibility() && !refresh.checkVisibility() && footer.checkVisibility(),
        "only archive should remain outside the jobs tab");
      get('[aria-controls="my-jobs-view"]').click();
      get("#show-job-history").click();
      const report = get("#history-report");
      await waitFor(() => !report.hidden && footer.dataset.state === "ready" &&
        lastRefresh.dataset.state === "ready", "archive report did not become available");
      footer.focus({ preventScroll: true });
      const tooltip = get(".table-tooltip:not([hidden])");
      assert(tooltip?.textContent.includes("History archive updated") && tooltip.textContent.includes("2026"),
        "archive update tooltip did not show the full date");
      footer.blur();
      assert(page() === "Page 1" && !get("#history-next").disabled && get("#history-previous").disabled,
        "archive navigation should work without an exact page count");
      get("#history-next").click();
      await waitFor(() => page() === "Page 2" && get("#history-next").disabled, "archive did not reach its last page");
      assert(historyRequests.at(-1)?.get("cursor") === "next-page" && !historyRequests.at(-1)?.has("page"),
        "archive next page used an offset instead of a cursor");
      get("#history-previous").click();
      await waitFor(() => page() === "Page 1" && !get("#history-next").disabled, "archive did not return to first page");
      assert(historyRequests.at(-1)?.get("cursor") === "previous-page" && !historyRequests.at(-1)?.has("page"),
        "archive previous page used an offset instead of a cursor");
      const archivedJob = trigger();
      archivedJob.focus();
      archivedJob.click();
      await waitFor(() => !get("#job-executions").hidden, "archive summary did not load");
      const jobReport = get("#job-report button");
      assert(jobReport?.checkVisibility() && !jobReport.closest(".job-details-content") &&
        jobReport.textContent.includes("Generate report") && jobReport.textContent.includes("PDF"),
        "completed job report action missing from the fixed header");
      jobReport.click();
      const options = get(".pdf-options");
      assert(options.open && !options.querySelector('[name="command"]').checked, "command should require explicit consent");
      const preset = options.querySelector("select");
      preset.value = "Share";
      preset.dispatchEvent(new Event("change"));
      assert(options.querySelector('[name="privacy"]').checked && options.querySelector('[name="command"]').disabled &&
        options.querySelector('[name="events"]').disabled, "sharing exposed private sections");
      options.querySelector("button").click();
      // Chrome's virtual clock can skip the frame that dispatches close.
      assert(!options.open, "cancel did not close the PDF dialog");
      options.dispatchEvent(new Event("close"));
      await waitFor(() => !get(".pdf-options"), "PDF dialog did not close");
      assert(!get("#job-execution-list").children.length, "closed execution list loaded eagerly");
      get("#job-executions summary").click();
      await waitFor(() => get("#job-execution-list").children.length > 0, "archive execution records did not load");
      assert(!executionQueries.length && get("#job-report button") && get("#job-execution-list button[type=button]"),
        "node history must only load on explicit export");
      const { executionPDF, diagnose } = await import("/execution-report.js");
      const record = { node: "node2.example.org", queue: "compute.q", start_time: 1700000100, end_time: 1700000200 };
      const signal = new AbortController().signal;
      const analysis = diagnose({...record, runtime_seconds:100, accounting:[{name:"slots",value:"4"}], cpu_seconds:20}, [
        { at: record.start_time - 60, end: record.start_time + 239, cpuPeak:100 },
        { at: record.start_time, end: record.start_time, ram:95, swap:80, occupancy:100, normalized:1 },
        { at: record.end_time + 1, end: record.end_time + 1, cpu:99 },
      ], [{at:new Date(record.start_time * 1000).toISOString(),kind:"node_unreachable"}]);
      assert(analysis.measured && analysis.findings.length === 6 && !analysis.findings.some(f => f.field === "cpu"),
        "incorrect thresholds or context samples attributed to the job");
      assert(!diagnose(record, [], null).measured, "missing measurements treated as zero");
      const taskPDF = await executionPDF(job, record, signal);
      const query = executionQueries[0];
      assert(query.get("name") === record.node && Number(query.get("from")) <= record.start_time - 300 &&
        Number(query.get("to")) === record.end_time + 301 && !taskPDF.error &&
        (await taskPDF.blob.text()).includes("/ToUnicode"), "execution graph used the wrong host or interval");
      const missing = await executionPDF(job, { ...record, node: "missing" }, signal);
      assert(missing.error === "utilizationHistoryEmpty" && missing.blob.type === "application/pdf",
        "missing metrics prevented execution export");
      const archiveDetails = get("#job-details");
      archiveDetails.close();
      // The native close event is queued for a rendering frame, which the
      // virtual clock can skip. Exercise its cleanup handler explicitly.
      archiveDetails.dispatchEvent(new Event("close"));
      assert(!archiveDetails.open && document.activeElement === archivedJob &&
        !get("#job-execution-list").children.length, "closing archive details did not restore focus and release executions");
      assert(get("#history-last").disabled, "last page jump was enabled before the total arrived");
      const pageSuffix = get("#history-page-suffix");
      assert(pageSuffix.textContent === "/" && pageSuffix.querySelector(".history-page-spinner")?.checkVisibility(),
        "pending archive count did not show a spinner after the slash");
      assert(get("#history-outcomes").hidden, "premature outcomes");
      completeArchiveCount();
      await waitFor(() => page() === "Page 1/2" && !get("#history-last").disabled, "archive did not show the total page count");
      assert(!pageSuffix.querySelector(".history-page-spinner") && pageSuffix.textContent === "/2",
        "archive page total did not replace the spinner");
      assert(get("#history-outcomes").checkVisibility() && get("#history-outcomes .history-code-success").textContent.includes("19") &&
        get("#history-outcomes .history-code-error").textContent.includes("3"), "missing snapshot outcomes");
      const seriesRequests = () => historyRequests.filter(params => params.get("pagination") === "timeline");
      const bars = () => window.Chart.getChart(get(".history-bars"));
      assert(!seriesRequests().length, "closed charts requested data");
      get("#history-charts summary").click();
      await waitFor(() => bars()?.data.datasets[0].data.join() === "19,0", "archive chart missing");
      assert(window.Chart.getChart(get(".history-ring")).data.datasets[0].data.join() === "19,3" &&
        seriesRequests()[0].get("cursor") === "archive-snapshot" && seriesRequests()[0].has("timezone"),
        "chart did not use filtered snapshot");
      get("#history-last").click();
      await waitFor(() => page() === "Page 2/2" && get("#history-last").disabled, "last page jump did not navigate");
      assert(historyRequests.at(-1)?.get("cursor") === "last-page" && !historyRequests.at(-1)?.has("page"),
        "last page jump did not use the archive cursor");
      get("#history-first").click();
      await waitFor(() => page() === "Page 1/2" && get("#history-first").disabled, "first page jump did not navigate");
      const archivePageInput = get("#history-page-input");
      archivePageInput.value = "2";
      archivePageInput.dispatchEvent(new Event("change"));
      await waitFor(() => page() === "Page 2/2" && get("#history-next").disabled, "direct archive page navigation failed");
      assert(historyRequests.at(-1)?.get("cursor") === "last-page" && !historyRequests.at(-1).has("page"), "direct jump ignored known cursor");
      assert(seriesRequests().length === 1, "paging refetched charts");
      get("#history-queue-filter summary").click();
      await waitFor(() => get('#history-queue-filter input[value="compute.q"]'), "archive queue options");
      get('#history-queue-filter input[value="compute.q"]').click();
      get('#history-queue-filter input[value="batch.q"]').click();
      get("#history-node-filter summary").click();
      const short = get('#history-node-filter input[value="node1.example.org"]');
      assert(short.parentElement.textContent === "node1", "history node includes domain");
      short.click();
      await waitFor(() => historyRequests.at(-1)?.getAll("queue_is").join() === "compute.q,batch.q" &&
        historyRequests.at(-1).get("node_is") === short.value, "combined selection");
      await waitFor(() => bars()?.data.datasets[0].data[0] === 1, "charts not refreshed after filtering");
      assert(seriesRequests().at(-1).getAll("queue_is").join() === "compute.q,batch.q", "chart lost queues");
      get("#history-charts summary").click();
      await waitFor(() => !bars(), "closed chart not released");
      report.click();
      const form = get("#report-form");
      assert(!get("#reports-view").hidden && new FormData(form).getAll("queue_is").join() === "compute.q,batch.q" &&
        document.title === "Reports · AgeUI", "history did not open a filtered report");
      const calendar = get("#report-calendar");
      assert(calendar.closest(".cluster-intro") && !form.querySelector('input[type="date"]') &&
        get("#report-calendar-status").textContent === get("#history-calendar-status").textContent,
        "report did not inherit the history calendar selection");
      calendar.querySelector('[data-calendar-preset="week"]').click();
      assert(calendar.querySelector('[data-calendar-preset="week"]').getAttribute("aria-pressed") === "true",
        "report preset not selected");
      calendar.querySelector("[data-calendar-reset]").click();
      assert(form.querySelector('[type="submit"]').disabled, "empty report period allowed");
      const chooseMonth = (field, value) => {
        const input = calendar.querySelector(field);
        input.value = value;
        input.dispatchEvent(new Event("change"));
      };
      chooseMonth("[data-calendar-year]", "2026");
      chooseMonth("[data-calendar-month]", "0");
      const pickDay = day => calendar.querySelectorAll("[data-calendar-grid] button")[day - 1].click();
      pickDay(1);
      pickDay(31);
      form.requestSubmit();
      await waitFor(() => get("#report-results tbody").textContent.includes("compute.q"), "archive report did not render");
      assert(get("#report-results tbody td:last-child .job-cell-value").textContent === "2", "CPU seconds were not shown as hours");
      assert([...get("#report-totals").querySelectorAll("dd")].map(el => el.textContent).join() === "1,2,1,2",
        "report confused jobs, executions or hours");
      form.elements.group.value = "week";
      form.elements.analytics.checked = true;
      form.requestSubmit();
      await waitFor(() => get("#report-results tbody").textContent.includes("2025-12-29"), "weekly report missing");
      const { metricValue } = await import("/metric-value.js");
      for (const [locale, text] of [["en", "1,234.567"], ["ru", "1 234,567"], ["es", "1.234,567"]]) {
        const metric = metricValue(text, locale);
        assert(metric.textContent === text && metric.querySelector(".metric-fraction").textContent === "567",
          "incorrect decimal separator for " + locale);
      }
      const fraction = get("#report-totals .metric-fraction");
      assert(fraction.textContent === "125" && parseFloat(getComputedStyle(fraction).fontSize) <
        parseFloat(getComputedStyle(fraction.parentElement).fontSize), "report fractional digits");
      assert(get("#report-totals").textContent.includes("91") && document.querySelectorAll("#report-charts canvas").length === 3,
        "detailed statistics or charts missing");
      const { reportCSV, usageSeries } = await import("/report-series.js");
      const series = usageSeries([{ period: "2026-01", jobs: 3, runtime_seconds: 3600, cpu_seconds: 7200 }],
        new Intl.NumberFormat("en", { maximumFractionDigits: 3 }));
      assert(series[0].axis.labels.join() === "0,1,2,3" &&
        series[1].axis.labels.at(-1) === "1" && series[1].axis.ceiling === 3600 &&
        series[2].axis.labels.at(-1) === "2", "report chart axes must use integer job counts and hours");
      const csv = reportCSV([{ queue: '=cmd,"x"', period: "2026-01", stats: { wait_p95_seconds: 91 } }]);
      assert(csv.includes(`"'=cmd,""x"""`) && csv.includes("wait_p95_seconds") && csv.includes(",91,"), "invalid report CSV");
      get("#report-download").click();
      const summaryOptions = get(".pdf-options");
      assert(summaryOptions.open && summaryOptions.querySelector('[name="stats"]') &&
        !summaryOptions.querySelector('[name="command"]'), "wrong summary template sections");
      summaryOptions.querySelector("button").click();
      // Chrome's virtual clock can skip the frame that dispatches close.
      assert(!summaryOptions.open, "cancel did not close the PDF dialog");
      summaryOptions.dispatchEvent(new Event("close"));
      await waitFor(() => !get(".pdf-options"), "summary PDF options did not close");
      const { reportPDF } = await import("/report-pdf.js");
      const pdf = await reportPDF({
        title: "Отчёт", period: "January 2026", filters: ["compute"], note: "test",
        totals: ["1", "2", "1", "2"], headers: ["Month", "Queue", "Jobs", "Records", "Hours", "CPU"],
        rows: Array(32).fill(["Jan", "compute.q", "1", "2", "1", "2"]),
      });
      const pdfText = await pdf.text();
      assert(pdf.type === "application/pdf" && pdfText.startsWith("%PDF-") &&
        /\/Count 2\b/.test(pdfText) && pdfText.includes("/ToUnicode") && !pdfText.includes("/Subtype /Image") && pdfText.trimEnd().endsWith("%%EOF"), "invalid multipage PDF");
      get("#report-queue-filter summary").click();
      get('#report-queue-filter input[value="batch.q"]').click();
      assert(get("#report-results").hidden, "stale PDF available after changing filters");
      for (const [date, text] of [["2026-01-02", "Too many requests"], ["2026-01-03", "Request timed out"]]) {
        pickDay(Number(date.slice(-2)));
        pickDay(31);
        form.requestSubmit();
        await waitFor(() => get("#report-status").textContent.includes(text), "report failure not explained");
      }
      document.body.dataset.browserResult = "passed";
      return;
    }
    if (linked.get("test") === "filter-reload") {
      const stage = sessionStorage.getItem("test-filter-reload");
      const status = get('[data-job-status="running"]');
      const jobSearch = get("#job-name-search");
      const jobSlots = get("#job-slots-filter");
      const queueOption = get('#queue-filter input[value="compute.q"]');
      const historyForm = get("#history-filters");
      const search = historyForm.elements.q;
      const calendar = get("#history-calendar");
      const last30Days = calendar.querySelector('[data-calendar-preset="days30"]');
      const yesterday = calendar.querySelector('[data-calendar-preset="yesterday"]');
      const nodesTab = get('[aria-controls="nodes-view"]');
      const queuesTab = get('[aria-controls="queues-view"]');
      const queueReset = get("#reset-queue-filters");
      const jobReset = get("#reset-job-filters");
      const nodeReset = get("#reset-node-filters");
      function checkSortReset(kind, reset) {
        const sort = get("#" + kind + "-sort-by");
        const order = get("#" + kind + "-sort-order");
        sort.value = kind === "node" ? "cpu_percent" : "usage";
        sort.dispatchEvent(new Event("change", { bubbles: true }));
        assert(reset.getAttribute("aria-disabled") === "false", kind + " sort did not enable reset");
        order.value = "desc";
        order.dispatchEvent(new Event("change", { bubbles: true }));
        reset.click();
        assert(sort.value === "name" && order.value === "asc" && reset.getAttribute("aria-disabled") === "true",
          kind + " manual sort not reset");
      }
      const nodeSearch = get("#node-name-search");
      const architecture = get("#node-architecture-filter");
      if (!stage) {
        status.click();
        queueOption.click();
        jobSearch.value = "36";
        jobSearch.dispatchEvent(new Event("input"));
        jobSlots.querySelector('input[value="2"]').click();
        jobSlots.querySelector('input[value="4"]').click();
        get("#jobs-limit").value = "10";
        get("#jobs-limit").dispatchEvent(new Event("change"));
        get("#show-job-history").click();
        get("#history-limit").value = "50";
        get("#history-limit").dispatchEvent(new Event("change"));
        search.value = "sample";
        assert(last30Days.getAttribute("aria-pressed") === "true", "last 30 days was not selected by default");
        yesterday.click();
        search.dispatchEvent(new Event("input", { bubbles: true }));
        await waitFor(() => historyRequests.at(-1)?.get("q") === "sample", "history filter did not apply automatically");
        get("#history-queue-filter summary").click();
        await waitFor(() => get('#history-queue-filter input[value="batch.q"]'), "queue options");
        get('#history-queue-filter input[value="batch.q"]').click();
        queuesTab.click();
        await waitFor(() => get('#queues-view input[value="compute.q"]'), "queue options did not load");
        get('#queues-view input[value="compute.q"]').click();
        nodesTab.click();
        await waitFor(() => [...architecture.options].some(option => option.value === "lx-arm64"),
          "node architectures did not load");
        architecture.value = "lx-arm64";
        architecture.dispatchEvent(new Event("change", { bubbles: true }));
        nodeSearch.value = "node2";
        nodeSearch.dispatchEvent(new Event("input"));
        get('[data-node-availability="up"]').click();
        get('#node-queue-filter input[value="batch.q"]').click();
        sessionStorage.setItem("test-filter-reload", "restore");
        location.reload();
        return;
      }
      assert(get("#jobs-limit").value === "10" && get("#history-limit").value === "50" &&
        historyRequests[0]?.get("limit") === "50", "page sizes did not survive reload independently");
      if (stage === "restore") {
        assert(!get("#nodes-view").hidden && nodeSearch.value === "node2" && architecture.value === "lx-arm64",
          "node view and filters did not survive reload");
        assert(status.getAttribute("aria-pressed") === "true" && queueOption.checked &&
          jobSearch.value === "36" && [...jobSlots.querySelectorAll("input:checked")].map(input => input.value).join() === "2,4",
          "active job filters did not survive reload");
        assert(!get("#job-history").hidden && search.value === "sample" && yesterday.getAttribute("aria-pressed") === "true",
          "history view and filters did not survive reload");
        const today = new Date();
        const endOfYesterday = new Date(today.getFullYear(), today.getMonth(), today.getDate());
        const startOfYesterday = new Date(endOfYesterday);
        startOfYesterday.setDate(startOfYesterday.getDate() - 1);
        assert(historyRequests.some(params => params.get("q") === "sample" && params.get("queue_is") === "batch.q" &&
          params.get("ended_from") === String(startOfYesterday.getTime() / 1000) &&
          params.get("ended_before") === String(endOfYesterday.getTime() / 1000)),
        "restored history filters were missing from the request");
        await waitFor(() => get('#node-queue-filter input[value="batch.q"]') &&
          nodeReset.getAttribute("aria-disabled") === "false", "node reset did not activate");
        nodeReset.click();
        assert(!nodeSearch.value && !architecture.value &&
          get('[data-node-availability="up"]').getAttribute("aria-pressed") === "false" &&
          !get('#node-queue-filter input[value="batch.q"]').checked &&
          nodeReset.getAttribute("aria-disabled") === "true", "node reset did not clear all node filters");
        checkSortReset("node", nodeReset);
        queuesTab.click();
        await waitFor(() => get('#queues-view input[value="compute.q"]') &&
          queueReset.getAttribute("aria-disabled") === "false", "queue reset did not activate");
        queueReset.click();
        assert(!get('#queues-view input[value="compute.q"]').checked &&
          queueReset.getAttribute("aria-disabled") === "true", "queue reset did not clear all queue filters");
        checkSortReset("queue", queueReset);
        get('[aria-controls="my-jobs-view"]').click();
        get("#show-active-jobs").click();
        jobReset.focus();
        assert(get(".table-tooltip")?.textContent === "Reset filters", "reset tooltip did not open on focus");
        jobReset.click();
        assert(status.getAttribute("aria-pressed") === "false" && !queueOption.checked && !jobSearch.value &&
          !jobSlots.querySelector("input:checked") && jobReset.getAttribute("aria-disabled") === "true", "job reset did not clear all job filters");
        get("#show-job-history").click();
        get("#history-clear-filters").click();
        calendar.querySelector("[data-calendar-reset]").click();
        sessionStorage.setItem("test-filter-reload", "cleared");
        location.reload();
        return;
      }
      for (const kind of ["node", "queue"]) {
        assert(get("#" + kind + "-sort-by").value === "name" && get("#" + kind + "-sort-order").value === "asc",
          kind + " sort returned after reload");
      }
      assert(search.value === "" && calendar.querySelector("[data-calendar-reset]").disabled &&
        historyRequests.length > 0 && historyRequests.every(params => !params.has("q") && !params.has("queue_is") && !params.has("ended_before")),
      "cleared history filters returned after reload");
      assert(status.getAttribute("aria-pressed") === "false" && !queueOption.checked &&
        !jobSearch.value && !jobSlots.querySelector("input:checked") && !nodeSearch.value && !architecture.value,
        "reset filters returned after reload");
      document.body.dataset.browserResult = "passed";
      return;
    }
    assert(get("#history-archive-footer").hidden, "disabled archive showed a footer separator");
    const topbar = get(".topbar");
    const mobileTitle = get(".mobile-view-title");
    const toolbar = get(".cluster-toolbar");
    const settingsTrigger = get("#open-settings");
    assert((getComputedStyle(toolbar).position === "fixed") === mobile, "cluster navigation used the wrong positioning");
    assert((getComputedStyle(mobileTitle).display !== "none") === mobile &&
      (getComputedStyle(get(".brand-name")).display === "none") === mobile,
      "the header did not switch between the app name and the mobile tab title");
    if (mobile) {
      const bounds = toolbar.getBoundingClientRect();
      const topbarBounds = topbar.getBoundingClientRect();
      const expandedFont = parseFloat(getComputedStyle(mobileTitle).fontSize);
      const mark = get(".topbar .mark").getBoundingClientRect();
      const titleBounds = mobileTitle.getBoundingClientRect();
      const searchBounds = get("#open-search").getBoundingClientRect();
      const profileBounds = settingsTrigger.getBoundingClientRect();
      assert(mark.width > 0 && mark.right < titleBounds.left && titleBounds.right < searchBounds.left &&
        searchBounds.right < profileBounds.left && profileBounds.right <= topbarBounds.right &&
        profileBounds.bottom <= topbarBounds.bottom && profileBounds.height >= 44 && searchBounds.height >= 44,
        "mobile title, search and profile do not fit in the header");
      assert(getComputedStyle(topbar).position === "sticky" && mobileTitle.textContent === "Jobs" &&
        get("#jobs-heading").getBoundingClientRect().height <= 1 &&
        get('meta[name="viewport"]').content.includes("viewport-fit=cover"),
        "the mobile header did not replace the in-page heading or opt into the safe area");
      assert(Math.abs(bounds.bottom - innerHeight) <= 1 && topbarBounds.bottom < bounds.top,
        "mobile navigation did not move from the header to the bottom edge");
      const controls = [...toolbar.querySelectorAll(".cluster-nav button")].filter(button => button.offsetWidth);
      assert(controls.length === 5 && controls[0].getAttribute("aria-controls") === "overview-view" && controls.at(-1).id === "open-more", "wrong mobile navigation items");
      for (const control of controls) {
        const icon = control.firstElementChild;
        const label = control.lastElementChild;
        const button = control.getBoundingClientRect();
        const hit = document.elementFromPoint(button.x + button.width / 2, button.y + button.height / 2);
        assert(icon.getBoundingClientRect().bottom <= label.getBoundingClientRect().top &&
          parseFloat(getComputedStyle(label).fontSize) < icon.getBoundingClientRect().height &&
          button.height >= 44 && hit && control.contains(hit), "a mobile navigation control was misaligned or obstructed");
      }
      window.scrollTo(0, 320);
      window.dispatchEvent(new Event("scroll"));
      assert(scrollY > 0 && toolbar.getBoundingClientRect().top === bounds.top,
        "mobile navigation moved when the page scrolled");
      await waitFor(() => parseFloat(getComputedStyle(mobileTitle).fontSize) < expandedFont,
        "the mobile title did not get smaller on scroll");
      const scrolledBounds = topbar.getBoundingClientRect();
      assert(scrolledBounds.top === topbarBounds.top && scrolledBounds.height === topbarBounds.height,
        "the top bar moved or resized while its title shrank");
      window.scrollTo(0, 0);
      window.dispatchEvent(new Event("scroll"));
      await waitFor(() => parseFloat(getComputedStyle(mobileTitle).fontSize) === expandedFont,
        "the mobile title did not return to its full size");
    }
    assertMobileFilters(["#job-name-search", "#queue-filter summary"], []);
    assertMobileFilters(["#node-filter summary", "#job-slots-filter summary"], []);
    const filterOrder = [...get("#jobs-screen .toolbar").querySelectorAll(".job-filter")].filter(field => field.getClientRects().length);
    assert(filterOrder.map(field => field.querySelector("input, details").id).join() ===
      "job-name-search,queue-filter,node-filter,job-slots-filter", "active filters appeared out of order");
    assert(!get("#jobs-screen .toolbar #status"), "a duplicate status filter appeared above the jobs table");
    const jobIDs = () => [...get("#jobs").rows].map(row => row.querySelector(".job-cell-jobID .job-cell-value").textContent).join();
    const idSort = get('#jobs-screen [data-job-sort="id"]');
    assert(jobIDs() === "38,37,36,35,34,33" && idSort.closest("th").getAttribute("aria-sort") === "descending", "default ID order");
    idSort.click();
    assert(jobIDs() === "33,34,35,36,37,38", "ascending ID order");
    get('#jobs-screen [data-job-sort="slots"]').click();
    assert(jobIDs() === "33,36,34,38,37,35", "numeric slot order");
    get("#reset-job-filters").click();
    assert(jobIDs() === "38,37,36,35,34,33", "default sort on reset");
    const statusButton = status => get(`[data-job-status="${status}"]`);
    const jobStatusCount = status => statusButton(status).querySelector("strong").textContent;
    const hasFilterOutline = control => getComputedStyle(control).boxShadow !== "none";
    const jobQueueSummary = get("#queue-filter summary");
    const jobNodeSummary = get("#node-filter summary");
    assert(!hasFilterOutline(jobQueueSummary) && !hasFilterOutline(jobNodeSummary),
      "active jobs outlined unapplied filters");
    const jobFilterOption = (filter, value) => get(`#${filter} input[value="${value}"]`);
    const openJobFilter = filter => get(`#${filter} summary`).click();
    const clearJobFilter = filter => get(`#${filter} .queue-picker-clear`).click();
    assert(!get("#job-status-overview").hidden && jobStatusCount("pending") === "3" &&
      jobStatusCount("running") === "1" && jobStatusCount("unknown") === "0", "job status counts did not match active jobs");
    statusButton("running").click();
    assert(jobIDs() === "36" && statusButton("running").getAttribute("aria-pressed") === "true" && jobStatusCount("pending") === "3",
      "the status overview did not filter jobs");
    assert(hasFilterOutline(statusButton("running")) && !hasFilterOutline(statusButton("pending")),
      "the active jobs status filter did not outline only the selected status");
    const outlineMotion = getComputedStyle(statusButton("running"));
    if (matchMedia("(prefers-reduced-motion: reduce)").matches) {
      assert(outlineMotion.animationName === "none", "the filter outline animated with reduced motion enabled");
    } else {
      assert(outlineMotion.animationName === "filter-outline-pulse" && outlineMotion.animationDuration === "8s" &&
        outlineMotion.animationIterationCount === "infinite", "the filter outline did not pulse repeatedly");
    }
    statusButton("suspended").click();
    assert(jobIDs() === "37,36" && statusButton("suspended").getAttribute("aria-pressed") === "true",
      "multiple statuses were not combined");
    statusButton("running").click();
    assert(jobIDs() === "37", "deselecting a status did not preserve the other selection");
    statusButton("suspended").click();
    openJobFilter("queue-filter");
    jobFilterOption("queue-filter", "compute.q").click();
    jobFilterOption("queue-filter", "batch.q").click();
    assert(jobIDs() === "37,36" && jobStatusCount("pending") === "0" && jobStatusCount("suspended") === "1",
      "multiple queues were not combined or did not update the status counts");
    openJobFilter("node-filter");
    jobFilterOption("node-filter", "node2").click();
    assert(jobIDs() === "37" && jobStatusCount("running") === "0", "node filtering did not intersect with queue selections");
    jobFilterOption("node-filter", "node1").click();
    assert(jobIDs() === "37,36" && jobStatusCount("running") === "1", "multiple nodes were not combined");
    statusButton("suspended").click();
    assert(jobIDs() === "37" && jobStatusCount("running") === "1", "statuses did not intersect with queue and node selections");
    assert([statusButton("suspended"), jobQueueSummary, jobNodeSummary].every(hasFilterOutline),
      "the active jobs view did not outline all applied filters");
    statusButton("suspended").click();
    openJobFilter("node-filter");
    clearJobFilter("node-filter");
    openJobFilter("queue-filter");
    clearJobFilter("queue-filter");
    assert(jobIDs() === "38,37,36,35,34,33" && jobStatusCount("pending") === "3",
      "clearing the filters did not restore the rows and status counts");
    assert([statusButton("suspended"), jobQueueSummary, jobNodeSummary].every(control => !hasFilterOutline(control)),
      "active jobs kept a filter outlined after clearing");
    const activeJobSearch = get("#job-name-search");
    const slotsSummary = get("#job-slots-filter summary");
    openJobFilter("job-slots-filter");
    jobFilterOption("job-slots-filter", "2").click();
    assert(jobIDs() === "36,34" && hasFilterOutline(slotsSummary), "slot count did not filter active jobs");
    jobFilterOption("job-slots-filter", "4").click();
    assert(jobIDs() === "36,34,33", "multiple slot counts were not combined");
    activeJobSearch.value = " RUNNING ";
    activeJobSearch.dispatchEvent(new Event("input"));
    assert(jobIDs() === "36" && hasFilterOutline(activeJobSearch), "job name search did not intersect with slot count");
    activeJobSearch.value = "34";
    activeJobSearch.dispatchEvent(new Event("input"));
    assert(jobIDs() === "34", "job ID search did not match the exact ID");
    activeJobSearch.value = "6";
    activeJobSearch.dispatchEvent(new Event("input"));
    assert(jobIDs() === "36", "job ID search did not match a partial ID");
    activeJobSearch.parentElement.querySelector(".filter-search-clear").click();
    assert(jobIDs() === "36,34,33" && !hasFilterOutline(activeJobSearch), "clearing job search reset the slot filter");
    get("#reset-job-filters").click();
    assert(jobIDs() === "38,37,36,35,34,33" && !get("#job-slots-filter input:checked") && !hasFilterOutline(slotsSummary),
      "reset did not restore all slot counts");
    const jobAction = (id, action) => get(`#jobs button[data-job-id="${id}"][data-action="${action}"]`);
    const runningHeldBadges = jobAction(36, "cancel").closest("tr").querySelectorAll(".job-status-badges .badge");
    assert([...runningHeldBadges].map(badge => badge.textContent).join("/") === "Running/On hold" && jobStatusCount("held") === "0",
      "a running job with a hold lost its running status or was counted as waiting");
    const holdJob = jobAction(33, "hold");
    assert(holdJob.querySelector(".semantic-icon.icon-pause") && !jobAction(36, "hold"), "hold was shown for the wrong jobs");
    holdJob.click();
    await waitFor(() => jobAction(33, "resume") && !jobAction(33, "resume").disabled, "the hold button did not update after refreshing");
    assert(!get("#job-details").open && jobActionRequests[0].action === "hold" && jobActionRequests[0].method === "POST",
      "the hold button opened details or sent the wrong request");
    assert(jobStatusCount("held") === "1" && jobStatusCount("pending") === "2" &&
      jobAction(33, "resume").closest("tr").querySelector(".badge.held").textContent === "On hold",
      "placing a job on hold did not update its badge or counts");
    statusButton("held").click();
    assert(jobIDs() === "33", "the on-hold filter included a running job");
    statusButton("held").click();
    jobAction(33, "resume").click();
    await waitFor(() => jobAction(33, "hold") && !jobAction(33, "hold").disabled, "release did not restore the hold action");
    assert(jobActionRequests[1].action === "resume" && jobStatusCount("held") === "0" && jobStatusCount("pending") === "3",
      "releasing the hold did not restore the pending counts");
    const cancelDialog = get("#job-cancel-confirmation");
    jobAction(38, "cancel").click();
    assert(cancelDialog.open && get("#job-cancel-description").textContent.includes("render error") && jobActionRequests.length === 2,
      "cancel did not ask for confirmation before contacting Grid Engine");
    cancelDialog.querySelector('button[type="button"]').click();
    assert(!cancelDialog.open && jobIDs().startsWith("38,"), "dismissing confirmation removed the job");
    jobAction(38, "cancel").click();
    cancelDialog.querySelector("form").requestSubmit();
    await waitFor(() => !cancelDialog.open && !jobAction(38, "cancel"), "confirmed cancellation did not refresh the job list");
    assert(jobActionRequests[2].action === "cancel" && jobActionRequests[2].name === "render error",
      "the confirmation did not cancel the selected job");
    assertGridText("#jobs");
    const pending = () => [...document.querySelectorAll("#jobs .job-details-trigger")].reverse();
    pending()[0].click();
    await waitFor(() => !get("#job-waiting").hidden, "pending job explanation did not load");
    const reasons = get("#job-waiting-reasons").textContent;
    assert(reasons.startsWith("The job is on hold.") && reasons.includes("Queue instances: 2"), "wait reasons were not prioritized or deduplicated");
    async function checkJobCopy(id, name, command, script, values) {
      let copied;
      Object.defineProperty(navigator, "clipboard", { configurable: true, value: {
        writeText: async value => { copied = value; },
      } });
      const check = async (button, expected) => {
        copied = undefined;
        button.click();
        await waitFor(() => button.hasAttribute("data-copied"), "copy feedback missing");
        assert(copied === expected, "copied wrong job value");
      };
      try {
        const [copyID, copyName] = document.querySelectorAll("#job-details-fields .job-copy");
        const buttons = [...document.querySelectorAll("#job-details .job-copy")].filter(button => button.offsetWidth);
        const column = copyID.getBoundingClientRect();
        const value = copyName.nextElementSibling.getBoundingClientRect();
        const status = get("#job-details-fields dd:nth-of-type(3)").getBoundingClientRect();
        assert(buttons.every(button => Math.abs(button.getBoundingClientRect().left - column.left) < 1) &&
          column.right <= value.left && Math.abs(status.left - value.left) < 1, "misaligned job copy column");
        await check(copyID, String(id));
        await check(copyName, name);
        await check(get("#job-submission .job-copy"), command);
        if (script) await check(get("#job-files .job-copy"), script);
        else assert(!get("#job-files .job-copy"), "invented script file");
        const usage = get("#job-usage");
        const wasOpen = usage.open;
        const expected = [...usage.querySelectorAll("dt")].map((term, i) => term.textContent + ": " + values[i]).join("\n");
        await check(usage.querySelector("summary .job-copy"), expected);
        assert(wasOpen === usage.open, "copy toggled resource usage");
        assert(usage.querySelectorAll(".job-copy").length === 1, "only the usage heading should have a copy button");
      } finally {
        delete navigator.clipboard;
      }
    }
    const detailValues = selector => [...get(selector).querySelectorAll("dd")].map(field => field.textContent);
    assert(detailValues("#job-dependencies").join("|") === "30, 31|32" && !get("#job-dependencies").hidden,
      "resolved job and array dependencies were not displayed with the scheduling status");
    assert(!get("#job-waiting-details").open, "scheduler details should be collapsed");
    get("#job-waiting-details summary").click();
    assertGridText("#job-waiting-output");
    assert(get("#job-waiting-details").open && get("#job-waiting-output").textContent.includes("unrecognized scheduler message"), "raw scheduler messages are unavailable");
    get("#job-details .job-details-header button[type=submit]").click();
    await waitFor(() => !get("#job-details").open, "waiting job details did not close");
    pending()[1].click();
    await waitFor(() => !get("#job-waiting").hidden, "missing scheduler information state did not load");
    assert(!get("#job-waiting-note").hidden && get("#job-waiting-details").hidden, "missing scheduler information was not handled");
    get("#job-details .job-details-header button[type=submit]").click();
    await waitFor(() => !get("#job-details").open, "second waiting job details did not close");
    pending()[2].click();
    await waitFor(() => !get("#job-waiting").hidden, "memory shortage explanation did not load");
    const memoryReason = get("#job-waiting-reasons").textContent;
    assert(memoryReason === "Not enough memory on node-c04 (m_mem_free): requested 1500G, available 515.747G.", "target host memory shortage was lost in slot diagnostics");
    assert(detailValues("#job-parallel").join("|") === "mpi|8-32" && get("#job-dependencies").hidden,
      "a pending job reported granted slots or inherited another job's dependencies");
    assert(get("#job-waiting-output").textContent.includes("host slots are full"), "slot diagnostics were removed from the original output");
    const memoryHelp = get("#job-waiting-reasons .complex-label");
    memoryHelp.dispatchEvent(new Event("pointerenter"));
    assert(get("#job-details > .table-tooltip:not([hidden])").textContent.includes("Grid Engine can offer"),
      "memory shortage tooltip is not visible inside the job dialog");
    const requirements = get("#job-placement");
    assert(!requirements.hidden && requirements.open && get("#job-submission").open && get("#job-result").hidden &&
      get("#job-details-fields").nextElementSibling === get("#job-waiting"),
      "pending job did not prioritize scheduling status and open the default sections");
    assert([...requirements.querySelectorAll("dd .complex-label")].map(node => node.textContent).join() === "h_vmem,m_mem_free",
      "job requirements did not preserve the resource tooltips");
    requirements.querySelector("summary").click();
    assert(!requirements.open, "the default scheduling section could not be collapsed");

    get("#job-details .job-details-header button[type=submit]").click();
    await waitFor(() => !get("#job-details").open, "memory shortage details did not close");
    get("#show-job-history").click();
    const historyStatus = get("#history-status");
    assert(historyStatus.hasAttribute("data-loading") && historyStatus.textContent,
      "history did not show a spinner next to its loading text");
    await waitFor(() => !get("#history-page-number").hidden && page() === "Page 1/1", "initial history page did not load");
    assert(historyRequests.at(-1).get("sort") === "id" && historyRequests.at(-1).get("order") === "desc", "default history sort");
    const sortHistory = get("#job-history .job-sort-mobile select");
    assert((sortHistory.offsetWidth > 0) === mobile, "mobile sort visibility");
    sortHistory.value = "runtime";
    sortHistory.dispatchEvent(new Event("change"));
    await waitFor(() => get("#history-rows tr") && historyRequests.at(-1).get("sort") === "runtime", "runtime sort");
    get('#job-history [data-job-sort="runtime"]').click();
    await waitFor(() => get("#history-rows tr") && historyRequests.at(-1).get("order") === "asc", "history ascending");
    get("#history-clear-filters").click();
    await waitFor(() => get("#history-rows tr") && historyRequests.at(-1).get("sort") === "id", "history default order restored");
    assertGridText("#history-rows");
    assert(get("#active-jobs-view").hidden, "active jobs remained visible");
    assert(getComputedStyle(get("#job-status-overview")).display === "none", "active status counters appeared in history");
    assert((getComputedStyle(get("#job-history .history-pagination")).position === "fixed") === mobile, "incorrect pagination positioning");
    if (mobile) {
      const row = get("#history-rows tr");
      assert(row.scrollWidth <= row.clientWidth, "mobile history card overflows");
      const pager = get("#job-history .history-pagination").getBoundingClientRect();
      assert(pager.height > 0 && Math.abs(pager.bottom - toolbar.getBoundingClientRect().top) <= 1,
        "history pagination was not above the mobile navigation");
    }

    const historyNext = get("#history-next");
    const historyPrevious = get("#history-previous");
    const historyFirst = get("#history-first");
    const historyLast = get("#history-last");
    const pageInput = get("#history-page-input");
    const assertHistoryPageLayout = () => {
      const bounds = pageInput.getBoundingClientRect();
      const center = bounds.top + bounds.height / 2;
      for (const element of [get("#history-page-prefix"), get("#history-page-suffix"), historyFirst, historyPrevious, historyNext, historyLast]) {
        const rect = element.getBoundingClientRect();
        assert(rect.height > 0 && Math.abs(rect.top + rect.height / 2 - center) <= 1,
          "the page number and navigation buttons did not fit on the same line");
      }
    };
    assertHistoryPageLayout();
    const nextWidth = historyNext.getBoundingClientRect().width;
    assert(!historyNext.disabled && pageInput.disabled &&
      historyNext.getAttribute("aria-label") === "Next" && historyPrevious.getAttribute("aria-label") === "Previous" &&
      historyNext.querySelector(".icon-angle-right") && historyPrevious.querySelector(".icon-angle-left") &&
      historyFirst.querySelector(".icon-angle-double-left") && historyLast.querySelector(".icon-angle-double-right") &&
      !historyNext.textContent.trim() && !historyPrevious.textContent.trim() &&
      Math.abs(nextWidth - historyPrevious.getBoundingClientRect().width) <= 1,
      "history navigation did not use equal icon buttons with accessible labels");
    get("#history-next").click();
    await waitFor(() => page() === "Page 2/3" && !historyNext.disabled, "Next did not advance after loading older items");
    assert(historyNext.getAttribute("aria-label") === "Next" && Math.abs(historyNext.getBoundingClientRect().width - nextWidth) <= 1,
      "the next button changed label or size after loading more history");
    historyPrevious.click();
    await waitFor(() => page() === "Page 1/3", "previous page or expanded page count was lost");
    const beforeJump = historyRequests.length;
    pageInput.value = "3";
    get("#history-page-number").requestSubmit();
    await waitFor(() => page() === "Page 3/3" && !pageInput.readOnly, "selecting a later page did not load it");
    assert(historyRequests.length === beforeJump + 1 && historyRequests.at(-1).get("page") === "3" &&
      historyRequests.at(-1).get("cursor") === "expanded" && historyNext.disabled,
      "the page selector replayed intermediate requests or lost the expanded snapshot");
    pageInput.value = "1";
    pageInput.dispatchEvent(new Event("change"));
    await waitFor(() => page() === "Page 1/3" && !pageInput.readOnly, "changing the page number did not return to the first page");

    const size = get("#history-limit");
    for (const limit of ["10", "50", "20"]) {
      size.value = limit;
      size.dispatchEvent(new Event("change"));
      await waitFor(() => Boolean(trigger()) && historyRequests.at(-1)?.get("limit") === limit, "page size was not applied");
    }
    assertMobileFilters(['#history-queue-filter summary', '#history-node-filter summary'],
      ['#history-filters [name="q"]', '#history-filters [name="result"]']);
    assert(!get('#history-filters input[type="date"]') && !get("#history-calendar").hidden,
      "history date filters were not moved to the calendar");
    const yearOptions = get("#history-calendar [data-calendar-year]").options;
    await waitFor(() => Array.from(yearOptions, option => option.value).join() === "2022,2024,2026",
      "history calendar did not skip empty years");
    const historyReset = get("#history-clear-filters");
    assert(!get("#history-apply-filters") && historyReset.querySelector(".icon-eraser"),
      "history should only show the reset button");
    for (const control of get("#history-filters").querySelectorAll("input, select")) {
      assert(control.previousElementSibling.getBoundingClientRect().bottom <= control.getBoundingClientRect().top,
        "history filter label was not above its control");
    }
    const historySearch = get('#history-filters [name="q"]');
    historySearch.value = "sample";
    assert(!hasFilterOutline(historySearch), "editing history filters showed an outline before applying");
    historySearch.dispatchEvent(new Event("input", { bubbles: true }));
    await waitFor(() => Boolean(trigger()) && historyRequests.at(-1)?.get("q") === "sample", "filter was not applied");
    assert(historyRequests.at(-1).get("cursor") === "expanded", "filter lost the expanded history snapshot");
    assert(hasFilterOutline(historySearch) && !hasFilterOutline(get('#history-node-filter summary')),
      "history did not outline only the applied field");
    assert(historyReset.getAttribute("aria-disabled") === "false", "applied filters did not enable reset");

    trigger().focus();
    assert(document.activeElement === trigger(), "job details button could not receive focus");
    trigger().click();
    await waitFor(() => get("#job-details").open && get("#job-files").textContent.includes("/work/alice"), "job details did not load");
    assertGridText("#job-files");
    await checkJobCopy(42, job.name, "qsub -v URI=a:b test.sh", "", ["24.000", "2.5"]);
    assert(detailValues("#job-accounting").join("|") === "simulation" &&
      detailValues("#job-parallel").join("|") === "mpi|16" && detailValues("#job-submission").join("|") === "alice|qsub -v URI=a:b test.sh|19",
      "completed job details did not show accounting, granted PE or reservation");
    assert(!get("#job-result").hidden && get("#job-waiting").hidden && !get("#job-accounting").open &&
      !get("#job-parallel").open && !get("#job-files").open &&
      (get("#job-result").compareDocumentPosition(get("#job-timing")) & Node.DOCUMENT_POSITION_FOLLOWING),
      "completed job did not prioritize its result and collapse the detail sections");
    assert(detailValues("#job-result-fields").join("|") === "0|0" && !get("#job-executions").hidden &&
      !get("#job-executions").open, "latest result omitted zero codes or opened the full execution records");
    const shareTrigger = get("#job-share-trigger");
    assert(!shareTrigger.hidden && shareTrigger.nextElementSibling.type === "submit" &&
      shareTrigger.querySelector(".icon-share"), "job card is missing the share icon beside Close");
    get("#job-share-trigger").click();
    await waitFor(() => get("#job-share").open && !get("#job-share-create").disabled, "share section did not open");
    const createShare = get("#job-share-create");
    assert(!createShare.hasAttribute("data-loading"), "share create spinner was visible while idle");
    createShare.click();
    assert(createShare.hasAttribute("data-loading") && createShare.getAttribute("aria-busy") === "true",
      "creating a share link did not show a spinner on the button");
    await waitFor(() => !get("#job-share-link").hidden, "share link was not displayed");
    assert(!createShare.hasAttribute("data-loading") && createShare.getAttribute("aria-busy") === "false",
      "completed share creation left the button busy");
    assert(!historyStatus.hasAttribute("data-loading"), "loaded history left its spinner visible");
    assert(get("#job-share-link").value === location.origin + "/s#" + "A".repeat(22) &&
      get("#job-share-create").textContent === "Replace link" && !get("#job-share-expiry").hidden,
      "share controls show the wrong link or expiration state");
    Object.defineProperty(navigator, "clipboard", { configurable: true, value: {
      writeText: async () => { throw new Error("clipboard permission denied"); },
    } });
    const nativeCommand = document.execCommand;
    document.execCommand = command => {
      const area = document.activeElement;
      return command === "copy" && area.matches("#job-share textarea") &&
        area.value.slice(area.selectionStart, area.selectionEnd) === get("#job-share-link").value;
    };
    get("#job-share-copy").click();
    await waitFor(() => get("#job-share-copy[data-copied]") && get("#job-share-message").textContent === "Link copied.",
      "share copy fallback failed");
    document.execCommand = nativeCommand;
    delete navigator.clipboard;
    const shareBounds = get("#job-share").getBoundingClientRect();
    if (mobile) {
      assert(shareBounds.top === 0 && shareBounds.left === 0 &&
        shareBounds.width === innerWidth && shareBounds.height === innerHeight,
        `share dialog bounds ${shareBounds.left},${shareBounds.top} ${shareBounds.width}x${shareBounds.height} did not fill ${innerWidth}x${innerHeight}`);
    } else {
      const buttons = ["#job-share-create", "#job-share-copy", "#job-share-revoke"];
      const buttonTops = buttons.map(selector => get(selector).getBoundingClientRect().top);
      assert(shareBounds.width > 400 && buttonTops.every(top => top === buttonTops[0]),
        "share actions did not fit in one desktop row");
    }
    get("#job-share .job-details-header button").click();
    await waitFor(() => !get("#job-share").open && document.activeElement === shareTrigger, "share dialog did not restore focus");
    get("#job-details .job-details-header button[type=submit]").click();
    await waitFor(() => !get("#job-details").open, "job details did not close");
    trigger().click();
    await waitFor(() => !shareTrigger.hidden && get("#job-details").open, "reopened job card did not load");
    shareTrigger.click();
    await waitFor(() => !get("#job-share-copy").hidden && !get("#job-share-copy").disabled, "the current link could not be copied after reopening");
    get("#job-share-revoke").click();
    await waitFor(() => get("#job-share-link").hidden && get("#job-share-expiry").hidden, "revoked link stayed visible");
    get("#job-share .job-details-header button").click();
    get("#job-executions summary").click();
    await waitFor(() => get("#job-execution-list").children.length, "execution list not loaded");
    assert(get("#job-executions").open, "execution records could not be expanded");
    const timing = get("#job-timing");
    assert(!timing.hidden && timing.tagName === "SECTION" && get("#job-submission").open,
      "job timing should be permanently visible and submission open by default");
    const startHelp = [...timing.querySelectorAll("dt button")].find(button => button.textContent === "Start time");
    const expectedStart = new Intl.DateTimeFormat("en", { dateStyle: "medium", timeStyle: "medium" })
      .format(new Date("2026-12-08T10:00:00Z"));
    assert(startHelp?.closest("dt").nextElementSibling.textContent === expectedStart &&
      /^Dec 8, 2026, \d{1,2}:\d{2}:\d{2} [AP]M$/.test(expectedStart),
      "start_time did not get a friendly label and an English timestamp with seconds");
    startHelp.dispatchEvent(new Event("pointerenter"));
    const startTooltip = get("#job-details > .table-tooltip:not([hidden])");
    assert(startTooltip?.textContent.includes("start_time") && startTooltip.textContent.includes("started on a compute node"),
      "start time tooltip did not explain the Grid Engine field");
    assert([...get("#job-details").querySelectorAll("dt")].every(term => term.querySelector("button[aria-description]")) &&
      get("#job-execution-list").querySelectorAll("dt button").length === 5,
      "some job detail or execution record fields are missing accessible help");
    get("#job-details .job-details-header button[type=submit]").click();
    await waitFor(() => !get("#job-details").open && document.activeElement === trigger(), "closing details did not restore focus");

    settingsTrigger.click();
    const settings = get("#settings");
    assert(settings.matches(":modal"), "settings not modal");
    for (const zoom of mobile ? [1] : [1, 1.5]) {
      settings.style.zoom = zoom;
      for (const label of settings.querySelectorAll(".settings-menu .settings-option-label [data-i18n]")) {
        if (!label.offsetWidth) continue;
        const row = label.closest(".settings-option, .settings-row");
        assert(row.scrollWidth <= row.clientWidth + 1, "settings row overflow");
        if (mobile) continue;
        const text = document.createRange();
        text.selectNodeContents(label);
        assert(text.getClientRects().length === 1, "wrapped settings label: " + label.textContent);
      }
    }
    settings.style.removeProperty("zoom");
    const settingsBounds = settings.getBoundingClientRect();
    assert(settingsBounds.left > 0 && settingsBounds.right < innerWidth &&
      Math.abs(settingsBounds.left + settingsBounds.right - document.documentElement.getBoundingClientRect().width) < 2, "settings not centered");
    clickBackdrop(settings);
    assert(!settings.open && document.activeElement === settingsTrigger, "settings backdrop or focus failed");
    settingsTrigger.click();
    get('[data-open-panel="language"]').click();
    const search = get(".language-search input");
    assert(document.activeElement === search, "language search did not receive focus");
    for (const [language, country] of [["en", "gb"], ["ru", "ru"], ["sr", "rs"], ["hi", "in"], ["es", "es"], ["zh", "cn"]]) {
      const flag = get(`.language-options [lang="${language}"] img`);
      assert(flag?.getAttribute("src") === `/flags/${country}.png`, "locale flag is missing");
      await waitFor(() => flag.complete && flag.naturalWidth > flag.naturalHeight && flag.naturalHeight > 0, "locale flag failed to load");
    }
    search.value = "espanol";
    search.dispatchEvent(new Event("input"));
    const options = document.querySelectorAll(".language-options li:not([hidden]) button");
    assert(options.length === 1 && options[0].lang === "es", "language search did not find Spanish");
    options[0].click();
    assert(document.documentElement.lang === "es" && page() === "Página 1/3", "language switch did not update history");
    assert(mobileTitle.textContent === "Trabajos" && document.title === "Trabajos · AgeUI",
      "the current view and browser tab titles were not translated");
    assert(get('[data-open-panel="language"] img.locale-flag')?.getAttribute("src") === "/flags/es.png", "current locale flag was not updated");
    get("[data-close-settings]").click();
    get("#history-clear-filters").click();
    await waitFor(() => Boolean(trigger()) && !historyRequests.at(-1)?.has("q"), "history filters did not clear");
    assert(!hasFilterOutline(historySearch) && historyReset.getAttribute("aria-disabled") === "true",
      "history kept a filter outlined or enabled reset after clearing");
    assertHistoryPageLayout();
    get('[aria-controls="queues-view"]').click();
    assert(mobileTitle.textContent === "Colas" && document.title === "Colas · AgeUI",
      "the view and browser tab titles did not follow the queues tab");
    if (mobile) assert(scrollY === 0, "switching tabs left the mobile page scrolled down");
    const queues = () => [...document.querySelectorAll(".queue-usage-name")].map(node => node.textContent);
    await waitFor(() => queues().length === 3, "queue metrics did not load");
    const queueMemory = get(".queue-memory-summary");
    assert(/^RAM: 50\s*% · 8\sGiB \/ 16\sGiB/.test(queueMemory.textContent) && queueMemory.textContent.includes("2/3 nodos") &&
      queueMemory.textContent.includes("Datos desactualizados"), "queue RAM summary is missing or incorrect");
    const cpuSummary = get(".queue-cpu-summary");
    assert(/^CPU: 31,3\s*% · 40 \/ 128/.test(cpuSummary.textContent) &&
      cpuSummary.textContent.includes("1/3 nodos") && cpuSummary.textContent.includes("Datos desactualizados"),
      "queue CPU summary is missing or incorrect");
    assert(cpuSummary.nextElementSibling?.textContent === "|" && cpuSummary.nextElementSibling.nextElementSibling === queueMemory,
      "queue resource summaries are not displayed in CPU | RAM order");
    const [firstCard, secondCard] = get(".queue-cards").children;
    assert(firstCard.classList.contains("panel") && secondCard.classList.contains("panel") &&
      secondCard.getBoundingClientRect().top > firstCard.getBoundingClientRect().bottom,
      "queue cards are not visually separated");
    for (const selector of [".queue-usage-name", ".queue-usage-summary"]) {
      assert(Number(getComputedStyle(get(selector)).fontWeight) >= 600, "queue name or slot count is not emphasized");
    }
    assert(getComputedStyle(get(".queue-overview")).borderBlockStartStyle === "solid", "queue overview divider is missing");
    const queueMeter = get(".queue-usage meter");
    assert(queueMemory.getBoundingClientRect().top >= queueMeter.getBoundingClientRect().bottom,
      "queue RAM summary is not below the slot meter");
    const overviewSlots = get("#queue-overview-slot-count");
    assert(overviewSlots.textContent === "10 de 40 slots", "overview did not sum used and total queue slots");
    const overviewJobs = get("#queue-overview-job-count");
    assert(overviewJobs.textContent === "—" && overviewJobs.parentElement.previousElementSibling === overviewSlots &&
      overviewJobs.previousElementSibling.textContent === "Trabajos activos",
      "the localized jobs total was misplaced or showed a partial count");
    const slotPercent = get("#queue-overview-slot-percent");
    assert(/^25\s*%$/.test(slotPercent.textContent), "queue chart did not show the localized percentage");
    const canvas = get(".queue-overview .utilization-chart canvas");
    const chart = window.Chart.getChart(canvas);
    const centerX = element => {
      const { left, width } = element.getBoundingClientRect();
      return left + width / 2;
    };
    if (matchMedia("(width < 72rem)").matches) {
      assert(Math.abs(centerX(canvas) - document.documentElement.clientWidth / 2) <= 1,
        "queue chart is not centered on the mobile viewport");
    } else {
      assert(Math.abs(centerX(canvas) - centerX(get("#queues-view .cluster-intro"))) <= 1,
        "queue chart is not centered in the left column");
    }
    assert(chart.data.datasets[0].data.join() === "10,30", "queue chart did not show aggregate slot usage");
    const [occupied, remaining] = chart.getDatasetMeta(0).data;
    assert(Math.abs(occupied.startAngle - Math.PI / 2) < 0.001 && Math.abs(occupied.endAngle - Math.PI) < 0.001,
      "queue chart did not fill clockwise from the bottom");
    const thickness = occupied.outerRadius - occupied.innerRadius;
    assert(remaining.outerRadius === occupied.outerRadius &&
      Math.abs((remaining.outerRadius - remaining.innerRadius) / thickness - 0.7) < 0.001,
      "the gray segment is not 70% as wide as the filled segment");
    const paletteMatches = meter => {
      const meterStyle = getComputedStyle(meter);
      const expected = ["--usage-fill", "--usage-track"].map(color => meterStyle.getPropertyValue(color).trim());
      return chart.data.datasets[0].backgroundColor.join() === expected.join();
    };
    assert(paletteMatches(queueMeter), "queue chart colors did not match the queue meter in the light theme");
    const themeToggle = get(".theme-toggle");
    themeToggle.click();
    assert(document.documentElement.dataset.theme === "dark" && paletteMatches(queueMeter),
      "queue chart colors did not update to the dark theme");
    themeToggle.click();
    const ringTop = canvas.getBoundingClientRect().top + occupied.y - occupied.outerRadius;
    const ringBottom = ringTop + 2 * occupied.outerRadius;
    const headingGap = ringTop - get("#queue-overview-heading").getBoundingClientRect().bottom;
    const countGap = overviewSlots.getBoundingClientRect().top - ringBottom;
    const rem = parseFloat(getComputedStyle(document.documentElement).fontSize);
    assert([headingGap, countGap].every(gap => gap >= rem / 2 - 0.5 && gap <= rem),
      "the ring did not leave space above and below");
    assert(!get(".queue-slot-legend") && !get(".queue-overview-ram"), "queue overview still shows a legend or overall RAM");
    const queueStatus = get("#queues-view .catalog-status").textContent;
    assert(queueStatus.includes("Datos de slots desactualizados") && queueStatus.includes("cqueues"),
      "queue list did not show stale slots and the unavailable catalog");
    assert(!get("#queue-name-search"), "duplicate queue search field");
    const queueFilterSummary = get("#queues-view .queue-picker summary");
    assertMobileFilters(["#queue-sort-by", "#queue-sort-order"], ["#queues-view .queue-picker summary"]);
    for (const [label, field] of [
      ['#queues-view label:has(#queue-sort-by) > span', "#queue-sort-by"],
      ['#queues-view label:has(#queue-sort-order) > span', "#queue-sort-order"],
    ]) {
      const labelBounds = get(label).getBoundingClientRect();
      const fieldBounds = get(field).getBoundingClientRect();
      assert(labelBounds.bottom <= fieldBounds.top && Math.abs(labelBounds.left - fieldBounds.left) <= 1,
        `the label for ${field} was not above the field`);
    }
    const picker = get("#queues-view .queue-picker");
    picker.querySelector("summary").click();
    const pickerSearch = picker.querySelector('input[type="search"]');
    pickerSearch.value = " IDLE ";
    pickerSearch.dispatchEvent(new Event("input"));
    assert(picker.querySelector('input[value="compute.q"]').closest("label").hidden &&
      !picker.querySelector('input[value="compute.q-idle"]').closest("label").hidden &&
      queues().length === 3, "picker search should narrow only the queue options");
    picker.querySelector(".filter-search-clear").click();
    picker.querySelector('input[value="compute.q"]').click();
    assert(queues().join() === "compute.q" && overviewSlots.textContent === "10 de 20 slots" &&
      /^50\s*%$/.test(slotPercent.textContent), "single queue selection did not filter the list and chart");
    picker.querySelector('input[value="compute.q-idle"]').click();
    assert(picker.open && queues().join() === "compute.q,compute.q-idle" && overviewSlots.textContent === "10 de 40 slots" &&
      overviewJobs.textContent === "4" &&
      picker.querySelector("summary").textContent === "Colas seleccionadas: 2",
      "multiple queue selection did not filter the list and chart");
    assert(hasFilterOutline(queueFilterSummary), "queue selection missing outline");
    picker.querySelector(".queue-picker-clear").click();
    assert(queues().length === 3 && overviewSlots.textContent === "10 de 40 slots", "clearing filters did not restore the queue totals");
    const sort = get("#queue-sort-by");
    sort.value = "job_count";
    sort.dispatchEvent(new Event("change"));
    assert(queues().join() === "compute.q-idle,compute.q,unavailable.q", "ascending job sort mishandled zero or missing counts");
    assert([sort, queueFilterSummary].every(control => !hasFilterOutline(control)),
      "queue sorting was outlined or a cleared filter stayed outlined");
    const order = get("#queue-sort-order");
    order.value = "desc";
    order.dispatchEvent(new Event("change"));
    assert(queues().join() === "compute.q,compute.q-idle,unavailable.q", "descending job sort did not keep missing counts last");
    const { renderQueueSlotChart } = await import("/queue-slot-chart.js");
    const { usageMeter } = await import("/usage-meter.js");
    for (const [used, level] of [[69, "low"], [70, "medium"], [90, "high"]]) {
      renderQueueSlotChart(get(".queue-overview"), [{ slots: { used_slots: used, total_slots: 100 } }]);
      const reference = usageMeter(used, 100, "");
      get(".queue-usage meter").after(reference);
      assert(get(".queue-overview .utilization-ring").dataset.usage === level && paletteMatches(reference),
        "queue chart did not use the same utilization thresholds as the meters");
      reference.remove();
    }
    sort.dispatchEvent(new Event("change"));
    const historyTrigger = get("#queue-history-trigger");
    const slotHistoryDialog = get("#utilization-history");
    assert(queueHistoryRequests.length === 0, "queue overview requested history before opening the dialog");
    historyTrigger.click();
    assert(slotHistoryDialog.open, "the ring did not open queue slot history");
    const slotHistoryCanvas = get("#utilization-history-plot canvas");
    await waitFor(() => Boolean(window.Chart.getChart(slotHistoryCanvas)), "queue slot history did not render");
    const historyChart = window.Chart.getChart(slotHistoryCanvas);
    await waitFor(() => get(".chart-event-marker"), "queue event missing");
    assert(get(".chart-event-marker").ariaLabel.includes("compute.q@node1\n") &&
      get(".chart-event-marker").ariaLabel.includes("12 → 16") &&
      get(".chart-event-marker").dataset.level === "info", "incorrect queue events");
    checkUsageBands(historyChart);
    checkZoom(historyChart);
    const historyRequest = queueHistoryRequests.at(-1);
    assert(historyRequest.getAll("name").join() === "compute.q,compute.q-idle,unavailable.q" && historyRequest.get("view") === "queue_slots" &&
      historyRequest.get("to") - historyRequest.get("from") === 86400,
    "the initial request did not combine visible queues over 24 hours");
    assert(historyChart.scales.y.min === 0 && historyChart.scales.y.max === 100 &&
      historyChart.data.datasets[0].data.map(point => point.y).join() === "25,,45",
    "slot history chart did not show percentages or skipped a gap");
    slotHistoryCanvas.scrollIntoView({ block: "center" });
    const slotBounds = slotHistoryCanvas.getBoundingClientRect();
    const slotPoint = historyChart.getDatasetMeta(0).data[0];
    const hover = new MouseEvent("mousemove", {
      clientX: slotBounds.left + slotPoint.x, clientY: slotBounds.top + slotPoint.y,
    });
    // Chart.js defers native mouse events to animation frames. Use its hit test
    // directly so the check can also run under Chrome's virtual clock.
    slotHistoryCanvas.addEventListener("mousemove", event => {
      const activeSlots = historyChart.getElementsAtEventForMode(event, "nearest", historyChart.options.interaction, false);
      historyChart.tooltip.setActiveElements(activeSlots, slotPoint);
    }, { once: true });
    slotHistoryCanvas.dispatchEvent(hover);
    historyChart.update("none");
    assert(historyChart.tooltip.body?.[0]?.lines[0].includes("10 de 40"),
      "slot history tooltip did not show occupied and total slots");
    const historyMode = get("#utilization-history-mode");
    const changeHistoryMode = value => {
      historyMode.value = value;
      historyMode.dispatchEvent(new Event("change"));
    };
    const plottedLines = () => window.Chart.getChart(slotHistoryCanvas)?.data.datasets ?? [];
    changeHistoryMode("separate");
    await waitFor(() => plottedLines().length === 2, "queue history did not switch to separate lines");
    assert(plottedLines().map(line => line.label).join() === "compute.q,compute.q-idle" &&
      plottedLines().map(line => line.data[0].y).join() === "50,0" &&
      plottedLines()[0].borderColor !== plottedLines()[1].borderColor &&
      queueHistoryRequests.at(-1).get("from") === historyRequest.get("from"),
      "separate queue lines lost their labels, values, colors or time range");
    const separateChart = window.Chart.getChart(slotHistoryCanvas);
    const firstLinePoint = separateChart.getDatasetMeta(0).data[0];
    separateChart.tooltip.setActiveElements([{ datasetIndex: 0, index: 0 }], firstLinePoint);
    separateChart.update("none");
    assert(separateChart.tooltip.body?.[0]?.lines.some(line => line.includes("Pico 80")),
      "the separate chart's tooltip lost the archived peak");
    const { updateUtilizationSelection } = await import("/utilization-history.js");
    updateUtilizationSelection("queue", ["compute.q", ...Array.from({ length: 12 }, (_, index) => `extra-${index}.q`)]);
    const linePage = get("#utilization-history-line-page");
    assert(!get("#utilization-history-line-pages").hidden && linePage.options.length === 2,
      "large selections did not offer pages of lines");
    const legend = () => window.Chart.getChart(slotHistoryCanvas)?.legend;
    await waitFor(() => legend()?.legendItems.length === 12, "separate chart legend did not show all lines on the page");
    const { legendItems, options: { labels: legendLabels } } = legend();
    assert(legendLabels.usePointStyle && legendItems[0].pointStyle === "line" && legendItems[0].lineDash.length === 0 &&
      legendItems[6].pointStyle === "line" && legendItems[6].lineDash.join() === plottedLines()[6].borderDash.join() &&
      legendItems[6].lineDash.length > 0, "legend did not draw separate solid and dashed line samples");
    linePage.value = "1";
    linePage.dispatchEvent(new Event("change"));
    assert(queueHistoryRequests.at(-1).getAll("name").join() === "extra-9.q",
      "changing the line page did not request the remaining queue");
    sort.dispatchEvent(new Event("change"));
    changeHistoryMode("sum");
    await waitFor(() => plottedLines().length === 1 && plottedLines()[0].data[0].y === 25,
      "queue history did not return to the total line");
    const historyPeriod = get("#utilization-history-period");
    historyPeriod.value = 90 * 86400;
    historyPeriod.dispatchEvent(new Event("change"));
    await waitFor(() => queueHistoryRequests.at(-1).get("to") - queueHistoryRequests.at(-1).get("from") === 90 * 86400 &&
      Boolean(window.Chart.getChart(slotHistoryCanvas)), "queue slot history did not load a 90-day range");
    historyPeriod.value = "custom";
    historyPeriod.dispatchEvent(new Event("change"));
    const historyDates = get("#utilization-history-dates");
    historyDates.elements.from.value = "2026-12-01T10:00";
    historyDates.elements.to.value = "2026-12-01T10:15";
    historyDates.requestSubmit();
    await waitFor(() => queueHistoryRequests.at(-1).get("to") - queueHistoryRequests.at(-1).get("from") === 900 &&
      Boolean(window.Chart.getChart(slotHistoryCanvas)), "queue slot history did not load a custom range");
    const closeSlotHistory = async () => {
      slotHistoryDialog.querySelector(".job-details-header button").click();
      await waitFor(() => !slotHistoryDialog.open && document.activeElement === historyTrigger &&
        !window.Chart.getChart(slotHistoryCanvas), "slot history did not close or restore focus");
    };
    await closeSlotHistory();
    picker.querySelector('input[value="compute.q-idle"]').click();
    historyTrigger.click();
    await waitFor(() => window.Chart.getChart(slotHistoryCanvas)?.data.datasets[0].data[0].y === 0,
      "slot history did not update for the filtered queue");
    assert(queueHistoryRequests.at(-1).getAll("name").join() === "compute.q-idle" &&
      queueHistoryRequests.at(-1).get("to") - queueHistoryRequests.at(-1).get("from") === 900,
      "reopening the chart did not apply queue selection or preserve the custom period");
    await closeSlotHistory();
    picker.querySelector(".queue-picker-clear").click();
    const jobsTrigger = get("#queue-jobs-trigger");
    jobsTrigger.click();
    await waitFor(() => plottedLines()[0]?.data[0].y === 150, "queue job history should show counts above 100");
    assert(queueHistoryRequests.at(-1).get("view") === "queue_jobs" &&
      get("#queue-jobs-stats").textContent.includes("155"), "queue peak missing");
    assert(!window.Chart.getChart(slotHistoryCanvas).isPluginEnabled("usageBands"), "percentage bands on job counts");
    const jobsMetric = get("#queue-jobs-metric");
    jobsMetric.value = "used_slots";
    jobsMetric.dispatchEvent(new Event("change"));
    assert(window.Chart.getChart(slotHistoryCanvas).config.type === "line" && plottedLines().length === 1 &&
      plottedLines()[0].data[0].y === 300 && plottedLines()[0].borderDash.length === 0, "used slots line missing");
    jobsMetric.value = "combined";
    jobsMetric.dispatchEvent(new Event("change"));
    assert(plottedLines().length === 2 && plottedLines()[1].data[0].y === 300, "used slots missing");
    assert(window.Chart.getChart(slotHistoryCanvas).config.type === "bar" &&
      plottedLines()[0].data.length <= 36 && plottedLines()[0].data[0].peak === 155,
      "expected grouped bars preserving peak counts");
    checkZoom(window.Chart.getChart(slotHistoryCanvas));
    changeHistoryMode("separate");
    const queueRows = () => slotHistoryDialog.querySelectorAll("#queue-jobs-stats button");
    await waitFor(() => queueRows().length > 1, "queue rows missing");
    const queueCount = queueRows().length;
    const queueName = queueRows()[1].dataset.queue;
    queueRows()[1].click();
    assert(plottedLines().length === 2 && plottedLines().every(line => line.label.startsWith(queueName + " · ")) &&
      queueRows()[1].getAttribute("aria-pressed") === "true", "queue isolation failed");
    queueRows()[1].click();
    assert(plottedLines().length === queueCount * 2, "queue comparison not restored");
    changeHistoryMode("sum");
    await waitFor(() => plottedLines().length === 2 && !queueRows().length, "queue sum missing");
    jobsMetric.value = "average_slots";
    jobsMetric.dispatchEvent(new Event("change"));
    assert(plottedLines()[0].data[0].y === 2, "wrong average slot count");
    changeHistoryMode("separate");
    await waitFor(() => plottedLines().length > 1, "queue job comparison missing");
    slotHistoryDialog.querySelector(".job-details-header button").click();
    await waitFor(() => !slotHistoryDialog.open && document.activeElement === jobsTrigger, "queue jobs focus lost");
    const queueTrigger = get('.queue-usage-name[data-queue="compute.q"]');
    const queueDialog = get("#queue-details");
    assert(get("#manage-queue").hidden, "unexpected queue administration shortcut");
    queueTrigger.focus();
    queueTrigger.click();
    assert(queueDialog.open && get("#queue-details-heading").textContent === "compute.q",
      "queue card did not open its details");
    assert([...get("#queue-details-slots").querySelectorAll("dd")].map(node => node.textContent).join() === "10,8,2,20" &&
      get("#queue-details-slots-status").textContent.includes("desactualizados"),
      "queue details did not show scheduler slot counts and freshness");
    assert(get("#queue-details-job-count").textContent === "1", "queue details did not count the signed-in user's jobs");
    assert(!slotHistoryDialog.open && !queueDialog.querySelector("canvas"),
      "the individual queue card still opens its own history chart");
    const configuredHosts = () => [...document.querySelectorAll("#queue-details-hosts li")].map(node => node.textContent);
    await waitFor(() => configuredHosts().join() === "node1,node2,node12",
      "queue card did not list configured hosts without telemetry");
    assert(!get("#queue-parameters").hidden && get("#queue-main-parameters").textContent.includes("24:00:00") &&
      get("#queue-main-parameters dd li").textContent === "node2.example.org · 48:00:00" &&
      get("#queue-extra-parameters dd").textContent === "Sin límite",
      "queue conditions did not preserve the default, override and optional limits");
    assertGridText("#queue-scheduling");
    assert(get("#queue-main-parameters").textContent.includes("-10") &&
      !get("#queue-scheduling").hidden && get("#queue-scheduling").textContent.includes("slots=32") &&
      get("#queue-scheduling dd li").textContent === "node2 · 1.5" &&
      get("#queue-extra-parameters").textContent.includes("32M"), "queue scheduling or limits missing");
    const runtimeHelp = [...get("#queue-main-parameters").querySelectorAll(".complex-label")]
      .find(button => button.textContent.includes("duración"));
    runtimeHelp.scrollIntoView({ block: "center" });
    runtimeHelp.dispatchEvent(new Event("pointerenter"));
    const runtimeTooltip = get("#queue-details > .table-tooltip:not([hidden])");
    const tooltipBounds = runtimeTooltip.getBoundingClientRect();
    const tooltipTarget = document.elementFromPoint(tooltipBounds.left + 5, tooltipBounds.top + 5);
    assert(runtimeTooltip.textContent.includes("tiempo transcurrido") && tooltipBounds.height > 0 && !runtimeTooltip.contains(tooltipTarget),
      "queue runtime help missing or intercepting pointer");
    const runtimeBounds = runtimeHelp.getBoundingClientRect();
    assert(mobile
      ? tooltipBounds.bottom <= runtimeBounds.top || tooltipBounds.top >= runtimeBounds.bottom
      : tooltipBounds.right <= runtimeBounds.left - 7 && tooltipBounds.left >= 7,
    "queue tooltip did not use the expected placement for the viewport");

    const queueNode = () => get("#queue-details-nodes button");
    await waitFor(() => Boolean(queueNode()), "queue node metrics did not load");
    const queueNodes = get("#queue-details-nodes");
    const queueNodeMetrics = queueNodes.querySelector(".queue-instance-metrics");
    assert(queueNodes.children.length === 1 && queueNode().textContent === "node1" &&
      queueNodeMetrics.querySelectorAll("dt").length === 2 &&
      queueNodeMetrics.textContent.includes("508.3G") && !queueNodeMetrics.textContent.includes("m_mem_free") &&
      get(".queue-instance-state").textContent.includes("Deshabilitada"), "queue nodes were not scoped or rendered");
    queueNode().focus();
    queueNode().click();
    assert(get("#node-details").open && queueDialog.open, "queue node link did not open the node card");
    assert(get("#node-details-content").textContent.includes("52G") && get("#node-details-content").textContent.includes("515.7G"),
      "node dialog omitted resource metrics");
    const nodeGroup = name => get(`[data-node-detail-group="${name}"]`);
    nodeGroup("memory").querySelector("summary").click();
    const swapHelp = [...get("#node-details-content").querySelectorAll(".complex-label")]
      .find(button => button.textContent === "Swap libre");
    swapHelp.focus();
    assert(get("#node-details > .table-tooltip:not([hidden])").textContent.includes("espacio de swap libre"),
      "node resource help did not open on keyboard focus");

    get("#node-details button[type=submit]").click();
    await waitFor(() => !get("#node-details").open && document.activeElement === queueNode(), "node dialog did not return to queue");
    queueDialog.querySelector("form button[type=submit]").click();
    await waitFor(() => !queueDialog.open && document.activeElement === queueTrigger, "queue details did not restore focus");
    queueHostConfigUnavailable = true;
    queueTrigger.click();
    await waitFor(() => configuredHosts().join() === "node1" &&
      get("#queue-details-hosts-status").textContent.includes("instantánea"),
      "queue host list did not fall back to the latest node snapshot");
    get("#queue-details-open-jobs").click();
    await waitFor(() => !queueDialog.open && document.activeElement === get("#queue-filter summary"),
      "queue job shortcut did not focus the active jobs filter");
    assert(!get("#my-jobs-view").hidden && !get("#active-jobs-view").hidden &&
      jobFilterOption("queue-filter", "compute.q").checked && get("#jobs").rows.length === 1 &&
      get("#jobs").textContent.includes("running in compute"), "queue job shortcut did not filter the user's active jobs");
    get("#jobs .job-details-trigger").click();
    await waitFor(() => !get("#job-accounting").hidden, "active job accounting details did not load");
    await checkJobCopy(36, "running in compute", 'qsub -q compute.q "run job.sh"', "/work/alice/run job.sh", ["cpu=12, mem=3G"]);
    assert(detailValues("#job-accounting").join("|") === "simulation|eda|cost-12" &&
      detailValues("#job-parallel").join("|") === "threads|2-4|threads|2" &&
      detailValues("#job-submission").join("|") === 'alice|qsub -q compute.q "run job.sh"|eda.large|19|ckpt',
      "active job details did not distinguish requested and granted PE slots or show submission attributes");
    const topologyDetails = get("#job-binding-topology");
    const bindingHost = get("#job-binding-host");
    assert(!topologyDetails.hidden && topologyDetails.open && bindingHost.value === "node1",
      "the running job did not expand CPU binding for its execution node");
    assert(detailValues("#job-details-fields").includes("node1") &&
      [...bindingHost.options].some(option => option.value === "node2.example.org" && option.textContent === "node2"),
      "job details did not shorten host labels while preserving the topology lookup key");
    await waitFor(() => topologyDetails.querySelector(".cpu-topology-sockets")?.children.length === 2, "job CPU topology did not load automatically");
    assert([...topologyDetails.querySelectorAll(".cpu-topology-sockets h4")].map(title => title.textContent).join() ===
      "NUMA 0 · Socket 0,NUMA 1 · Socket 1", "the topology lost its NUMA groups");
    const assigned = () => [...topologyDetails.querySelectorAll('.cpu-topology-core[data-assigned="true"]')];
    assert(assigned().map(core => core.textContent).join() === "1,0",
      "the job did not highlight the allocated core on each socket");
    assigned()[1].click();
    assert(get(".cpu-topology-selection").textContent.includes("Socket 1"), "selecting the assigned core did not show its socket");
    bindingHost.value = "node2.example.org";
    bindingHost.dispatchEvent(new Event("change"));
    await waitFor(() => topologyDetails.querySelector(".cpu-topology-sockets")?.children.length === 1, "the parallel job could not switch hosts");
    assert(assigned().length === 1 && assigned()[0].querySelectorAll('.cpu-topology-threads [data-assigned="true"]').length === 1,
      "the placement mask did not preserve partial thread binding");
    get("#job-details .job-details-header button[type=submit]").click();
    await waitFor(() => !get("#job-details").open, "active job card could not close");
    get('[aria-controls="nodes-view"]').click();
    assert(mobileTitle.textContent === "Nodos" && document.title === "Nodos · AgeUI",
      "the view and browser tab titles did not follow the nodes tab");
    await waitFor(() => Boolean(get(".node-card")), "node metrics did not load");
    assertMobileFilters(["#node-sort-by", "#node-sort-order"],
      ["#node-name-search", "#node-queue-filter summary", "#node-architecture-filter"]);
    const nodeRings = [...document.querySelectorAll(".node-overview .utilization-ring")];
    const nodeCharts = nodeRings.map(ring => window.Chart.getChart(ring.querySelector("canvas")));
    const [cpuChart, ramChart] = nodeCharts;
    const nodePercents = () => nodeRings.map(ring => ring.querySelector(".utilization-percent").textContent);
    const nodeCoverage = () => [...document.querySelectorAll(".node-overview .utilization-coverage:not([hidden])")];
    await waitFor(() => nodeCharts.every(candidate => candidate?.getDatasetMeta(0).data[0]?.outerRadius > 0),
      "node charts did not size after switching tabs");
    if (matchMedia("(min-width: 72rem)").matches) {
      const columnCenter = centerX(get("#nodes-view .cluster-intro"));
      assert(nodeRings.every(ring => Math.abs(centerX(ring) - columnCenter) <= 1),
        "node charts are not centered in the left column");
    }
    assert(cpuChart !== chart && ramChart !== cpuChart && cpuChart.data.datasets[0].data.join() === "40,152" &&
      Math.abs(ramChart.data.datasets[0].data[0] / 1024 ** 3 - 988.3) < 0.001 &&
      nodePercents().every((value, index) => value === new Intl.NumberFormat("es", {
        style: "percent", maximumFractionDigits: 1,
      }).format([40 / 192, 988.3 / 1924][index])) &&
      nodeCoverage().map(note => note.textContent).join("|") === "2/3 nodos|2/3 nodos",
      "node overview did not aggregate CPU and RAM or report missing data");
    const availabilityButtons = [...document.querySelectorAll(".node-availability-filters button")];
    const nodeQueueSummary = get("#node-queue-filter summary");
    const architectureFilter = get("#node-architecture-filter");
    const availabilityCounts = () => availabilityButtons.map(button => button.querySelector("strong").textContent).join();
    const visibleNodes = () => [...document.querySelectorAll(".node-card-name")].map(node => node.textContent).join();
    assert(availabilityCounts() === "1,1,1", "availability counts did not match the node statuses");
    const filterBounds = get(".node-availability-filters").getBoundingClientRect();
    const cpuBounds = get('[data-node-utilization="cpu"]').getBoundingClientRect();
    assert(filterBounds.bottom <= cpuBounds.top && (mobile || filterBounds.width > cpuBounds.width),
      "availability buttons were not above the charts or were too narrow");
    const limitedCount = availabilityButtons[1].querySelector("strong");
    const singleDigitHeight = limitedCount.getBoundingClientRect().height;
    limitedCount.textContent = "1234";
    assert(limitedCount.getBoundingClientRect().height === singleDigitHeight &&
      getComputedStyle(limitedCount).whiteSpace === "nowrap", "the availability count wrapped");
    limitedCount.textContent = "1";
    assert(get('[data-i18n="nodeAvailabilityLimited"]').textContent === "Limitados",
      "the limited status label was not shortened");
    for (const [index, name] of [[0, "node2"], [1, "node3"], [2, "node1"]]) {
      availabilityButtons[index].click();
      assert(visibleNodes() === name && availabilityCounts() === "1,1,1" &&
        availabilityButtons.filter(button => button.getAttribute("aria-pressed") === "true").length === 1,
        "status summary did not filter the node list or preserved the wrong counts");
      if (index !== 2) availabilityButtons[index].click();
    }
    assert(cpuChart.data.datasets[0].data.join() === "40,88", "availability filtering did not update the CPU ring");
    availabilityButtons[0].click();
    assert(visibleNodes() === "node1,node2" && availabilityCounts() === "1,1,1" &&
      availabilityButtons.map(button => button.getAttribute("aria-pressed")).join() === "true,false,true" &&
      cpuChart.data.datasets[0].data.join() === "40,152" &&
      Math.abs(ramChart.data.datasets[0].data[0] / 1024 ** 3 - 988.3) < 0.001,
      "multiple statuses were not combined in the node list and utilization charts");
    availabilityButtons[0].click();
    assert(visibleNodes() === "node1" && availabilityButtons[2].getAttribute("aria-pressed") === "true",
      "deselecting one status also removed the other selection");
    const availabilitySearch = get("#node-name-search");
    const clearNodeSearch = get("#nodes-view .filter-search-clear");
    availabilitySearch.value = "node2";
    availabilitySearch.dispatchEvent(new Event("input"));
    assert(visibleNodes() === "" && availabilityCounts() === "1,0,0" && !get(".node-filter-empty").hidden,
      "availability filtering ignored the name query");
    assert(hasFilterOutline(availabilityButtons[2]) && hasFilterOutline(availabilitySearch),
      "nodes did not outline the selected status and name search");
    assert(!clearNodeSearch.hidden, "the node search clear button was hidden");
    clearNodeSearch.click();
    assert(availabilitySearch.value === "" && clearNodeSearch.hidden && document.activeElement === availabilitySearch &&
      visibleNodes() === "node1" && availabilityButtons[2].getAttribute("aria-pressed") === "true" &&
      cpuChart.data.datasets[0].data.join() === "40,88", "clearing the node search did not preserve the status filter and restore the chart");
    availabilitySearch.value = "node2";
    availabilitySearch.dispatchEvent(new Event("input"));
    availabilityButtons[2].click();
    assert(visibleNodes() === "node2" && availabilityButtons.every(button => button.getAttribute("aria-pressed") === "false"),
      "clicking the active availability filter did not clear it");
    availabilitySearch.value = "";
    availabilitySearch.dispatchEvent(new Event("input"));
    themeToggle.click();
    assert(nodeCharts.every((candidate, index) => candidate.data.datasets[0].backgroundColor[1] ===
      getComputedStyle(nodeRings[index]).getPropertyValue("--usage-track").trim()),
      "node charts did not follow theme colors");
    themeToggle.click();

    const node = get(".node-card");
    assert(node.querySelector("h2").textContent === "node1" && !node.hasAttribute("title"), "node name or tooltip changed");
    const meters = node.querySelectorAll(".node-card-metric meter");
    assert(meters.length === 3 && meters[0].max === 1024 ** 4 &&
      Math.abs(meters[0].value / 1024 ** 3 - 508.3) < 0.001, "RAM meter did not normalize units");
    assert(meters[1].value === 31.25 && meters[1].max === 100, "CPU meter did not render");
    assert(meters[2].value === 11 && meters[2].max === 32, "slot meter did not aggregate the queues");
    assert([...document.querySelectorAll(".node-card .node-status-dot")].map(dot => dot.dataset.state).join() === "down,up,limited",
      "node availability indicators did not distinguish three states");
    assert(node.querySelector(".node-slot-warning"), "zero-capacity queue with work did not mark the host card");
    assert(!node.textContent.includes("515.747G") && !node.textContent.includes("compute.q"), "compact card shows detail fields");
    const triggerNode = node.querySelector(".node-card-trigger");
    const longName = triggerNode.querySelector(".node-card-name");
    const originalName = longName.textContent;
    const lineHeight = longName.getBoundingClientRect().height;
    longName.textContent = "node-c04-compute";
    assert(longName.getBoundingClientRect().height === lineHeight && longName.scrollWidth <= longName.clientWidth,
      "node name did not fit in the available width");
    longName.textContent = "long-node-name-".repeat(12);
    assert(longName.getBoundingClientRect().height > lineHeight && longName.scrollWidth <= longName.clientWidth,
      "exceptionally long node name should wrap without clipping");
    longName.textContent = originalName;
    triggerNode.focus();
    triggerNode.click();
    assert(get("#node-details").open, "node details did not open");
    assertGridText("#node-details-content");
    const details = get("#node-details-content");
    assert(details.textContent.includes("515.747G") && details.textContent.includes("508.3G"), "details lost scheduler memory or RAM");
    assert(details.firstElementChild.querySelector("h3").textContent === "Estado y carga" &&
      [...details.children].slice(1).map(group => group.dataset.nodeDetailGroup).join() === "queues,extra,cpu,memory,numa,load,docker" &&
      details.firstElementChild.textContent.includes("508.3G") && nodeGroup("memory").textContent.includes("515.747G") &&
      nodeGroup("cpu").textContent.includes("lx-amd64") && nodeGroup("load").textContent.includes("0.097"),
      "node detail groups omitted metrics or put them under the wrong headings");
    assert(nodeGroup("queues").matches("section") && !nodeGroup("memory").open && nodeGroup("cpu").open && !nodeGroup("load").open && nodeGroup("extra").open,
      "node detail groups did not use the requested default state");
    await waitFor(() => nodeGroup("cpu").querySelectorAll(".cpu-topology-core").length === 46,
      "the node topology did not render all cores");
    const numaRows = nodeGroup("numa").querySelectorAll("li");
    assert(numaRows.length === 2 && numaRows[0].textContent.includes("NUMA 0") && !numaRows[0].querySelector("meter") &&
      numaRows[1].textContent.includes("NUMA 7") && numaRows[1].querySelector("meter").value === 384 * 1024 ** 3,
      "NUMA memory usage or partial data rendered incorrectly");
    assert(nodeGroup("cpu").textContent.includes("96M") && nodeGroup("memory").textContent.includes("12M") &&
      nodeGroup("docker").textContent.includes("linux:latest") && nodeGroup("load").textContent.includes("0.12"),
      "optional node metrics missing");
    for (const name of ["load", "numa", "docker"]) {
      const group = nodeGroup(name);
      group.open = true;
      assert(group.scrollWidth <= group.clientWidth + 1, "overflow in " + name);
      group.open = false;
    }
    const nodeSockets = [...nodeGroup("cpu").querySelectorAll(".cpu-topology-sockets section")];
    assert(nodeSockets.map(socket => socket.querySelector("h4").textContent).join() === "NUMA 0 · Socket 0,NUMA 1 · Socket 1" &&
      nodeSockets.map(socket => socket.querySelectorAll('.cpu-topology-core[data-assigned="true"]').length).join() === "2,0" &&
      nodeGroup("cpu").querySelectorAll('.cpu-topology-threads [data-assigned="true"]').length === 4,
      "node topology did not distinguish the NUMA groups or bound hardware threads");
    const selectedCore = nodeGroup("cpu").querySelector('[data-topology-core="1,3"]');
    selectedCore.click();
    assert(nodeGroup("cpu").querySelector(".cpu-topology-selection").textContent.includes("Socket 1 · Núcleo 3"),
      "the node topology did not show information for the clicked core");
    const extras = nodeGroup("extra");
    assert(extras.textContent.includes("gpu2 · hc") && extras.textContent.includes("license_eda3/10 · gc"),
      "the node did not show configured resources and their source codes");
    [...extras.querySelectorAll("button")].find(button => button.textContent === "license_eda").focus();
    assert(get("#node-details > .table-tooltip:not([hidden])").textContent.includes("Global del clúster"),
      "the license resource did not explain its global scope");
    assert(details.textContent.includes("Deshabilitada") && details.textContent.includes("0 reservados"), "queue state or reservations missing in details");
    const emptyQueueMeter = details.querySelector(".node-queues li:last-child meter");
    assert(emptyQueueMeter?.value === 0 && emptyQueueMeter.hasAttribute("aria-valuetext"), "zero-capacity queue lost its empty scale");
    const occupiedZero = details.querySelector(".node-queues .node-slot-warning").parentElement.querySelector("meter");
    assert(occupiedZero.dataset.usage === "high" && occupiedZero.value === occupiedZero.max, "busy zero-capacity queue lost its indicator");
    nodeGroup("extra").querySelector("summary").click();
    const memorySummary = nodeGroup("memory").querySelector("summary");
    memorySummary.focus();
    memorySummary.click();
    get("#node-name-search").dispatchEvent(new Event("input"));
    assert(!nodeGroup("extra").open && nodeGroup("memory").open &&
      document.activeElement === nodeGroup("memory").querySelector("summary"),
      "refreshing the node details reset the disclosure state or focus");
    get("#node-details button[type=submit]").click();
    await waitFor(() => !get("#node-details").open && document.activeElement === get(".node-card-trigger"), "node dialog did not restore focus");
    get('.node-card-trigger[data-node-name="node2.example.org"]').click();
    await waitFor(() => nodeGroup("cpu").querySelectorAll(".cpu-topology-core").length === 2,
      "the node topology disappeared when no cores were bound");
    assert(!details.querySelector('[data-node-detail-group="numa"], [data-node-detail-group="docker"]'),
      "empty optional sections on a host without data");
    assert(!nodeGroup("cpu").querySelector('[data-assigned="true"]') &&
      nodeGroup("cpu").textContent.includes("0 de 2"), "the topology misreported an idle binding mask");
    get("#node-details button[type=submit]").click();
    await waitFor(() => !get("#node-details").open, "the second node dialog did not close");
    const names = () => [...document.querySelectorAll(".node-card h2")].map(heading => heading.textContent).join();
    const groups = [...document.querySelectorAll("#node-sort-by optgroup")];
    assert(groups.map(group => group.label).join("|") === "General|Cantidades y capacidad|Utilización|Recursos adicionales",
      "node sort groups were not localized");
    assert(groups.map(group => [...group.querySelectorAll("option")].map(option => option.value).join()).join("|") ===
      "name,status,queue,load_average|processors,memory_total,memory_free,swap_total,swap_used,used_slots|cpu_percent,ram_utilization,swap_utilization,slot_utilization|extra:gpu,extra:license_eda,extra:missing_complex",
      "node sort options are not in the expected groups");
    const selectNodeOption = (id, value) => {
      const field = get(id);
      field.value = value;
      field.dispatchEvent(new Event("change", { bubbles: true }));
    };
    for (const [field, ascending, descending] of [
      ["status", "node1,node3,node2", "node2,node3,node1"],
      ["load_average", "node1,node2,node3", "node2,node1,node3"],
      ["slot_utilization", "node2,node1,node3", "node1,node2,node3"],
      ["queue", "node2,node1,node3", "node1,node2,node3"],
      ["processors", "node2,node1,node3", "node1,node2,node3"],
      ["cpu_percent", "node2,node1,node3", "node1,node2,node3"],
      ["used_slots", "node2,node1,node3", "node1,node2,node3"],
      ["ram_utilization", "node1,node2,node3", "node2,node1,node3"],
      ["memory_total", "node2,node1,node3", "node1,node2,node3"],
      ["memory_free", "node1,node2,node3", "node2,node1,node3"],
      ["swap_total", "node2,node1,node3", "node1,node2,node3"],
      ["swap_used", "node1,node2,node3", "node2,node1,node3"],
      ["swap_utilization", "node1,node2,node3", "node2,node1,node3"],
      ["extra:gpu", "node1,node2,node3", "node2,node1,node3"],
    ]) {
      selectNodeOption("#node-sort-by", field);
      selectNodeOption("#node-sort-order", "asc");
      assert(names() === ascending, `node sort ascending failed for ${field}`);
      selectNodeOption("#node-sort-order", "desc");
      assert(names() === descending, `node sort descending failed for ${field}`);
    }
    const metricPicker = get("#node-metric-picker");
    metricPicker.querySelector("summary").click();
    const metricOption = name => metricPicker.querySelector(`input[value="${name}"]`);
    assert(metricOption("extra:missing_complex"), "configured metric without a value was unavailable");
    const coreMetrics = ["nodeCPU", "nodeRAM", "nodeSlotUsage"];
    assert(coreMetrics.every(name => metricOption(name).checked) &&
      metricOption("nodeCPU").closest("fieldset") !== metricOption("extra:gpu").closest("fieldset"),
      "standard metrics were not enabled by default or grouped separately from complex values");
    for (const name of coreMetrics) metricOption(name).click();
    assert(!get(".node-card-metric") && get(".node-card-load"), "disabling all standard scales also affected LA");
    for (const name of coreMetrics) metricOption(name).click();
    metricOption("swap").click();
    metricOption("extra:gpu").click();
    const cardFor = host => get(`[data-node-name="${host}.example.org"]`).closest(".node-card");
    const computeCard = cardFor("node1");
    const centerY = element => {
      const bounds = element.getBoundingClientRect();
      return bounds.top + bounds.height / 2;
    };
    assert(Math.abs(centerY(computeCard.querySelector(".node-card-load")) -
      centerY(computeCard.querySelector(".node-card-trigger"))) <= 1, "LA did not align with the host name");
    const swap = computeCard.querySelector(".node-card-swap");
    assert(computeCard.querySelector(".node-card-load").textContent === "LA 12,40" &&
      cardFor("node2").querySelector(".node-card-load[data-high]").textContent.includes("80,13"),
      "load average did not round to hundredths or flag a high value");
    assert(swap.textContent.includes("2G / 8G") && swap.querySelector("meter").max === 8 * 1024 ** 3 &&
      swap.previousElementSibling.textContent.includes("RAM"),
      "swap was not shown on a separate scale below RAM");
    assert(getComputedStyle(swap).borderBlockStartStyle === "none" &&
      getComputedStyle(swap.querySelector("meter")).getPropertyValue("--usage-fill").includes("color-mix") &&
      cardFor("node2").querySelector('.node-card-swap meter[data-usage="high"]'),
      "swap did not use a neutral meter without a separator and warn at high utilization");
    assert(computeCard.lastElementChild.matches(".node-card-extra-metrics") &&
      computeCard.lastElementChild.querySelector("dd").textContent === "2",
      "custom metrics did not appear under the bars");
    const nodeSearchForReset = get("#node-name-search");
    nodeSearchForReset.value = "node1";
    nodeSearchForReset.dispatchEvent(new Event("input"));
    get("#reset-node-filters").click();
    assert(!nodeSearchForReset.value && metricOption("swap").checked && metricOption("extra:gpu").checked &&
      get(".node-card-swap") && get(".node-card-extra-metrics"), "reset did not preserve the metric display settings");
    metricOption("swap").click();
    metricOption("extra:gpu").click();
    const nodeQueueFilter = get("#node-queue-filter");
    nodeQueueFilter.querySelector("summary").click();
    const pickerBounds = nodeQueueFilter.querySelector(".queue-picker-menu").getBoundingClientRect();
    assert(pickerBounds.left >= 0 && pickerBounds.right <= document.documentElement.clientWidth,
      "node queue picker overflows the viewport");
    const toggleNodeQueue = name => nodeQueueFilter.querySelector(`input[value="${name}"]`).click();
    toggleNodeQueue("draining.q");
    const occupiedMeter = get(".node-card-metric:last-child meter");
    assert(names() === "node1" && occupiedMeter?.dataset.usage === "high" &&
      get(".node-card-metric:last-child").textContent.includes("3 / 0"), "compact card did not render 3 / 0 slots");
    toggleNodeQueue("compute.q");
    assert(names() === "node1" && get(".node-card-metric:last-child").textContent.includes("11 / 32") &&
      cpuChart.data.datasets[0].data.join() === "40,88",
      "a node in two selected queues was duplicated or its slots were not combined");
    for (const [view, heading, utilization] of [
      ["node_cpu", "Historial de uso de CPU", 31.25],
      ["node_ram", "Historial de uso de RAM", 50],
    ]) {
      const historyButton = get(`[data-utilization-history="${view}"]`);
      historyButton.click();
      await waitFor(() => slotHistoryDialog.open && window.Chart.getChart(slotHistoryCanvas)?.data.datasets[0].data[0].y === utilization,
        `${view} history did not use filtered nodes`);
      const request = queueHistoryRequests.at(-1);
      checkUsageBands(window.Chart.getChart(slotHistoryCanvas));
      assert(request.get("kind") === "node" && request.get("view") === view &&
        request.getAll("name").join() === "node1.example.org" &&
        request.get("to") - request.get("from") === 86400 &&
        get("#utilization-history-heading").textContent === heading,
        `${view} history did not use the correct metric, title or default period`);
      slotHistoryDialog.querySelector(".job-details-header button").click();
      assert(!slotHistoryDialog.open && document.activeElement === historyButton, `${view} did not restore focus to its ring`);
    }
    toggleNodeQueue("batch.q");
    assert(names().split(",").sort().join() === "node1,node2" && cpuChart.data.datasets[0].data.join() === "40,152" &&
      nodeQueueFilter.querySelector("summary").textContent === "Colas seleccionadas: 3",
      "multiple queue selection did not combine nodes across queues");
    for (const [view, percentages] of [["node_cpu", "31.25,0"], ["node_ram", "50,25"]]) {
      get(`[data-utilization-history="${view}"]`).click();
      changeHistoryMode("separate");
      await waitFor(() => plottedLines().length === 2, `${view} did not plot one line per filtered node`);
      assert(plottedLines().map(line => line.label).join() === "node1,node2" &&
        plottedLines().map(line => line.data[0].y).join() === percentages &&
        queueHistoryRequests.at(-1).getAll("name").join() === "node1.example.org,node2.example.org",
        `${view} separate history lost the node filters or the expected percentages`);
      slotHistoryDialog.querySelector(".job-details-header button").click();
    }
    toggleNodeQueue("draining.q");
    toggleNodeQueue("compute.q");
    toggleNodeQueue("batch.q");
    toggleNodeQueue("render.q");
    const selectedQueueMeter = get(".node-card-metric:last-child meter");
    assert(names() === "node1" && selectedQueueMeter?.value === 0 && selectedQueueMeter.hasAttribute("aria-valuetext"),
      "queue filter did not scope cards and slot aggregation");
    selectNodeOption("#node-architecture-filter", "lx-arm64");
    assert(names() === "" && !get(".node-filter-empty").hidden && nodePercents().join() === "—,—",
      "combined filters did not clear the list and the node charts");
    assert(hasFilterOutline(nodeQueueSummary) && hasFilterOutline(architectureFilter),
      "nodes did not outline queue and architecture filtering");
    nodeQueueFilter.querySelector(".queue-picker-clear").click();
    assert(names() === "node2" && cpuChart.data.datasets[0].data.join() === "0,64" &&
      ramChart.data.datasets[0].data[0] === 480 * 1024 ** 3 && !nodeCoverage().length,
      "resetting the queue filter did not preserve the architecture filter or update both charts");
    selectNodeOption("#node-architecture-filter", "");
    assert(!hasFilterOutline(nodeQueueSummary) && !hasFilterOutline(architectureFilter),
      "nodes kept a cleared filter outlined");
    const nodeSearch = get("#node-name-search");
    nodeSearch.value = " NODE3 ";
    nodeSearch.dispatchEvent(new Event("input"));
    assert(names() === "node3", "node search is not case-insensitive");
    get("#open-settings").click();
    get('[data-open-panel="language"]').click();
    get('.language-options button[lang="ru"]').click();
    get("[data-close-settings]").click();
    get('[aria-controls="my-jobs-view"]').click();
    get("#jobs tr:last-child .job-details-trigger").click();
    await waitFor(() => detailValues("#job-timing").length >= 3, "Russian job timestamps did not load");
    assert(detailValues("#job-timing").slice(0, 3).join("|") ===
      "09 декабря 2026 09:35:47|09 декабря 2026 09:35:47|09 декабря 2026 10:15:32",
      "mixed scheduler timestamp formats were not normalized in Russian");
    assert(get("#job-placement").open && get("#job-submission").open, "new card did not restore default open states");
    get("#job-details .job-details-header button[type=submit]").click();
    await waitFor(() => !get("#job-details").open, "Russian job card could not close");
    get('[aria-controls="queues-view"]').click();
    get('.queue-usage-name[data-queue="compute.q"]').click();
    const slotLabels = [...get("#queue-details-slots").querySelectorAll("dt")].map(term => term.textContent);
    assert(document.documentElement.lang === "ru" && slotLabels[0] === "Число занятых слотов" &&
      slotLabels.at(-1) === "Общее число слотов" && get('#queue-sort-by option[value="used_slots"]').textContent === "Числу занятых слотов",
      "standalone Russian slot labels did not preserve the grammar of the sort options");
    document.body.dataset.browserResult = "passed";
  } catch (error) {
    document.body.dataset.browserResult = error.message;
  }
});
