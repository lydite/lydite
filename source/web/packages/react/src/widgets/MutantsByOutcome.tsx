import type { MutationView } from "@lydite/sdk";
import { StackedBarChart } from "@vipengele/react-charts";
import { Typography } from "@vipengele/react-ui";
import { StatePanel } from "./States.tsx";

export type MutantsByOutcomeProps = {
  view: MutationView;
  // component names the component in the empty state.
  component: string;
};

const outcomes = [
  { key: "killed", label: "Killed", color: "success" },
  { key: "timed_out", label: "Timed out", color: "chart-2" },
  { key: "out_of_memory", label: "Out of memory", color: "chart-4" },
  { key: "survived", label: "Survived", color: "danger" },
  { key: "unviable", label: "Unviable", color: "neutral" },
  { key: "acknowledged", label: "Acknowledged", color: "info" },
] as const;

// MutantsByOutcome stacks each recorded run's mutant outcomes for one
// component, one bar per run. A bar's x is the run's record position, labelled
// with its short commit. A run that recorded no mutation figure has no bar, and
// a component with none at all renders a panel saying so, never zeros.
export function MutantsByOutcome({ view, component }: MutantsByOutcomeProps) {
  if (view.state === "none") {
    return <StatePanel state="no-mutation" title={`No mutation figures recorded for ${component}`} />;
  }
  const byX = new Map(view.bars.map((b) => [b.x, b]));
  return (
    <StackedBarChart
      data={view.bars.map((b) => ({ x: b.x, ...b.counts }))}
      xKey="x"
      series={outcomes}
      formatX={(x) => byX.get(x)?.commit.slice(0, 7) ?? String(x)}
      renderTooltipDetail={({ x }) => {
        const bar = byX.get(x);
        return bar === undefined ? null : (
          <div data-testid="mutants-detail">
            <Typography variant="body-sm" color="secondary">
              <code>{bar.commit.slice(0, 7)}</code> · {bar.date}
            </Typography>
          </div>
        );
      }}
    />
  );
}
