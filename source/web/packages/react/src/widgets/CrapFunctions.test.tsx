import type { CRAPFunction } from "@lydite/sdk";
import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, beforeAll, describe, expect, it, vi } from "vitest";
import { CrapFunctions } from "./CrapFunctions.tsx";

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

const fn = (extra: Partial<CRAPFunction> = {}): CRAPFunction => ({ name: "Parse", file: "a/b.go", line: 12, complexity: 9, covered: 1, total: 4, score: 31.5, ...extra });

describe("CrapFunctions", () => {
  it("lists the functions above the gate in the order given", () => {
    render(<CrapFunctions view={{ state: "measured", above: 2, worst: 31.5, functions: [fn(), fn({ name: "Walk", score: 12 })] }} />);
    expect(screen.getByText("This run's functions")).toBeTruthy();
    expect(screen.getByText("Parse")).toBeTruthy();
    expect(screen.getByText("Walk")).toBeTruthy();
    expect(screen.getAllByText("25.0%")).toBeTruthy();
    expect(screen.getByText("31.5")).toBeTruthy();
    for (const h of ["Function", "File", "Line", "Complexity", "Coverage", "Score"]) {
      expect(screen.getByText(h)).toBeTruthy();
    }
  });

  it("says none is above the gate for a clean run", () => {
    render(<CrapFunctions view={{ state: "clean", above: 0, worst: 3 }} />);
    expect(screen.getByRole("status").textContent).toContain("No function is above the gate");
  });

  it("states the recorded count for a carried component", () => {
    render(<CrapFunctions view={{ state: "carried", recorded: 4 }} />);
    expect(screen.getByRole("status").textContent).toContain("Not measured in this run");
    expect(document.body.textContent).toContain("The recorded count is 4.");
  });

  it("does not invent a count for a carried component with none recorded", () => {
    render(<CrapFunctions view={{ state: "carried", recorded: undefined }} />);
    expect(document.body.textContent).toContain("No recorded count is available");
    expect(document.body.textContent).not.toContain("The recorded count is");
  });

  it("says a component has no CRAP figure when unmeasured", () => {
    render(<CrapFunctions view={{ state: "unmeasured" }} />);
    expect(screen.getByRole("status").textContent).toContain("No CRAP figure");
  });

  it("renders the recorded trend beside the run's functions", () => {
    render(<CrapFunctions view={{ state: "unmeasured" }} recorded={<div data-testid="trend" />} />);
    expect(screen.getByTestId("trend")).toBeTruthy();
  });
});
