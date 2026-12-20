import type { BaseComparison, ComparisonState, Inline, InlineBranch } from "../generated/types.ts";
import { history, parseInstant } from "../derive/index.ts";
import type { DataSource, Failure, Result, Run } from "./types.ts";

// InlineElementId is the id of the <script type="application/json"> element
// `lydite report` writes its data into.
export const InlineElementId = "lydite-data";

// InlineData is the document `lydite report` inlines: one run and the history
// of the branches it is read against. It is the contract's own Inline: `at` is
// the run's own time, an RFC 3339 timestamp and the asOf of every read, and
// `branch` is the base branch a widget reads the ledger of when it is not told
// another.
export type InlineData = Inline;

// InlineBranch is one branch's history as the report read it. A section
// absent is a history the report carries none of. failure, when set, is why
// the report could not read the branch, and answers every read of it;
// skipped is how many ledger lines would not parse when the report read them.
export type { InlineBranch };

// InlineSource is a DataSource that also names what its data inlines beside
// the history: the branch, the base comparison, the repository and the head commit. Each is
// undefined when the report recorded none, the data was unreadable, or the
// recorded value is not the shape it is read as.
export interface InlineSource extends DataSource {
  readonly branch?: string;
  readonly comparison?: BaseComparison;
  readonly repository?: string;
  readonly head?: string;
}

const comparisonStates: readonly ComparisonState[] = ["recorded", "no-record", "unresolved"];

// validComparison answers the recorded base comparison when its state is a
// known one and its base_commit, when present, is a string.
function validComparison(value: unknown): BaseComparison | undefined {
  if (!isObject(value) || !comparisonStates.includes(value.state as ComparisonState)) {
    return undefined;
  }
  if (value.base_commit !== undefined && typeof value.base_commit !== "string") {
    return undefined;
  }
  return value as unknown as BaseComparison;
}

// ElementHost is the part of a Document the inline source reads, so the
// source is usable wherever something can look an element up by id.
export interface ElementHost {
  getElementById(id: string): { textContent: string | null } | null;
}

