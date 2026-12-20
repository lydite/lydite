import { type BaseComparison, coveredLines, crapAbove, type History, type Inline, type Select, testsFailed, testsPassed, type Tile, type Tiles, tiles, totalLines, type Trend, trend } from "@lydite/sdk";
import { Sparkline, StatTile } from "@vipengele/react-ui";
import { useLedger, useRun } from "../hooks.ts";
import { StatePanel } from "./States.tsx";

// percentOf is part as a percentage of whole, null when either is not measured
// or there is nothing to take a proportion of: an absent measurement is never
// zero.
export function percentOf(part: number | null, whole: number | null): number | null {
  return part === null || whole === null || whole === 0 ? null : (part / whole) * 100;
}

// sparkValues is the trend's point values with a null before each point that
// follows a gap slot, which is where Sparkline breaks its line. A history with
// missing records otherwise draws as one continuous line.
export function sparkValues({ points, slots }: Pick<Trend, "points" | "slots">): (number | null)[] {
  const breaks = new Set(slots.filter((s) => s.end > 0).map((s) => s.end));
  return points.flatMap((p, i) => (breaks.has(i) ? [null, p.value] : [p.value]));
}

const percent = (n: number | null) => (n === null ? null : `${n.toFixed(1)}%`);
const count = (n: number | null) => (n === null ? null : String(n));
const floor = (n: number | null) => (n === null ? null : `at least ${n}`);
const signed =(n: number | null) => (n === null ? null : n > 0 ? `+${n}` : String(n));

// allFindings is every open finding the point reports, across the root, every
// component and every gate, null when no scope ran a gate.
const allFindings: Select = (p) => {
  const counts = [...Object.values(p.root_findings ?? {}), ...Object.values(p.components ?? {}).flatMap((c) => Object.values(c.findings ?? {}))];
  return counts.length === 0 ? null : counts.reduce((a, b) => a + b, 0);
};

const coveragePercent: Select = (p) => percentOf(coveredLines(p), totalLines(p));

// Figure is one tile's text. change is the movement against the base, already
// formatted, and null when there is none to state; run and base are whether
// each side measured the figure, which says why a change is null.
type Figure = { label: string; value: string | null; change: string | null; run: number | null; base: number | null; spark: Select; extra?: string };

const shown = (source: Tiles["source"], t: Tile) => (source === "run" ? t.run : t.base);

function delta(a: number | null, b: number | null): number | null {
  return a === null || b === null ? null : a - b;
}

function figures(t: Tiles, gate: number | undefined): Figure[] {
  const side = (tile: Tile) => shown(t.source, tile);
  const coverage = percentOf(side(t.coveredLines), side(t.totalLines));
  const coverageRun = percentOf(t.coveredLines.run, t.totalLines.run);
  const coverageBase = percentOf(t.coveredLines.base, t.totalLines.base);
  const coverageChange = delta(coverageRun, coverageBase);
  const gateText = gate === undefined ? undefined : `gate ${gate}%`;
  // A scan with a crashed scanner reports a floor: a bare count, zero above
  // all, would read as a scan that ran clean.
  const findings = t.findingsComplete ? { value: count(side(t.findings)) } : { value: floor(side(t.findings)), extra: "a scanner crashed" };
  return [
    { label: "Coverage", value: percent(coverage), change: coverageChange === null ? null : `${signed(Number(coverageChange.toFixed(1)))} pp`, run: coverageRun, base: coverageBase, spark: coveragePercent, ...(gateText === undefined ? {} : { extra: gateText }) },
    { label: "Tests passed", value: count(side(t.testsPassed)), change: signed(t.testsPassed.change), run: t.testsPassed.run, base: t.testsPassed.base, spark: testsPassed, extra: `${count(side(t.testsFailed)) ?? "not measured"} failed` },
    { label: "Open findings", ...findings, change: signed(t.findings.change), run: t.findings.run, base: t.findings.base, spark: allFindings },
    { label: "CRAP above 30", value: count(side(t.crapAbove)), change: signed(t.crapAbove.change), run: t.crapAbove.run, base: t.crapAbove.base, spark: crapAbove },
  ];
}

// vsBase says how a tile stands against the base, or why it does not. A
// recorded comparison with no base record in hand is a record that could not be
// read or was not inlined, which is not the same as a base that lacks the figure.
function vsBase(t: Tiles, f: Figure, baseFound: boolean): string {
  if (t.source === "base") {
    return "the base's latest record";
  }
  if (t.comparison !== "recorded") {
    return "no base record";
  }
  if (!baseFound) {
    return "base record could not be read or was not inlined on this page";
  }
  return f.change === null ? missingSide(f) : `${f.change} vs base`;
}

// missingSide names the side that did not measure a figure with no change, the
// run first; a figure both sides measured has no change figure to state.
function missingSide(f: Figure): string {
  if (f.run === null) {
    return "not measured in this run";
  }
  return f.base === null ? "not measured on the base" : "no change figure";
}

function Tilesheet({ t, history, gate, baseFound }: { t: Tiles; history: History | undefined; gate: number | undefined; baseFound: boolean }) {
  return (
    <div style={{ display: "grid", gridTemplateColumns: "repeat(auto-fit, minmax(min(100%, 14rem), 1fr))", gap: "var(--vpg-space-3)" }}>
      {figures(t, gate).map((f) => (
        <StatTile
          key={f.label}
          label={f.label}
          value={f.value}
          placeholder="not measured"
          supporting={[f.extra, vsBase(t, f, baseFound)].filter(Boolean).join(" · ")}
          {...(history === undefined ? {} : { visual: <Sparkline values={sparkValues(trend(history, f.spark))} label={f.label} /> })}
        />
      ))}
    </div>
  );
}

export type OverviewTilesProps = {
  // comparison is the report's own state for the base; absent reads as no base record.
  comparison?: BaseComparison;
  // coverageGate is the coverage percentage the gate requires, named beside the figure when known.
  coverageGate?: number;
};

// OverviewTiles is the overview's four headline figures: coverage, tests,
// open findings and CRAP above the threshold. With a run each shows the run's
// value and its change against the base; a run with no base record shows its
// own values and says so; a report with no run shows the base's latest record
// and says that. A figure nothing measured shows "not measured", never zero.
export function OverviewTiles({ comparison, coverageGate }: OverviewTilesProps) {
  const run = useRun();
  const ledger = useLedger();
  if (run.status === "loading" || ledger.status === "loading") {
    return <StatePanel state="loading" title="Reading the run and the history…" />;
  }
  const history = ledger.status === "ready" ? ledger.data : undefined;
  const entries = history?.records.map((r) => r.record).reverse().filter((r) => r.kind === "entry");
  // A run is compared with the entry its comparison names, never the newest one,
  // which may postdate the merge-base; a named entry outside the window is no base.
  const base = run.status === "ready" && comparison?.state === "recorded" ? entries?.find((r) => r.commit === comparison.base_commit) : entries?.[0];
  if (run.status === "failed" && base === undefined) {
    return <StatePanel state="empty" title="No run and no base record to show" />;
  }
  const inline: Inline = { at: run.status === "ready" ? run.asOf : "", ...(run.status === "ready" ? { run: run.data } : {}), ...(comparison === undefined ? {} : { comparison }) };
  return <Tilesheet t={tiles(inline, base)} history={history} gate={coverageGate} baseFound={base !== undefined} />;
}
