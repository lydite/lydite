import { FindingPanel, FindingsFilters, FindingsList, type Read, ResolvedFindings, StatePanel, useFindings, useLedger, useRun } from "@lydite/react";
import { decodeFragment, encodeFragment, type FindingsState, type FindingsView, findingHistory, type OpenDocument, type Run, findingsView, type Failure, resolvedFindings, snapshotRow } from "@lydite/sdk";
import { Stack, Typography } from "@vipengele/react-ui";
import { useCallback, useEffect, useMemo, useState, useSyncExternalStore } from "react";

export interface FindingsTabProps {
  /** The repository ("owner/name") file links point into. */
  repository?: string | undefined;
  /** The commit file links are pinned to. */
  head?: string | undefined;
}

type ViewRead = { status: "loading" } | { status: "ready"; view: FindingsView } | { status: "failed"; failure: Failure };

function onHashChange(notify: () => void): () => void {
  window.addEventListener("hashchange", notify);
  return () => window.removeEventListener("hashchange", notify);
}

const readHash = () => window.location.hash;

// useFindingsState is the filters, sort and selection the URL fragment holds
// after `#/findings`, and a setter that writes them back to it.
function useFindingsState(): [FindingsState, (next: FindingsState) => void] {
  const hash = useSyncExternalStore(onHashChange, readHash, () => "");
  const state = useMemo(() => decodeFragment(hash), [hash]);
  const set = useCallback((next: FindingsState) => {
    window.location.hash = encodeFragment(next);
  }, []);
  return [state, set];
}

// useFindingsView joins the run's findings to the base's open snapshot. A run
// the report does not carry lists the snapshot alone, and a base with no
// recorded findings is an empty snapshot, so every finding of the run is new.
function useFindingsView(run: Read<Run>, open: Read<OpenDocument>): ViewRead {
  const [view, setView] = useState<{ run: typeof run; open: typeof open; read: ViewRead } | null>(null);
  useEffect(() => {
    if (run.status === "loading" || open.status === "loading") {
      return;
    }
    const noRun = run.status === "failed" && run.failure.kind === "no-history";
    const noBase = open.status === "failed" && open.failure.kind === "no-history";
    let live = true;
    const abort = new AbortController();
    const settle = (read: ViewRead) => live && setView({ run, open, read });
    if (run.status === "failed" && !noRun) {
      settle({ status: "failed", failure: run.failure });
    } else if (open.status === "failed" && !noBase) {
      settle({ status: "failed", failure: open.failure });
    } else if (noRun && noBase) {
      settle({ status: "failed", failure: { kind: "no-history" } });
    } else {
      const snapshot = open.status === "ready" ? open.data : { branch: "", commit: "", at: "", part: 1, parts: 1, findings: [] };
      findingsView(run.status === "ready" ? run.data : undefined, snapshot, abort.signal).then(
        (v) => settle({ status: "ready", view: v }),
        (err: unknown) => settle({ status: "failed", failure: { kind: "unavailable", detail: String(err) } }),
      );
    }
    return () => {
      live = false;
      abort.abort();
    };
  }, [run, open]);
  return view !== null && view.run === run && view.open === open ? view.read : { status: "loading" };
}

function Counts({ view }: { view: FindingsView }) {
  const shown = Object.entries(view.counts).filter(([, n]) => n > 0);
  return (
    <Typography variant="body-md" color="secondary" aria-label="Finding totals">
      {view.findings.length} {view.findings.length === 1 ? "finding" : "findings"}
      {shown.map(([level, n]) => ` · ${n} ${level}`).join("")}
      {view.source === "snapshot" ? " · the base branch's open findings, this report holds no run" : ""}
      {view.incomplete ? " · the snapshot is one part of several, so a finding marked new may be open on base" : ""}
    </Typography>
  );
}

