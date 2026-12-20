import type { FindingPanelProps, Read } from "@lydite/react";
import { type FindingsView, type OpenDocument, type Run, snapshotRow } from "@lydite/sdk";

// ViewStatus is as much of the findings view's read as a selection consults.
export type ViewStatus = { status: "loading" } | { status: "ready"; view: FindingsView } | { status: "failed" };

export interface Selection {
  row: FindingPanelProps["row"];
  source: NonNullable<FindingPanelProps["source"]>;
  head: string | undefined;
}

// selectRow resolves the selected fingerprint to its row, where the row came
// from and the commit its file links are pinned to. A finding the run lacks may
// still be open on base: the snapshot holds it. The snapshot lookup waits only
// while the view is loading, because the run may yet hold the finding; a settled
// view, ready or failed, falls back to the snapshot. A row from the base
// snapshot links at the snapshot's commit, whatever state the view is in.
export function selectRow(selected: string, read: ViewStatus, run: Read<Run>, open: Read<OpenDocument>, head: string | undefined): Selection {
  const view = read.status === "ready" ? read.view : undefined;
  const inRun = view?.findings.find((r) => r.fingerprint === selected);
  const inSnapshot = inRun === undefined && read.status !== "loading" && open.status === "ready" ? open.data.findings?.find((f) => f.fingerprint === selected) : undefined;
  const row = inRun ?? (inSnapshot === undefined ? undefined : snapshotRow(inSnapshot));
  const fromSnapshot = inSnapshot !== undefined || (row !== undefined && view?.source === "snapshot");
  // The PR head wins when the report carries one; outside a pull_request run it is empty and the run's own checked-out commit stands in.
  const runHead = head || (run.status === "ready" ? run.data.commit : undefined);
  let source: Selection["source"] = view?.source ?? "run";
  if (inSnapshot !== undefined) {
    source = view?.source === "run" ? "absent" : "snapshot";
  }
  return { row, source, head: fromSnapshot && open.status === "ready" ? open.data.commit : runHead };
}

// unreadable says whether a read failed for a reason other than there being no history to read.
const unreadable = (r: Read<unknown>) => r.status === "failed" && r.failure.kind !== "no-history";

// unreadSources names every source that could not be read. Such a source may
// hold the finding, so its absence from the rest is not evidence.
export function unreadSources(run: Read<unknown>, open: Read<unknown>, ledger: Read<unknown>): string[] {
  return [
    ...(unreadable(run) ? ["this run"] : []),
    ...(unreadable(open) ? ["the base branch's open findings"] : []),
    ...(unreadable(ledger) ? ["the history"] : []),
  ];
}
