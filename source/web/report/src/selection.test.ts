import type { Read } from "@lydite/react";
import type { FindingRow, FindingsView, OpenDocument, Run } from "@lydite/sdk";
import { describe, expect, it } from "vitest";
import { selectRow, unreadSources, type ViewStatus } from "./selection";

const runRow = { fingerprint: "in-run", path: "a.go", gate: "gosec" } as FindingRow;
const viewOf = (source: FindingsView["source"]): ViewStatus => ({ status: "ready", view: { source, findings: [runRow] } as unknown as FindingsView });
const snapshot: Read<OpenDocument> = {
  status: "ready",
  asOf: "",
  data: { branch: "main", commit: "snap", at: "", part: 1, parts: 1, findings: [{ fingerprint: "in-snapshot", gate: "gosec", component: "cli", path: "b.go" }] },
};
const run: Read<Run> = { status: "ready", asOf: "", data: { commit: "run-commit" } as Run };
const loading = { status: "loading" } as const;
const failed = (kind: "no-history" | "no-access"): Read<never> => ({ status: "failed", failure: { kind } });

describe("selectRow", () => {
  it("answers the run's own row, linked at the PR head when there is one", () => {
    expect(selectRow("in-run", viewOf("run"), run, snapshot, "pr-head")).toEqual({ row: runRow, source: "run", head: "pr-head" });
  });

  it("links a run row at the run's commit when the report carries no head", () => {
    expect(selectRow("in-run", viewOf("run"), run, snapshot, "").head).toBe("run-commit");
    expect(selectRow("in-run", viewOf("run"), loading, snapshot, undefined).head).toBeUndefined();
  });

  it("marks a snapshot row the run lacks as absent, linked at the snapshot's commit", () => {
    const s = selectRow("in-snapshot", viewOf("run"), run, snapshot, "pr-head");
    expect(s.row?.fingerprint).toBe("in-snapshot");
    expect(s).toMatchObject({ source: "absent", head: "snap" });
  });

  it("answers a snapshot row as the snapshot's when the view lists the snapshot", () => {
    expect(selectRow("in-snapshot", viewOf("snapshot"), run, snapshot, "pr-head")).toMatchObject({ source: "snapshot", head: "snap" });
    expect(selectRow("in-run", viewOf("snapshot"), run, snapshot, "pr-head")).toMatchObject({ source: "snapshot", head: "snap" });
  });

  it("falls back to the snapshot when the view failed", () => {
    expect(selectRow("in-snapshot", { status: "failed" }, run, snapshot, "pr-head")).toMatchObject({ source: "snapshot", head: "snap" });
  });

  it("waits for a loading view before consulting the snapshot", () => {
    expect(selectRow("in-snapshot", loading, run, snapshot, "pr-head")).toEqual({ row: undefined, source: "run", head: "pr-head" });
  });

  it("answers no row for a fingerprint found nowhere", () => {
    expect(selectRow("nowhere", viewOf("run"), run, snapshot, "pr-head")).toEqual({ row: undefined, source: "run", head: "pr-head" });
    expect(selectRow("in-snapshot", { status: "failed" }, run, loading, "pr-head")).toEqual({ row: undefined, source: "run", head: "pr-head" });
  });
});

describe("unreadSources", () => {
  it("names every source that failed for a reason other than no history", () => {
    expect(unreadSources(failed("no-access"), failed("no-access"), failed("no-access"))).toEqual(["this run", "the base branch's open findings", "the history"]);
  });

  it("names nothing for a loaded, loading or historyless source", () => {
    expect(unreadSources(run, loading, failed("no-history"))).toEqual([]);
  });
});
