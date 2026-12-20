import type { HistoryWindow, ResolvedFinding, ResolvedList } from "@lydite/sdk";
import { Button, DataTable, type DataTableColumn, Typography } from "@vipengele/react-ui";
import type { CSSProperties } from "react";
import { Commit } from "./Commit.tsx";

export type ResolvedFindingsProps = {
  list: ResolvedList;
  onSelect: (fingerprint: string) => void;
  // selected is the fingerprint whose details are open.
  selected?: string;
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

const plural = (n: number, noun: string) => `${n} ${noun}${n === 1 ? "" : "s"}`;

// windowText says only what the window records: where it starts, how many
// older records a cut left out and how many unreadable records were skipped.
// It claims the whole history only when nothing was cut or skipped.
function windowText({ start, truncated, dropped, skipped }: HistoryWindow): string {
  const from = start === undefined ? "" : ` from ${start}`;
  const lost = skipped > 0 ? ` ${plural(skipped, "unreadable record")} ${skipped === 1 ? "was" : "were"} skipped, so a resolution or reappearance they held is missing.` : "";
  if (!truncated) {
    return skipped > 0 ? `This list covers the readable recorded history.${lost}` : "This list covers the whole recorded history.";
  }
  return `This list covers the ${skipped > 0 ? "readable " : ""}recorded history${from}; ${plural(dropped, "older record")} left out.${lost}`;
}

// earlier notes the appearances and resolutions beyond the one that resolved
// the finding, and says nothing when the data holds no others.
function earlier(r: ResolvedFinding): string {
  const parts: string[] = [];
  if (r.appearances.length > 1) {
    parts.push(`appeared ${r.appearances.length} times`);
  }
  if (r.resolutions.length > 1) {
    parts.push(`resolved ${r.resolutions.length} times`);
  }
  return parts.join(", ");
}

function columns(selected: string | undefined, onSelect: (fingerprint: string) => void): DataTableColumn<ResolvedFinding>[] {
  const all: DataTableColumn<ResolvedFinding>[] = [
    {
      id: "gate",
      header: "Gate",
      accessor: (r) => r.gate,
      cell: ({ row }) => (
        <Button variant="ghost" size="sm" aria-label={`Show history: ${row.rule ?? row.path ?? row.fingerprint}`} aria-pressed={row.fingerprint === selected} onClick={() => onSelect(row.fingerprint)}>
          {row.gate}
        </Button>
      ),
    },
    { id: "component", header: "Component", accessor: (r) => r.component ?? "—" },
    { id: "rule", header: "Rule", accessor: (r) => r.rule ?? "—", cell: ({ value }) => <span style={mono}>{String(value)}</span> },
    { id: "path", header: "Path", accessor: (r) => r.path ?? "—", cell: ({ value }) => <span style={mono}>{String(value)}</span> },
    { id: "commit", header: "Resolved in", accessor: (r) => r.resolvedIn.commit, cell: ({ row }) => <Commit sha={row.resolvedIn.commit} repository={undefined} /> },
    { id: "at", header: "Resolved at", accessor: (r) => r.resolvedIn.at },
    { id: "earlier", header: "History", accessor: earlier },
  ];
  return all.map((c) => ({ ...c, sortable: false }));
}

// ResolvedFindings is the findings a history window leaves resolved, newest
// first, under a statement of the window. It shows only what the replay holds:
// no message and no severity, which finding events do not carry. Each row's
// first cell is a button that selects it. The widget reads nothing but its props.
export function ResolvedFindings({ list, onSelect, selected }: ResolvedFindingsProps) {
  return (
    <div style={{ display: "flex", flexDirection: "column", gap: "var(--vpg-space-3)" }}>
      <Typography variant="body-md" color="secondary">
        {windowText(list.window)}
      </Typography>
      {list.resolved.length === 0 ? (
        <div role="status" data-state="no-resolved" style={panel}>
          <Typography variant="h3">No findings resolved in this window</Typography>
        </div>
      ) : (
        <DataTable
          aria-label="Resolved findings"
          virtualized
          rowHeight={48}
          style={{ maxHeight: "32rem" }}
          columns={columns(selected, onSelect)}
          rows={list.resolved}
          getRowId={(r) => r.fingerprint}
        />
      )}
    </div>
  );
}
