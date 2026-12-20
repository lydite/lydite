import type { ResolvedFinding, ResolvedList } from "@lydite/sdk";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeAll, describe, expect, it, vi } from "vitest";
import { ResolvedFindings } from "./ResolvedFindings.tsx";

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

const resolution = { commit: "abcdef1234567890", at: "2026-03-02T10:00:00Z" };
const finding = (extra: Partial<ResolvedFinding> = {}): ResolvedFinding => ({
  fingerprint: "f1",
  gate: "gosec",
  path: "a.go",
  rule: "G204",
  open: false,
  appearances: [{ commit: "1111111", at: "2026-03-01T10:00:00Z" }],
  resolutions: [resolution],
  resolvedIn: resolution,
  ...extra,
});
const listOf = (resolved: ResolvedFinding[], window: ResolvedList["window"] = { start: "2026-03-01T00:00:00Z", truncated: false, dropped: 0, skipped: 0 }): ResolvedList => ({ window, resolved, findings: resolved });
const show = (list: ResolvedList, selected?: string) => {
  const onSelect = vi.fn();
  render(<ResolvedFindings list={list} onSelect={onSelect} {...(selected === undefined ? {} : { selected })} />);
  return { onSelect };
};

describe("ResolvedFindings", () => {
  it("says the list covers the whole history when nothing was dropped", () => {
    show(listOf([finding()]));
    expect(screen.getByText(/covers the whole recorded history/)).toBeTruthy();
  });

  it("states the window start and dropped count when truncated", () => {
    show(listOf([finding()], { start: "2026-03-01T00:00:00Z", truncated: true, dropped: 3, skipped: 0 }));
    const text = document.body.textContent ?? "";
    expect(text).toContain("from 2026-03-01T00:00:00Z");
    expect(text).toContain("3 older records left out");
    expect(text).toContain("This list covers the recorded history from 2026-03-01T00:00:00Z; 3 older records left out.");
    expect(text).not.toContain("unreadable");
  });

  it("states a truncated window's skipped records and calls what it covers readable", () => {
    show(listOf([finding()], { start: "2026-03-01T00:00:00Z", truncated: true, dropped: 3, skipped: 1 }));
    expect(document.body.textContent).toContain(
      "This list covers the readable recorded history from 2026-03-01T00:00:00Z; 3 older records left out. 1 unreadable record was skipped, so a resolution or reappearance they held is missing.",
    );
  });

  it("states skipped records apart from dropped ones and never claims the whole history", () => {
    show(listOf([finding()], { start: "2026-03-01T00:00:00Z", truncated: false, dropped: 0, skipped: 2 }));
    const text = document.body.textContent ?? "";
    expect(text).toContain("2 unreadable records were skipped, so a resolution or reappearance they held is missing");
    expect(text).toContain("readable recorded history");
    expect(text).not.toContain("whole recorded history");
    expect(text).not.toContain("left out");
  });

  it("shows a dash and the fingerprint for a finding with no recorded path or rule", () => {
    const { path: _p, rule: _r, ...bare } = finding();
    show(listOf([bare as ResolvedFinding]));
    expect(screen.getByRole("button", { name: "Show history: f1" })).toBeTruthy();
    expect(screen.getAllByText("—").length).toBeGreaterThanOrEqual(2);
  });

  it("renders each row's commit, time, rule and path", () => {
    show(listOf([finding()]));
    expect(screen.getByText("abcdef1")).toBeTruthy();
    expect(screen.getByText("2026-03-02T10:00:00Z")).toBeTruthy();
    expect(screen.getByText("G204")).toBeTruthy();
    expect(screen.getByText("a.go")).toBeTruthy();
  });

  it("notes earlier appearances only when the data holds them", () => {
    show(listOf([finding(), finding({ fingerprint: "f2", path: "b.go", appearances: [resolution, resolution], resolutions: [resolution, resolution] })]));
    expect(screen.getAllByText("appeared 2 times, resolved 2 times")).toHaveLength(1);
    expect(document.body.textContent).not.toMatch(/1 times/);
  });

  it("selects a row from its button", () => {
    const { onSelect } = show(listOf([finding()]), "f1");
    const button = screen.getByRole("button", { name: "Show history: G204" });
    fireEvent.click(button);
    expect(onSelect).toHaveBeenLastCalledWith("f1");
    expect(button.getAttribute("aria-pressed")).toBe("true");
  });

  it("states the window in an explicit empty panel", () => {
    show(listOf([]));
    expect(screen.getByText("No findings resolved in this window")).toBeTruthy();
    expect(screen.getByText(/covers the whole recorded history/)).toBeTruthy();
  });

  it("renders no severity or message", () => {
    show(listOf([finding()]));
    expect(screen.queryByText("Severity")).toBeNull();
    expect(screen.queryByText("Message")).toBeNull();
  });
});
