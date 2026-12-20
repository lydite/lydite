// The five levels a finding's severity is ranked on, most severe first.
export const severities = ["critical", "high", "medium", "low", "info"] as const;

export type Severity = (typeof severities)[number];

// Rating is a finding's severity on lydite's own scale. `unrated` is a finding
// whose tool states no severity, or states one this table does not know; word
// then holds the tool's own word, when it gave one, so a reader can still see it.
export interface Rating {
  severity: Severity | "unrated";
  word?: string;
}

// byGate maps, per gate, the lowercase word its producer carries in a finding's
// `severity` to a level. A gate with no severity of its own (gitleaks, licence,
// crap, mutation, patch) has no entry, as do the words a tool uses for a kind of
// claim rather than a grade: govulncheck's and cargo-audit's `vulnerability`.
const byGate: Readonly<Record<string, Readonly<Record<string, Severity>>>> = {
  gosec: { high: "high", medium: "medium", low: "low" },
  semgrep: { error: "high", warning: "medium", info: "info" },
  shellcheck: { error: "high", warning: "medium", info: "low", style: "info" },
  biome: { fatal: "critical", error: "high", warning: "medium", information: "info", hint: "info" },
  "cargo clippy": { error: "high", warning: "medium", note: "info", help: "info" },
  "cargo-deny": { error: "high", warning: "medium", note: "info", help: "info" },
  "cargo-audit": { unsound: "medium", unmaintained: "low", yanked: "low", notice: "info" },
};

// rate answers the rating of a finding's severity word under its gate.
export function rate(gate: string, word?: string): Rating {
  if (word === undefined || word === "") {
    return { severity: "unrated" };
  }
  const table = Object.hasOwn(byGate, gate) ? byGate[gate] : undefined;
  const severity = table !== undefined && Object.hasOwn(table, word) ? table[word] : undefined;
  return severity === undefined ? { severity: "unrated", word } : { severity, word };
}
