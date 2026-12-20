import { type Crash, type FindingRow, type FindingsState, type FindingsView, filterFindings, ruleUrl, severities, sortFindings } from "@lydite/sdk";
import { Badge, Button, DataTable, type DataTableColumn, Typography } from "@vipengele/react-ui";
import { type CSSProperties, type ReactNode, useMemo } from "react";
import { SeverityPill } from "./SeverityPill.tsx";

export type FindingsListProps = {
  view: FindingsView;
  // state carries the filters and sort the list applies and the selected fingerprint.
  state: FindingsState;
  onSelect: (fingerprint: string) => void;
  // onChange reports the next state when the list itself changes it (clearing the filters).
  onChange: (next: FindingsState) => void;
  // commits names the commit the base's open snapshot is recorded at and the
  // change's merge base, when first-seen cannot be told because the two differ.
  commits?: { snapshot: string; mergeBase: string } | undefined;
};

const mono: CSSProperties = { fontFamily: "var(--vpg-font-mono, monospace)" };

const panel: CSSProperties = {
  display: "flex",
  flexDirection: "column",
  alignItems: "center",
  gap: "var(--vpg-space-2)",
  padding: "var(--vpg-space-5) var(--vpg-space-4)",
  border: "1px solid var(--vpg-border)",
  borderRadius: "var(--vpg-radius-lg, 12px)",
};

const location = (r: FindingRow) => (r.line === undefined ? r.path : `${r.path}:${r.line}`);

function Rule({ row }: { row: FindingRow }) {
  if (row.rule === undefined) {
    return <span>—</span>;
  }
  const href = ruleUrl(row.gate, row.rule);
  return href === undefined ? (
    <span style={mono}>{row.rule}</span>
  ) : (
    <a href={href} target="_blank" rel="noopener noreferrer" style={mono}>
      {row.rule}
    </a>
  );
}

// The order is the state's sort, so no column sorts itself from its header.
function columns(selected: string | undefined, onSelect: (fingerprint: string) => void): DataTableColumn<FindingRow>[] {
  const all: DataTableColumn<FindingRow>[] = [
    {
      id: "severity",
      header: "Severity",
      accessor: (r) => r.severity,
      cell: ({ row }) => (
        <Button variant="ghost" size="sm" aria-label={`Show details: ${row.rule ?? location(row)}`} aria-pressed={row.fingerprint === selected} onClick={() => onSelect(row.fingerprint)}>
          <SeverityPill severity={row.severity} {...(row.word === undefined ? {} : { word: row.word })} />
        </Button>
      ),
    },
    { id: "rule", header: "Rule", accessor: (r) => r.rule, cell: ({ row }) => <Rule row={row} /> },
    { id: "path", header: "Path", accessor: location, cell: ({ value }) => <span style={mono}>{String(value)}</span> },
    { id: "gate", header: "Gate", accessor: (r) => r.gate },
    { id: "component", header: "Component", accessor: (r) => r.component ?? "—" },
    {
      id: "firstSeen",
      header: "First seen",
      accessor: (r) => r.firstSeen,
      cell: ({ row }) =>
        row.firstSeen === "new" ? (
          <Badge variant="accent">new in this change</Badge>
        ) : row.firstSeen === "unknown" ? (
          <Badge variant="neutral">first seen unknown</Badge>
        ) : (
          <Badge variant="neutral">already open on base</Badge>
        ),
    },
  ];
  return all.map((c) => ({ ...c, sortable: false }));
}

const crashName = ({ gate, component }: Crash) => (component === undefined || component === "" ? gate : `${gate}(${component})`);

function Notice({ role, children }: { role: "status" | "alert"; children: ReactNode }) {
  return (
    <div role={role} style={{ ...panel, alignItems: "flex-start" }}>
      <Typography variant="body-md">{children}</Typography>
    </div>
  );
}

function Counts({ view }: { view: FindingsView }) {
  return (
    <ul aria-label="Findings by severity" style={{ display: "flex", flexWrap: "wrap", gap: "var(--vpg-space-3)", margin: 0, padding: 0 }}>
      {[...severities, "unrated" as const].map((level) => (
        <li key={level} style={{ listStyle: "none" }}>
          <Typography variant="body-md">
            <strong>{view.counts[level]}</strong> {level}
          </Typography>
        </li>
      ))}
    </ul>
  );
}

// FindingsList is the findings of a view, filtered and sorted by state, as a
// windowed table. Each row's first cell is a button that selects it, so a row
// is reachable and openable from the keyboard. A snapshot view says the list is
// the base branch's open findings, and an incomplete one warns that "new" may
// be wrong. A view whose first-seen was told from nothing says why when commits
// names the snapshot and merge-base commits. The widget reads nothing but its props.
export function FindingsList({ view, state, onSelect, onChange, commits }: FindingsListProps) {
  // The filter fields are keyed one by one: the state's filters object is rebuilt on every
  // fragment change, and the selection does not change what is listed.
  const { gate, severity, component, firstSeen, search } = state.filters;
  // biome-ignore lint/correctness/useExhaustiveDependencies: the primitive filter fields stand for state.filters.
  const shown = useMemo(
    () => sortFindings(filterFindings(view.findings, { gate, severity, component, firstSeen, search }), state.sort),
    [view.findings, gate, severity, component, firstSeen, search, state.sort],
  );
  return (
    <div style={{ display: "flex", flexDirection: "column", gap: "var(--vpg-space-3)" }}>
      {view.source === "snapshot" ? <Notice role="status">This report holds no run, so the list is the base branch's open findings.</Notice> : null}
      {view.firstSeenFrom === "none" && commits !== undefined ? (
        <Notice role="status">
          The base's open findings are recorded at {commits.snapshot}, not this change's merge base {commits.mergeBase}, so whether a finding is new cannot be told.
        </Notice>
      ) : null}
      {view.incomplete ? <Notice role="alert">The base's open findings are one part of several, so a finding marked "new in this change" may already be open on base in another part.</Notice> : null}
      {view.crashed.length > 0 ? <Notice role="alert">Crashed, so its findings are not a complete answer: {view.crashed.map(crashName).join(", ")}</Notice> : null}
      <Counts view={view} />
      {view.findings.length === 0 ? (
        <div role="status" data-state="no-findings" style={panel}>
          <Typography variant="h3">No findings</Typography>
          <Typography variant="body-md" color="secondary">
            {view.source === "snapshot"
              ? "No findings are open on the base branch."
              : view.crashed.length > 0
                ? "This run reports no findings, but a scanner crashed, so this is not a complete answer."
                : "This run reports no findings."}
          </Typography>
        </div>
      ) : shown.length === 0 ? (
        <div role="status" data-state="no-match" style={panel}>
          <Typography variant="h3">No findings match the filters</Typography>
          {/* Only a filter leaves a list with findings showing none, so clearing them is always the way back. */}
          <Button variant="secondary" onClick={() => onChange({ ...state, filters: {} })}>
            Clear filters
          </Button>
        </div>
      ) : (
        <>
          <Typography variant="caption" color="secondary">
            Showing {shown.length} of {view.findings.length}
          </Typography>
          <DataTable
            aria-label="Findings"
            virtualized
            rowHeight={48}
            style={{ maxHeight: "32rem" }}
            columns={columns(state.selected, onSelect)}
            rows={shown}
            getRowId={(r) => r.fingerprint}
          />
        </>
      )}
    </div>
  );
}
