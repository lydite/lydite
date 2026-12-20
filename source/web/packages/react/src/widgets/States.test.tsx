import { fakeSource, type Failure, history, inlineSource, type Ledger, type Record as LedgerRecord } from "@lydite/sdk";
import { cleanup, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { GateDidNotRun, LedgerState } from "../index.ts";
import { renderWithSource } from "../testing.tsx";

afterEach(cleanup);

const asOf = "2026-01-02T03:04:05Z";
const entry: LedgerRecord = { kind: "entry", at: "2026-01-01T00:00:00Z", commit: "c1", branch: "main" };
const gap: LedgerRecord = { kind: "gap", at: "2026-01-02T00:00:00Z", commit: "deadbeefcafe", branch: "main", gap: { missing: 3, reason: "force-push" } };
const ledger = (...records: LedgerRecord[]) => history([{ values: records, skipped: 0 }], "main");
const show = (source: ReturnType<typeof fakeSource>) =>
  renderWithSource(<LedgerState>{(h) => <p data-testid="chart">{h.records.length} records</p>}</LedgerState>, { source, branch: "main" });
const failing = (failure: Failure) => show(fakeSource({ asOf, failures: { ledger: failure } }));

describe("LedgerState", () => {
  it("says it is reading while loading", () => {
    show(fakeSource({ asOf, data: { ledger: { main: ledger(entry) } } }));
    expect(screen.getByRole("status").textContent).toContain("Reading the history");
  });

  it.each([
    [{ kind: "no-history" }, "No history yet", ["lydite test record"]],
    [{ kind: "unavailable", detail: "no such ref" }, "History not available", ["git fetch origin lydite", "no such ref"]],
    [{ kind: "no-access" }, "not available to this viewer", ["credentials"]],
    [{ kind: "rate-limited", retryAt: "2026-12-01T11:00:00Z" }, "rate limited", ["2026-12-01T11:00:00Z"]],
  ] as [Failure, string, string[]][])("explains a %j failure and draws no chart", async (failure, title, parts) => {
    failing(failure);
    const panel = await waitFor(() => {
      const el = document.querySelector("[data-state]");
      expect(el).not.toBeNull();
      expect(el?.getAttribute("data-state")).not.toBe("loading");
      return el as HTMLElement;
    });
    const text = panel.textContent ?? "";
    expect(text).toContain(title);
    for (const part of parts) {
      expect(text).toContain(part);
    }
    expect(screen.queryByTestId("chart")).toBeNull();
  });

  it.each([0, 2])("gives a read ledger with no records and %i skipped lines its own panel", async (skipped) => {
    show(fakeSource({ asOf, data: { ledger: { main: history([{ values: [], skipped }], "main") } } }));
    const panel = await waitFor(() => {
      const el = document.querySelector('[data-state="empty"]');
      expect(el).not.toBeNull();
      return el as HTMLElement;
    });
    const text = panel.textContent ?? "";
    expect(text).not.toContain("no lydite branch");
    expect(text).not.toContain("No history yet");
    if (skipped > 0) {
      expect(text).toContain("No readable records for main");
      expect(text).toContain(`No records could be read: ${skipped} ledger lines would not parse`);
      expect(text).not.toContain("holds no entries or gaps");
    } else {
      expect(text).toContain("No records for main yet");
      expect(text).toContain("holds no entries or gaps");
      expect(text).not.toContain("would not parse");
    }
    expect(screen.queryByTestId("chart")).toBeNull();
  });

  it("gives fetch advice for an unavailable failure not marked malformed, whatever its detail says", async () => {
    failing({ kind: "unavailable", detail: "refs/heads/lydite is not a valid ref" });
    const panel = await waitFor(() => {
      const el = document.querySelector("[data-state]");
      expect(el).not.toBeNull();
      expect(el?.getAttribute("data-state")).not.toBe("loading");
      return el as HTMLElement;
    });
    const text = panel.textContent ?? "";
    expect(text).toContain("is not a valid ref");
    expect(text).toContain("git fetch origin lydite");
    expect(text).not.toContain("regenerate the report");
  });

  it("tells a reader to regenerate a report whose inline ledger is malformed, with no fetch advice", async () => {
    show(inlineSource({ at: asOf, branch: "main", branches: { main: { ledger: null as unknown as LedgerRecord[] } } }));
    const panel = await waitFor(() => {
      const el = document.querySelector("[data-state]");
      expect(el).not.toBeNull();
      expect(el?.getAttribute("data-state")).not.toBe("loading");
      return el as HTMLElement;
    });
    const text = panel.textContent ?? "";
    expect(text).toContain("The history could not be read");
    expect(text).toContain("is not a list of records");
    expect(text).toContain("regenerate the report");
    expect(text).not.toContain("git fetch");
  });

  it("names a gap's width, commit and reason beside the children", async () => {
    show(fakeSource({ asOf, data: { ledger: { main: ledger(entry, gap) } } }));
    const notice = await waitFor(() => {
      const el = document.querySelector('[data-state="gap"]');
      expect(el).not.toBeNull();
      return el as HTMLElement;
    });
    const text = notice.textContent ?? "";
    for (const part of ["A gap in the record", "3 commits unrecorded", "deadbee", "force-push"]) {
      expect(text).toContain(part);
    }
    expect(screen.getByTestId("chart").textContent).toBe("2 records");
  });

  it.each([
    [0, "width unknown"],
    [1, "1 commit unrecorded"],
  ])("names a gap of %i missing commits as %s", async (missing, width) => {
    show(fakeSource({ asOf, data: { ledger: { main: ledger(entry, { ...gap, gap: { missing, reason: "force-push" } }) } } }));
    const notice = await waitFor(() => {
      const el = document.querySelector('[data-state="gap"]');
      expect(el).not.toBeNull();
      return el as HTMLElement;
    });
    expect(notice.textContent).toContain(width);
  });

  it.each([
    ["lydite/lydite", "https://github.com/lydite/lydite/commit/deadbeefcafe"],
    [undefined, null],
    ["lydite/../x", null],
    ["not a repo", null],
  ])("links a gap's commit only for a well-formed repository (%s)", async (repository, href) => {
    renderWithSource(<LedgerState repository={repository}>{() => <p />}</LedgerState>, {
      source: fakeSource({ asOf, data: { ledger: { main: ledger(entry, gap) } } }),
      branch: "main",
    });
    const el = await waitFor(() => {
      const found = document.querySelector('[data-state="gap"]');
      expect(found).not.toBeNull();
      return found as HTMLElement;
    });
    expect(el.querySelector("a")?.getAttribute("href") ?? null).toBe(href);
    expect(el.querySelector("code")?.textContent).toBe("deadbee");
  });

  it("renders only the children for a ledger without a gap", async () => {
    show(fakeSource({ asOf, data: { ledger: { main: ledger(entry) } } }));
    await screen.findByTestId("chart");
    expect(document.querySelector('[data-state="gap"]')).toBeNull();
  });
});

describe("LedgerState oversized ledger", () => {
  it("reports the dropped count instead of an empty ledger", async () => {
    const empty = history([{ values: [], skipped: 0 }], "main");
    show(fakeSource({ asOf, data: { ledger: { main: { ...empty, window: { truncated: true, kept: 0, dropped: 1 } } as typeof empty } } }));
    const panel = await waitFor(() => {
      const el = document.querySelector('[data-state="oversized"]');
      expect(el).not.toBeNull();
      return el as HTMLElement;
    });
    expect(panel.textContent).toContain("its newest record was larger");
    expect(panel.textContent).not.toContain("holds no entries");
    expect(screen.queryByTestId("chart")).toBeNull();
  });

  it("says only the newest record is known to exceed the budget when several were dropped", async () => {
    const empty = history([{ values: [], skipped: 0 }], "main");
    show(fakeSource({ asOf, data: { ledger: { main: { ...empty, window: { truncated: true, kept: 0, dropped: 50 } } as Ledger } } }));
    const panel = await waitFor(() => {
      const el = document.querySelector('[data-state="oversized"]');
      expect(el).not.toBeNull();
      return el as HTMLElement;
    });
    expect(panel.textContent).toContain("its newest record was larger than the page's budget, so it and the 49 older records behind it were left out");
    expect(panel.textContent).not.toContain("each of");
  });
});

describe("LedgerState window", () => {
  const windowed = (window: { start?: string; truncated: boolean; kept: number; dropped: number }) =>
    show(fakeSource({ asOf, data: { ledger: { main: { ...ledger(entry), window } as Ledger } } }));

  it("labels the start and says how many older records were left out", async () => {
    windowed({ start: "2026-01-01T00:00:00Z", truncated: true, kept: 1, dropped: 1 });
    const note = await waitFor(() => {
      const el = document.querySelector('[data-state="window"]');
      expect(el).not.toBeNull();
      return el as HTMLElement;
    });
    expect(note.textContent).toBe("History from 2026-01-01T00:00:00Z; 1 older record was left out.");
  });

  it("labels the start alone for an untruncated window", async () => {
    windowed({ start: "2026-01-01T00:00:00Z", truncated: false, kept: 1, dropped: 0 });
    const note = await waitFor(() => {
      const el = document.querySelector('[data-state="window"]');
      expect(el).not.toBeNull();
      return el as HTMLElement;
    });
    expect(note.textContent).toBe("History from 2026-01-01T00:00:00Z.");
  });

  it("renders no note for a source with no window", async () => {
    show(fakeSource({ asOf, data: { ledger: { main: ledger(entry) } } }));
    await screen.findByTestId("chart");
    expect(document.querySelector('[data-state="window"]')).toBeNull();
  });

  it("reads the window off an inlined branch", async () => {
    const window = { start: "2026-01-01T00:00:00Z", truncated: true, kept: 1, dropped: 5 };
    show(inlineSource({ at: asOf, branches: { main: { ledger: [entry], window } } }) as never);
    const note = await waitFor(() => {
      const el = document.querySelector('[data-state="window"]');
      expect(el).not.toBeNull();
      return el as HTMLElement;
    });
    expect(note.textContent).toContain("5 older records were left out");
  });
});

describe(GateDidNotRun.name, () => {
  it("says the command did not run", () => {
    renderWithSource(<GateDidNotRun command="mutation" />, { source: fakeSource({ asOf }), branch: "main" });
    expect(screen.getByRole("region", { name: "mutation" }).textContent).toContain("did not run");
  });
});
