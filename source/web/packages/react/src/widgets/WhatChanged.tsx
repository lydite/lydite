import { type FeedEntry, feed, type History } from "@lydite/sdk";
import { Typography } from "@vipengele/react-ui";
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

// Commit is a short SHA, a link to the commit on GitHub when the repository is
// known.
function Commit({ sha, repository }: { sha: string; repository: string | undefined }) {
  const short = <code>{sha.slice(0, 7)}</code>;
  return repository === undefined ? short : <a href={`https://github.com/${repository}/commit/${sha}`}>{short}</a>;
}

function Entries({ history, repository }: { history: History; repository: string | undefined }) {
  const entries = feed(history);
  if (entries.length === 0) {
    return <StatePanel state="quiet" title="Nothing changed in this history" />;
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
};

// WhatChanged lists a history's notable records: findings that appeared or
// resolved, gaps and breaks. A quiet record is not listed, and a history with
// none says so.
export function WhatChanged({ history, repository }: WhatChangedProps) {
  return <Entries history={history} repository={repository} />;
}
