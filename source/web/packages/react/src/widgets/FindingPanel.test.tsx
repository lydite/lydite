import type { FindingHistory, FindingRow } from "@lydite/sdk";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { FindingPanel, type FindingPanelProps } from "./FindingPanel.tsx";

afterEach(cleanup);

const sha = "0123456789abcdef0123456789abcdef01234567";
const row = (extra: Partial<FindingRow> = {}): FindingRow => ({ fingerprint: "f1", gate: "gosec", path: "app/[slug]/a b.go", severity: "high", firstSeen: "new", ...extra });
const hist = (extra: Partial<FindingHistory> = {}): FindingHistory => ({
  fingerprint: "f1",
  gate: "gosec",
  path: "a.go",
  open: false,
  appearances: [{ commit: "aaaaaaa1111", at: "t1" }],
  resolutions: [{ commit: "bbbbbbb2222", at: "t2" }],
  ...extra,
});
const show = (props: Partial<FindingPanelProps> = {}) => {
  const onClose = vi.fn();
  render(<FindingPanel fingerprint="f1" onClose={onClose} {...props} />);
  return { onClose };
};
const pathLink = () => screen.queryByRole("link", { name: /a b\.go/ });

describe("FindingPanel", () => {
  it("shows the fix, then the tool's detail, then the rule link", () => {
    show({ row: row({ rule: "G101", fix: "rotate it", detail: ["tool says"], line: 3 }) });
    const text = document.body.textContent ?? "";
    expect(text.indexOf("rotate it")).toBeLessThan(text.indexOf("tool says"));
    expect(text.indexOf("tool says")).toBeLessThan(text.lastIndexOf("G101"));
    const rule = screen.getByRole("link", { name: "G101" });
    expect(rule.getAttribute("target")).toBe("_blank");
    expect(rule.getAttribute("rel")).toBe("noopener noreferrer");
  });

  it("links the line when positive, the file at line 0 or none, and text without repository and head", () => {
    const base = "https://github.com/o/r/blob/" + sha + "/app/%5Bslug%5D/a%20b.go";
    const { unmount } = render(<FindingPanel fingerprint="f1" row={row({ line: 7 })} repository="o/r" head={sha} onClose={() => {}} />);
    expect(pathLink()?.getAttribute("href")).toBe(`${base}#L7`);
    expect(pathLink()?.getAttribute("rel")).toBe("noopener noreferrer");
    unmount();
    const zero = render(<FindingPanel fingerprint="f1" row={row({ line: 0 })} repository="o/r" head={sha} onClose={() => {}} />);
    expect(pathLink()?.getAttribute("href")).toBe(base);
    zero.unmount();
    show({ row: row({ line: 7 }), repository: "o/r" });
    expect(pathLink()).toBeNull();
    expect(screen.getByText("app/[slug]/a b.go:7")).toBeTruthy();
  });

  it("renders no link for an unsafe repository or head", () => {
    const a = render(<FindingPanel fingerprint="f1" row={row()} repository="o/r/../x" head={sha} onClose={() => {}} />);
    expect(pathLink()).toBeNull();
    a.unmount();
    show({ row: row(), repository: "o/r", head: "main" });
    expect(pathLink()).toBeNull();
  });

  it("renders no link for a dot-segment repository or a path with an empty or dot segment", () => {
    for (const repository of ["o/..", "../.."]) {
      const r = render(<FindingPanel fingerprint="f1" row={row({ path: "a/f.go", line: 2 })} repository={repository} head={sha} onClose={() => {}} />);
      expect(screen.queryByRole("link", { name: /f\.go/ })).toBeNull();
      expect(screen.getByText("a/f.go:2")).toBeTruthy();
      r.unmount();
    }
    for (const path of ["../x/f", "a//b"]) {
      const r = render(<FindingPanel fingerprint="f1" row={row({ path, line: 2 })} repository="o/r" head={sha} onClose={() => {}} />);
      expect(screen.queryByRole("link", { name: new RegExp(path.replace(/\./g, "\\.")) })).toBeNull();
      expect(screen.getByText(`${path}:2`)).toBeTruthy();
      r.unmount();
    }
  });

  it("opens a fingerprint with only history as resolved with its details", () => {
    show({ history: [hist({ rule: "G101", component: "cli" })] });
    expect(screen.getByText("resolved")).toBeTruthy();
    expect(screen.getByText("cli")).toBeTruthy();
    expect(screen.getByText(/bbbbbbb \(t2\)/)).toBeTruthy();
    expect(screen.getByText(/message and severity are not recorded/)).toBeTruthy();
  });

  it("links a history-only path at its appearance's commit, not the report's head", () => {
    show({ history: [hist({ path: "a b.go", pathCommit: sha })], repository: "o/r", head: "f".repeat(40) });
    expect(pathLink()?.getAttribute("href")).toBe(`https://github.com/o/r/blob/${sha}/a%20b.go`);
  });

  it("renders a history-only path as text when no appearance supplied a commit", () => {
    show({ history: [hist({ path: "a b.go" })], repository: "o/r", head: sha });
    expect(pathLink()).toBeNull();
    expect(screen.getByText("a b.go")).toBeTruthy();
  });

  it("says the path is not recorded when the window holds no appearance", () => {
    const { path: _p, ...bare } = hist();
    show({ history: [bare as FindingHistory] });
    expect(screen.getByText("not recorded in the history window")).toBeTruthy();
  });

  it("does not label a fingerprint with a still-open history bucket resolved", () => {
    show({ history: [hist({ open: true, openFor: 3 })] });
    expect(screen.queryByText("resolved")).toBeNull();
    expect(screen.queryByText("Resolved finding")).toBeNull();
    expect(screen.getByText("Open finding")).toBeTruthy();
    expect(screen.getByText("3 records")).toBeTruthy();
  });

  it("says a fingerprint found nowhere is found nowhere", () => {
    show();
    expect(screen.getByText("Finding not found")).toBeTruthy();
  });

  it("says a fingerprint missing from the sources read may be in one that could not be read", () => {
    show({ unread: ["this run", "the history"] });
    expect(screen.getByText("Finding not located")).toBeTruthy();
    expect(screen.queryByText("Finding not found")).toBeNull();
    expect(document.body.textContent).toContain("not in the sources that could be read, and this run, the history could not be read, so it may be there");
    expect(document.body.textContent).not.toContain("in neither");
  });

  it("reads first seen unknown as unknown", () => {
    show({ row: row({ firstSeen: "unknown" }) });
    expect(screen.getByText("unknown")).toBeTruthy();
  });

  it("says the tool's detail is not recorded for a snapshot row", () => {
    show({ row: row(), source: "snapshot" });
    expect(screen.getByText(/detail is not recorded/)).toBeTruthy();
  });

  it("says a finding the run does not report is absent from it and links the given commit", () => {
    show({ row: row({ firstSeen: "open" as FindingRow["firstSeen"] }), source: "absent", repository: "o/r", head: sha });
    expect(screen.getByText("not in this run")).toBeTruthy();
    expect(screen.getByText(/This run does not report this finding/)).toBeTruthy();
    expect(screen.getByText("open on base, not in this run")).toBeTruthy();
    expect(screen.getByText(/detail is not recorded/)).toBeTruthy();
    expect(pathLink()?.getAttribute("href")).toContain(`blob/${sha}/`);
  });

  it("shows the earlier resolution of a reappeared finding and how long it has been open", () => {
    show({ row: row({ line: 1, fix: "x" }), history: [hist({ open: true, openFor: 2, appearances: [{ commit: "aaaaaaa1111", at: "t1" }, { commit: "ccccccc3333", at: "t3" }] })] });
    expect(screen.getByText(/bbbbbbb \(t2\)/)).toBeTruthy();
    expect(screen.getByText("2 records")).toBeTruthy();
  });

  it("says the tool's detail is not recorded only for a run row carrying none of line, fix, detail and message", () => {
    for (const extra of [{ line: 3 }, { fix: "x" }, { detail: ["d"] }, { message: "m" }]) {
      const r = render(<FindingPanel fingerprint="f1" row={row(extra)} onClose={() => {}} />);
      expect(screen.queryByText(/detail is not recorded/)).toBeNull();
      r.unmount();
    }
    show({ row: row() });
    expect(screen.getByText(/detail is not recorded/)).toBeTruthy();
  });

  it("shows a row's history only for a bucket open for a counted span or one resolved before", () => {
    const historyOf = (history: FindingHistory[]) => {
      const r = render(<FindingPanel fingerprint="f1" row={row({ line: 1 })} history={history} onClose={() => {}} />);
      const shown = screen.queryByRole("region", { name: "History" })?.textContent ?? null;
      r.unmount();
      return shown;
    };
    expect(historyOf([])).toBeNull();
    expect(historyOf([hist({ open: true, resolutions: [] })])).toBeNull();
    expect(historyOf([hist({ open: true, openFor: 2, resolutions: [] })])).toContain("2 records");
    expect(historyOf([hist()])).toContain("bbbbbbb (t2)");
  });

  it("reports close", () => {
    const { onClose } = show({ row: row({ line: 1 }) });
    fireEvent.click(screen.getByRole("button", { name: "Close finding details" }));
    expect(onClose).toHaveBeenCalledOnce();
  });
});
