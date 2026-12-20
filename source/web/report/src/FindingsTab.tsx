import { FindingPanel, FindingsFilters, FindingsList, type Read, ResolvedFindings, StatePanel, useFindings, useLedger, useRun } from "@lydite/react";
import {
  decodeFragment,
  encodeFragment,
  type Failure,
  type FindingsState,
  type FindingsView,
  findingHistory,
  findingsView,
  type Ledger,
  type OpenBase,
  type OpenDocument,
  type Run,
  type ResolvedList,
  replay,
  resolvedFindings,
  snapshotBase,
} from "@lydite/sdk";
import { Stack, Typography } from "@vipengele/react-ui";
import { useCallback, useEffect, useMemo, useState, useSyncExternalStore } from "react";
import { selectRow, unreadSources } from "./selection";

export interface FindingsTabProps {
  /** The repository ("owner/name") file links point into. */
  repository?: string | undefined;
  /** The commit file links are pinned to. */
  head?: string | undefined;
  /** The base commit the change is compared against, its merge base. */
  baseCommit?: string | undefined;
}

type Commits = { snapshot: string; mergeBase: string };

// A ready view carries baseFailure when the base's open findings could not be
// read, and commits when they are recorded at a commit other than the merge base
// and the ledger could not be replayed to it.
type ViewRead = { status: "loading" } | { status: "ready"; view: FindingsView; baseFailure?: Failure; commits?: Commits } | { status: "failed"; failure: Failure };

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

const emptySnapshot: OpenDocument = { branch: "", commit: "", at: "", part: 1, parts: 1, findings: [] };

// openAt is every fingerprint the ledger leaves open at commit, replayed from its
// first record up to and including commit's entry. A replay over a truncated
// window or a ledger with unparsed lines may miss an appearance, so it answers
// undefined there, as it does when commit has no entry.
function openAt(ledger: Ledger, commit: string): Set<string> | undefined {
  if (ledger.skipped > 0 || ledger.window?.truncated) {
    return undefined;
  }
  let end = -1;
  ledger.records.forEach(({ record }, i) => {
    if (record.kind === "entry" && record.commit === commit) {
      end = i;
    }
  });
  if (end < 0) {
    return undefined;
  }
  const open = new Set<string>();
  for (const fps of replay(ledger.records.slice(0, end + 1)).values()) {
    for (const fingerprint of fps.keys()) {
      open.add(fingerprint);
    }
  }
  return open;
}

type BaseRead = { status: "loading" } | { status: "ready"; base: OpenBase | undefined; commits?: Commits };

// useBase is what base has open at the merge base, for a ready snapshot. The
// snapshot is base's latest, so it answers only when it is recorded at the merge
// base, or when no merge base is named; otherwise the ledger is replayed to the
// merge base, and a ledger that cannot be leaves the base undefined. The ledger
// is a dependency only when it is replayed, so its settling does not rehash a
// run whose base is the snapshot.
function useBase(open: OpenDocument | undefined, ledger: Read<Ledger>, baseCommit: string | undefined): BaseRead {
  const replays = open !== undefined && baseCommit !== undefined && baseCommit !== open.commit;
  const used = replays ? ledger : null;
  return useMemo((): BaseRead => {
    if (open === undefined) {
      return { status: "ready", base: undefined };
    }
    if (used === null || baseCommit === undefined) {
      return { status: "ready", base: snapshotBase(open) };
    }
    if (used.status === "loading") {
      return { status: "loading" };
    }
    const fps = used.status === "ready" ? openAt(used.data, baseCommit) : undefined;
    if (fps === undefined) {
      // A base with no snapshot has no commit to name in the notice.
      return open.commit === "" ? { status: "ready", base: undefined } : { status: "ready", base: undefined, commits: { snapshot: open.commit, mergeBase: baseCommit } };
    }
    return { status: "ready", base: { snapshot: open, open: fps, from: "history" } };
  }, [open, used, baseCommit]);
}

