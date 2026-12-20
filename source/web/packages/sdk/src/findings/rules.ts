const advisory =
  /^(?:RUSTSEC-\d{4}-\d{4}|GHSA-[a-z0-9]{4}-[a-z0-9]{4}-[a-z0-9]{4})$/;

function advisoryUrl(rule: string): string | undefined {
  if (rule.startsWith("RUSTSEC-")) {
    return advisory.test(rule) ? `https://rustsec.org/advisories/${rule}.html` : undefined;
  }
  return advisory.test(rule) ? `https://github.com/advisories/${rule}` : undefined;
}

// byGate maps, per gate, a finding's `rule` to the page documenting it. Each
// builder validates the id against the shape its producer emits and answers
// undefined for anything else, so an odd id never becomes a malformed link.
// The rule id is the only input: nothing else a finding carries reaches a URL.
// Semgrep has no entry: its ruleset is configurable, so a rule id may name a local
// rule that no public page documents, and linking it would send an internal rule
// name to semgrep.dev.
const byGate: Readonly<Record<string, (rule: string) => string | undefined>> = {
  "cargo-audit": advisoryUrl,
  // cargo-deny's own codes (`vulnerability`, `unmaintained`, ...) name a kind of
  // claim, not a page; only an advisory id links.
  "cargo-deny": advisoryUrl,
  govulncheck: (rule) =>
    /^GO-\d{4}-\d{4,}$/.test(rule) ? `https://pkg.go.dev/vuln/${rule}` : undefined,
  // Only a `clippy::` lint is in the lint list; a rustc lint (`unused_variables`)
  // is not.
  "cargo clippy": (rule) =>
    /^clippy::[a-z][a-z0-9_]*$/.test(rule)
      ? `https://rust-lang.github.io/rust-clippy/master/index.html#${rule.slice("clippy::".length)}`
      : undefined,
  shellcheck: (rule) => (/^SC\d{4}$/.test(rule) ? `https://www.shellcheck.net/wiki/${rule}` : undefined),
  gosec: (rule) =>
    /^G\d{3}$/.test(rule) ? `https://securego.io/docs/rules/${rule.toLowerCase()}.html` : undefined,
  // A lint category is `lint/<group>/<camelCaseRule>`; its page is the kebab-case
  // rule name. `format`, `parse` and the like have no page.
  biome: (rule) => {
    const match = /^lint\/[a-z]+\/([a-z][A-Za-z0-9]*)$/.exec(rule);
    const name = match?.[1]?.replace(/[A-Z]/g, (c) => `-${c.toLowerCase()}`);
    return name === undefined ? undefined : `https://biomejs.dev/linter/rules/${name}/`;
  },
};

// ruleUrl answers the documentation URL of a finding's rule under its gate, or
// undefined when the gate has no rule pages (crap, mutation, patch, licence) or
// the id is not one the gate's producer emits; the caller then renders the text.
export function ruleUrl(gate: string, rule?: string): string | undefined {
  if (rule === undefined || rule === "" || !Object.hasOwn(byGate, gate)) {
    return undefined;
  }
  return byGate[gate]?.(rule);
}
