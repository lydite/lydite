import { history, type Record as LedgerRecord } from "@lydite/sdk";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { WhatChanged } from "./WhatChanged.tsx";

afterEach(cleanup);

const items = () => within(screen.getByRole("list", { name: "What changed" })).getAllByRole("listitem");

const sha = "abcdef0".padEnd(16, "0");
const entry = (extra: Partial<LedgerRecord>): LedgerRecord => ({ kind: "entry", at: "2026-01-01T00:00:00Z", commit: sha, branch: "main", ...extra });
const gap: LedgerRecord = { kind: "gap", at: "2026-01-02T00:00:00Z", commit: "deadbeefcafe0000", branch: "main", gap: { missing: 3, reason: "force-push" } };
const show = (records: LedgerRecord[], repository?: string, gaps?: boolean) =>
  render(<WhatChanged history={history([{ values: records, skipped: 0 }], "main")} {...(repository === undefined ? {} : { repository })} {...(gaps === undefined ? {} : { gaps })} />);

describe("WhatChanged", () => {
  it("lists findings movement and a gap, linking commits to GitHub when the repository is known", async () => {
    show([entry({ finding_events: [{ transition: "appeared", fingerprint: "f", gate: "gosec", path: "a" }, { transition: "resolved", fingerprint: "g", gate: "gosec", path: "b" }] }), gap], "lydite/lydite");
    const found = await waitFor(() => {
      const list = items();
      expect(list.length).toBe(2);
      return list;
    });
    expect(found[0]?.textContent).toContain("1 finding appeared, 1 resolved");
    expect(found[0]?.querySelector("a")?.getAttribute("href")).toBe(`https://github.com/lydite/lydite/commit/${sha}`);
    expect(found[1]?.textContent).toContain("3 commits missing: force-push");
  });

  it("shows a short SHA as text without a repository", async () => {
    show([entry({ finding_events: [{ transition: "appeared", fingerprint: "f", gate: "gosec", path: "a" }] })]);
    await waitFor(() => expect(items()[0]?.textContent).toContain("abcdef0"));
    expect(items()[0]?.querySelector("a")).toBeNull();
  });

  const findings = [{ transition: "appeared" as const, fingerprint: "f", gate: "gosec", path: "a" }];

  it("renders no link for a commit carrying path syntax", async () => {
    show([entry({ commit: "abc/../../x", finding_events: findings })], "lydite/lydite");
    await waitFor(() => expect(items()[0]?.textContent).toContain("abc/../"));
    expect(items()[0]?.querySelector("a")).toBeNull();
  });

  it.each(["o/r/../../x", "o/..", "o/r?x", "o/r#x"])("renders no link for the malformed repository %s", async (repository) => {
    show([entry({ finding_events: findings })], repository);
    await waitFor(() => expect(items()[0]?.textContent).toContain("abcdef0"));
    expect(items()[0]?.querySelector("a")).toBeNull();
  });

  it("links a well-formed commit and repository to the exact commit URL", async () => {
    show([entry({ finding_events: findings })], "my-org/repo.name_1");
    await waitFor(() => expect(items()[0]?.querySelector("a")?.getAttribute("href")).toBe(`https://github.com/my-org/repo.name_1/commit/${sha}`));
  });

  it("links a commit in a repository whose owner carries an underscore", async () => {
    show([entry({ finding_events: findings })], "mona-cat_octo/app");
    await waitFor(() => expect(items()[0]?.querySelector("a")?.getAttribute("href")).toBe(`https://github.com/mona-cat_octo/app/commit/${sha}`));
  });

  it("describes a gap with no reason and a history break", async () => {
    show([entry({ commit: "aaaa000", parent: "zzz" } as Partial<LedgerRecord>), entry({ at: "2026-01-03T00:00:00Z", commit: "bbbb111", parent: "unknown" } as Partial<LedgerRecord>), { ...gap, gap: { reason: "" } }]);
    await waitFor(() => expect(items().length).toBeGreaterThan(0));
    const text = items().map((i) => i.textContent).join("|");
    expect(text).toContain("width unknown");
    expect(text).not.toContain("width unknown:");
  });

  it("omits gaps when gaps is false and lists them by default", async () => {
    const records = [entry({ finding_events: [{ transition: "appeared", fingerprint: "f", gate: "gosec", path: "a" }] }), gap];
    show(records, undefined, false);
    await waitFor(() => expect(items().length).toBe(1));
    expect(items()[0]?.getAttribute("data-kind")).toBe("findings");
    cleanup();
    show(records);
    await waitFor(() => expect(items().map((i) => i.getAttribute("data-kind"))).toEqual(["findings", "gap"]));
  });

  it("renders nothing when every notable record is a gap the caller shows itself", async () => {
    const { container } = show([entry({}), gap], undefined, false);
    await new Promise((resolve) => setTimeout(resolve, 20));
    expect(screen.queryByRole("list", { name: "What changed" })).toBeNull();
    expect(screen.queryByRole("status")).toBeNull();
    expect(container.textContent).toBe("");
  });

  it("says nothing changed when no record is notable", async () => {
    show([entry({})]);
    await waitFor(() => expect(screen.getByRole("status").getAttribute("data-state")).toBe("quiet"));
  });
});
