import type { Failure, History, Ledger } from "@lydite/sdk";
import { Typography } from "@vipengele/react-ui";
import type { CSSProperties, ReactNode } from "react";
import { useLedger } from "../hooks.ts";
import { Commit } from "./Commit.tsx";
import { DidNotRun } from "./ThisRun.tsx";

const mono: CSSProperties = { fontFamily: "var(--vpg-font-mono, monospace)" };

const frame = (accent: string): CSSProperties => ({
  display: "flex",
  flexDirection: "column",
  alignItems: "center",
  textAlign: "center",
  gap: "var(--vpg-space-2)",
  padding: "var(--vpg-space-5) var(--vpg-space-4)",
  border: `1px solid ${accent}`,
  borderRadius: "var(--vpg-radius-lg, 12px)",
  background: "var(--vpg-surface-raised)",
});

const command = (text: string) => (
  <code style={{ ...mono, padding: "var(--vpg-space-1) var(--vpg-space-3)", border: "1px solid var(--vpg-border)", borderRadius: "var(--vpg-radius-md, 8px)" }}>$ {text}</code>
);

// StatePanel is one explicit missing-data state: a title saying what is
// missing and why, never a blank panel, so absence cannot read as "nothing
// happened".
export function StatePanel({ state, title, role = "status", accent = "var(--vpg-border)", children }: { state: string; title: string; role?: "status" | "alert"; accent?: string; children?: ReactNode }) {
  return (
    <div role={role} data-state={state} style={frame(accent)}>
      <Typography variant="caption" color="secondary">
        HISTORY
      </Typography>
      <Typography variant="h3">{title}</Typography>
      {children}
    </div>
  );
}

const line = (text: ReactNode) => (
  <Typography variant="body-md" color="secondary">
    {text}
  </Typography>
);

function FailurePanel({ failure }: { failure: Failure }) {
  switch (failure.kind) {
    case "no-history":
      return (
        <StatePanel state="no-history" title="No history yet">
          {line(
            <>
              This repository has no <code>lydite</code> branch, so there is nothing to draw a trend from. History accumulates once CI runs <code>lydite test record</code> on main.
            </>,
          )}
          {command("lydite test record --help")}
          {line("No chart is drawn: a blank chart would read as \"nothing happened\".")}
        </StatePanel>
      );
    case "unavailable":
      return (
        <StatePanel state="not-fetched" title="History not available" role="alert" accent="var(--vpg-status-med)">
          {line(`The history could not be read${failure.detail === undefined ? "" : `: ${failure.detail}`}.`)}
          {failure.malformed === true ? (
            line("The report's own data is malformed: regenerate the report.")
          ) : (
            <>
              {line(
                <>
                  If the <code>lydite</code> branch is missing from this checkout, fetch it:
                </>,
              )}
              {command("git fetch origin lydite")}
              {line("The report never fetches on its own: it reads only what is already on disk.")}
            </>
          )}
        </StatePanel>
      );
    case "no-access":
      return (
        <StatePanel state="no-access" title="History not available to this viewer" role="alert" accent="var(--vpg-status-med)">
          {line("The viewer's credentials cannot read the recorded history. No chart is drawn rather than one built from a partial read.")}
        </StatePanel>
      );
    case "rate-limited":
      return (
        <StatePanel state="rate-limited" title="History not fetched: rate limited" role="alert" accent="var(--vpg-status-med)">
          {line(
            <>
              The host refuses further reads until <time dateTime={failure.retryAt}>{failure.retryAt}</time>.
            </>,
          )}
        </StatePanel>
      );
  }
}

function span(missing: number | undefined) {
  if (missing === undefined || missing <= 0) {
    return "width unknown";
  }
  return `${missing} ${missing === 1 ? "commit" : "commits"} unrecorded`;
}

function Gaps({ history, repository }: { history: History; repository: string | undefined }) {
  const gaps = history.records.filter(({ record }) => record.kind === "gap");
  if (gaps.length === 0) {
    return null;
  }
  return (
    <div role="status" data-state="gap" style={{ ...frame("var(--vpg-status-med)"), alignItems: "flex-start", textAlign: "left" }}>
      <Typography variant="h4">A gap in the record</Typography>
      <ul style={{ margin: 0, padding: 0 }}>
        {gaps.map(({ record, at }) => (
          <li key={`${at.text}-${record.commit}`} style={{ listStyle: "none" }}>
            <Typography variant="body-md" color="secondary">
              {span(record.gap?.missing)} at <Commit sha={record.commit} repository={repository} />, {at.text}
              {record.gap?.reason === undefined || record.gap.reason === "" ? "" : `: ${record.gap.reason}`}
            </Typography>
          </li>
        ))}
      </ul>
      {line("Lines never join across a gap: a chart breaks at it rather than drawing through it.")}
    </div>
  );
}

