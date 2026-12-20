import { fakeSource, fingerprintOf, type Identity, type Record as LedgerRecord } from "@lydite/sdk";
import { history } from "@lydite/sdk";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeAll, expect, it, vi } from "vitest";
import { App } from "./App";
import { brand, surface } from "./theme/tokens";

const findings = "#/findings";

// jsdom has no layout engine: the windowed tables get a stub observer and a
// viewport tall enough to mount every row.
beforeAll(() => {
  vi.stubGlobal("ResizeObserver", class { observe() {} unobserve() {} disconnect() {} });
  const box = { x: 0, y: 0, top: 0, left: 0, right: 800, bottom: 800, width: 800, height: 800 };
  vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockReturnValue({ ...box, toJSON: () => box });
  for (const key of ["offsetHeight", "offsetWidth", "clientHeight", "clientWidth"]) {
    Object.defineProperty(HTMLElement.prototype, key, { configurable: true, value: 800 });
  }
});

afterEach(() => {
  cleanup();
  window.location.hash = "";
});

const asOf = "2026-01-02T03:04:05Z";
const ruleset: Identity = { version: "1.0.0", hash: "aaa111" };
const entry: LedgerRecord = { kind: "entry", at: "2026-01-01T00:00:00Z", commit: "c1", branch: "main", ruleset };
const source = fakeSource({
  asOf,
  data: {
    ledger: { main: history([{ values: [entry], skipped: 0 }], "main") },
    run: { commit: "9f3c2e1abcdef", measurements: { ruleset } as never, documents: [] },
  },
});

it("renders the shell: header, parity banner, three tabs and this run", async () => {
  render(<App source={source} />);
  expect(screen.getByRole("heading", { level: 1, name: "lydite" })).toBeDefined();
  await waitFor(() => expect(screen.getByLabelText("commit").textContent).toBe("@ 9f3c2e1"));
  await waitFor(() => expect(document.querySelector("[data-parity=matches]")).not.toBeNull());
  expect(screen.getAllByRole("tab").map((tab) => tab.textContent)).toEqual(["Overview", "Findings", "Components"]);
  await waitFor(() => expect(document.querySelector("[data-this-run=ready]")).not.toBeNull());
});

it("shows the no-history state when the page carries no inlined data", async () => {
  render(<App />);
  expect(await screen.findByText("No history yet")).toBeDefined();
  expect(screen.getAllByText("No history yet")).toHaveLength(1);
});

it("shows a gap in the record once", async () => {
  const gap: LedgerRecord = { kind: "gap", at: "2026-01-02T00:00:00Z", commit: "deadbeefcafe0000", branch: "main", gap: { missing: 3, reason: "force-push" } };
  const gapped = fakeSource({ asOf, data: { ledger: { main: history([{ values: [entry, gap], skipped: 0 }], "main") } } });
  render(<App source={gapped} />);
  expect(await screen.findByText("A gap in the record")).toBeDefined();
  expect(screen.getAllByText("A gap in the record")).toHaveLength(1);
  const text = document.body.textContent ?? "";
  expect(text.match(/force-push/g)).toHaveLength(1);
  expect(text.match(/deadbee/g)).toHaveLength(1);
});

it("renders inside a vipengele root pinned to lydite's dark theme", () => {
  render(<App source={source} />);
  const root = screen.getByRole("main").closest(".vpg-root");
  if (!(root instanceof HTMLElement)) {
    throw new Error("the dashboard rendered outside a vipengele theme root");
  }
  expect(root.dataset.vpgMode).toBe("dark");
  expect(root.style.getPropertyValue("--vpg-surface-dark")).toBe(surface.bg);
  expect(root.style.getPropertyValue("--vpg-accent-dark")).toBe(brand.accent);
});

