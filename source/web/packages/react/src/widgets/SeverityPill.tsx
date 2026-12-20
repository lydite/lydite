import type { Severity } from "@lydite/sdk";
import { Badge, type BadgeProps } from "@vipengele/react-ui";

type Level = Severity | "unrated";

// style separates the levels by variant and emphasis; the label always names the
// level, so colour is never what tells them apart.
const style: Record<Level, Pick<BadgeProps, "variant" | "emphasis">> = {
  critical: { variant: "danger", emphasis: "solid" },
  high: { variant: "danger", emphasis: "subtle" },
  medium: { variant: "accent", emphasis: "solid" },
  low: { variant: "accent", emphasis: "subtle" },
  info: { variant: "neutral", emphasis: "subtle" },
  unrated: { variant: "neutral", emphasis: "subtle" },
};

export type SeverityPillProps = {
  severity: Level;
  // word is the tool's own severity word; an unrated finding shows it beside the level.
  word?: string;
};

// SeverityPill is a finding's severity as a badge labelled with the level's
// name. An unrated finding shows the tool's own word when it gave one.
export function SeverityPill({ severity, word }: SeverityPillProps) {
  return (
    <Badge {...style[severity]} data-severity={severity}>
      {severity === "unrated" && word !== undefined && word !== "" ? `unrated (${word})` : severity}
    </Badge>
  );
}
