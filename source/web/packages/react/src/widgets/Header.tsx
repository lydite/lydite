import { Typography } from "@vipengele/react-ui";
import { useBranch, useRun } from "../hooks.ts";

const short = (commit: string) => commit.slice(0, 7);

// Header names the product, the base branch the run is compared against and,
// once the run reads, its commit. A run that cannot be read leaves the commit
// out rather than failing the header.
export function Header() {
  const branch = useBranch();
  const run = useRun();
  const commit = run.status === "ready" ? run.data.commit : undefined;
  return (
    <header
      style={{
        display: "flex",
        alignItems: "baseline",
        flexWrap: "wrap",
        gap: "var(--vpg-space-3)",
        padding: "var(--vpg-space-4) var(--vpg-space-8)",
        borderBottom: "1px solid var(--vpg-border)",
      }}
    >
      <Typography as="h1" variant="h3">
        lydite
      </Typography>
      {commit !== undefined && (
        <code aria-label="commit" title={commit}>
          @ {short(commit)}
        </code>
      )}
      <span
        style={{ border: "1px solid var(--vpg-border-strong)", borderRadius: "999px", padding: "0 var(--vpg-space-3)" }}
        aria-label="base branch"
      >
        <Typography variant="body-sm" color="secondary">
          vs {branch}
        </Typography>
      </span>
    </header>
  );
}
