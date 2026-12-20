import type { FindingRow, FirstSeen } from "../derive/findings.ts";
import { type Severity, severities } from "./severity.ts";

// FindingsFilters narrows the findings list. An absent field, or an empty
// search, leaves that dimension unfiltered.
export interface FindingsFilters {
  gate?: string;
  severity?: Severity | "unrated";
  component?: string;
  firstSeen?: FirstSeen;
  // search is matched, case-insensitively, against a finding's path and rule.
  search?: string;
}

export type FindingsSort = "severity" | "gate" | "path";

// FindingsState is everything the Findings tab keeps in the URL fragment: the
// filters, the sort and the fingerprint of the selected finding. A selected
// fingerprint need not name a finding in the list.
export interface FindingsState {
  filters: FindingsFilters;
  sort: FindingsSort;
  selected?: string;
}

const prefix = "#/findings";
const sorts: readonly FindingsSort[] = ["severity", "gate", "path"];
const levels: readonly string[] = [...severities, "unrated"];
const firstSeens: readonly string[] = ["new", "open", "unknown"];

// encodeFragment writes state as `#/findings?key=value&...`, leaving out every
// value that is the default. Only filters, sort and the selected fingerprint
// are written, so nothing a finding says reaches the URL.
export function encodeFragment(state: FindingsState): string {
  const params = new URLSearchParams();
  const { gate, severity, component, firstSeen, search } = state.filters;
  const set = (key: string, value: string | undefined) => {
    if (value) {
      params.set(key, value);
    }
  };
  set("gate", gate);
  set("severity", severity);
  set("component", component);
  set("seen", firstSeen);
  set("q", search);
  set("sort", state.sort === "severity" ? undefined : state.sort);
  set("sel", state.selected);
  const query = params.toString();
  return query === "" ? prefix : `${prefix}?${query}`;
}

// decodeFragment reads what encodeFragment writes. It never throws: an unknown
// key is ignored and a value outside its field's set reads as the default.
export function decodeFragment(fragment: string): FindingsState {
  const at = fragment.indexOf("?");
  const params = new URLSearchParams(at < 0 ? "" : fragment.slice(at + 1));
  const text = (key: string) => params.get(key) || undefined;
  const oneOf = <T extends string>(key: string, allowed: readonly string[]) => {
    const value = text(key);
    return value !== undefined && allowed.includes(value) ? (value as T) : undefined;
  };
  const filters: FindingsFilters = {};
  const gate = text("gate");
  const severity = oneOf<Severity | "unrated">("severity", levels);
  const component = text("component");
  const firstSeen = oneOf<FirstSeen>("seen", firstSeens);
  const search = text("q");
  if (gate) filters.gate = gate;
  if (severity) filters.severity = severity;
  if (component) filters.component = component;
  if (firstSeen) filters.firstSeen = firstSeen;
  if (search) filters.search = search;
  const state: FindingsState = { filters, sort: oneOf<FindingsSort>("sort", sorts) ?? "severity" };
  const selected = text("sel");
  if (selected) state.selected = selected;
  return state;
}

// filterFindings keeps the rows every set filter admits.
export function filterFindings(rows: readonly FindingRow[], f: FindingsFilters): FindingRow[] {
  const needle = f.search?.toLowerCase();
  return rows.filter(
    (r) =>
      (f.gate === undefined || r.gate === f.gate) &&
      (f.severity === undefined || r.severity === f.severity) &&
      (f.component === undefined || r.component === f.component) &&
      (f.firstSeen === undefined || r.firstSeen === f.firstSeen) &&
      (!needle || r.path.toLowerCase().includes(needle) || (r.rule?.toLowerCase().includes(needle) ?? false)),
  );
}

function rank(r: FindingRow): number {
  const at = severities.indexOf(r.severity as Severity);
  return at < 0 ? severities.length : at;
}

function compare(a: string, b: string): number {
  return a < b ? -1 : a > b ? 1 : 0;
}

// sortFindings answers a sorted copy of rows. `severity` puts the most severe
// first and unrated last; every sort breaks ties by gate, path, line and
// fingerprint, so the order is the same whatever order the rows arrive in.
export function sortFindings(rows: readonly FindingRow[], sort: FindingsSort): FindingRow[] {
  const lead = (a: FindingRow, b: FindingRow) =>
    sort === "severity" ? rank(a) - rank(b) : sort === "path" ? compare(a.path, b.path) : 0;
  return [...rows].sort(
    (a, b) =>
      lead(a, b) ||
      compare(a.gate, b.gate) ||
      compare(a.path, b.path) ||
      (a.line ?? 0) - (b.line ?? 0) ||
      compare(a.fingerprint, b.fingerprint),
  );
}
