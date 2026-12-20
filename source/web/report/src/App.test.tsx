import { fakeSource, type Identity, type Record as LedgerRecord } from "@lydite/sdk";
import { history } from "@lydite/sdk";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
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

it("reads the base comparison and repository from the page's inlined element", () => {
  const el = document.createElement("script");
  el.id = "lydite-data";
  el.type = "application/json";
  el.textContent = JSON.stringify({ at: asOf, comparison: { state: "recorded" } });
  document.body.append(el);
  try {
    render(<App source={source} />);
    expect(screen.getAllByRole("tab")).toHaveLength(3);
  } finally {
    el.remove();
  }
});