it("renders the overview's tiles, charts and what-changed feed", async () => {
  render(<App source={source} inline={{ at: asOf, comparison: { state: "recorded" }, repository: "o/r" }} />);
  await waitFor(() => expect(document.querySelector("[data-this-run=ready]")).not.toBeNull());
  await waitFor(() => expect(document.querySelector("[data-chart]")).not.toBeNull());
  expect(screen.getByText("Nothing changed in this history")).toBeDefined();
  expect(screen.queryByText("Reading the run and the history…")).toBeNull();
});

it("selects the tab the URL fragment names", () => {
  window.location.hash = findings;
  render(<App source={source} inline={{ at: asOf }} />);
  expect(screen.getByRole("tab", { name: "Findings" }).getAttribute("aria-selected")).toBe("true");
});

it("reads the base comparison and repository from the page's inlined element", async () => {
  const sha = "abcdef0".padEnd(16, "0");
  const component = (covered: number) => ({ app: { coverage: { covered, total: 100 } } });
  const base = { kind: "entry", at: "2026-01-01T00:00:00Z", commit: "basecommit", branch: "main", components: component(80) };
  const newer = {
    kind: "entry",
    at: "2026-01-01T12:00:00Z",
    commit: sha,
    branch: "main",
    components: component(60),
    finding_events: [{ transition: "appeared", fingerprint: "f", gate: "gosec", path: "a" }],
  };
  const gapSha = "feedfac".padEnd(16, "0");
  const gap = { kind: "gap", at: "2026-01-01T18:00:00Z", commit: gapSha, branch: "main", gap: { missing: 1, reason: "force-push" } };
  const el = document.createElement("script");
  el.id = "lydite-data";
  el.type = "application/json";
  el.textContent = JSON.stringify({
    at: asOf,
    branch: "main",
    comparison: { state: "recorded", base_commit: "basecommit" },
    repository: "o/r",
    run: { commit: "runcommit", measurements: { tree: "t", components: { app: { covered: 85, total: 100 } } }, documents: [] },
    branches: { main: { ledger: [base, gap, newer] } },
  });
  document.body.append(el);
  try {
    render(<App />);
    const coverage = await screen.findByRole("group", { name: /Coverage/ });
    await waitFor(() => expect(coverage.textContent).toContain("+5 pp vs base"));
    const feed = await screen.findByRole("list", { name: "What changed" });
    await waitFor(() => expect(feed.querySelector("a")?.getAttribute("href")).toBe(`https://github.com/o/r/commit/${sha}`));
    const banner = (await screen.findByText("A gap in the record")).closest("[role=status]");
    if (!(banner instanceof HTMLElement)) {
      throw new Error("the gap notice did not render");
    }
    expect(within(banner).getByRole("link").getAttribute("href")).toBe(`https://github.com/o/r/commit/${gapSha}`);
  } finally {
    el.remove();
  }
});

const finding = (path: string, severity: string) => ({ gate: "gosec", path, line: 3, rule: "G204", severity, message: `msg ${path}`, site: path, ordinal: 0 });
const event = (transition: "appeared" | "resolved", at: string, commit: string) => ({
  kind: "entry",
  at,
  commit,
  branch: "main",
  ruleset,
  finding_events: [{ transition, fingerprint: "v1:gone", gate: "gosec", path: "old.go", rule: "G101" }],
});
const findingsData = {
    ledger: { main: history([{ values: [event("appeared", "2026-01-01T00:00:00Z", "c1"), event("resolved", "2026-01-02T00:00:00Z", "c2")] as LedgerRecord[], skipped: 0 }], "main") },
    run: { commit: "9f3c2e1abcdef", documents: [{ command: "scan", verdict: "fail", exit: 1, duration_ms: 1, rows: [], findings: [finding("a.go", "high"), finding("b.go", "low")] }] as never },
    findings: { main: { branch: "main", commit: "c2", at: asOf, part: 1, parts: 1, findings: [] } },
};
const findingsSource = fakeSource({ asOf, data: findingsData });

