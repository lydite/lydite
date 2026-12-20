import { type FindingHistory, type FindingRow, ruleUrl } from "@lydite/sdk";
import { Badge, Button, Typography } from "@vipengele/react-ui";
import type { CSSProperties, ReactNode } from "react";
import { linkable, onlyDots } from "./Commit.tsx";
import { SeverityPill } from "./SeverityPill.tsx";

export type FindingPanelProps = {
  fingerprint: string;
  // row is the finding when this run or the snapshot holds it.
  row?: FindingRow | undefined;
  // source is where row came from; a snapshot row carries no message, detail or line.
  // absent is a base-snapshot row in a report whose run does not report it.
  source?: "run" | "snapshot" | "absent";
  // history is the fingerprint's history in the window, one entry per gate and component it appeared in.
  history?: readonly FindingHistory[];
  // unread names each source that could not be read, so a finding missing from
  // the rest may be in it.
  unread?: readonly string[];
  // repository ("owner/name") and head (a commit sha) locate the file; without both, a path is text.
  repository?: string | undefined;
  head?: string | undefined;
  onClose: () => void;
};

const mono: CSSProperties = { fontFamily: "var(--vpg-font-mono, monospace)" };
const box: CSSProperties = {
  display: "flex",
  flexDirection: "column",
  gap: "var(--vpg-space-3)",
  padding: "var(--vpg-space-4)",
  border: "1px solid var(--vpg-border)",
  borderRadius: "var(--vpg-radius-lg, 12px)",
};

// fileUrl is the file at the commit, on the line when there is a positive one. A
// line of 0 or none links the file: a line is never guessed. A repository or head
// of any other shape yields no link.
function fileUrl(repository: string | undefined, head: string | undefined, path: string, line: number | undefined): string | undefined {
  if (repository === undefined || head === undefined || !linkable(head, repository)) {
    return undefined;
  }
  const segments = path.split("/");
  if (segments.some((s) => s === "" || onlyDots.test(s))) {
    return undefined;
  }
  const file = segments.map(encodeURIComponent).join("/");
  return `https://github.com/${repository}/blob/${head}/${file}${line !== undefined && line > 0 ? `#L${line}` : ""}`;
}

function Path({ path, line, repository, head }: { path: string; line?: number | undefined; repository?: string | undefined; head?: string | undefined }) {
  const text = line === undefined ? path : `${path}:${line}`;
  const href = fileUrl(repository, head, path, line);
  return href === undefined ? (
    <span style={mono}>{text}</span>
  ) : (
    <a href={href} target="_blank" rel="noopener noreferrer" style={mono}>
      {text}
    </a>
  );
}

function Rule({ gate, rule }: { gate: string; rule: string }) {
  const href = ruleUrl(gate, rule);
  return href === undefined ? (
    <span style={mono}>{rule}</span>
  ) : (
    <a href={href} target="_blank" rel="noopener noreferrer" style={mono}>
      {rule}
    </a>
  );
}

function Field({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div style={{ display: "flex", gap: "var(--vpg-space-2)" }}>
      <Typography variant="caption" color="secondary">
        {label}
      </Typography>
      <Typography variant="body-md" as="span">
        {children}
      </Typography>
    </div>
  );
}

const shortSha = (sha: string) => sha.slice(0, 7);

function Transitions({ label, items }: { label: string; items: FindingHistory["appearances"] }) {
  if (items.length === 0) {
    return null;
  }
  return (
    <Field label={label}>
      {items.map((t) => `${shortSha(t.commit)} (${t.at})`).join(", ")}
    </Field>
  );
}

function History({ entries }: { entries: readonly FindingHistory[] }) {
  return (
    <section aria-label="History" style={{ display: "flex", flexDirection: "column", gap: "var(--vpg-space-2)" }}>
      <Typography variant="h3">History</Typography>
      {entries.map((h) => (
        <div key={`${h.gate}/${h.component ?? ""}`} style={{ display: "flex", flexDirection: "column", gap: "var(--vpg-space-1)" }}>
          <Transitions label="Appeared in" items={h.appearances} />
          <Transitions label="Resolved in" items={h.resolutions} />
          {h.open && h.openFor !== undefined ? <Field label="Open for">{`${h.openFor} ${h.openFor === 1 ? "record" : "records"}`}</Field> : null}
        </div>
      ))}
    </section>
  );
}

function Header({ title, onClose, children }: { title: string; onClose: () => void; children?: ReactNode }) {
  return (
    <div style={{ display: "flex", alignItems: "center", gap: "var(--vpg-space-2)" }}>
      <Typography variant="h3">{title}</Typography>
      {children}
      <Button variant="ghost" size="sm" aria-label="Close finding details" style={{ marginLeft: "auto" }} onClick={onClose}>
        Close
      </Button>
    </div>
  );
}

