import { fakeSource, type Failure, history, type Identity, type Record as LedgerRecord, type Run } from "@lydite/sdk";
import { cleanup, fireEvent, screen, waitFor } from "@testing-library/react";
import { renderToString } from "react-dom/server";
import { afterEach, describe, expect, it } from "vitest";
import { renderWithSource } from "../testing.tsx";
import { Header, ParityBanner, Tabs } from "../index.ts";

afterEach(cleanup);

const asOf = "2026-01-02T03:04:05Z";
const one: Identity = { version: "1.0.0", hash: "aaa111" };
const other: Identity = { version: "1.1.0", hash: "bbb222" };
const entry = (ruleset: Identity): LedgerRecord => ({ kind: "entry", at: "2026-01-01T00:00:00Z", commit: "c1", branch: "main", ruleset });
const ledger = (ruleset: Identity) => history([{ values: [entry(ruleset)], skipped: 0 }], "main");
const run = (ruleset: Identity, commit = "9f3c2e1abcdef"): Run => ({ commit, measurements: { ruleset } as Run["measurements"] });
const failure: Failure = { kind: "unavailable", detail: "down" };

describe("ParityBanner", () => {
  it("shows a neutral placeholder while loading", () => {
    renderWithSource(<ParityBanner />, { source: fakeSource({ asOf, data: { ledger: { main: ledger(one) }, run: run(one) } }), branch: "main" });
    expect(screen.getByRole("status").getAttribute("data-parity")).toBe("loading");
  });

  it("says local matches CI", async () => {
    renderWithSource(<ParityBanner />, { source: fakeSource({ asOf, data: { ledger: { main: ledger(one) }, run: run(one) } }), branch: "main" });
    await waitFor(() => expect(screen.getByRole("status").textContent).toContain("Local matches CI"));
  });

  it("shows both rulesets' versions and hashes and what to do when they drift", async () => {
    renderWithSource(<ParityBanner />, { source: fakeSource({ asOf, data: { ledger: { main: ledger(one) }, run: run(other) } }), branch: "main" });
    await waitFor(() => expect(screen.getByRole("status").getAttribute("data-parity")).toBe("drifts"));
    const text = screen.getByRole("status").textContent ?? "";
    for (const part of [one.version, one.hash, other.version, other.hash, "not comparable", "update lydite"]) {
      expect(text).toContain(part);
    }
  });

  it.each([
    ["the ledger fails", { ledger: failure }, { ledger: { main: ledger(one) }, run: run(one) }],
    ["the run fails", { run: failure }, { ledger: { main: ledger(one) }, run: run(one) }],
  ])("says it cannot compare when %s", async (_, failures, data) => {
    renderWithSource(<ParityBanner />, { source: fakeSource({ asOf, data, failures }), branch: "main" });
    await waitFor(() => expect(screen.getByRole("status").textContent).toContain("Cannot compare with CI"));
    expect(screen.getByRole("status").textContent).toContain("the run or the base branch's history could not be read, or one of them carries none");
  });
});

describe("Header", () => {
  it("names lydite, the base branch and the run's commit", async () => {
    renderWithSource(<Header />, { source: fakeSource({ asOf, data: { run: run(one) } }), branch: "main" });
    expect(screen.getByRole("heading", { name: "lydite" })).toBeTruthy();
    expect(screen.getByLabelText("base branch").textContent).toBe("vs main");
    await waitFor(() => expect(screen.getByLabelText("commit").textContent).toBe("@ 9f3c2e1"));
  });

  it("leaves the commit out when the run cannot be read", async () => {
    renderWithSource(<Header />, { source: fakeSource({ asOf, failure }), branch: "main" });
    await waitFor(() => expect(screen.getByLabelText("base branch")).toBeTruthy());
    expect(screen.queryByLabelText("commit")).toBeNull();
  });
});

describe("Tabs", () => {
  const source = fakeSource({ asOf });
  afterEach(() => {
    window.location.hash = "";
  });

  it("renders three tabs with the first selected", () => {
    renderWithSource(<Tabs />, { source, branch: "main" });
    const tabs = screen.getAllByRole("tab");
    expect(tabs.map((t) => t.textContent)).toEqual(["Overview", "Findings", "Components"]);
    expect(tabs.map((t) => t.getAttribute("aria-selected"))).toEqual(["true", "false", "false"]);
    expect(screen.getByRole("tabpanel").textContent).toContain("comes with the next feature");
  });

  it("switches panels on selection", async () => {
    renderWithSource(<Tabs>{{ findings: <p>the findings</p> }}</Tabs>, { source, branch: "main" });
    fireEvent.click(screen.getByRole("tab", { name: "Findings" }));
    await waitFor(() => expect(screen.getByRole("tab", { name: "Findings" }).getAttribute("aria-selected")).toBe("true"));
    expect(screen.getByRole("tabpanel").textContent).toBe("the findings");
  });

  it("places supplied content in its tab", () => {
    renderWithSource(<Tabs>{{ overview: <p>this run</p> }}</Tabs>, { source, branch: "main" });
    expect(screen.getByRole("tabpanel").textContent).toBe("this run");
  });

  const selected = () => screen.getAllByRole("tab").find((t) => t.getAttribute("aria-selected") === "true")?.textContent;

  it("selects the tab a pasted fragment names", () => {
    window.location.hash = "#/components";
    renderWithSource(<Tabs />, { source, branch: "main" });
    expect(selected()).toBe("Components");
  });

  it("selects overview for an unknown fragment", () => {
    window.location.hash = "#/nowhere";
    renderWithSource(<Tabs />, { source, branch: "main" });
    expect(selected()).toBe("Overview");
  });

  it("follows a hashchange", async () => {
    renderWithSource(<Tabs />, { source, branch: "main" });
    window.location.hash = "#/findings";
    await waitFor(() => expect(selected()).toBe("Findings"));
  });

  it("writes the fragment when a tab is clicked", async () => {
    renderWithSource(<Tabs />, { source, branch: "main" });
    fireEvent.click(screen.getByRole("tab", { name: "Components" }));
    expect(window.location.hash).toBe("#/components");
    await waitFor(() => expect(selected()).toBe("Components"));
  });

  it("selects overview when rendered to a string on the server", () => {
    window.location.hash = "#/components";
    const html = renderToString(<Tabs />);
    expect(html).toMatch(/<[^>]*aria-selected="true"[^>]*>Overview</);
  });
});
