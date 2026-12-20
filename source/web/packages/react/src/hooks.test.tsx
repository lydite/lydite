import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, expect, it } from "vitest";
import { useFragmentTab } from "./hooks.ts";

const findings = "#/findings";

afterEach(() => {
  cleanup();
  window.location.hash = "";
});

const ids = ["overview", "findings"] as const;

function Tab() {
  const [tab] = useFragmentTab(ids, "overview");
  return <output>{tab}</output>;
}

function tabAt(hash: string): string | null {
  window.location.hash = hash;
  render(<Tab />);
  return screen.getByRole("status").textContent;
}

it("selects the tab a plain fragment names", () => {
  expect(tabAt(findings)).toBe("findings");
});

it("ignores the query after the tab id", () => {
  expect(tabAt(`${findings}?severity=low`)).toBe("findings");
});

it("selects the fallback for an unknown tab", () => {
  expect(tabAt("#/nope?x=1")).toBe("overview");
});

it("selects the fallback for an empty fragment", () => {
  expect(tabAt("")).toBe("overview");
});
