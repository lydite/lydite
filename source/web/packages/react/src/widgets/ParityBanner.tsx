import type { Identity } from "@lydite/sdk";
import { Typography } from "@vipengele/react-ui";
import type { CSSProperties, ReactNode } from "react";
import { useParity } from "../hooks.ts";

const frame = (accent: string): CSSProperties => ({
  display: "flex",
  alignItems: "baseline",
  flexWrap: "wrap",
  gap: "var(--vpg-space-2)",
  padding: "var(--vpg-space-3) var(--vpg-space-4)",
  border: `1px solid ${accent}`,
  borderRadius: "var(--vpg-radius-lg, 12px)",
  background: "var(--vpg-surface-raised)",
});

const id = ({ version, hash }: Identity) => (
  <>
    ruleset <code>{hash}</code> · lydite <code>{version}</code>
  </>
);

function Banner({ accent, glyph, children, ...rest }: { accent: string; glyph: string; children: ReactNode; "data-parity": string }) {
  return (
    <div role="status" style={frame(accent)} {...rest}>
      <span aria-hidden="true" style={{ color: accent }}>
        {glyph}
      </span>
      <Typography variant="body-md">{children}</Typography>
    </div>
  );
}

// ParityBanner says whether the run's ruleset is the one the base branch's
// history last recorded with a ruleset identity, so a reader knows whether the run's figures are
// comparable with it. The comparison is useParity's; the banner only words it.
export function ParityBanner() {
  const parity = useParity();
  if (parity.status === "loading") {
    return (
      <Banner accent="var(--vpg-border)" glyph="…" data-parity="loading">
        Comparing the run's ruleset with CI's record…
      </Banner>
    );
  }
  const { data } = parity;
  switch (data.kind) {
    case "matches":
      return (
        <Banner accent="var(--vpg-status-pass)" glyph="✓" data-parity="matches">
          <strong>Local matches CI</strong> — same ruleset as the latest CI record that names one
        </Banner>
      );
    case "drifts":
      return (
        <Banner accent="var(--vpg-status-med)" glyph="!" data-parity="drifts">
          <strong>Local differs from CI</strong> — local {id(data.local)}; CI recorded {id(data.recorded)}. Figures from different rulesets are not comparable: update lydite, or re-run with CI's ruleset.
        </Banner>
      );
    case "no-record":
      return (
        <Banner accent="var(--vpg-border)" glyph="→" data-parity="no-record">
          <strong>Cannot compare with CI</strong> — no ruleset identity could be compared: the run or the base branch's history could not be read, or one of them carries none.
        </Banner>
      );
  }
}
