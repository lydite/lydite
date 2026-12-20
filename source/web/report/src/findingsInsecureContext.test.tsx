import { fakeSource, history, type Identity, type Record as LedgerRecord } from "@lydite/sdk";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeAll, beforeEach, expect, it, vi } from "vitest";
import { App } from "./App";

// A page outside a secure context exposes `crypto` without `crypto.subtle`.
// The Findings tab still lists a run's findings there.

beforeAll(() => {
  vi.stubGlobal("ResizeObserver", class { observe() {} unobserve() {} disconnect() {} });
  const box = { x: 0, y: 0, top: 0, left: 0, right: 800, bottom: 800, width: 800, height: 800 };
  vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockReturnValue({ ...box, toJSON: () => box });
  for (const key of ["offsetHeight", "offsetWidth", "clientHeight", "clientWidth"]) {
    Object.defineProperty(HTMLElement.prototype, key, { configurable: true, value: 800 });
  }
});

beforeEach(() => {
  vi.stubGlobal("crypto", { getRandomValues: globalThis.crypto.getRandomValues.bind(globalThis.crypto), subtle: undefined });
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  vi.stubGlobal("ResizeObserver", class { observe() {} unobserve() {} disconnect() {} });
  window.location.hash = "";
});

const asOf = "2026-01-02T03:04:05Z";
const ruleset: Identity = { version: "1.0.0", hash: "aaa111" };
const entry: LedgerRecord = { kind: "entry", at: "2026-01-01T00:00:00Z", commit: "c1", branch: "main", ruleset };
const finding = (path: string, severity: string) => ({ gate: "gosec", path, line: 3, rule: "G204", severity, message: `msg ${path}`, site: path, ordinal: 0 });
const source = fakeSource({
  asOf,
  data: {
    ledger: { main: history([{ values: [entry], skipped: 0 }], "main") },
    run: { commit: "9f3c2e1abcdef", documents: [{ command: "scan", verdict: "fail", exit: 1, duration_ms: 1, rows: [], findings: [finding("a.go", "high"), finding("b.go", "low")] }] as never },
    findings: { main: { branch: "main", commit: "c1", at: asOf, part: 1, parts: 1, findings: [] } },
  },
});

it("lists the run's findings when the page has no crypto.subtle", async () => {
  expect(globalThis.crypto.subtle).toBeUndefined();
  window.location.hash = "#/findings";
  render(<App source={source} inline={{ at: asOf }} />);
  await waitFor(() => expect(screen.queryByText("Loading findings")).toBeNull());
  expect(screen.queryByText("Findings not available")).toBeNull();
  expect(screen.getByLabelText("Finding totals").textContent).toContain("2 findings · 1 high · 1 low");
  expect(screen.getByText("a.go:3")).toBeDefined();
});
