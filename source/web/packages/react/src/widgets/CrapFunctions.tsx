import type { CRAPFunction, CrapView } from "@lydite/sdk";
import { DataTable, type DataTableColumn, Typography } from "@vipengele/react-ui";
import type { CSSProperties, ReactNode } from "react";
import { StatePanel } from "./States.tsx";

export type CrapFunctionsProps = {
  view: CrapView;
  // recorded is the component's recorded above-the-gate trend, drawn beside this run's functions.
  recorded?: ReactNode;
};

const mono: CSSProperties = { fontFamily: "var(--vpg-font-mono, monospace)" };

const percent = (f: CRAPFunction) => (f.total === 0 ? "—" : `${((f.covered / f.total) * 100).toFixed(1)}%`);

const all: DataTableColumn<CRAPFunction>[] = [
  { id: "name", header: "Function", accessor: (f) => f.name, cell: ({ value }) => <span style={mono}>{String(value)}</span> },
  { id: "file", header: "File", accessor: (f) => f.file, cell: ({ value }) => <span style={mono}>{String(value)}</span> },
  { id: "line", header: "Line", accessor: (f) => f.line },
  { id: "complexity", header: "Complexity", accessor: (f) => f.complexity },
  { id: "coverage", header: "Coverage", accessor: percent },
  { id: "score", header: "Score", accessor: (f) => f.score.toFixed(1) },
];
const columns = all.map((c) => ({ ...c, sortable: false }));

function ThisRunsFunctions({ view }: { view: CrapView }) {
  switch (view.state) {
    case "measured":
      return (
        <DataTable
          aria-label="Functions above the CRAP gate in this run"
          virtualized
          rowHeight={48}
          style={{ maxHeight: "32rem" }}
          columns={columns}
          rows={view.functions}
          getRowId={(f) => `${f.file}:${f.line}:${f.name}`}
        />
      );
    case "clean":
      return <StatePanel state="clean" title="No function is above the gate in this run" />;
    case "carried":
      return (
        <StatePanel state="carried" title="Not measured in this run">
          <Typography variant="body-md" color="secondary">
            {view.recorded === undefined ? "No recorded count is available for this component." : `The recorded count is ${view.recorded}.`} No function list is shown, because this run scored none.
          </Typography>
        </StatePanel>
      );
    case "unmeasured":
      return <StatePanel state="unmeasured" title="No CRAP figure for this component in this run" />;
  }
}

// CrapFunctions is one component's CRAP functions for this run, worst first,
// each state its own panel: the functions above the gate, none above it, a
// figure carried from the base with no list, and no figure at all. The recorded
// trend, when given, renders beside it. The widget reads nothing but its props.
export function CrapFunctions({ view, recorded }: CrapFunctionsProps) {
  return (
    <div style={{ display: "flex", flexWrap: "wrap", gap: "var(--vpg-space-4)" }}>
      <section aria-label="This run's functions" style={{ flex: "2 1 28rem", display: "flex", flexDirection: "column", gap: "var(--vpg-space-3)" }}>
        <Typography variant="h4">This run's functions</Typography>
        <ThisRunsFunctions view={view} />
      </section>
      {recorded === undefined ? null : (
        <section aria-label="Recorded trend" style={{ flex: "1 1 20rem" }}>
          <Typography variant="h4">Recorded</Typography>
          {recorded}
        </section>
      )}
    </div>
  );
}
