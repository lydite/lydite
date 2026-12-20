import type { Trend, TrendPoint } from "@lydite/sdk";
import { LineChart } from "@vipengele/react-charts";
import { Typography } from "@vipengele/react-ui";
import { GateDidNotRun } from "./States.tsx";

export type TrendChartProps = {
  trend: Trend;
  // label names the metric: the series in the legend and the tooltip.
  label: string;
  // command is the command whose gate produces the metric, named when the gate did not run.
  command: string;
  // gate is the threshold drawn as a reference line, absent when the metric has none.
  gate?: number;
  formatValue?: (value: number) => string;
};

const key = "value";

// TrendChart draws one metric's trend as a line. A missing measurement is a gap
// in the line, never a zero, and the line never joins across one. A trend in
// which no point measured the metric renders GateDidNotRun: an empty chart
// would read as a pass.
export function TrendChart({ trend, label, command, gate, formatValue }: TrendChartProps) {
  if (trend.points.every((p) => p.value === null)) {
    return <GateDidNotRun command={command} />;
  }
  const byX = new Map<number, TrendPoint>(trend.points.map((p) => [p.x, p]));
  return (
    <LineChart
      data={trend.points.map((p) => ({ x: p.x, [key]: p.value }))}
      xKey="x"
      series={[{ key, label }]}
      connectGaps={false}
      gaps={trend.slots}
      markers={trend.markers}
      {...(gate === undefined ? {} : { referenceLines: [{ y: gate, label: "gate" }] })}
      {...(formatValue === undefined ? {} : { formatY: formatValue })}
      renderTooltipDetail={({ x }) => {
        const p = byX.get(x);
        return p === undefined ? null : <PointDetail point={p} />;
      }}
    />
  );
}

function PointDetail({ point }: { point: TrendPoint }) {
  return (
    <div data-testid="trend-detail">
      <Typography variant="body-sm" color="secondary">
        <code>{point.commit.slice(0, 7)}</code> · {point.date}
        {point.ruleset === undefined ? "" : ` · ruleset ${point.ruleset}`}
      </Typography>
    </div>
  );
}