function Recorded({ fingerprint, history, repository, onClose }: { fingerprint: string; history: readonly FindingHistory[]; repository?: string | undefined; onClose: () => void }) {
  const [latest] = history;
  const resolved = history.every((h) => !h.open);
  return (
    <section aria-label="Finding details" style={box}>
      <Header title={resolved ? "Resolved finding" : "Open finding"} onClose={onClose}>
        {resolved ? <Badge variant="neutral">resolved</Badge> : null}
      </Header>
      <Typography variant="caption" color="secondary" style={mono}>
        {fingerprint}
      </Typography>
      {latest === undefined ? null : (
        <>
          <Field label="Path">
            {latest.path === undefined ? "not recorded in the history window" : <Path path={latest.path} repository={repository} head={latest.pathCommit} />}
          </Field>
          <Field label="Gate">{latest.gate}</Field>
          {latest.component === undefined ? null : <Field label="Component">{latest.component}</Field>}
          {latest.rule === undefined ? null : (
            <Field label="Rule">
              <Rule gate={latest.gate} rule={latest.rule} />
            </Field>
          )}
        </>
      )}
      <Typography variant="body-md" color="secondary">
        Its message and severity are not recorded in the history.
      </Typography>
      <History entries={history} />
    </section>
  );
}

// FindingPanel is one finding's details. A row shows lydite's fix, then the
// tool's own detail, then the rule's link, beside its severity, gate, component
// and first-seen. A fingerprint with no row but a history opens with the
// details its events carry, titled and badged resolved only when no bucket is
// still open; one found nowhere says so, unless a source could not be read, when
// it says the finding may be there instead. The widget reads nothing but its props.
export function FindingPanel({ fingerprint, row, source = "run", history = [], unread = [], repository, head, onClose }: FindingPanelProps) {
  if (row === undefined) {
    if (history.length === 0 && unread.length > 0) {
      return (
        <section aria-label="Finding details" style={box}>
          <Header title="Finding not located" onClose={onClose} />
          <Typography variant="body-md">
            This finding is not in the sources that could be read, and {unread.join(", ")} could not be read, so it may be there.
          </Typography>
          <Typography variant="caption" color="secondary" style={mono}>
            {fingerprint}
          </Typography>
        </section>
      );
    }
    if (history.length === 0) {
      return (
        <section aria-label="Finding details" style={box}>
          <Header title="Finding not found" onClose={onClose} />
          <Typography variant="body-md">This finding is in neither this run, the base branch's open findings nor the history window.</Typography>
          <Typography variant="caption" color="secondary" style={mono}>
            {fingerprint}
          </Typography>
        </section>
      );
    }
    return <Recorded fingerprint={fingerprint} history={history} repository={repository} onClose={onClose} />;
  }
  const absent = source === "absent";
  const earlier = history.filter((h) => h.resolutions.length > 0);
  const unrecorded = source !== "run" || (row.line === undefined && row.fix === undefined && row.detail === undefined && row.message === undefined);
  return (
    <section aria-label="Finding details" style={box}>
      <Header title={row.rule ?? row.message ?? row.path} onClose={onClose}>
        <SeverityPill severity={row.severity} />
        {row.word === undefined ? null : <Typography variant="caption">{row.word}</Typography>}
        {absent ? <Badge variant="neutral">not in this run</Badge> : null}
      </Header>
      {absent ? (
        <Typography variant="body-md">
          This run does not report this finding. It is open in the base branch's snapshot, so the change may have fixed it, or the gate that reports it did not run.
        </Typography>
      ) : null}
      {row.fix === undefined ? null : (
        <section aria-label="Fix">
          <Typography variant="h3">Fix</Typography>
          <Typography variant="body-md">{row.fix}</Typography>
        </section>
      )}
      {row.message === undefined ? null : <Typography variant="body-md">{row.message}</Typography>}
      {row.detail === undefined || row.detail.length === 0 ? null : (
        <pre aria-label="Tool detail" style={{ ...mono, margin: 0, whiteSpace: "pre-wrap" }}>
          {row.detail.join("\n")}
        </pre>
      )}
      {unrecorded ? <Typography variant="body-md" color="secondary">The tool's detail is not recorded for this finding.</Typography> : null}
      <Field label="Path">
        <Path path={row.path} line={row.line} repository={repository} head={head} />
      </Field>
      {row.rule === undefined ? null : (
        <Field label="Rule">
          <Rule gate={row.gate} rule={row.rule} />
        </Field>
      )}
      <Field label="Gate">{row.gate}</Field>
      {row.component === undefined ? null : <Field label="Component">{row.component}</Field>}
      <Field label="First seen">{row.firstSeen === "new" ? "new in this change" : row.firstSeen === "unknown" ? "unknown" : absent ? "open on base, not in this run" : "already open on base"}</Field>
      {history.some((h) => h.open && h.openFor !== undefined) || earlier.length > 0 ? <History entries={history} /> : null}
    </section>
  );
}
