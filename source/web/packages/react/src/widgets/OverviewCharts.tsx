import { crapAbove, type History, killedMutants, openFindingsOf, type Select, scoredMutants, series, testsFailed, testsPassed, trend } from "@lydite/sdk";
import { Typography } from "@vipengele/react-ui";
import { percentOf } from "./OverviewTiles.tsx";
import { TrendChart } from "./TrendChart.tsx";

// measured reads the measurement select's value is computed from: non-null
// wherever the command recorded it, including a zero whole that leaves select
// null. Without it, select itself is the measurement.
type ChartSpec = { id: string; title: string; command: string; select: Select; measured?: Select; gate?: number; formatValue?: (value: number) => string };

const asPercent = (value: number) => `${value.toFixed(1)}%`;

// namesIn is every key kept(record) names across the history, sorted.
function namesIn(h: History, keys: (r: History["records"][number]["record"]) => string[]): string[] {
  return [...new Set(h.records.flatMap(({ record }) => keys(record)))].sort();
}

const coverageOf =
  (name: string): Select =>
  (p) => {
    const lines = p.components?.[name]?.coverage;
    return lines === undefined ? null : percentOf(lines.covered, lines.total);
  };

const linesOf =
  (name: string): Select =>
  (p) =>
    p.components?.[name]?.coverage?.total ?? null;

const killRate: Select = (p) => percentOf(killedMutants(p), scoredMutants(p));

// charts lists what the history supports: coverage per component, tests, open
// findings per gate that ran, CRAP and mutation kill rate.
function charts(h: History, coverageGate: number | undefined): ChartSpec[] {
  const components = namesIn(h, (r) => Object.keys(r.components ?? {}));
  const gates = namesIn(h, (r) => [...Object.keys(r.root_findings ?? {}), ...Object.values(r.components ?? {}).flatMap((c) => Object.keys(c.findings ?? {}))]);
  return [
    ...components.map((name) => ({ id: `coverage-${name}`, title: `Coverage: ${name}`, command: "lydite test", select: coverageOf(name), measured: linesOf(name), formatValue: asPercent, ...(coverageGate === undefined ? {} : { gate: coverageGate }) })),
    { id: "tests-passed", title: "Tests passed", command: "lydite test", select: testsPassed },
    { id: "tests-failed", title: "Tests failed", command: "lydite test", select: testsFailed },
    ...gates.map((gate) => ({ id: `findings-${gate}`, title: `Open findings: ${gate}`, command: "lydite scan", select: openFindingsOf(gate) })),
    { id: "crap", title: "Functions above the CRAP threshold", command: "lydite test", select: crapAbove },
    { id: "mutation", title: "Mutation kill rate", command: "lydite mutation", select: killRate, measured: scoredMutants, formatValue: asPercent },
  ];
}

// wasMeasured is whether the metric was recorded anywhere: a plotted value
// says so, and otherwise the measured select is read over the raw series, which
// builds no slots or markers.
function wasMeasured(h: History, t: ReturnType<typeof trend>, select: Select, measured: Select | undefined): boolean {
  if (t.points.some((p) => p.value !== null)) {
    return true;
  }
  return measured !== undefined && measured !== select && series(h).some((p) => measured(p) !== null);
}

// SkippedNote says when ledger lines would not parse, so a history drawn from
// the rest is never read as the whole of it.
function SkippedNote({ skipped }: { skipped: number }) {
  if (skipped === 0) {
    return null;
  }
  return (
    <div role="note" data-state="skipped">
      <Typography variant="body-md" color="secondary">
        {skipped} ledger {skipped === 1 ? "line" : "lines"} would not parse and {skipped === 1 ? "is" : "are"} left out of these charts.
      </Typography>
    </div>
  );
}

export type OverviewChartsProps = {
  // history is the base branch's ledger, read and gated by the caller's LedgerState.
  history: History;
  // coverageGate is the coverage percentage the gate requires, drawn as a reference line.
  coverageGate?: number;
};

// OverviewCharts draws a history as trend charts, each over its own metric. A
// metric no entry measured is its gate did-not-run state, not an empty chart,
// and a rate measured with nothing to take a proportion of is a no-rate panel.
// The ledger's loading, failure and empty states are the caller's LedgerState.
export function OverviewCharts({ history: h, coverageGate }: OverviewChartsProps) {
  return (
    <>
      <SkippedNote skipped={h.skipped} />
      <div style={{ display: "grid", gridTemplateColumns: "repeat(auto-fit, minmax(min(100%, 22rem), 1fr))", gap: "var(--vpg-space-4)" }}>
        {charts(h, coverageGate).map(({ id, title, command, select, measured, gate, formatValue }) => {
          const t = trend(h, select);
          return (
            <section key={id} aria-label={title} data-chart={id}>
              <Typography variant="h4">{title}</Typography>
              <TrendChart trend={t} label={title} command={command} measured={wasMeasured(h, t, select, measured)} {...(gate === undefined ? {} : { gate })} {...(formatValue === undefined ? {} : { formatValue })} />
            </section>
          );
        })}
      </div>
    </>
  );
}
