import type { Measurements, Mutants, OpenDocument, Rollup, RunDocument, Window as LedgerWindow } from "../generated/types.ts";
import type { History } from "../derive/index.ts";

// Failure is why a read has no data. Each is an expected answer a widget
// renders, never an exception: a source that meets one returns it as a value,
// so a widget's switch over kind is the whole of its error handling.
export type Failure =
  // no-history: the source holds nothing for what was asked — a branch never
  // recorded, or a report written with no run in it.
  | { kind: "no-history" }
  // no-access: the viewer's credentials cannot read the history.
  | { kind: "no-access" }
  // rate-limited: the host refuses further reads until retryAt, an RFC 3339
  // timestamp.
  | { kind: "rate-limited"; retryAt: string }
  // unavailable: the source could not answer — a network failure, a host
  // outage, data that would not parse — and detail says why, when it can.
  // malformed is set by the inline source when its own embedded data is not
  // the shape it reads: no fetch repairs that, only regenerating the report.
  | { kind: "unavailable"; detail?: string; malformed?: true };

export type FailureKind = Failure["kind"];

// Result is one read's answer. asOf is when the data was read at its source,
// an RFC 3339 timestamp, so a widget can say how old what it shows is.
export type Result<T> = { ok: true; data: T; asOf: string } | { ok: false; failure: Failure };

// Run is one run's report documents: what each command reported, and the
// measurements and mutant counts it wrote. A document the run did not produce
// is absent.
export interface Run {
  commit?: string;
  documents?: RunDocument[];
  measurements?: Measurements;
  mutants?: Mutants;
}

// Ledger is a branch's history with the window the report kept of it. window
// is absent when the source records no window, which is not a truncation.
export interface Ledger extends History {
  window?: LedgerWindow;
}

// DataSource is what every widget reads through. Every read is asynchronous
// and answers a Result, because a source backed by a host meets every Failure
// even where an inlined one meets almost none.
export interface DataSource {
  // ledger is branch's recorded history, ordered.
  ledger(branch: string): Promise<Result<Ledger>>;
  // projection is branch's daily rollups, oldest first.
  projection(branch: string): Promise<Result<Rollup[]>>;
  // findings is branch's open-findings snapshot.
  findings(branch: string): Promise<Result<OpenDocument>>;
  // run is the run the source reports on.
  run(): Promise<Result<Run>>;
}