// WindowNote says where the history shown begins and, when the report left
// older records out, how many. It renders nothing when the source carries no
// window. The start is inlined text and renders as text.
function WindowNote({ window }: { window: Ledger["window"] }) {
  if (window === undefined) {
    return null;
  }
  const dropped = window.truncated || window.dropped > 0;
  return (
    <div data-state="window" role="note" style={{ textAlign: "left" }}>
      <Typography variant="body-md" color="secondary">
        {window.start === undefined ? "History start unknown" : `History from ${window.start}`}
        {dropped ? `; ${window.dropped} older ${window.dropped === 1 ? "record was" : "records were"} left out.` : "."}
      </Typography>
    </div>
  );
}

// EmptyLedger is a ledger that yielded no records for its branch. The branch
// exists, so it is not the no-history failure. Only a ledger with no skipped
// lines is known to be empty; otherwise its records may be among the lines that
// would not parse.
function EmptyLedger({ history }: { history: History }) {
  if (history.skipped > 0) {
    return (
      <StatePanel state="empty" title={`No readable records for ${history.branch}`}>
        {line(`No records could be read: ${history.skipped} ledger ${history.skipped === 1 ? "line" : "lines"} would not parse. No chart is drawn: a blank chart would read as "nothing happened".`)}
      </StatePanel>
    );
  }
  return (
    <StatePanel state="empty" title={`No records for ${history.branch} yet`}>
      {line("The ledger was read, and it holds no entries or gaps for this branch. No chart is drawn: a blank chart would read as \"nothing happened\".")}
    </StatePanel>
  );
}

// OversizedLedger is a branch with history whose newest record was larger
// than the page's budget: the window is a contiguous newest suffix, so it
// stops at that record and every older one is left out with it. None was
// inlined, so the ledger is not empty and no chart can be drawn from it.
function OversizedLedger({ history, dropped }: { history: History; dropped: number }) {
  return (
    <StatePanel state="oversized" title={`No records inlined for ${history.branch}`}>
      {line(`${history.branch} has history, but ${dropped === 1 ? "its newest record was larger than the page's budget, so none was inlined." : `its newest record was larger than the page's budget, so it and the ${dropped - 1} older ${dropped === 2 ? "record" : "records"} behind it were left out.`} No chart is drawn: a blank chart would read as "nothing happened".`)}
    </StatePanel>
  );
}

export type LedgerStateProps = {
  // repository is `owner/name`; a gap's commit links to GitHub only when it is known.
  repository?: string;
  children: (history: History) => ReactNode;
};

// LedgerState reads the base branch's ledger and renders children with it only
// when there is history to draw. Every other outcome is its own explicit
// panel: loading, each failure kind, and a ledger with no records. A ledger
// holding gap records renders a notice of each beside the children, and a
// window the report kept is labelled with its start and what it dropped.
export function LedgerState({ repository, children }: LedgerStateProps) {
  const ledger = useLedger();
  if (ledger.status === "loading") {
    return (
      <StatePanel state="loading" title="Reading the history…" />
    );
  }
  if (ledger.status === "failed") {
    return <FailurePanel failure={ledger.failure} />;
  }
  const dropped = ledger.data.window?.dropped ?? 0;
  if (ledger.data.records.length === 0 && dropped > 0) {
    return <OversizedLedger history={ledger.data} dropped={dropped} />;
  }
  if (ledger.data.records.length === 0) {
    return <EmptyLedger history={ledger.data} />;
  }
  return (
    <div style={{ display: "flex", flexDirection: "column", gap: "var(--vpg-space-3)" }}>
      <WindowNote window={ledger.data.window} />
      <Gaps history={ledger.data} repository={repository} />
      {children(ledger.data)}
    </div>
  );
}

// GateDidNotRun is ThisRun's did-not-run state for one command: a gate that
// did not run is never drawn as a zero or a pass.
export function GateDidNotRun({ command }: { command: string }) {
  return <DidNotRun command={command} />;
}
