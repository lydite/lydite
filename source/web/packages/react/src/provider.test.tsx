import { type DataSource, type Failure, fakeSource, history, type Identity, type Record as LedgerRecord, type Run } from "@lydite/sdk";
import { act, cleanup, render, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { LyditeProvider, useBranch, useFindings, useLedger, useParity, useRun, useSource } from "./index.ts";
import { renderWithSource } from "./testing.tsx";

afterEach(cleanup);

const asOf = "2026-01-02T03:04:05Z";
const one: Identity = { version: "1.0.0", hash: "aaa" };
const other: Identity = { version: "1.1.0", hash: "bbb" };
const failures: Failure[] = [{ kind: "no-history" }, { kind: "unavailable", detail: "down" }, { kind: "no-access" }, { kind: "rate-limited", retryAt: "2026-01-02T04:00:00Z" }];

function entry(ruleset: Identity): LedgerRecord {
  return { kind: "entry", at: "2026-01-01T00:00:00Z", commit: "c1", branch: "main", ruleset };
}

const ledger = (ruleset: Identity) => history([{ values: [entry(ruleset)], skipped: 0 }], "main");
const run = (ruleset: Identity): Run => ({ measurements: { ruleset } as Run["measurements"] });

// plain is value as the DOM shows it: JSON, with an Instant's bigint as a string.
const plain = (value: unknown): unknown => JSON.parse(JSON.stringify(value, (_, v) => (typeof v === "bigint" ? v.toString() : v)));

function Show({ read }: { read: () => unknown }) {
  return <output>{JSON.stringify(plain(read()))}</output>;
}

async function state(read: () => unknown, source: DataSource): Promise<unknown> {
  renderWithSource(<Show read={read} />, { source, branch: "main" });
  expect(JSON.parse(screen.getByRole("status").textContent ?? "")).toEqual({ status: "loading" });
  await waitFor(() => expect(JSON.parse(screen.getByRole("status").textContent ?? "").status).not.toBe("loading"));
  return JSON.parse(screen.getByRole("status").textContent ?? "");
}

describe("hooks", () => {
  it("useFindings reads the base branch's open findings", async () => {
    const data = { branch: "main", commit: "c1", at: "2026-01-01T00:00:00Z", part: 0, parts: 1, findings: [] };
    expect(await state(useFindings, fakeSource({ asOf, data: { findings: { main: data } } }))).toEqual({ status: "ready", data, asOf });
  });

  it("useFindings answers a failure", async () => {
    expect(await state(useFindings, fakeSource({ asOf, failures: { findings: { kind: "no-access" } } }))).toEqual({ status: "failed", failure: { kind: "no-access" } });
  });

  it("useLedger reads the base branch's ledger", async () => {
    const data = ledger(one);
    expect(await state(useLedger, fakeSource({ asOf, data: { ledger: { main: data } } }))).toEqual(plain({ status: "ready", data, asOf }));
  });

  it("useRun reads the run", async () => {
    const data = run(one);
    expect(await state(useRun, fakeSource({ asOf, data: { run: data } }))).toEqual(plain({ status: "ready", data, asOf }));
  });

  it("expose the source and the branch", () => {
    const source = fakeSource({ asOf });
    function Probe() {
      return <output>{String(useSource() === source)} {useBranch()}</output>;
    }
    renderWithSource(<Probe />, { source, branch: "trunk" });
    expect(screen.getByRole("status").textContent).toBe("true trunk");
  });

  it("refuse to read outside a provider", () => {
    const original = console.error;
    console.error = () => {};
    try {
      expect(() => render(<Show read={useBranch} />)).toThrow("outside a LyditeProvider");
    } finally {
      console.error = original;
    }
  });

  it.each(failures)("useLedger and useRun answer a $kind failure", async (failure) => {
    expect(await state(useLedger, fakeSource({ asOf, failure }))).toEqual({ status: "failed", failure });
    cleanup();
    expect(await state(useRun, fakeSource({ asOf, failure }))).toEqual({ status: "failed", failure });
  });

  it("answer an unavailable failure when the source rejects", async () => {
    const source: DataSource = { ...fakeSource({ asOf }), run: () => Promise.reject(new Error("boom")) };
    expect(await state(useRun, source)).toEqual({ status: "failed", failure: { kind: "unavailable", detail: "Error: boom" } });
  });

  it("answer an unavailable failure when the source throws instead of rejecting", async () => {
    const source: DataSource = {
      ...fakeSource({ asOf }),
      ledger: () => {
        throw new Error("boom");
      },
    };
    expect(await state(useLedger, source)).toEqual({ status: "failed", failure: { kind: "unavailable", detail: "Error: boom" } });
  });
});

describe("useParity", () => {
  const data = { ledger: { main: ledger(one) }, run: run(one) };

  it("matches when the run and the recorded identity agree", async () => {
    expect(await state(useParity, fakeSource({ asOf, data }))).toEqual({ status: "ready", data: { kind: "matches" }, asOf });
  });

  it("drifts when they differ", async () => {
    const drifted = { ...data, run: run(other) };
    expect(await state(useParity, fakeSource({ asOf, data: drifted }))).toEqual({
      status: "ready",
      data: { kind: "drifts", local: other, recorded: one },
      asOf,
    });
  });

  it.each(failures)("is no-record when the ledger fails with $kind and the run reads", async (failure) => {
    const read = (await state(useParity, fakeSource({ asOf, data, failures: { ledger: failure } }))) as { status: string; data: unknown };
    expect(read).toMatchObject({ status: "ready", data: { kind: "no-record" } });
  });

  it.each(failures)("is no-record when the run fails with $kind", async (failure) => {
    const read = await state(useParity, fakeSource({ asOf, data, failures: { run: failure } }));
    expect(read).toMatchObject({ status: "ready", data: { kind: "no-record" } });
  });

  it("is no-record while the ledger is pending once the run has failed", async () => {
    const pending: DataSource = { ...fakeSource({ asOf, data, failures: { run: failures[1] } }), ledger: () => new Promise(() => {}) };
    renderWithSource(<Show read={useParity} />, { source: pending, branch: "main" });
    await waitFor(() => expect(JSON.parse(screen.getByRole("status").textContent ?? "")).toMatchObject({ status: "ready", data: { kind: "no-record" } }));
    expect(JSON.parse(screen.getByRole("status").textContent ?? "")).not.toHaveProperty("asOf");
  });

  it("dates a failed run's no-record by the ledger it read", async () => {
    const source = fakeSource({ asOf, data, failures: { run: failures[1] } });
    expect(await state(useParity, source)).toEqual({ status: "ready", data: { kind: "no-record" }, asOf });
  });

  it("dates a failed ledger's no-record by the run it read", async () => {
    const runAsOf = "2026-02-03T04:05:06Z";
    const source: DataSource = { ...fakeSource({ asOf, data, failures: { ledger: failures[1] } }), run: () => Promise.resolve({ ok: true, data: run(one), asOf: runAsOf }) };
    expect(await state(useParity, source)).toEqual({ status: "ready", data: { kind: "no-record" }, asOf: runAsOf });
  });

  it("carries no asOf property when both reads failed", async () => {
    const source = fakeSource({ asOf, failure: failures[1] });
    function HasAsOf() {
      const read = useParity();
      return <output>{JSON.stringify({ status: read.status, has: "asOf" in read })}</output>;
    }
    renderWithSource(<HasAsOf />, { source, branch: "main" });
    await waitFor(() => expect(JSON.parse(screen.getByRole("status").textContent ?? "")).toEqual({ status: "ready", has: false }));
  });

  it("is no-record without waiting for the ledger when the run carries no ruleset", async () => {
    const bare: Run = { measurements: {} as Run["measurements"] };
    const pending: DataSource = { ...fakeSource({ asOf, data: { run: bare } }), ledger: () => new Promise(() => {}) };
    renderWithSource(<Show read={useParity} />, { source: pending, branch: "main" });
    await waitFor(() => expect(JSON.parse(screen.getByRole("status").textContent ?? "")).toEqual({ status: "ready", data: { kind: "no-record" }, asOf }));
  });

  it("is loading until both reads settle", async () => {
    let settle: (r: Awaited<ReturnType<DataSource["run"]>>) => void = () => {};
    const pending: DataSource = { ...fakeSource({ asOf, data }), run: () => new Promise((resolve) => (settle = resolve)) };
    renderWithSource(<Show read={useParity} />, { source: pending, branch: "main" });
    await act(async () => {});
    expect(JSON.parse(screen.getByRole("status").textContent ?? "")).toEqual({ status: "loading" });
    await act(async () => settle({ ok: true, data: run(one), asOf }));
    expect(JSON.parse(screen.getByRole("status").textContent ?? "")).toEqual({ status: "ready", data: { kind: "matches" }, asOf });
  });
});

describe("a changed source", () => {
  it("reads again, never showing the previous source's answer", async () => {
    const a = fakeSource({ asOf, data: { run: run(one) } });
    const b = fakeSource({ asOf, data: { run: run(other) } });
    const tree = (source: DataSource) => (
      <LyditeProvider source={source} branch="main">
        <Show read={useRun} />
      </LyditeProvider>
    );
    const view = render(tree(a));
    await waitFor(() => expect(screen.getByRole("status").textContent).toContain('"aaa"'));
    view.rerender(tree(b));
    expect(JSON.parse(screen.getByRole("status").textContent ?? "")).toEqual({ status: "loading" });
    await waitFor(() => expect(screen.getByRole("status").textContent).toContain('"bbb"'));
  });

  it("keeps the newer source's answer when an older read settles late", async () => {
    let settle: (r: Awaited<ReturnType<DataSource["run"]>>) => void = () => {};
    const a: DataSource = { ...fakeSource({ asOf }), run: () => new Promise((resolve) => (settle = resolve)) };
    const b = fakeSource({ asOf, data: { run: run(other) } });
    const tree = (source: DataSource) => (
      <LyditeProvider source={source} branch="main">
        <Show read={useRun} />
      </LyditeProvider>
    );
    const view = render(tree(a));
    view.rerender(tree(b));
    await waitFor(() => expect(screen.getByRole("status").textContent).toContain('"bbb"'));
    await act(async () => settle({ ok: true, data: run(one), asOf }));
    expect(screen.getByRole("status").textContent).toContain('"bbb"');
    expect(screen.getByRole("status").textContent).not.toContain('"aaa"');
  });
  it("reads again on returning to an equal source, never showing its first answer", async () => {
    let current = run(one);
    let settle: (r: Awaited<ReturnType<DataSource["run"]>>) => void = () => {};
    const a: DataSource = { ...fakeSource({ asOf }), run: () => Promise.resolve({ ok: true, data: current, asOf }) };
    const b: DataSource = { ...fakeSource({ asOf }), run: () => new Promise((resolve) => (settle = resolve)) };
    const tree = (source: DataSource) => (
      <LyditeProvider source={source} branch="main">
        <Show read={useRun} />
      </LyditeProvider>
    );
    const view = render(tree(a));
    await waitFor(() => expect(screen.getByRole("status").textContent).toContain('"aaa"'));
    view.rerender(tree(b));
    current = run(other);
    let reread: (r: Awaited<ReturnType<DataSource["run"]>>) => void = () => {};
    a.run = () => new Promise((resolve) => (reread = resolve));
    view.rerender(tree(a));
    expect(JSON.parse(screen.getByRole("status").textContent ?? "")).toEqual({ status: "loading" });
    await act(async () => reread({ ok: true, data: current, asOf }));
    expect(screen.getByRole("status").textContent).toContain('"bbb"');
    expect(screen.getByRole("status").textContent).not.toContain('"aaa"');
    await act(async () => settle({ ok: true, data: run(one), asOf }));
    expect(screen.getByRole("status").textContent).toContain('"bbb"');
    expect(screen.getByRole("status").textContent).not.toContain('"aaa"');
  });
});
