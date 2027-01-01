// biome-ignore-all lint: generated from source/cli/schema/v0/lydite.schema.json by json-schema-to-typescript
/*
 * The TypeScript types of the documents lydite publishes. Do not edit this
 * file by hand: regenerate it from source/web with
 *
 *   pnpm --filter @lydite/sdk generate
 */

export type Kind = "entry" | "gap";
export type FindingTransition = "appeared" | "resolved";
export type Verdict = "pass" | "fail" | "refer" | "incomplete";
export type Status = "pass" | "fail" | "refer" | "unmeasured" | "dropped" | "new" | "context" | "declined";
export type Anchor = "" | "file" | "line";
export type HistoryState = "read" | "no-ref" | "no-history" | "not-fetched" | "unavailable";
export type ComparisonState = "recorded" | "no-record" | "unresolved";

export interface Contract {
  record: Record;
  rollup: Rollup;
  open_findings: OpenDocument;
  run: RunDocument;
  measurements: Measurements;
  mutants: Mutants;
  thread_ops: ThreadOps;
  surfaces: SurfaceDocument;
  report: Report;
  inline: Inline;
}
export interface Record {
  kind: Kind;
  at: string;
  commit: string;
  parent?: string;
  tree?: string;
  branch: string;
  ruleset?: Identity;
  components?: {
    [k: string]: Component;
  };
  root_findings?: {
    [k: string]: number;
  };
  finding_events?: FindingEvent[];
  gap?: Gap;
}
export interface Identity {
  version: string;
  hash: string;
}
export interface Component {
  coverage?: Lines;
  crap?: CRAP;
  tests?: Counts;
  findings?: {
    [k: string]: number;
  };
  mutation?: Mutation;
  producer?: string;
}
export interface Lines {
  covered: number;
  total: number;
}
export interface CRAP {
  above: number;
  worst: number;
}
export interface Counts {
  total: number;
  failed: number;
  skipped: number;
}
export interface Mutation {
  killed: number;
  timed_out: number;
  out_of_memory: number;
  survived: number;
  unviable: number;
  acknowledged: number;
  elapsed_seconds?: number;
}
export interface FindingEvent {
  transition: FindingTransition;
  fingerprint: string;
  gate: string;
  component?: string;
  path: string;
  rule?: string;
}
export interface Gap {
  from?: string;
  missing?: number;
  reason: string;
}
export interface Rollup {
  day: string;
  branch: string;
  at: string;
  commit?: string;
  components?: {
    [k: string]: Component;
  };
  root_findings?: {
    [k: string]: number;
  };
  entries: number;
  gaps?: number;
}
export interface OpenDocument {
  branch: string;
  commit: string;
  at: string;
  part: number;
  parts: number;
  findings: OpenFinding[] | null;
}
export interface OpenFinding {
  gate: string;
  component: string;
  path?: string;
  line?: number;
  end_line?: number;
  rule?: string;
  severity?: string;
  message?: string;
  ordinal?: number;
  fix?: string;
  fingerprint: string;
}
export interface RunDocument {
  command: string;
  verdict: Verdict;
  exit: number;
  duration_ms: number;
  rows: RunRow[] | null;
  findings?: Finding[];
  crashed?: Crash[];
  ruleset?: Identity;
}
export interface RunRow {
  status: Status;
  label: string;
  value?: string;
  detail?: string[];
  log?: string;
}
export interface Finding {
  gate: string;
  component?: string;
  path: string;
  line: number;
  end_line?: number;
  rule?: string;
  severity?: string;
  message: string;
  fix?: string;
  detail?: string[];
  site: string;
  ordinal: number;
  row?: string;
  anchor?: Anchor;
}
export interface Crash {
  gate: string;
  component?: string;
}
export interface Measurements {
  tree: string;
  components?: {
    [k: string]: ComponentMeasurement;
  };
  gated?: boolean;
  reason?: string;
  tests?: {
    [k: string]: Counts;
  };
  patch_skipped?: {
    [k: string]: number;
  };
  ruleset?: Identity;
}
export interface ComponentMeasurement {
  covered: number;
  total: number;
  producer?: string;
  unanchored?: LineCount;
  carried?: boolean;
  patch?: PatchCount;
  base?: Entry;
  crap?: CRAPEntry;
  crap_functions?: CRAPFunction[];
}
export interface LineCount {
  covered: number;
  total: number;
}
export interface PatchCount {
  hit: number;
  total: number;
  skipped?: number;
}
export interface Entry {
  covered: number;
  total: number;
  producer?: string;
}
export interface CRAPEntry {
  above: number;
  worst: number;
  producer?: string;
}
export interface CRAPFunction {
  name: string;
  file: string;
  line: number;
  complexity: number;
  covered: number;
  total: number;
  score: number;
}
export interface Mutants {
  tree: string;
  components?: {
    [k: string]: MutantCounts;
  };
  incomplete_components?: {
    [k: string]: MutantCounts;
  };
  ruleset?: Identity;
}
export interface MutantCounts {
  killed: number;
  timed_out: number;
  out_of_memory: number;
  survived: number;
  unviable: number;
  acknowledged: number;
  elapsed_seconds?: number;
  reused?: number;
  incomplete?: IncompleteCounts;
}
export interface IncompleteCounts {
  measured: number;
  wanted: number;
}
export interface ThreadOps {
  version: number;
  pull_request: number;
  head: string;
  create?: ThreadCreate[];
  reply?: ThreadReply[];
  delete?: ThreadDelete[];
}
export interface ThreadCreate {
  fingerprint: string;
  path: string;
  line?: number;
  subject: string;
  body: string;
}
export interface ThreadReply {
  comment: number;
  body: string;
}
export interface ThreadDelete {
  comment: number;
  refused: string;
}
export interface SurfaceDocument {
  base: string;
  results: SurfaceComparison[] | null;
}
export interface SurfaceComparison {
  component: string;
  dir: string;
  findings?: Finding[];
  uncomputable?: string;
  skipped?: string[];
}
export interface Report {
  at: string;
  branch?: string;
  base?: string;
  commit?: string;
  bundle: ReportBundle;
  documents: ReportDocuments;
  history?: {
    [k: string]: ReportBranch;
  };
  comparison: BaseComparison;
}
export interface ReportBundle {
  sha256: string;
  size: number;
}
export interface ReportDocuments {
  read?: string[];
  missing?: string[];
}
export interface ReportBranch {
  state: HistoryState;
  detail?: string;
  window?: Window;
  skipped?: number;
}
export interface Window {
  start?: string;
  truncated: boolean;
  kept: number;
  dropped: number;
}
export interface BaseComparison {
  base_commit?: string;
  state: ComparisonState;
}
export interface Inline {
  at: string;
  branch?: string;
  repository?: string;
  head?: string;
  run?: InlineRun;
  branches?: {
    [k: string]: InlineBranch;
  };
  comparison?: BaseComparison;
}
export interface InlineRun {
  commit?: string;
  documents?: RunDocument[];
  measurements?: Measurements;
  mutants?: Mutants;
}
export interface InlineBranch {
  ledger?: Record[];
  skipped?: number;
  window?: Window;
  projection?: Rollup[];
  findings?: OpenDocument;
  failure?: InlineFailure;
}
export interface InlineFailure {
  kind: string;
  retryAt?: string;
  detail?: string;
}
