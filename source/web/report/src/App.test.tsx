import { fakeSource, type Identity, type Record as LedgerRecord } from "@lydite/sdk";
import { history } from "@lydite/sdk";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, expect, it } from "vitest";
import { App } from "./App";
import { brand, surface } from "./theme/tokens";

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
  window.location.hash = "#/findings";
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
