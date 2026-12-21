import {
  type BaseComparison,
  componentCovered,
  componentCrapAbove,
  componentNames,
  componentTotal,
  componentTrend,
  crapView,
  defaultComponent,
  type History,
  type Inline,
  type Measurements,
  mutationView,
  type Record as LedgerRecord,
  type Run,
  tiles,
} from "@lydite/sdk";
import { Dropdown, Sparkline, StatTile, Typography } from "@vipengele/react-ui";
import { useCallback, useSyncExternalStore } from "react";
import { type Read, useRun } from "../hooks.ts";
import { CrapFunctions } from "./CrapFunctions.tsx";
import { MutantsByOutcome } from "./MutantsByOutcome.tsx";
import { percentOf, sparkValues } from "./OverviewTiles.tsx";
import { StatePanel } from "./States.tsx";
import { TrendChart } from "./TrendChart.tsx";

export type ComponentPanelProps = {
  // history is the base branch's ledger. It holds no records when the ledger is
  // empty or could not be read; the panel then shows only what the run names.
  history: History;
  // comparison is the report's own state for the base; absent reads as no base record.
  comparison?: BaseComparison;
};

const hashOf = () => window.location.hash;

function onHashChange(notify: () => void): () => void {
  window.addEventListener("hashchange", notify);
  return () => window.removeEventListener("hashchange", notify);
}

// chosenIn is the component the URL fragment's `c` parameter names
// (`#/components?c=<name>`), undefined when it names none.
function chosenIn(hash: string): string | undefined {
  const query = hash.split("?")[1];
  return query === undefined ? undefined : (new URLSearchParams(query).get("c") ?? undefined);
}

const percent = (n: number | null) => (n === null ? null : `${n.toFixed(1)}%`);
const count = (n: number | null) => (n === null ? null : String(n));
const signed = (n: number | null, unit = "") => (n === null ? "" : `${n > 0 ? "+" : ""}${n}${unit} vs base`);

// only is the measurements and record narrowed to one component, so the sdk's
// totals over every component are that component's own.
function only(name: string, run: Measurements | undefined, base: LedgerRecord | undefined) {
  const pick = <T,>(from: { [k: string]: T } | undefined): { [k: string]: T } | undefined =>
    from !== undefined && Object.hasOwn(from, name) ? { [name]: from[name] as T } : {};
  return {
    run: run === undefined ? undefined : { ...run, components: pick(run.components), tests: pick(run.tests) },
    base: base === undefined ? undefined : { ...base, components: pick(base.components) },
  };
}

function Figures({ name, history, comparison, run }: { name: string; run: Read<Run> } & ComponentPanelProps) {
  const measurements = run.status === "ready" ? run.data.measurements : undefined;
  const entries = history.records.map((r) => r.record).reverse().filter((r) => r.kind === "entry");
  const base = measurements !== undefined && comparison?.state === "recorded" ? entries.find((r) => r.commit === comparison.base_commit) : entries[0];
  const scoped = only(name, measurements, base);
  const inline: Inline = { at: run.status === "ready" ? run.asOf : "", ...(scoped.run === undefined ? {} : { run: { ...(run.status === "ready" ? run.data : {}), measurements: scoped.run } }), ...(comparison === undefined ? {} : { comparison }) };
  const t = tiles(inline, scoped.base);
  const shown = (tile: { run: number | null; base: number | null }) => (t.source === "run" ? tile.run : tile.base);
  const coverage = percentOf(shown(t.coveredLines), shown(t.totalLines));
  const coverageRun = percentOf(t.coveredLines.run, t.totalLines.run);
  const coverageBase = percentOf(t.coveredLines.base, t.totalLines.base);
  const coverageChange = coverageRun === null || coverageBase === null ? null : Number((coverageRun - coverageBase).toFixed(1));
  const skipped = t.source === "run" ? measurements?.tests?.[name]?.skipped : scoped.base?.components?.[name]?.tests?.skipped;
  const source = t.source === "run" ? "this run" : "the base's latest record";
  const spark = (label: string, select: Parameters<typeof componentTrend>[2]) => <Sparkline values={sparkValues(componentTrend(history, name, select))} label={label} />;
  const figures = [
    { label: "Coverage", value: percent(coverage), supporting: signed(coverageChange, " pp"), visual: spark("Coverage", (c) => percentOf(componentCovered(c), componentTotal(c))) },
    { label: "Tests passed", value: count(shown(t.testsPassed)), supporting: signed(t.testsPassed.change), visual: spark("Tests passed", (c) => (c.tests === undefined ? null : c.tests.total - c.tests.failed - c.tests.skipped)) },
    { label: "Tests failed", value: count(shown(t.testsFailed)), supporting: signed(t.testsFailed.change), visual: spark("Tests failed", (c) => c.tests?.failed ?? null) },
    { label: "Tests skipped", value: count(skipped ?? null), supporting: "", visual: spark("Tests skipped", (c) => c.tests?.skipped ?? null) },
    { label: "CRAP above 30", value: count(shown(t.crapAbove)), supporting: signed(t.crapAbove.change), visual: spark("CRAP above 30", componentCrapAbove) },
  ];
  return (
    <div role="group" aria-label={`${name} figures`} style={{ display: "grid", gridTemplateColumns: "repeat(auto-fit, minmax(min(100%, 12rem), 1fr))", gap: "var(--vpg-space-3)" }}>
      {figures.map((f) => (
        <StatTile key={f.label} label={f.label} value={f.value} placeholder="not measured" supporting={[source, f.supporting].filter(Boolean).join(" · ")} visual={f.visual} />
      ))}
    </div>
  );
}

