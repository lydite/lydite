import type { Identity } from "../generated/types.ts";
import type { Run } from "../source/types.ts";
import { orderRecords, type Recorded } from "./index.ts";

// Parity is how a run's ruleset identity stands against the one a history last
// recorded. Two numbers are comparable only when the same rules produced them,
// so a widget reads this before it sets a run's figures beside recorded ones.
export type Parity =
  // matches: the run and the latest recorded identity name the same version
  // and the same hash.
  | { kind: "matches" }
  // drifts: both carry an identity and they differ in version, hash or both.
  | { kind: "drifts"; local: Identity; recorded: Identity }
  // no-record: there is nothing to compare — the run carries no identity, or
  // no record in the history carries one.
  | { kind: "no-record" };

// runIdentity is the ruleset identity every report the run holds carries: each
// of its documents, its measurements and its mutants, whichever are present.
// When any present one carries none, or any two differ in version or hash, the
// run has none, and a run holding no report has none either: an identity is
// never guessed from part of a run.
export function runIdentity(run: Run): Identity | undefined {
  const carriers = [...(run.documents ?? []), ...(run.measurements ? [run.measurements] : []), ...(run.mutants ? [run.mutants] : [])];
  let identity: Identity | undefined;
  for (const { ruleset } of carriers) {
    if (ruleset === undefined) {
      return undefined;
    }
    if (identity !== undefined && !sameIdentity(identity, ruleset)) {
      return undefined;
    }
    identity = ruleset;
  }
  return identity;
}

// parity compares identity with the identity of the latest record in history
// that carries one, latest as orderRecords orders them: by instant, then by
// commit. A gap carries no identity, so it is never the record compared
// against. history is not reordered in place.
export function parity(identity: Identity | undefined, history: readonly Recorded[]): Parity {
  if (identity === undefined) {
    return { kind: "no-record" };
  }
  const ordered = [...history];
  orderRecords(ordered);
  for (let i = ordered.length - 1; i >= 0; i--) {
    const { record } = ordered[i] as Recorded;
    if (record.kind === "gap" || record.ruleset === undefined) {
      continue;
    }
    return sameIdentity(identity, record.ruleset) ? { kind: "matches" } : { kind: "drifts", local: identity, recorded: record.ruleset };
  }
  return { kind: "no-record" };
}

function sameIdentity(a: Identity, b: Identity): boolean {
  return a.version === b.version && a.hash === b.hash;
}
