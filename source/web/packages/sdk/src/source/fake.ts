import type { OpenDocument, Rollup } from "../generated/types.ts";
import type { History } from "../derive/index.ts";
import type { DataSource, Failure, Result, Run } from "./types.ts";

// FakeData is what a fake answers, per branch for the branch reads. A read
// whose data is absent answers no-history.
export interface FakeData {
  ledger?: { [branch: string]: History };
  projection?: { [branch: string]: Rollup[] };
  findings?: { [branch: string]: OpenDocument };
  run?: Run;
}

export interface FakeOptions {
  data?: FakeData;
  // failure, when set, is every read's answer, whatever data holds.
  failure?: Failure;
  // failures fails single reads: a read named here answers its failure while
  // the others answer their data. failure, when set, takes precedence.
  failures?: { ledger?: Failure; projection?: Failure; findings?: Failure; run?: Failure };
  // asOf is the age every successful read reports.
  asOf: string;
}

// fakeSource is a DataSource for tests and stories: it answers what it is
// given, so a widget can be rendered under every Result without a host.
export function fakeSource(options: FakeOptions): DataSource {
  const { data = {}, failure, failures = {}, asOf } = options;
  const answer = <T>(read: keyof typeof failures, value: T | undefined): Promise<Result<T>> => {
    const failed = failure ?? failures[read];
    if (failed !== undefined) {
      return Promise.resolve({ ok: false, failure: failed });
    }
    if (value === undefined) {
      return Promise.resolve({ ok: false, failure: { kind: "no-history" } });
    }
    return Promise.resolve({ ok: true, data: value, asOf });
  };
  return {
    ledger: (branch) => answer("ledger", data.ledger?.[branch]),
    projection: (branch) => answer("projection", data.projection?.[branch]),
    findings: (branch) => answer("findings", data.findings?.[branch]),
    run: () => answer("run", data.run),
  };
}
