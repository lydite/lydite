import { fakeSource, type Failure, type Run, type RunDocument, type RunRow, type Status } from "@lydite/sdk";
import { cleanup, screen, waitFor, within } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { ThisRun } from "../index.ts";
import { renderWithSource } from "../testing.tsx";
import { commands } from "./commands.ts";

afterEach(cleanup);

const asOf = "2026-01-02T03:04:05Z";
const doc = (command: string, over: Partial<RunDocument> = {}): RunDocument => ({
  command,
  verdict: "pass",
  exit: 0,
  duration_ms: 1,
  rows: [{ status: "pass", label: "gosec(cli)", value: "0 findings" }],
  ...over,
});
const show = (run: Run, failure?: Failure) =>
  renderWithSource(<ThisRun />, {
    source: failure === undefined ? fakeSource({ asOf, data: { run } }) : fakeSource({ asOf, failure }),
    branch: "main",
  });
const section = async (command: string) => (await screen.findByRole("region", { name: command })) as HTMLElement;
const all = commands.map((c) => doc(c));

describe("ThisRun", () => {
  it("shows a placeholder while loading", () => {
    show({ documents: all });
    expect(screen.getByRole("status").getAttribute("data-this-run")).toBe("loading");
  });

  it("says the run could not be read, not an empty panel", async () => {
    show({}, { kind: "unavailable", detail: "down" });
    const alert = await screen.findByRole("alert");
    expect(alert.textContent).toContain("could not be read");
    expect(alert.textContent).toContain("down");
  });

  it("lists every command in order with its verdict", async () => {
    show({ documents: all.map((d) => ({ ...d, verdict: "fail" as const })) });
    await section("scan");
    const sections = screen.getAllByRole("region");
    expect(sections.map((s) => s.getAttribute("data-command"))).toEqual([...commands]);
    expect(within(sections[1] as HTMLElement).getByText("Failure")).toBeTruthy();
  });

  it("renders a command with no document as did not run", async () => {
    show({ documents: all.filter((d) => d.command !== "mutation") });
    const s = await section("mutation");
    expect(s.getAttribute("data-state")).toBe("did-not-run");
    expect(s.textContent).toContain("did not run");
    expect(s.textContent).not.toContain("Success");
  });

  it("renders a document with null rows as did not run", async () => {
    show({ documents: all.map((d) => (d.command === "test" ? { ...d, rows: null } : d)) });
    const s = await section("test");
    expect(s.getAttribute("data-state")).toBe("did-not-run");
    expect(s.textContent).not.toContain("Success");
  });

  it("renders a crashed document as crashed, naming the gate", async () => {
    show({ documents: [doc("scan", { crashed: [{ gate: "gosec", component: "cli" }] })] });
    const s = await section("scan");
    expect(s.querySelector("[data-crashed]")?.textContent).toContain("gosec(cli)");
  });

  it("renders an incomplete verdict as incomplete", async () => {
    show({ documents: [doc("test", { verdict: "incomplete" })] });
    expect((await section("test")).textContent).toContain("Incomplete");
  });

  it("displays each verdict", async () => {
    show({ documents: [doc("review", { verdict: "refer" }), doc("scan"), doc("test", { verdict: "fail" })] });
    expect((await section("review")).textContent).toContain("Needs attention");
    expect((await section("scan")).textContent).toContain("Success");
    expect((await section("test")).textContent).toContain("Failure");
  });

  const labels: [Status, string][] = [
    ["pass", "passed"],
    ["fail", "failed"],
    ["refer", "referred"],
    ["unmeasured", "did not run: unmeasured"],
    ["dropped", "did not run: dropped"],
    ["new", "new"],
    ["context", "context"],
    ["declined", "declined"],
  ];
  it.each(labels)("labels a %s row", async (status, label) => {
    const row: RunRow = { status, label: "crap(cli)", value: "v", detail: ["why"] };
    show({ documents: [doc("scan", { rows: [row] })] });
    const item = (await section("scan")).querySelector(`li[data-status="${status}"]`);
    expect(item?.textContent).toContain("crap(cli)");
    expect(item?.textContent).toContain(label);
    expect(item?.textContent).toContain("v");
    expect(item?.textContent).toContain("why");
  });

  it.each(["unmeasured", "dropped"] as const)("never renders a %s row as passed", async (status) => {
    show({ documents: [doc("scan", { rows: [{ status, label: "crap(cli)" }] })] });
    const item = (await section("scan")).querySelector("li");
    expect(item?.textContent).toContain("did not run");
    expect(item?.textContent).not.toContain("✓");
  });

  it("renders an unrecognised status and verdict as attention naming the value", async () => {
    const row = { status: "skipped", label: "crap(cli)" } as unknown as RunRow;
    show({ documents: [doc("scan", { verdict: "error" as unknown as RunDocument["verdict"], rows: [row] })] });
    const s = await section("scan");
    expect(s.textContent).toContain("unknown verdict: error");
    expect(s.querySelector("li")?.textContent).toContain("unknown status: skipped");
    expect(s.textContent).not.toContain("✓");
  });

  it("reads an inherited Object.prototype member as an unrecognised status and verdict", async () => {
    const row = { status: "constructor", label: "crap(cli)" } as unknown as RunRow;
    show({ documents: [doc("scan", { verdict: "toString" as unknown as RunDocument["verdict"], rows: [row] })] });
    const s = await section("scan");
    expect(s.textContent).toContain("unknown verdict: toString");
    expect(s.querySelector("li")?.textContent).toContain("unknown status: constructor");
    expect(s.textContent).toContain("!");
    expect(s.textContent).not.toContain("✓");
  });

  it("keeps the rows in the order the document has them", async () => {
    const rows: RunRow[] = ["c", "a", "b"].map((label) => ({ status: "pass", label }));
    show({ documents: [doc("scan", { rows })] });
    await waitFor(async () => {
      const items = (await section("scan")).querySelectorAll("li");
      expect([...items].map((li) => li.querySelector("span:nth-of-type(2)")?.textContent)).toEqual(["c", "a", "b"]);
    });
  });
});