function Section({ title, children }: { title: string; children: React.ReactNode }) {
  return (
    <section aria-label={title} style={{ display: "flex", flexDirection: "column", gap: "var(--vpg-space-3)" }}>
      <Typography variant="h4">{title}</Typography>
      {children}
    </section>
  );
}

// ComponentPanel is one component's figures: headline tiles, the coverage
// trend, mutants by outcome and the functions over the CRAP gate. The
// component is the URL fragment's `c` parameter, and the first component the
// history or the run names when the fragment names none that exists. The
// picker writes the choice back to the fragment, so a link or a reload keeps it.
// A history or a run that names no component is a panel saying so.
export function ComponentPanel({ history, comparison }: ComponentPanelProps) {
  const run = useRun();
  const measurements = run.status === "ready" ? run.data.measurements : undefined;
  const hash = useSyncExternalStore(onHashChange, hashOf, () => "");
  const pick = useCallback((name: string) => {
    window.location.hash = `/components?c=${encodeURIComponent(name)}`;
  }, []);
  if (run.status === "loading") {
    return <StatePanel state="loading" title="Reading the run…" />;
  }
  const names = componentNames(history, measurements);
  const chosen = chosenIn(hash);
  const name = chosen !== undefined && names.includes(chosen) ? chosen : defaultComponent(history, measurements);
  if (name === undefined) {
    return <StatePanel state="empty" title="No component is named by the history or this run" />;
  }
  const base = history.records.map((r) => r.record).reverse().find((r) => r.kind === "entry" && (comparison?.state !== "recorded" || r.commit === comparison.base_commit));
  const covered = componentTrend(history, name, (c) => percentOf(componentCovered(c), componentTotal(c)));
  return (
    <div style={{ display: "flex", flexDirection: "column", gap: "var(--vpg-space-5)" }}>
      <Dropdown aria-label="Component" value={{ value: name, label: name }} onChange={(picked) => picked !== null && picked !== undefined && pick(picked.value)}>
        {names.map((n) => (
          <Dropdown.Option key={n} value={n} label={n} />
        ))}
      </Dropdown>
      <Figures name={name} run={run} history={history} {...(comparison === undefined ? {} : { comparison })} />
      <Section title="Coverage">
        <TrendChart trend={covered} label={`Coverage: ${name}`} command="lydite test" formatValue={(v) => `${v.toFixed(1)}%`} />
      </Section>
      <Section title="Mutants by outcome">
        <MutantsByOutcome view={mutationView(history, name)} component={name} />
      </Section>
      <Section title="Functions over the CRAP gate">
        <CrapFunctions
          view={crapView(measurements, name, base)}
          recorded={<TrendChart trend={componentTrend(history, name, componentCrapAbove)} label={`Above the gate: ${name}`} command="lydite test" />}
        />
      </Section>
    </div>
  );
}
