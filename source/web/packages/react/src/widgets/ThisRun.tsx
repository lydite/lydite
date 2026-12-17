import type { Crash, Failure, RunDocument, RunRow, Status, Verdict } from "@lydite/sdk";
import { Typography } from "@vipengele/react-ui";
import type { CSSProperties } from "react";
import { useRun } from "../hooks.ts";
import { commands } from "./commands.ts";

const pass = "var(--vpg-status-pass)";
const attention = "var(--vpg-status-med)";
const fail = "var(--vpg-status-high, var(--vpg-status-med))";
const neutral = "var(--vpg-border)";

// glyph and label are how each row status reads. The glyphs are the CLI's: four
// marks for eight statuses, so the label is what tells a gate that did not run
// from one that passed.
const statuses: Record<Status, { glyph: string; label: string; accent: string }> = {
  pass: { glyph: "✓", label: "passed", accent: pass },
  fail: { glyph: "✗", label: "failed", accent: fail },
  refer: { glyph: "!", label: "referred", accent: attention },
  unmeasured: { glyph: "!", label: "did not run: unmeasured", accent: attention },
  dropped: { glyph: "!", label: "did not run: dropped", accent: attention },
  new: { glyph: "→", label: "new", accent: neutral },
  context: { glyph: "→", label: "context", accent: neutral },
  declined: { glyph: "→", label: "declined", accent: neutral },
};

const verdicts: Record<Verdict, { glyph: string; label: string; accent: string }> = {
  pass: { glyph: "✓", label: "Success", accent: pass },
  fail: { glyph: "✗", label: "Failure", accent: fail },
  refer: { glyph: "!", label: "Needs attention", accent: attention },
  incomplete: { glyph: "!", label: "Incomplete: the run stopped before it finished", accent: attention },
};

// A status or verdict the contract carries that this build does not know reads
// as attention naming the value, never as passed and never as did not run.
const unknownStatus = (value: string) => ({ glyph: "!", label: `unknown status: ${value}`, accent: attention });
const unknownVerdict = (value: string) => ({ glyph: "!", label: `unknown verdict: ${value}`, accent: attention });

// A value read off the wire is looked up only among the table's own keys: an inherited
// Object.prototype member ("constructor", "toString") is not a known entry.
const lookup = <T,>(table: Record<string, T>, value: string): T | undefined => (Object.hasOwn(table, value) ? table[value] : undefined);

const frame: CSSProperties = {
  display: "flex",
  flexDirection: "column",
  gap: "var(--vpg-space-3)",
  padding: "var(--vpg-space-3) var(--vpg-space-4)",
  border: `1px solid ${neutral}`,
  borderRadius: "var(--vpg-radius-lg, 12px)",
  background: "var(--vpg-surface-raised)",
};

const mono: CSSProperties = { fontFamily: "var(--vpg-font-mono, monospace)" };

function Mark({ glyph, accent }: { glyph: string; accent: string }) {
  return (
    <span aria-hidden="true" style={{ color: accent }}>
      {glyph}
    </span>
  );
}

function Row({ row }: { row: RunRow }) {
  const { glyph, label, accent } = lookup<(typeof statuses)[Status]>(statuses, row.status) ?? unknownStatus(row.status);
  return (
    <li data-status={row.status} style={{ listStyle: "none" }}>
      <div style={{ display: "flex", alignItems: "baseline", gap: "var(--vpg-space-2)", flexWrap: "wrap" }}>
        <Mark glyph={glyph} accent={accent} />
        <span style={mono}>{row.label}</span>
        <Typography variant="body-sm" color="secondary">
          {label}
        </Typography>
        {row.value !== undefined && row.value !== "" && <span style={mono}>{row.value}</span>}
      </div>
      {row.detail?.map((line, i) => (
        <div key={`${i}-${line}`} style={{ paddingLeft: "var(--vpg-space-5)" }}>
          <Typography variant="body-sm" color="secondary">
            → {line}
          </Typography>
        </div>
      ))}
    </li>
  );
}

const crashName = ({ gate, component }: Crash) => (component === undefined || component === "" ? gate : `${gate}(${component})`);

export function DidNotRun({ command }: { command: string }) {
  return (
    <section aria-label={command} data-command={command} data-state="did-not-run" style={frame}>
      <div style={{ display: "flex", alignItems: "baseline", gap: "var(--vpg-space-2)" }}>
        <Mark glyph="!" accent={attention} />
        <span style={mono}>{command}</span>
        <Typography variant="body-sm" color="secondary">
          did not run
        </Typography>
      </div>
    </section>
  );
}

function Document({ doc }: { doc: RunDocument }) {
  if (doc.rows === null) {
    return <DidNotRun command={doc.command} />;
  }
  const { glyph, label, accent } = lookup<(typeof verdicts)[Verdict]>(verdicts, doc.verdict) ?? unknownVerdict(doc.verdict);
  const crashed = doc.crashed ?? [];
  return (
    <section aria-label={doc.command} data-command={doc.command} data-verdict={doc.verdict} style={frame}>
      <div style={{ display: "flex", alignItems: "baseline", gap: "var(--vpg-space-2)", flexWrap: "wrap" }}>
        <Mark glyph={glyph} accent={accent} />
        <span style={mono}>{doc.command}</span>
        <Typography variant="body-md">{label}</Typography>
      </div>
      {crashed.length > 0 && (
        <Typography variant="body-sm" color="secondary">
          <span data-crashed="">
            Crashed, so its findings are not a complete answer: {crashed.map(crashName).join(", ")}
          </span>
        </Typography>
      )}
      <ul style={{ margin: 0, padding: 0, display: "flex", flexDirection: "column", gap: "var(--vpg-space-1)" }}>
        {doc.rows.map((row, i) => (
          <Row key={`${i}-${row.label}`} row={row} />
        ))}
      </ul>
    </section>
  );
}

function why(failure: Failure): string {
  switch (failure.kind) {
    case "no-history":
      return "the source holds no run";
    case "no-access":
      return "the viewer's credentials cannot read it";
    case "rate-limited":
      return `the host refuses further reads until ${failure.retryAt}`;
    case "unavailable":
      return failure.detail ?? "the source could not answer";
  }
}

function Placeholder({ state, children }: { state: string; children: string }) {
  return (
    <div role={state === "failed" ? "alert" : "status"} data-this-run={state} style={frame}>
      <Typography variant="body-md">{children}</Typography>
    </div>
  );
}

// ThisRun lists, for every command lydite writes a document for, the verdict
// and rows the CLI printed, in its order. A command with no document, a
// document with no rows and a row that was unmeasured or dropped all read as
// did not run: a gate that did not run never renders as one that passed.
export function ThisRun() {
  const run = useRun();
  if (run.status === "loading") {
    return <Placeholder state="loading">Reading this run…</Placeholder>;
  }
  if (run.status === "failed") {
    return <Placeholder state="failed">{`This run could not be read: ${why(run.failure)}`}</Placeholder>;
  }
  const documents = run.data.documents ?? [];
  return (
    <div data-this-run="ready" style={{ display: "flex", flexDirection: "column", gap: "var(--vpg-space-3)" }}>
      {commands.map((command) => {
        const doc = documents.find((d) => d.command === command);
        return doc === undefined ? <DidNotRun key={command} command={command} /> : <Document key={command} doc={doc} />;
      })}
    </div>
  );
}
