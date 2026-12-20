import type { FindingRow, FindingsState, FindingsView } from "@lydite/sdk";
import { countBySeverity } from "@lydite/sdk";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeAll, describe, expect, it, vi } from "vitest";
import { FindingsList } from "./FindingsList.tsx";

afterEach(cleanup);

// jsdom has no layout engine: the windowed table gets a stub observer and a
// viewport tall enough to mount every row.
beforeAll(() => {
  vi.stubGlobal("ResizeObserver", class { observe() {} unobserve() {} disconnect() {} });
  const box = { x: 0, y: 0, top: 0, left: 0, right: 800, bottom: 800, width: 800, height: 800 };
  vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockReturnValue({ ...box, toJSON: () => box });
  for (const key of ["offsetHeight", "offsetWidth", "clientHeight", "clientWidth"]) {
    Object.defineProperty(HTMLElement.prototype, key, { configurable: true, value: 800 });
  }
});

const row = (extra: Partial<FindingRow>): FindingRow => ({ fingerprint: "f1", gate: "gosec", path: "a.go", severity: "high", firstSeen: "new", ...extra });
const viewOf = (findings: FindingRow[], extra: Partial<FindingsView> = {}): FindingsView => ({ source: "run", incomplete: false, findings, counts: countBySeverity(findings), crashed: [], firstSeenFrom: "snapshot", ...extra });
const plain: FindingsState = { filters: {}, sort: "severity" };
const show = (view: FindingsView, state: FindingsState = plain, commits?: { snapshot: string; mergeBase: string }) => {
  const onSelect = vi.fn();
  const onChange = vi.fn();
  render(<FindingsList view={view} state={state} onSelect={onSelect} onChange={onChange} commits={commits} />);
  return { onSelect, onChange };
};

describe("FindingsList", () => {
  it("renders a row per finding with its location, gate, component and first seen", () => {
    show(viewOf([row({ line: 12, component: "cli" }), row({ fingerprint: "f2", path: "b.go", firstSeen: "open" })]));
    expect(screen.getByText("a.go:12")).toBeTruthy();
    expect(screen.getByText("cli")).toBeTruthy();
    expect(screen.getByText("new in this change")).toBeTruthy();
    expect(screen.getByText("already open on base")).toBeTruthy();
  });

  it("says a crashed scanner makes the list incomplete, with and without findings", () => {
    const crashed = [{ gate: "gosec", component: "api" }, { gate: "semgrep" }];
    show(viewOf([], { crashed }));
    expect(screen.getByRole("alert").textContent).toContain("Crashed, so its findings are not a complete answer: gosec(api), semgrep");
    expect(screen.getByText("This run reports no findings, but a scanner crashed, so this is not a complete answer.")).toBeTruthy();
    cleanup();
    show(viewOf([]));
    expect(screen.queryByRole("alert")).toBeNull();
    expect(screen.getByText("This run reports no findings.")).toBeTruthy();
  });

  it("summarises the counts by severity with labels", () => {
    show(viewOf([row({}), row({ fingerprint: "f2", severity: "low" })]));
    const counts = screen.getByRole("list", { name: "Findings by severity" });
    expect(counts.textContent).toContain("1 high");
    expect(counts.textContent).toContain("1 low");
    expect(counts.textContent).toContain("0 critical");
  });

  it("selects a row from a focusable native button, which Enter and Space activate", () => {
    const { onSelect } = show(viewOf([row({ rule: "G204" })]));
    const button = screen.getByRole("button", { name: "Show details: G204" });
    fireEvent.click(button);
    expect(onSelect).toHaveBeenLastCalledWith("f1");
    expect(button.tagName).toBe("BUTTON");
    expect(button.tabIndex).toBeGreaterThanOrEqual(0);
  });

  it("marks the selected row's button pressed", () => {
    show(viewOf([row({ rule: "G204" })]), { ...plain, selected: "f1" });
    expect(screen.getByRole("button", { name: "Show details: G204" }).getAttribute("aria-pressed")).toBe("true");
  });

  it("links a rule with a documentation page and shows other rules as text", () => {
    show(viewOf([row({ rule: "G204" }), row({ fingerprint: "f2", gate: "crap", rule: "complexity" })]));
    const link = screen.getByRole("link", { name: "G204" });
    expect(link.getAttribute("href")).toBe("https://securego.io/docs/rules/g204.html");
    expect(link.getAttribute("target")).toBe("_blank");
    expect(link.getAttribute("rel")).toBe("noopener noreferrer");
    expect(screen.getByText("complexity").closest("a")).toBeNull();
  });

  it("says a snapshot list is the base branch's open findings", () => {
    show(viewOf([row({ firstSeen: "open" })], { source: "snapshot" }));
    expect(screen.getByText(/the list is the base branch's open findings/)).toBeTruthy();
  });

  it("badges a finding whose first seen is unknown", () => {
    show(viewOf([row({ firstSeen: "unknown" })], { firstSeenFrom: "none" }));
    expect(screen.getByText("first seen unknown")).toBeTruthy();
    expect(screen.queryByText("new in this change")).toBeNull();
  });

  it("says first seen cannot be told when the snapshot is recorded at another commit than the merge base", () => {
    show(viewOf([row({ firstSeen: "unknown" })], { firstSeenFrom: "none" }), plain, { snapshot: "snapsha", mergeBase: "basesha" });
    expect(screen.getByRole("status").textContent).toContain("recorded at snapsha, not this change's merge base basesha, so whether a finding is new cannot be told");
    cleanup();
    show(viewOf([row({})], { firstSeenFrom: "history" }), plain, { snapshot: "snapsha", mergeBase: "basesha" });
    expect(screen.queryByText(/cannot be told/)).toBeNull();
  });

  it("warns that an incomplete snapshot may misreport new findings", () => {
    show(viewOf([row({})], { source: "snapshot", incomplete: true }));
    expect(screen.getByRole("alert").textContent).toContain("one part of several");
  });

  it("states that a run has no findings", () => {
    show(viewOf([]));
    expect(screen.getByText("No findings")).toBeTruthy();
  });

  it("offers to clear the filters when none match", () => {
    const { onChange } = show(viewOf([row({})]), { filters: { gate: "semgrep" }, sort: "gate" });
    expect(screen.getByText("No findings match the filters")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Clear filters" }));
    expect(onChange).toHaveBeenCalledWith({ filters: {}, sort: "gate" });
  });

  it("applies the filters to the rows", () => {
    show(viewOf([row({}), row({ fingerprint: "f2", gate: "semgrep", path: "b.yml" })]), { filters: { gate: "semgrep" }, sort: "severity" });
    expect(screen.queryByText("a.go")).toBeNull();
    expect(screen.getByText("b.yml")).toBeTruthy();
    expect(screen.getByText("Showing 1 of 2")).toBeTruthy();
  });
});
