import { type DataSource, type Failure, type History, type Parity, parity, type Result, type Run, runIdentity } from "@lydite/sdk";
import { useContext, useEffect, useState } from "react";
import { Context, type Scope } from "./provider.tsx";

// Read is one read's state: loading until the source answers, then the data
// with how old it is, or the failure the source answered.
export type Read<T> = { status: "loading" } | { status: "ready"; data: T; asOf: string } | { status: "failed"; failure: Failure };

function useScope(): Scope {
  const scope = useContext(Context);
  if (scope === null) {
    throw new Error("a lydite hook is used outside a LyditeProvider");
  }
  return scope;
}

export function useSource(): DataSource {
  return useScope().source;
}

export function useBranch(): string {
  return useScope().branch;
}

const loading = { status: "loading" } as const;

function fromResult<T>(result: Result<T>): Read<T> {
  return result.ok ? { status: "ready", data: result.data, asOf: result.asOf } : { status: "failed", failure: result.failure };
}

// useAsync runs read whenever the scope changes and answers its state. The
// provider builds a new scope object on every source or branch change, so a
// settled answer is current only for the very scope it was read under, never for
// an equal source and branch reached again. A read that settles after the scope
// changed or the component unmounted is dropped, so a stale answer never
// replaces a newer one. A read that throws instead of rejecting is read as a
// rejection, so it answers failed rather than unmounting the tree.
function useAsync<T>(read: (scope: Scope) => Promise<Result<T>>): Read<T> {
  const scope = useScope();
  const [state, setState] = useState<{ scope: Scope; read: Read<T> } | null>(null);
  useEffect(() => {
    let live = true;
    let pending: Promise<Result<T>>;
    try {
      pending = read(scope);
    } catch (err) {
      pending = Promise.reject(err);
    }
    pending.then(
      (result) => live && setState({ scope, read: fromResult(result) }),
      (err: unknown) => live && setState({ scope, read: { status: "failed", failure: { kind: "unavailable", detail: String(err) } } }),
    );
    return () => {
      live = false;
    };
    // read is a module-level function per hook, so the scope is the only input.
  }, [scope]);
  return state !== null && state.scope === scope ? state.read : loading;
}

const readLedger = ({ source, branch }: Scope) => source.ledger(branch);
const readRun = ({ source }: Scope) => source.run();

// useLedger is the base branch's recorded history.
export function useLedger(): Read<History> {
  return useAsync(readLedger);
}

// useRun is the run the source reports on.
export function useRun(): Read<Run> {
  return useAsync(readRun);
}

// useParity is how the run's ruleset identity stands against the history's
// latest. A run or a ledger that cannot be read leaves nothing to compare, so
// it answers no-record as a ready value, never a failure, even while the other
// read is still pending.
export function useParity(): Exclude<Read<Parity>, { status: "failed" }> {
  const run = useRun();
  const ledger = useLedger();
  if (run.status === "failed" || ledger.status === "failed") {
    return { status: "ready", data: { kind: "no-record" }, asOf: ledger.status === "ready" ? ledger.asOf : run.status === "ready" ? run.asOf : "" };
  }
  if (run.status === "loading" || ledger.status === "loading") {
    return loading;
  }
  return { status: "ready", data: parity(runIdentity(run.data), ledger.data.records), asOf: ledger.asOf };
}
