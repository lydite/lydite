import { crapAbove, type History, killedMutants, openFindingsOf, type Select, scoredMutants, testsFailed, testsPassed, trend } from "@lydite/sdk";
import { Typography } from "@vipengele/react-ui";
import { LedgerState } from "./States.tsx";
import { percentOf } from "./OverviewTiles.tsx";
import { TrendChart } from "./TrendChart.tsx";

type ChartSpec = { id: string; title: string; command: string; select: Select; gate?: number; formatValue?: (value: number) => string };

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

const killRate: Select = (p) => percentOf(killedMutants(p), scoredMutants(p));

// charts lists what the history supports: coverage per component, tests, open
// findings per gate that ran, CRAP and mutation kill rate.
function charts(h: History, coverageGate: number | undefined): ChartSpec[] {
  const components = namesIn(h, (r) => Object.keys(r.components ?? {}));
  const gates = namesIn(h, (r) => [...Object.keys(r.root_findings ?? {}), ...Object.values(r.components ?? {}).flatMap((c) => Object.keys(c.findings ?? {}))]);
  return [
    ...components.map((name) => ({ id: `coverage-${name}`, title: `Coverage: ${name}`, command: "lydite test", select: coverageOf(name), formatValue: asPercent, ...(coverageGate === undefined ? {} : { gate: coverageGate }) })),
    { id: "tests-passed", title: "Tests passed", command: "lydite test", select: testsPassed },
    { id: "tests-failed", title: "Tests failed", command: "lydite test", select: testsFailed },
    ...gates.map((gate) => ({ id: `findings-${gate}`, title: `Open findings: ${gate}`, command: "lydite scan", select: openFindingsOf(gate) })),
    { id: "crap", title: "Functions above the CRAP threshold", command: "lydite test", select: crapAbove },
    { id: "mutation", title: "Mutation kill rate", command: "lydite mutation", select: killRate, formatValue: asPercent },
  ];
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
  // coverageGate is the coverage percentage the gate requires, drawn as a reference line.
  coverageGate?: number;
};

// OverviewCharts draws the base branch's history as trend charts, each over
// its own metric. A metric no entry measured is its gate did-not-run state, not
// an empty chart. The base's loading, failure and empty states are LedgerState's.
export function OverviewCharts({ coverageGate }: OverviewChartsProps) {
  return (
    <LedgerState>
      {(h) => (
        <>
          <SkippedNote skipped={h.skipped} />
          <div style={{ display: "grid", gridTemplateColumns: "repeat(auto-fit, minmax(22rem, 1fr))", gap: "var(--vpg-space-4)" }}>
            {charts(h, coverageGate).map(({ id, title, command, select, gate, formatValue }) => (
              <section key={id} aria-label={title} data-chart={id}>
                <Typography variant="h4">{title}</Typography>
                <TrendChart trend={trend(h, select)} label={title} command={command} {...(gate === undefined ? {} : { gate })} {...(formatValue === undefined ? {} : { formatValue })} />
              </section>
            ))}
          </div>
        </>
      )}
    </LedgerState>
  );
}
