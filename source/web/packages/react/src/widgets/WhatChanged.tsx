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

const commitSha = /^[0-9a-f]{7,64}$/i;
const repositoryName = /^[A-Za-z0-9_-]+\/[A-Za-z0-9._-]+$/;
const onlyDots = /^\.+$/;

// linkable is true only for a hex commit and an `owner/name` whose name is not a
// dot segment; anything else carries path syntax that would point the link at
// another GitHub path while it displays as a commit.
function linkable(sha: string, repository: string): boolean {
  return commitSha.test(sha) && repositoryName.test(repository) && !onlyDots.test(repository.split("/")[1] ?? "");
}

// Commit is a short SHA, a link to the commit on GitHub when the repository is
// known and both it and the SHA are well formed.
function Commit({ sha, repository }: { sha: string; repository: string | undefined }) {
  const short = <code>{sha.slice(0, 7)}</code>;
  return repository !== undefined && linkable(sha, repository) ? <a href={`https://github.com/${repository}/commit/${sha}`}>{short}</a> : short;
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
