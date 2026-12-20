const commitSha = /^[0-9a-f]{7,64}$/i;
const repositoryName = /^[A-Za-z0-9_-]+\/[A-Za-z0-9._-]+$/;
export const onlyDots = /^\.+$/;

// linkable is true only for a hex commit and an `owner/name` whose name is not a
// dot segment; anything else carries path syntax that would point the link at
// another GitHub path while it displays as a commit.
export function linkable(sha: string, repository: string): boolean {
  return commitSha.test(sha) && repositoryName.test(repository) && !onlyDots.test(repository.split("/")[1] ?? "");
}

// Commit is a short SHA, a link to the commit on GitHub when the repository is
// known and both it and the SHA are well formed.
export function Commit({ sha, repository }: { sha: string; repository: string | undefined }) {
  const short = <code>{sha.slice(0, 7)}</code>;
  return repository !== undefined && linkable(sha, repository) ? <a href={`https://github.com/${repository}/commit/${sha}`}>{short}</a> : short;
}