export function FindingsTab({ repository, head }: FindingsTabProps) {
  const [state, setState] = useFindingsState();
  const run = useRun();
  const open = useFindings();
  const ledger = useLedger();
  const read = useFindingsView(run, open);
  const resolved = useMemo(() => (ledger.status === "ready" ? resolvedFindings(ledger.data) : undefined), [ledger]);
  const select = (fingerprint: string) => setState({ ...state, selected: fingerprint });
  const close = () => {
    const { selected: _, ...rest } = state;
    setState(rest);
  };

  let findings;
  if (read.status === "loading") {
    findings = (
      <StatePanel state="loading" title="Loading findings">
        <Typography variant="body-md" color="secondary">
          Reading this run and the base branch's open findings.
        </Typography>
      </StatePanel>
    );
  } else if (read.status === "failed") {
    findings =
      read.failure.kind === "no-history" ? (
        <StatePanel state="no-findings-data" title="No findings data">
          <Typography variant="body-md" color="secondary">
            This report holds no run and the base branch has no recorded open findings, so there is nothing to list.
          </Typography>
        </StatePanel>
      ) : (
        <StatePanel state="findings-failed" title="Findings not available" role="alert">
          <Typography variant="body-md" color="secondary">
            {read.failure.kind === "unavailable" && read.failure.detail !== undefined ? read.failure.detail : `The findings could not be read (${read.failure.kind}).`}
          </Typography>
        </StatePanel>
      );
  } else {
    findings = (
      <Stack gap="space-4">
        <Counts view={read.view} />
        <FindingsFilters rows={read.view.findings} state={state} onChange={setState} />
        <FindingsList view={read.view} state={state} onSelect={select} onChange={setState} />
      </Stack>
    );
  }

  let panel = null;
  if (state.selected !== undefined) {
    const inRun = read.status === "ready" ? read.view.findings.find((r) => r.fingerprint === state.selected) : undefined;
    // A finding the run lacks may still be open on base: the snapshot holds it.
    // A row from the base snapshot links at the snapshot's commit, whatever state the view is in.
    // The lookup waits only while the view is loading, because the run may yet hold the finding;
    // a settled view, ready or failed, falls back to the snapshot.
    const inSnapshot = inRun === undefined && read.status !== "loading" && open.status === "ready" ? open.data.findings?.find((f) => f.fingerprint === state.selected) : undefined;
    const row = inRun ?? (inSnapshot === undefined ? undefined : snapshotRow(inSnapshot));
    const fromSnapshot = row !== undefined && (inSnapshot !== undefined || (read.status === "ready" && read.view.source === "snapshot"));
    // The PR head wins when the report carries one; outside a pull_request run it is empty and the run's own checked-out commit stands in.
    const runHead = head || (run.status === "ready" ? run.data.commit : undefined);
    const absent = inRun === undefined && row !== undefined && read.status === "ready" && read.view.source === "run";
    const history = resolved === undefined ? [] : findingHistory(resolved, state.selected);
    if (row === undefined && (read.status === "loading" || ledger.status === "loading")) {
      panel = (
        <StatePanel state="loading" title="Loading finding">
          <Typography variant="body-md" color="secondary">
            Looking for {state.selected}.
          </Typography>
        </StatePanel>
      );
    } else {
      panel = (
        <FindingPanel
          fingerprint={state.selected}
          row={row}
          source={absent ? "absent" : inRun === undefined && row !== undefined ? "snapshot" : read.status === "ready" ? read.view.source : "run"}
          history={history}
          repository={repository}
          head={fromSnapshot && open.status === "ready" ? open.data.commit : runHead}
          onClose={close}
        />
      );
    }
  }

  let resolvedList;
  if (resolved !== undefined) {
    resolvedList = <ResolvedFindings list={resolved} onSelect={select} {...(state.selected === undefined ? {} : { selected: state.selected })} />;
  } else if (ledger.status === "loading") {
    resolvedList = (
      <StatePanel state="loading" title="Loading resolved findings">
        <Typography variant="body-md" color="secondary">
          Reading the recorded history.
        </Typography>
      </StatePanel>
    );
  } else {
    resolvedList = (
      <StatePanel state="resolved-unavailable" title="Resolved findings not available" role="alert">
        <Typography variant="body-md" color="secondary">
          The recorded history could not be read{ledger.status === "failed" ? ` (${ledger.failure.kind})` : ""}, so resolved findings cannot be listed.
        </Typography>
      </StatePanel>
    );
  }

  return (
    <Stack gap="space-5">
      {findings}
      {panel}
      <Typography variant="h3">Resolved</Typography>
      {resolvedList}
    </Stack>
  );
}
