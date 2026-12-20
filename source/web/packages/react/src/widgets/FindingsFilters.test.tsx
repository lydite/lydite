import type { FindingRow, FindingsState } from "@lydite/sdk";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { FindingsFilters } from "./FindingsFilters.tsx";

afterEach(cleanup);

const row = (extra: Partial<FindingRow>): FindingRow => ({ fingerprint: "f1", gate: "gosec", path: "a.go", severity: "high", firstSeen: "new", ...extra });
const rows = [row({ component: "cli" }), row({ fingerprint: "f2", gate: "semgrep", severity: "low", component: "web", firstSeen: "open" })];
const plain: FindingsState = { filters: {}, sort: "severity" };
const show = (state: FindingsState = plain) => {
  const onChange = vi.fn();
  render(<FindingsFilters rows={rows} state={state} onChange={onChange} />);
  return onChange;
};
const pick = (name: string, option: string) => {
  fireEvent.click(screen.getByRole("combobox", { name }));
  fireEvent.click(screen.getByRole("option", { name: option }));
};

describe("FindingsFilters", () => {
  it.each([
    ["Gate", "semgrep", { gate: "semgrep" }],
    ["Severity", "low", { severity: "low" }],
    ["Component", "web", { component: "web" }],
    ["First seen", "already open on base", { firstSeen: "open" }],
    ["First seen", "first seen unknown", { firstSeen: "unknown" }],
  ])("reports the %s filter chosen", (name, option, filters) => {
    const onChange = show();
    pick(name, option);
    expect(onChange).toHaveBeenCalledWith({ filters, sort: "severity" });
  });

  it("shows each filter's chosen value, and the placeholder where none is chosen", () => {
    show({ filters: { gate: "semgrep" }, sort: "severity" });
    expect(screen.getByRole("combobox", { name: "Gate" }).textContent).toBe("semgrep");
    expect(screen.getByRole("combobox", { name: "Severity" }).textContent).toBe("Severity: all");
  });

  it("offers only the values the rows hold", () => {
    show();
    fireEvent.click(screen.getByRole("combobox", { name: "Severity" }));
    expect(screen.getAllByRole("option").map((o) => o.textContent)).toEqual(["high", "low"]);
  });

  it("reports the search text and drops the filter when it is emptied", () => {
    const onChange = show({ filters: { search: "ab", gate: "gosec" }, sort: "path" });
    const box = screen.getByRole("textbox", { name: "Search path or rule" });
    fireEvent.change(box, { target: { value: "abc" } });
    expect(onChange).toHaveBeenLastCalledWith({ filters: { search: "abc", gate: "gosec" }, sort: "path" });
    fireEvent.change(box, { target: { value: "" } });
    expect(onChange).toHaveBeenLastCalledWith({ filters: { gate: "gosec" }, sort: "path" });
  });

  it("reports the sort chosen and keeps the filters and selection", () => {
    const onChange = show({ filters: { gate: "gosec" }, sort: "severity", selected: "f1" });
    fireEvent.click(screen.getByRole("radio", { name: "Path" }));
    expect(onChange).toHaveBeenCalledWith({ filters: { gate: "gosec" }, sort: "path", selected: "f1" });
  });
});