function isObject(value: unknown): value is { [key: string]: unknown } {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

// isRun holds for a run whose fields a widget reads are the shape it reads
// them as: a commit is a string, measurements and mutants are objects, and
// documents is a list of objects, each of whose rows is null or a list of
// objects whose detail, when present, is a list of strings, and whose crashed,
// when present, is a list of objects. A field it does not name, or a status or
// verdict it does not know, is left for a widget to handle.
function isRun(value: unknown): value is Run {
  if (!isObject(value)) {
    return false;
  }
  const { commit, documents, measurements, mutants } = value;
  return (
    (commit === undefined || typeof commit === "string") &&
    (measurements === undefined || isObject(measurements)) &&
    (mutants === undefined || isObject(mutants)) &&
    (documents === undefined || (Array.isArray(documents) && documents.every(isDocument)))
  );
}

function isDocument(value: unknown): boolean {
  if (!isObject(value)) {
    return false;
  }
  const { rows, crashed, findings } = value;
  return (
    (findings === undefined || (Array.isArray(findings) && findings.every(isObject))) &&
    (crashed === undefined || (Array.isArray(crashed) && crashed.every(isObject))) &&
    (rows === null || (Array.isArray(rows) && rows.every(isRow)))
  );
}

function isRow(value: unknown): boolean {
  return isObject(value) && (value.detail === undefined || (Array.isArray(value.detail) && value.detail.every((line) => typeof line === "string")));
}

function isHost(from: InlineData | ElementHost): from is ElementHost {
  return typeof (from as Partial<ElementHost>).getElementById === "function";
}

// read answers the inlined document, or why there is none. No element is a
// report written with no data, which is no history; an element whose text is
// not a document with a valid `at` is one the source cannot read.
function read(from: InlineData | ElementHost): { data: InlineData } | { failure: Failure } {
  let value: unknown = from;
  if (isHost(from)) {
    const text = from.getElementById(InlineElementId)?.textContent;
    if (text === undefined || text === null || text.trim() === "") {
      return { failure: { kind: "no-history" } };
    }
    try {
      value = JSON.parse(text);
    } catch (err) {
      return { failure: { kind: "unavailable", detail: `#${InlineElementId} is not JSON: ${String(err)}`, malformed: true } };
    }
  }
  if (!isObject(value) || typeof value.at !== "string" || parseInstant(value.at) === undefined) {
    return { failure: { kind: "unavailable", detail: `#${InlineElementId} carries no valid "at"`, malformed: true } };
  }
  return { data: value as unknown as InlineData };
}

// validFailure answers a failure the report recorded when it is one this
// package knows, and a malformed unavailable otherwise, so a widget's switch
// over kind never meets a kind it was not compiled against. A recorded
// failure is rebuilt from its kind and its known fields only: malformed is
// this reader's judgement of its own data, never something the report's
// producer records.
function validFailure(failure: unknown): Failure {
  if (isObject(failure)) {
    switch (failure.kind) {
      case "no-history":
      case "no-access":
        return { kind: failure.kind };
      case "rate-limited":
        if (typeof failure.retryAt === "string") {
          return { kind: "rate-limited", retryAt: failure.retryAt };
        }
        break;
      case "unavailable":
        return typeof failure.detail === "string" ? { kind: "unavailable", detail: failure.detail } : { kind: "unavailable" };
    }
  }
  return { kind: "unavailable", detail: "the report recorded a failure this reader does not know", malformed: true };
}

// FailureBox carries a recorded failure through a section read, so it cannot
// be mistaken for the section's own data.
class FailureBox {
  constructor(readonly failure: Failure) {}
}

// unavailable boxes a section whose inlined value is not the shape its read
// derives from. The inlined text is not checked against its types when it is
// parsed, so a section is checked before use: a null ledger handed to history
// throws rather than answering a failure.
function unavailable(detail: string): FailureBox {
  return new FailureBox({ kind: "unavailable", detail, malformed: true });
}

// inlineSource reads the data `lydite report` inlined: from the element with
// id InlineElementId in from, or from an InlineData passed directly. The data
// is read once, and every read answers from it with asOf the run's own time.
// Each read is answered once per source and the same promise is returned for
// a repeat, a failure included: the inlined data never changes, so a repeated
// or remounted read has nothing to recompute. Only the run and the branches
// the data carries are remembered; every read of a branch it does not carry
// answers one shared promise, so reads of arbitrary names never grow the
// source.
export function inlineSource(from: InlineData | ElementHost): InlineSource {
  const parsed = read(from);
  const memo = new Map<string, Promise<Result<unknown>>>();
  const answer = <T>(key: string, pick: (data: InlineData) => T | FailureBox | undefined): Promise<Result<T>> => {
    const known = memo.get(key);
    if (known !== undefined) {
      return known as Promise<Result<T>>;
    }
    const result = compute(pick);
    memo.set(key, result);
    return result;
  };
  const compute = <T>(pick: (data: InlineData) => T | FailureBox | undefined): Promise<Result<T>> => {
    if ("failure" in parsed) {
      return Promise.resolve({ ok: false, failure: parsed.failure });
    }
    let value: T | FailureBox | undefined;
    try {
      value = pick(parsed.data);
    } catch (err) {
      return Promise.resolve({ ok: false, failure: { kind: "unavailable", detail: String(err), malformed: true } });
    }
    if (value === undefined) {
      return Promise.resolve({ ok: false, failure: { kind: "no-history" } });
    }
    if (value instanceof FailureBox) {
      return Promise.resolve({ ok: false, failure: value.failure });
    }
    return Promise.resolve({ ok: true, data: value, asOf: parsed.data.at });
  };
  // absent answers every read of a branch the data does not carry: no-history,
  // or the failure that left the source with no data at all.
  const absent = compute(() => undefined);
  const section = <T>(kind: string, name: string, pick: (data: InlineData) => T | FailureBox | undefined): Promise<Result<T>> => {
    const branches = "data" in parsed ? parsed.data.branches : undefined;
    if (!isObject(branches) || !Object.hasOwn(branches, name)) {
      return absent as Promise<Result<T>>;
    }
    return answer(`${kind}\0${name}`, pick);
  };
  // branch answers a branch's section, its recorded failure, or undefined. A
  // branch is read by own property only, so a name like "constructor" is a
  // branch the report does not carry rather than a prototype member.
  const branch = <T>(data: InlineData, name: string, section: (b: InlineBranch) => T | undefined): T | FailureBox | undefined => {
    const branches = data.branches;
    if (!isObject(branches) || !Object.hasOwn(branches, name)) {
      return undefined;
    }
    const b = branches[name];
    if (!isObject(b)) {
      return undefined;
    }
    if (b.failure !== undefined) {
      return new FailureBox(validFailure(b.failure));
    }
    return section(b as InlineBranch);
  };
  return {
    branch: "data" in parsed && typeof parsed.data.branch === "string" ? parsed.data.branch : undefined,
    comparison: "data" in parsed ? validComparison(parsed.data.comparison) : undefined,
    repository: "data" in parsed && typeof parsed.data.repository === "string" ? parsed.data.repository : undefined,
    head: "data" in parsed && typeof parsed.data.head === "string" ? parsed.data.head : undefined,
    ledger: (name) =>
      section("ledger", name, (data) =>
        branch(data, name, (b) => {
          if (b.ledger === undefined) {
            return undefined;
          }
          if (!Array.isArray(b.ledger) || !b.ledger.every(isObject)) {
            return unavailable(`branch "${name}" ledger is not a list of records`);
          }
          if (!b.ledger.every((record) => record.finding_events === undefined || (Array.isArray(record.finding_events) && record.finding_events.every(isObject)))) {
            return unavailable(`branch "${name}" ledger carries finding_events that are not a list`);
          }
          if (b.skipped !== undefined && typeof b.skipped !== "number") {
            return unavailable(`branch "${name}" skipped is not a number`);
          }
          const read = history([{ values: b.ledger, skipped: b.skipped ?? 0 }], name);
          return isObject(b.window) ? { ...read, window: b.window } : read;
        }),
      ),
    projection: (name) =>
      section("projection", name, (data) =>
        branch(data, name, (b) =>
          b.projection === undefined || Array.isArray(b.projection) ? b.projection : unavailable(`branch "${name}" projection is not a list`),
        ),
      ),
    findings: (name) =>
      section("findings", name, (data) =>
        branch(data, name, (b) => {
          if (b.findings === undefined) {
            return undefined;
          }
          if (!isObject(b.findings)) {
            return unavailable(`branch "${name}" findings is not an object`);
          }
          const list = (b.findings as { findings?: unknown }).findings;
          if (list !== undefined && !(Array.isArray(list) && list.every(isObject))) {
            return unavailable(`branch "${name}" findings is not a list of findings`);
          }
          return b.findings;
        }),
      ),
    run: () => answer("run", (data) => (data.run === undefined || isRun(data.run) ? data.run : unavailable("run is not a valid run"))),
  };
}