// useFindingsView joins the run's findings to what the base has open at the
// merge base. A run the report does not carry, or one without documents, lists
// the snapshot alone. A base with neither a snapshot nor a ledger is an empty
// snapshot, so every finding of the run is new. A base with a ledger and no
// snapshot is replayed to the merge base. A readable run whose base could not
// be read is listed with every finding's first seen unknown, the base's failure
// carried beside it.
function useFindingsView(run: Read<Run>, open: Read<OpenDocument>, ledger: Read<Ledger>, baseCommit: string | undefined): ViewRead {
  const noRun = (run.status === "failed" && run.failure.kind === "no-history") || (run.status === "ready" && run.data.documents === undefined);
  const noBase = open.status === "failed" && open.failure.kind === "no-history";
  const snapshot = open.status === "ready" ? open.data : noBase ? emptySnapshot : undefined;
  const noLedger = ledger.status === "failed" && ledger.failure.kind === "no-history";
  // A run the report does not carry, or a base with neither a snapshot nor a ledger,
  // has nothing to replay, so the snapshot (empty for a base with none) stands. A
  // base with a ledger and no snapshot is replayed to the merge base.
  const base = useBase(snapshot, ledger, noRun || (noBase && noLedger) ? undefined : baseCommit);
  const [view, setView] = useState<{ run: typeof run; open: typeof open; base: BaseRead; read: ViewRead } | null>(null);
  useEffect(() => {
    if (run.status === "loading" || open.status === "loading" || base.status === "loading") {
      return;
    }
    let live = true;
    const abort = new AbortController();
    const settle = (read: ViewRead) => live && setView({ run, open, base, read });
    const derive = (extra: { baseFailure?: Failure; commits?: Commits }) =>
      findingsView(run.status === "ready" ? run.data : undefined, base.base, abort.signal).then(
        (v) => settle({ status: "ready", view: v, ...extra }),
        (err: unknown) => settle({ status: "failed", failure: { kind: "unavailable", detail: String(err) } }),
      );
    if (run.status === "failed" && !noRun) {
      settle({ status: "failed", failure: run.failure });
    } else if (open.status === "failed" && !noBase) {
      if (noRun) {
        settle({ status: "failed", failure: open.failure });
      } else {
        void derive({ baseFailure: open.failure });
      }
    } else if (noRun && noBase) {
      settle({ status: "failed", failure: { kind: "no-history" } });
    } else {
      void derive(base.commits === undefined ? {} : { commits: base.commits });
    }
    return () => {
      live = false;
      abort.abort();
    };
  }, [run, open, base, noRun, noBase]);
  return view !== null && view.run === run && view.open === open && view.base === base ? view.read : { status: "loading" };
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

// failureText is a failure's own detail when it carries one, its kind otherwise.
const failureText = (f: Failure) => (f.kind === "unavailable" && f.detail !== undefined ? f.detail : f.kind);

interface FindingsBodyProps {
  read: ViewRead;
  state: FindingsState;
  onChange: (next: FindingsState) => void;
  onSelect: (fingerprint: string) => void;
}

function FindingsBody({ read, state, onChange, onSelect }: FindingsBodyProps) {
  if (read.status === "loading") {
    return (
      <StatePanel state="loading" title="Loading findings">
        <Typography variant="body-md" color="secondary">
          Reading this run and the base branch's open findings.
        </Typography>
      </StatePanel>
    );
  }
  if (read.status === "failed") {
    return read.failure.kind === "no-history" ? (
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
  }
  return (
    <Stack gap="space-4">
      {read.baseFailure === undefined ? null : (
        <StatePanel state="base-unavailable" title="Base findings not available" role="alert">
          <Typography variant="body-md" color="secondary">
            The base branch's open findings could not be read ({failureText(read.baseFailure)}), so whether a finding is new cannot be told.
          </Typography>
        </StatePanel>
      )}
      <Counts view={read.view} />
      <FindingsFilters rows={read.view.findings} state={state} onChange={onChange} />
      <FindingsList view={read.view} state={state} onSelect={onSelect} onChange={onChange} commits={read.commits} />
    </Stack>
  );
}

interface SelectedFindingProps {
  selected: string;
  read: ViewRead;
  run: Read<Run>;
  open: Read<OpenDocument>;
  ledger: Read<Ledger>;
  resolved: ResolvedList | undefined;
  repository: string | undefined;
  head: string | undefined;
  onClose: () => void;
}

function SelectedFinding({ selected, read, run, open, ledger, resolved, repository, head, onClose }: SelectedFindingProps) {
  const { row, source, head: linkHead } = selectRow(selected, read, run, open, head);
  if (row === undefined && (read.status === "loading" || ledger.status === "loading")) {
    return (
      <StatePanel state="loading" title="Loading finding">
        <Typography variant="body-md" color="secondary">
          Looking for {selected}.
        </Typography>
      </StatePanel>
    );
  }
  return (
    <FindingPanel
      fingerprint={selected}
      row={row}
      source={source}
      history={resolved === undefined ? [] : findingHistory(resolved, selected)}
      unread={unreadSources(run, open, ledger)}
      repository={repository}
      head={linkHead}
      onClose={onClose}
    />
  );
}

interface ResolvedSectionProps {
  resolved: ResolvedList | undefined;
  ledger: Read<Ledger>;
  selected: string | undefined;
  onSelect: (fingerprint: string) => void;
}

function ResolvedSection({ resolved, ledger, selected, onSelect }: ResolvedSectionProps) {
  if (resolved !== undefined) {
    return <ResolvedFindings list={resolved} onSelect={onSelect} {...(selected === undefined ? {} : { selected })} />;
  }
  if (ledger.status === "loading") {
    return (
      <StatePanel state="loading" title="Loading resolved findings">
        <Typography variant="body-md" color="secondary">
          Reading the recorded history.
        </Typography>
      </StatePanel>
    );
  }
  return (
    <StatePanel state="resolved-unavailable" title="Resolved findings not available" role="alert">
      <Typography variant="body-md" color="secondary">
        The recorded history could not be read{ledger.status === "failed" ? ` (${ledger.failure.kind})` : ""}, so resolved findings cannot be listed.
      </Typography>
    </StatePanel>
  );
}

export function FindingsTab({ repository, head, baseCommit }: FindingsTabProps) {
  const [state, setState] = useFindingsState();
  const run = useRun();
  const open = useFindings();
  const ledger = useLedger();
  const read = useFindingsView(run, open, ledger, baseCommit);
  const resolved = useMemo(() => (ledger.status === "ready" ? resolvedFindings(ledger.data) : undefined), [ledger]);
  const select = (fingerprint: string) => setState({ ...state, selected: fingerprint });
  const close = () => {
    const { selected: _, ...rest } = state;
    setState(rest);
  };

  return (
    <Stack gap="space-5">
      <FindingsBody read={read} state={state} onChange={setState} onSelect={select} />
      {state.selected === undefined ? null : (
        <SelectedFinding
          selected={state.selected}
          read={read}
          run={run}
          open={open}
          ledger={ledger}
          resolved={resolved}
          repository={repository}
          head={head}
          onClose={close}
        />
      )}
      <Typography variant="h3">Resolved</Typography>
      <ResolvedSection resolved={resolved} ledger={ledger} selected={state.selected} onSelect={select} />
    </Stack>
  );
}
