import { fakeSource, history, type Identity, type Record as LedgerRecord } from "@lydite/sdk";
import { act, cleanup, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeAll, expect, it, vi } from "vitest";
import { App } from "./App";

// Every findingsView call is held until the test releases it, so a view whose
// inputs changed while it was being derived can be made to settle last.

const calls = vi.hoisted(() => [] as { signal: AbortSignal | undefined; release: () => void }[]);

vi.mock("@lydite/sdk", async (importOriginal) => {
  const sdk = await importOriginal<typeof import("@lydite/sdk")>();
  return {
    ...sdk,
    findingsView: (...args: Parameters<typeof sdk.findingsView>) => {
      const result = sdk.findingsView(...args);
      let release = () => {};
      const held = new Promise<void>((resolve) => {
        release = resolve;
      });
      calls.push({ signal: args[2], release });
      return held.then(() => result);
    },
  };
});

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
const finding = (path: string) => ({ gate: "gosec", path, line: 3, rule: "G204", severity: "high", message: `msg ${path}`, site: path, ordinal: 0 });
const source = fakeSource({
  asOf,
  data: {
    ledger: { main: history([{ values: [entry], skipped: 0 }], "main") },
    run: { commit: "9f3c2e1abcdef", documents: [{ command: "scan", verdict: "fail", exit: 1, duration_ms: 1, rows: [], findings: [finding("a.go")] }] as never },
    findings: { main: { branch: "main", commit: "c1", at: asOf, part: 1, parts: 1, findings: [] } },
  },
});

it("aborts a view whose inputs changed and never shows it when it settles after the current one", async () => {
  window.location.hash = "#/findings";
  const view = render(<App source={source} inline={{ at: asOf }} />);
  await waitFor(() => expect(calls).toHaveLength(1));
  const [stale] = calls;
  view.rerender(<App source={source} inline={{ at: asOf, comparison: { state: "recorded", base_commit: "c1" } }} />);
  await waitFor(() => expect(calls).toHaveLength(2));
  expect(stale?.signal?.aborted).toBe(true);

  await act(async () => calls[1]?.release());
  await waitFor(() => expect(screen.getByText("a.go:3")).toBeDefined());
  await act(async () => {
    stale?.release();
    await new Promise((resolve) => setTimeout(resolve, 0));
  });
  expect(screen.getByText("a.go:3")).toBeDefined();
  expect(screen.queryByText("Loading findings")).toBeNull();
});
