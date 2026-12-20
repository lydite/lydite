import { type DataSource, type Failure, type Ledger, type OpenDocument, type Parity, parity, type Result, type Run, runIdentity } from "@lydite/sdk";
import { useCallback, useContext, useEffect, useMemo, useState, useSyncExternalStore } from "react";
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
const readFindings = ({ source, branch }: Scope) => source.findings(branch);
const readRun = ({ source }: Scope) => source.run();

// useLedger is the base branch's recorded history.
export function useLedger(): Read<Ledger> {
  return useAsync(readLedger);
}

// useFindings is the base branch's open findings.
export function useFindings(): Read<OpenDocument> {
  return useAsync(readFindings);
}

// useRun is the run the source reports on.
export function useRun(): Read<Run> {
  return useAsync(readRun);
}

// ParityRead is useParity's state. asOf is the age of the read the answer rests
// on; it is absent when neither read settled, which leaves nothing to date.
export type ParityRead = { status: "loading" } | { status: "ready"; data: Parity; asOf?: string };

// useParity is how the run's ruleset identity stands against the history's
// latest. A run or a ledger that cannot be read leaves nothing to compare, so
// it answers no-record as a ready value, never a failure, even while the other
// read is still pending. A run carrying no ruleset identity answers no-record
// without waiting for the ledger. The comparison is memoised on the run and
// ledger data, so it is not recomputed on a render that changes neither.
export function useParity(): ParityRead {
  const run = useRun();
  const ledger = useLedger();
  const runData = run.status === "ready" ? run.data : undefined;
  const ledgerData = ledger.status === "ready" ? ledger.data : undefined;
  const compared = useMemo(
    () => (runData !== undefined && ledgerData !== undefined ? parity(runIdentity(runData), ledgerData.records) : undefined),
    [runData, ledgerData],
  );
  if (run.status === "failed" || ledger.status === "failed") {
    const asOf = ledger.status === "ready" ? ledger.asOf : run.status === "ready" ? run.asOf : undefined;
    return asOf === undefined ? { status: "ready", data: { kind: "no-record" } } : { status: "ready", data: { kind: "no-record" }, asOf };
  }
  if (run.status === "ready" && runIdentity(run.data) === undefined) {
    return { status: "ready", data: { kind: "no-record" }, asOf: run.asOf };
  }
  if (run.status === "loading" || ledger.status === "loading" || compared === undefined) {
    return loading;
  }
  return { status: "ready", data: compared, asOf: ledger.asOf };
}

function onHashChange(notify: () => void): () => void {
  window.addEventListener("hashchange", notify);
  return () => window.removeEventListener("hashchange", notify);
}

const readHash = () => window.location.hash;

// useFragmentTab is the tab the URL fragment (`#/<id>`) names, and a setter that
// writes it. Anything from a `?` on is the tab's own state and is ignored. A fragment naming none of ids selects fallback, and the selection
// follows every hashchange, so back/forward and a pasted URL choose the tab. With
// no window to read, as in a server render, the fragment is empty and fallback is
// selected.
export function useFragmentTab<T extends string>(ids: readonly T[], fallback: T): [T, (id: T) => void] {
  const hash = useSyncExternalStore(onHashChange, readHash, () => "");
  const named = hash.replace(/^#\//, "").replace(/\?.*$/, "");
  const select = useCallback((id: T) => {
    window.location.hash = `/${id}`;
  }, []);
  return [ids.find((id) => id === named) ?? fallback, select];
}
