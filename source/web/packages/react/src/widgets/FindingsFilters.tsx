import { type FindingRow, type FindingsFilters as Filters, type FindingsSort, type FindingsState, type FirstSeen, type Severity, severities } from "@lydite/sdk";
import { Dropdown, SegmentedControl, TextField } from "@vipengele/react-ui";
import { type CSSProperties, useMemo } from "react";

export type FindingsFiltersProps = {
  // rows are the view's findings; each dropdown offers the values they hold.
  rows: readonly FindingRow[];
  state: FindingsState;
  onChange: (next: FindingsState) => void;
};

const bar: CSSProperties = { display: "flex", flexWrap: "wrap", alignItems: "center", gap: "var(--vpg-space-2)" };

const sorts: { value: FindingsSort; label: string }[] = [
  { value: "severity", label: "Severity" },
  { value: "gate", label: "Gate" },
  { value: "path", label: "Path" },
];

const seen: { value: FirstSeen; label: string }[] = [
  { value: "new", label: "new in this change" },
  { value: "open", label: "already open on base" },
  { value: "unknown", label: "first seen unknown" },
];

const distinct = (values: (string | undefined)[]) => [...new Set(values.filter((v): v is string => v !== undefined && v !== ""))].sort();

const plain = (values: string[]) => values.map((v) => ({ value: v, label: v }));
const levels: (Severity | "unrated")[] = [...severities, "unrated"];

// without drops one filter, which leaves that dimension unfiltered.
function without(filters: Filters, key: keyof Filters): Filters {
  const { [key]: _dropped, ...rest } = filters;
  return rest;
}

function Choice({ label, value, options, onPick }: { label: string; value: string | undefined; options: { value: string; label: string }[]; onPick: (value: string | undefined) => void }) {
  const current = options.find((o) => o.value === value);
  return (
    <Dropdown
      aria-label={label}
      placeholder={`${label}: all`}
      clearable
      clearLabel={`Clear ${label.toLowerCase()} filter`}
      value={current === undefined ? null : { value: current.value, label: current.label }}
      onChange={(picked) => onPick(picked?.value)}
    >
      {options.map((o) => (
        <Dropdown.Option key={o.value} value={o.value} label={o.label} />
      ))}
    </Dropdown>
  );
}

// FindingsFilters is the Findings tab's filter bar: gate, severity, component,
// first seen, a search over path and rule, and the sort. It holds no state of
// its own; every change is reported as the next FindingsState.
export function FindingsFilters({ rows, state, onChange }: FindingsFiltersProps) {
  const { filters } = state;
  const set = (key: keyof Filters, value: string | undefined) => onChange({ ...state, filters: value === undefined || value === "" ? without(filters, key) : { ...filters, [key]: value } });
  const gates = useMemo(() => plain(distinct(rows.map((r) => r.gate))), [rows]);
  const components = useMemo(() => plain(distinct(rows.map((r) => r.component))), [rows]);
  const severityOptions = useMemo(() => {
    const present = new Set(rows.map((r) => r.severity));
    return plain(levels.filter((l) => present.has(l)));
  }, [rows]);
  return (
    <div role="group" aria-label="Filter findings" style={bar}>
      <Choice label="Gate" value={filters.gate} options={gates} onPick={(v) => set("gate", v)} />
      <Choice label="Severity" value={filters.severity} options={severityOptions} onPick={(v) => set("severity", v)} />
      <Choice label="Component" value={filters.component} options={components} onPick={(v) => set("component", v)} />
      <Choice label="First seen" value={filters.firstSeen} options={seen} onPick={(v) => set("firstSeen", v)} />
      <TextField aria-label="Search path or rule" placeholder="Search path or rule…" clearable value={filters.search ?? ""} onChange={(e) => set("search", e.target.value)} />
      <SegmentedControl aria-label="Sort by" options={sorts} value={state.sort} onChange={(sort) => onChange({ ...state, sort: sort as FindingsSort })} />
    </div>
  );
}
