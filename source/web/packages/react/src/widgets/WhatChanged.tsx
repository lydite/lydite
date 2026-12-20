import { type FeedEntry, feed, type History } from "@lydite/sdk";
import { Typography } from "@vipengele/react-ui";
import { Commit } from "./Commit.tsx";
import { StatePanel } from "./States.tsx";

const plural = (n: number, word: string) => `${n} ${word}${n === 1 ? "" : "s"}`;

function describe(e: FeedEntry): string {
  switch (e.kind) {
    case "findings":
      return `${plural(e.appeared ?? 0, "finding")} appeared, ${e.resolved ?? 0} resolved`;
    case "gap":
      return `${e.label ?? "a gap"}${e.reason === undefined ? "" : `: ${e.reason}`}`;
    case "break":
      return e.label ?? "history break";
  }
}

function Entries({ history, repository, gaps }: { history: History; repository: string | undefined; gaps: boolean }) {
  const all = feed(history);
  if (all.length === 0) {
    return <StatePanel state="quiet" title="Nothing changed in this history" />;
  }
  const entries = all.filter((e) => gaps || e.kind !== "gap");
  // Every entry is a gap the caller shows itself: claiming nothing changed would contradict it.
  if (entries.length === 0) {
    return null;
  }
  return (
    <ul aria-label="What changed" style={{ margin: 0, padding: 0 }}>
      {entries.map((e) => (
        <li key={`${e.kind}-${e.date}-${e.commit}`} data-kind={e.kind} style={{ listStyle: "none" }}>
          <Typography variant="body-md">
            <Commit sha={e.commit} repository={repository} /> · {e.date} · {describe(e)}
          </Typography>
        </li>
      ))}
    </ul>
  );
}

export type WhatChangedProps = {
  // history is the base branch's ledger, read and gated by the caller's LedgerState.
  history: History;
  // repository is `owner/name`; commits link to GitHub only when it is known.
  repository?: string;
  // gaps lists the record's gaps as feed entries; false omits them for a caller
  // that already shows each gap beside this feed. Defaults to true.
  gaps?: boolean;
};

// WhatChanged lists a history's notable records: findings that appeared or
// resolved, gaps (unless `gaps` is false) and breaks. A quiet record is not listed, and a history with
// none says so.
export function WhatChanged({ history, repository, gaps = true }: WhatChangedProps) {
  return <Entries history={history} repository={repository} gaps={gaps} />;
}
