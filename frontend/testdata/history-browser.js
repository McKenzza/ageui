const historyRequests = [];
const job = {
  id: 42, name: "Long-job-name-".repeat(12), queue: "compute.q", node: "node1.example.org",
  submission_time: 1700000000, end_time: 1700000200, failed: 0, exit_status: 0,
};

window.fetch = async (input) => {
  const { pathname, searchParams } = new URL(input, location.origin);
  switch (pathname) {
    case "/api/jobs":
      return Response.json([
        { id: 33, name: "waiting job", status: "pending", slots: 4 },
        { id: 34, name: "unknown wait", status: "pending", slots: 2 },
        { id: 35, name: "memory wait", status: "pending", slots: 1 },
      ], { headers: { "X-AgeUI-Username": "alice" } });
    case "/api/jobs/33":
      return Response.json([{ name: "scheduling info", value: [
        'queue instance "compute.q@node1" dropped because it is full',
        'queue instance "compute.q@node1" dropped because it is full',
        'queue instance "compute.q@node2" dropped because it is full',
        'unrecognized scheduler message',
        'Job is in hold state',
      ].join("\n") }]);
    case "/api/jobs/34":
      return Response.json([]);
    case "/api/jobs/35":
      return Response.json([{ name: "scheduling info", value: [
        'queue instance "compute.q@node1" dropped because it is full',
        'queue instance "compute.q@node2" dropped because host slots are full',
        'All queues dropped because of overload or full',
        '(-l hostname=node-c04,m_mem_free=1500G,versionOS=8|7) cannot run at host "node-c04" because',
        'it offers only hc:m_mem_free=515.747G',
      ].join("\n") }]);
    case "/api/queues":
      return Response.json(["compute.q"]);
    case "/api/queues/usage":
      return Response.json([
        { name: "unavailable.q", slots: null, jobs: null },
        { name: "compute.q", slots: { used_slots: 10, total_slots: 20, available_slots: 10 }, jobs: { count: 4, average_slots: 2.5 } },
        { name: "idle.q", slots: { used_slots: 0, total_slots: 20, available_slots: 20 }, jobs: { count: 0, average_slots: null } },
      ]);
    case "/api/jobs/history": {
      historyRequests.push(searchParams);
      const older = searchParams.get("older") === "1";
      const expanded = older || searchParams.get("cursor") === "expanded";
      const next = searchParams.get("cursor") === "next";
      return Response.json({
        jobs: [{ ...job, id: next ? 41 : 42 }],
        page_cursor: "current",
        snapshot_cursor: expanded ? "expanded" : "initial",
        total_pages: expanded || next ? 2 : 1,
        truncated: !expanded && !next,
        ...((expanded && !next) ? { next_cursor: "next" } : {}),
      });
    }
    case "/api/jobs/history/42":
      return Response.json({ fields: [{ name: "cwd", value: "/work/alice" }], records: [] });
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
  const page = () => get("#history-page-number").textContent;
  const trigger = () => get("#history-rows .job-details-trigger");
  try {
    await waitFor(() => !get("#settings").hidden, "jobs did not finish loading");
    const pending = () => document.querySelectorAll("#jobs .job-details-trigger");
    pending()[0].click();
    await waitFor(() => !get("#job-waiting").hidden, "pending job explanation did not load");
    const reasons = get("#job-waiting-reasons").textContent;
    assert(reasons.startsWith("The job is on hold.") && reasons.includes("Queue instances: 2"), "wait reasons were not prioritized or deduplicated");
    assert(!get("#job-waiting-details").open, "scheduler details should be collapsed");
    get("#job-waiting-details summary").click();
    assert(get("#job-waiting-details").open && get("#job-waiting-output").textContent.includes("unrecognized scheduler message"), "raw scheduler messages are unavailable");
    get(".job-details-header button").click();
    await waitFor(() => !get("#job-details").open, "waiting job details did not close");
    pending()[1].click();
    await waitFor(() => !get("#job-waiting").hidden, "missing scheduler information state did not load");
    assert(!get("#job-waiting-note").hidden && get("#job-waiting-details").hidden, "missing scheduler information was not handled");
    get(".job-details-header button").click();
    await waitFor(() => !get("#job-details").open, "second waiting job details did not close");
    pending()[2].click();
    await waitFor(() => !get("#job-waiting").hidden, "memory shortage explanation did not load");
    const memoryReason = get("#job-waiting-reasons").textContent;
    assert(memoryReason === "Not enough memory on node-c04 (m_mem_free): requested 1500G, available 515.747G.", "target host memory shortage was lost in slot diagnostics");
    assert(get("#job-waiting-output").textContent.includes("host slots are full"), "slot diagnostics were removed from the original output");
    get(".job-details-header button").click();
    await waitFor(() => !get("#job-details").open, "memory shortage details did not close");
    get("#show-job-history").click();
    await waitFor(() => page() === "Page 1/1", "initial history page did not load");
    assert(get("#active-jobs-view").hidden, "active jobs remained visible");
    const mobile = matchMedia("(max-width: 40rem)").matches;
    assert((getComputedStyle(get(".history-pagination")).position === "fixed") === mobile, "incorrect pagination positioning");
    if (mobile) {
      const row = get("#history-rows tr");
      assert(row.scrollWidth <= row.clientWidth, "mobile history card overflows");
    }

    assert(get("#history-next").hasAttribute("data-older"), "older action is missing");
    get("#history-next").click();
    await waitFor(() => page() === "Page 1/2" && !get("#history-next").disabled, "loading older items did not expand the page count");
    get("#history-next").click();
    await waitFor(() => page() === "Page 2/2", "next page did not load");
    get("#history-previous").click();
    await waitFor(() => page() === "Page 1/2", "previous page or expanded page count was lost");

    const size = get("#history-limit");
    for (const limit of ["10", "50", "20"]) {
      size.value = limit;
      size.dispatchEvent(new Event("change"));
      await waitFor(() => Boolean(trigger()) && historyRequests.at(-1)?.get("limit") === limit, "page size was not applied");
    }
    get(".history-filter-panel").open = true;
    get('#history-filters [name="q"]').value = "sample";
    get("#history-filters").requestSubmit();
    await waitFor(() => Boolean(trigger()) && historyRequests.at(-1)?.get("q") === "sample", "filter was not applied");
    assert(historyRequests.at(-1).get("cursor") === "expanded", "filter lost the expanded history snapshot");

    trigger().focus();
    assert(document.activeElement === trigger(), "job details button could not receive focus");
    trigger().click();
    await waitFor(() => get("#job-details").open && get("#job-details-fields").textContent.includes("/work/alice"), "job details did not load");
    get(".job-details-header button").click();
    await waitFor(() => !get("#job-details").open && document.activeElement === trigger(), "closing details did not restore focus");

    get("#settings > summary").click();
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
    assert(document.documentElement.lang === "es" && page() === "Página 1/2", "language switch did not update history");
    assert(get('[data-open-panel="language"] img.locale-flag')?.getAttribute("src") === "/flags/es.png", "current locale flag was not updated");
    get("[data-close-settings]").click();
    get('[aria-controls="queues-view"]').click();
    const queues = () => [...document.querySelectorAll(".queue-usage > span:first-child")].map(node => node.textContent);
    await waitFor(() => queues().length === 3, "queue metrics did not load");
    const sort = get("#queue-sort-by");
    sort.value = "job_count";
    sort.dispatchEvent(new Event("change"));
    assert(queues().join() === "idle.q,compute.q,unavailable.q", "ascending job sort mishandled zero or missing counts");
    const order = get("#queue-sort-order");
    order.value = "desc";
    order.dispatchEvent(new Event("change"));
    assert(queues().join() === "compute.q,idle.q,unavailable.q", "descending job sort did not keep missing counts last");
    document.body.dataset.browserResult = "passed";
  } catch (error) {
    document.body.dataset.browserResult = error.message;
  }
});