it("lists the run's findings with their counts and the resolved list", async () => {
  window.location.hash = findings;
  render(<App source={findingsSource} inline={{ at: asOf }} />);
  expect(await screen.findByLabelText("Finding totals")).toBeDefined();
  await waitFor(() => expect(screen.getByLabelText("Finding totals").textContent).toContain("2 findings · 1 high · 1 low"));
  expect(screen.getByText("a.go:3")).toBeDefined();
  expect(await screen.findByText("old.go")).toBeDefined();
});

it("selecting a row opens its panel and writes the fragment", async () => {
  window.location.hash = findings;
  render(<App source={findingsSource} inline={{ at: asOf }} />);
  const [pick] = await screen.findAllByRole("button", { name: /Show details: G204/ });
  fireEvent.click(pick as HTMLElement);
  expect(await screen.findByRole("region", { name: "Finding details" })).toBeDefined();
  expect(window.location.hash).toMatch(/^#\/findings\?.*sel=v1%3A/);
});

it("links a run finding at the run's commit when the report carries no head, and at the head when it does", async () => {
  window.location.hash = findings;
  const first = async (inline: { head?: string }) => {
    const view = render(<App source={findingsSource} inline={{ at: asOf, repository: "o/r", ...inline }} />);
    const [pick] = await screen.findAllByRole("button", { name: /Show details: G204/ });
    fireEvent.click(pick as HTMLElement);
    const panel = await screen.findByRole("region", { name: "Finding details" });
    const href = within(panel).getByRole("link", { name: /a\.go/ }).getAttribute("href");
    view.unmount();
    window.location.hash = findings;
    return href;
  };
  expect(await first({})).toContain("blob/9f3c2e1abcdef/");
  expect(await first({ head: "feedface00" })).toContain("blob/feedface00/");
});

it("restores the filters a fragment names", async () => {
  window.location.hash = `${findings}?severity=low`;
  render(<App source={findingsSource} inline={{ at: asOf }} />);
  await waitFor(() => expect(screen.getByText("b.go:3")).toBeDefined());
  expect(screen.queryByText("a.go:3")).toBeNull();
});

it("opens a resolved fingerprint from the fragment as resolved", async () => {
  window.location.hash = `${findings}?sel=v1%3Agone`;
  render(<App source={findingsSource} inline={{ at: asOf }} />);
  const panel = await screen.findByRole("region", { name: "Finding details" });
  await waitFor(() => expect(panel.textContent).not.toContain("not found"));
  expect(panel.textContent).toContain("old.go");
  expect(screen.getByRole("button", { name: "Show history: G101" }).getAttribute("aria-pressed")).toBe("true");
});

it("opens a fingerprint only the base snapshot holds with its snapshot row", async () => {
  const snap = fakeSource({
    asOf,
    data: {
      ...findingsData,
      findings: { main: { branch: "main", commit: "abcdef1234", at: asOf, part: 1, parts: 1, findings: [{ gate: "gosec", component: "api", path: "base.go", severity: "low", fingerprint: "v1:snap" }] } },
    } as never,
  });
  window.location.hash = `${findings}?sel=v1%3Asnap`;
  render(<App source={snap} inline={{ at: asOf, repository: "o/r" }} />);
  const panel = await screen.findByRole("region", { name: "Finding details" });
  await waitFor(() => expect(panel.textContent).toContain("base.go"));
  expect(panel.textContent).toContain("not in this run");
  expect(panel.textContent).toContain("open on base, not in this run");
  expect(within(panel).getByRole("link", { name: /base\.go/ }).getAttribute("href")).toContain("blob/abcdef1234/");
  expect(panel.textContent).not.toContain("not found");
  expect(window.location.hash).toContain(`sel=${encodeURIComponent("v1:snap")}`);
});

it("opens a fingerprint only the base snapshot holds when the run fails", async () => {
  const base = fakeSource({
    asOf,
    data: {
      ...findingsData,
      findings: { main: { branch: "main", commit: "abcdef1234", at: asOf, part: 1, parts: 1, findings: [{ gate: "gosec", component: "api", path: "base.go", severity: "low", fingerprint: "v1:snap" }] } },
    } as never,
  });
  const failing = { ...base, run: async () => ({ ok: false, failure: { kind: "unavailable", message: "down" } }) } as unknown as typeof base;
  window.location.hash = `${findings}?sel=v1%3Asnap`;
  render(<App source={failing} inline={{ at: asOf, repository: "o/r", head: "feedface00" }} />);
  const panel = await screen.findByRole("region", { name: "Finding details" });
  await waitFor(() => expect(panel.textContent).toContain("base.go"));
  expect(panel.textContent).toContain("The tool's detail is not recorded for this finding.");
  expect(within(panel).getByRole("link", { name: /base\.go/ }).getAttribute("href")).toContain("blob/abcdef1234/");
  expect(panel.textContent).not.toContain("not found");
});

it("links a snapshot row at the snapshot's commit when the report holds no run", async () => {
  const base = fakeSource({
    asOf,
    data: {
      ...findingsData,
      findings: { main: { branch: "main", commit: "abcdef1234", at: asOf, part: 1, parts: 1, findings: [{ gate: "gosec", component: "api", path: "base.go", severity: "low", fingerprint: "v1:snap" }] } },
    } as never,
  });
  const noRun = { ...base, run: async () => ({ ok: false, failure: { kind: "no-history" } }) } as unknown as typeof base;
  window.location.hash = `${findings}?sel=v1%3Asnap`;
  render(<App source={noRun} inline={{ at: asOf, repository: "o/r", head: "feedface00" }} />);
  const panel = await screen.findByRole("region", { name: "Finding details" });
  await waitFor(() => expect(panel.textContent).toContain("base.go"));
  expect(within(panel).getByRole("link", { name: /base\.go/ }).getAttribute("href")).toContain("blob/abcdef1234/");
  await waitFor(() => expect(screen.getByLabelText("Finding totals").textContent).toContain("this report holds no run"));
  expect(screen.queryByText("No findings data")).toBeNull();
});

it("shows the loading state, not the snapshot row, while the run is still loading", async () => {
  const both = fakeSource({
    asOf,
    data: {
      ...findingsData,
      findings: { main: { branch: "main", commit: "abcdef1234", at: asOf, part: 1, parts: 1, findings: [{ gate: "gosec", path: "base.go", severity: "low", fingerprint: "v1:both" }] } },
    } as never,
  });
  const release: { run?: () => void } = {};
  const slow = { ...both, run: () => new Promise<Awaited<ReturnType<typeof both.run>>>((resolve) => { release.run = () => resolve(both.run()); }) } as typeof both;
  window.location.hash = `${findings}?sel=v1%3Aboth`;
  render(<App source={slow} inline={{ at: asOf, repository: "o/r" }} />);
  await screen.findByText("Loading finding");
  expect(screen.queryByText(/not in this run/)).toBeNull();
  expect(screen.queryByText(/already open on base/)).toBeNull();
  release.run?.();
});

it("says a fingerprint found nowhere is not found", async () => {
  window.location.hash = `${findings}?sel=v1%3Anothing`;
  render(<App source={findingsSource} inline={{ at: asOf }} />);
  expect(await screen.findByText("Finding not found")).toBeDefined();
  await waitFor(() => expect(screen.getByText("a.go:3")).toBeDefined());
  expect(screen.getByText("Finding not found")).toBeDefined();
});

it("says so when the report holds no run and the base no findings", async () => {
  window.location.hash = findings;
  render(<App source={fakeSource({ asOf, data: {} })} inline={{ at: asOf }} />);
  expect(await screen.findByText("No findings data")).toBeDefined();
});

const merged = (fp: string, transition: "appeared" | "resolved", at: string, commit: string): LedgerRecord => ({
  kind: "entry",
  at,
  commit,
  branch: "main",
  ruleset,
  finding_events: [{ transition, fingerprint: fp, gate: "gosec", path: "a.go", rule: "G204" }],
});

// mergeBaseSource is a run of a.go and b.go against a base whose snapshot, at c2,
// holds nothing: a.go was open at the merge base m1 and fixed on base at c2.
const mergeBaseSource = async (records: (fp: string) => LedgerRecord[]) => {
  const fp = await fingerprintOf(finding("a.go", "high") as never);
  return fakeSource({ asOf, data: { ...findingsData, ledger: { main: history([{ values: records(fp), skipped: 0 }], "main") } } });
};
const atMergeBase = { at: asOf, comparison: { state: "recorded" as const, base_commit: "m1" } };
const firstSeenOf = (path: string) => screen.getByText(`${path}:3`).closest("tr")?.textContent ?? "";

it("tells first seen at the merge base from the replayed history when the snapshot is recorded at a later commit", async () => {
  window.location.hash = findings;
  const src = await mergeBaseSource((fp) => [merged(fp, "appeared", "2026-01-01T00:00:00Z", "m1"), merged(fp, "resolved", "2026-01-02T00:00:00Z", "c2")]);
  render(<App source={src} inline={atMergeBase} />);
  await waitFor(() => expect(screen.getByText("a.go:3")).toBeDefined());
  expect(firstSeenOf("a.go")).toContain("already open on base");
  expect(firstSeenOf("b.go")).toContain("new in this change");
  expect(screen.queryByText(/cannot be told/)).toBeNull();
});

it("marks first seen unknown when the snapshot is at another commit and the history does not reach the merge base", async () => {
  window.location.hash = findings;
  const src = await mergeBaseSource((fp) => [merged(fp, "resolved", "2026-01-02T00:00:00Z", "c2")]);
  render(<App source={src} inline={atMergeBase} />);
  await waitFor(() => expect(screen.getByText("a.go:3")).toBeDefined());
  expect(firstSeenOf("a.go")).toContain("first seen unknown");
  expect(firstSeenOf("b.go")).toContain("first seen unknown");
  expect(screen.queryByText("new in this change")).toBeNull();
  expect(screen.getByText(/recorded at c2, not this change's merge base m1, so whether a finding is new cannot be told/)).toBeDefined();
});

const noSnapshot = { ok: false, failure: { kind: "no-history" } };
const withLedgerOnly = async (records: (fp: string) => LedgerRecord[]) => {
  const src = await mergeBaseSource(records);
  return { ...src, findings: async () => noSnapshot } as unknown as typeof src;
};

it("tells first seen from the ledger when the base has a ledger and no snapshot", async () => {
  window.location.hash = findings;
  const src = await withLedgerOnly((fp) => [merged(fp, "appeared", "2026-01-01T00:00:00Z", "m1")]);
  render(<App source={src} inline={atMergeBase} />);
  await waitFor(() => expect(screen.getByText("a.go:3")).toBeDefined());
  expect(firstSeenOf("a.go")).toContain("already open on base");
  expect(firstSeenOf("b.go")).toContain("new in this change");
});

it("marks first seen unknown, with no recorded-at notice, when a base with no snapshot has no ledger entry at the merge base", async () => {
  window.location.hash = findings;
  const src = await withLedgerOnly((fp) => [merged(fp, "appeared", "2026-01-01T00:00:00Z", "other")]);
  render(<App source={src} inline={atMergeBase} />);
  await waitFor(() => expect(screen.getByText("a.go:3")).toBeDefined());
  expect(firstSeenOf("a.go")).toContain("first seen unknown");
  expect(firstSeenOf("b.go")).toContain("first seen unknown");
  expect(screen.queryByText(/recorded at/)).toBeNull();
});

it("lists a readable run's findings with a warning when the base's open findings cannot be read", async () => {
  window.location.hash = findings;
  const failing = { ...findingsSource, findings: async () => ({ ok: false, failure: { kind: "unavailable", detail: "snapshot down" } }) } as unknown as typeof findingsSource;
  render(<App source={failing} inline={{ at: asOf }} />);
  await waitFor(() => expect(screen.getByText("a.go:3")).toBeDefined());
  expect(screen.getByText("b.go:3")).toBeDefined();
  expect(firstSeenOf("a.go")).toContain("first seen unknown");
  const alert = screen.getByText(/open findings could not be read/).closest("[role=alert]");
  expect(alert?.textContent).toContain("The base branch's open findings could not be read (snapshot down), so whether a finding is new cannot be told.");
  expect(screen.queryByText("Findings not available")).toBeNull();
});

it("reads a run's findings as new when the base has no recorded history", async () => {
  window.location.hash = findings;
  const noHistory = { ok: false, failure: { kind: "no-history" } };
  const src = { ...findingsSource, findings: async () => noHistory, ledger: async () => noHistory } as unknown as typeof findingsSource;
  render(<App source={src} inline={{ at: asOf, comparison: { state: "no-record", base_commit: "m1" } as never }} />);
  await waitFor(() => expect(screen.getByText("a.go:3")).toBeDefined());
  expect(firstSeenOf("a.go")).toContain("new in this change");
  expect(screen.queryByText(/recorded at/)).toBeNull();
});

it("lists the snapshot when the run carries no documents and the history cannot reach the merge base", async () => {
  window.location.hash = findings;
  const snap = { branch: "main", commit: "c2", at: asOf, part: 1, parts: 1, findings: [{ gate: "gosec", path: "base.go", severity: "low", fingerprint: "v1:snap" }] };
  const src = fakeSource({
    asOf,
    data: { ...findingsData, run: { commit: "x", measurements: { ruleset } as never }, findings: { main: snap } } as never,
  });
  render(<App source={src} inline={atMergeBase} />);
  await waitFor(() => expect(screen.getByText("base.go")).toBeDefined());
  expect(screen.queryByText("No findings are open on the base branch.")).toBeNull();
});

it("does not list an empty base beside an unreadable snapshot when the run carries no documents", async () => {
  window.location.hash = findings;
  const src = {
    ...findingsSource,
    run: async () => ({ ok: true, data: { commit: "x" } }),
    findings: async () => ({ ok: false, failure: { kind: "unavailable", detail: "snapshot down" } }),
  } as unknown as typeof findingsSource;
  render(<App source={src} inline={{ at: asOf }} />);
  expect(await screen.findByText("Findings not available")).toBeDefined();
  expect(screen.queryByText("No findings are open on the base branch.")).toBeNull();
  expect(screen.queryByText("Base findings not available")).toBeNull();
});

it("says a deep-linked finding may be in the history when the history cannot be read", async () => {
  window.location.hash = `${findings}?sel=v1%3Agone`;
  const failing = { ...findingsSource, ledger: async () => ({ ok: false, failure: { kind: "unavailable", detail: "ledger down" } }) } as unknown as typeof findingsSource;
  render(<App source={failing} inline={{ at: asOf }} />);
  const panel = await screen.findByRole("region", { name: "Finding details" });
  await waitFor(() => expect(panel.textContent).toContain("Finding not located"));
  expect(panel.textContent).toContain("the history could not be read, so it may be there");
  expect(panel.textContent).not.toContain("Finding not found");
});

const componentsLedger = history(
  [
    {
      values: [
        { kind: "entry", at: "2026-01-01T00:00:00Z", commit: "c1", branch: "main", ruleset, components: { api: { coverage: { covered: 5, total: 10 } }, web: { coverage: { covered: 8, total: 10 } } } } as LedgerRecord,
      ],
      skipped: 0,
    },
  ],
  "main",
);

it("renders the Components tab on the component the fragment names", async () => {
  window.location.hash = "#/components?c=web";
  render(<App source={fakeSource({ asOf, data: { ledger: { main: componentsLedger } } })} inline={{ at: asOf }} />);
  expect(screen.getByRole("tab", { name: "Components" }).getAttribute("aria-selected")).toBe("true");
  expect(await screen.findByRole("group", { name: "web figures" })).toBeDefined();
});

it("opens the Components tab on the history's first component when the fragment names none", async () => {
  window.location.hash = "#/components";
  render(<App source={fakeSource({ asOf, data: { ledger: { main: componentsLedger } } })} inline={{ at: asOf }} />);
  expect(await screen.findByRole("group", { name: "api figures" })).toBeDefined();
});

it("renders the run's CRAP functions beside the notice when the ledger holds no records", async () => {
  window.location.hash = "#/components?c=api";
  const run = {
    commit: "r1",
    measurements: { tree: "t", components: { api: { covered: 6, total: 10, crap: { above: 1, worst: 40 }, crap_functions: [{ name: "tangled", file: "api.go", line: 3, complexity: 9, covered: 1, total: 10, score: 40 }] } } },
  };
  render(<App source={fakeSource({ asOf, data: { ledger: { main: history([], "main") }, run } })} inline={{ at: asOf }} />);
  expect(await screen.findByText("No records for main yet")).toBeDefined();
  expect(await screen.findByText("tangled")).toBeDefined();
});

const crapRun = {
  commit: "r1",
  measurements: { tree: "t", components: { api: { covered: 6, total: 10, crap: { above: 1, worst: 40 }, crap_functions: [{ name: "tangled", file: "api.go", line: 3, complexity: 9, covered: 1, total: 10, score: 40 }] } } },
};

it("keeps the Components tab's ledger notice mounted and reads the ledger once per consumer when it settles empty", async () => {
  window.location.hash = "#/components?c=api";
  const src = fakeSource({ asOf, data: { ledger: { main: history([], "main") }, run: crapRun } });
  const ledger = vi.spyOn(src, "ledger");
  render(<App source={src} inline={{ at: asOf }} />);
  expect(await screen.findByText("No records for main yet")).toBeDefined();
  expect(await screen.findByText("tangled")).toBeDefined();
  expect(screen.queryByText("Reading the history…")).toBeNull();
  // ParityBanner, ComponentsTab and its one LedgerState each read the ledger once; a remounted LedgerState would make it four.
  expect(ledger).toHaveBeenCalledTimes(3);
});

it("renders the run's CRAP functions beside the failure notice when the ledger cannot be read", async () => {
  window.location.hash = "#/components?c=api";
  render(<App source={fakeSource({ asOf, failures: { ledger: { kind: "unavailable" } }, data: { run: crapRun } })} inline={{ at: asOf }} />);
  expect(await screen.findByText("History not available")).toBeDefined();
  expect(await screen.findByText("tangled")).toBeDefined();
});

it("reads the Components tab's base figures from the inline comparison's base commit, not the latest entry", async () => {
  window.location.hash = "#/components?c=api";
  const at = (day: string, commit: string, covered: number) =>
    ({ kind: "entry", at: `2026-01-0${day}T00:00:00Z`, commit, branch: "main", ruleset, components: { api: { coverage: { covered, total: 10 } } } }) as LedgerRecord;
  const ledger = history([{ values: [at("1", "base1", 5), at("2", "latest", 8)], skipped: 0 }], "main");
  const run = { commit: "r1", measurements: { tree: "t", components: { api: { covered: 9, total: 10 } } } };
  render(<App source={fakeSource({ asOf, data: { ledger: { main: ledger }, run } })} inline={{ at: asOf, comparison: { state: "recorded", base_commit: "base1" } }} />);
  const figures = await screen.findByRole("group", { name: "api figures" });
  await waitFor(() => expect(figures.textContent).toContain("+40 pp"));
  expect(figures.textContent).not.toContain("+10 pp");
});
