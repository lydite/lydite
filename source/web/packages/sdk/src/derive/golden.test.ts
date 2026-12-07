// biome-ignore-all lint/correctness/noNodejsModules: the suite runs under Node and reads the Go side's golden trees from disk
import { readdir, readFile } from "node:fs/promises";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { describe, expect, it } from "vitest";
import type { Record as LedgerRecord, Measurements } from "../generated/types.ts";
import { type Parsed, parseRecords } from "../ledger/parse.ts";
import { againstBase, breaks, history, openFindings, series } from "./index.ts";

const here = dirname(fileURLToPath(import.meta.url));
const testdata = resolve(here, "../../../../../cli/internal/ledger/testdata");
const golden = join(testdata, "golden");
const derived = join(testdata, "derived");

// partitionFile matches a month's partition and its numbered parts, and
// nothing else under history/v1 — the daily projection lives in a
// subdirectory of its own.
const partitionFile = /^[0-9]{4}-[0-9]{2}(\.[0-9]+)?\.ndjson$/;

// partitions reads every partition of a golden tree in the order Go's
// os.ReadDir lists them, sorted by name.
async function partitions(root: string): Promise<Parsed<LedgerRecord>[]> {
  const dir = join(root, "history/v1");
  const names = (await readdir(dir, { withFileTypes: true }))
    .filter((e) => e.isFile() && partitionFile.test(e.name))
    .map((e) => e.name)
    .sort();
  return Promise.all(names.map(async (name) => parseRecords(await readFile(join(dir, name), "utf8"))));
}

interface DerivedScenario {
  skipped: number;
  branches: { [branch: string]: { breaks: unknown; open_findings: unknown; series: unknown } };
  measurements?: Measurements;
  against_base?: unknown;
}

const scenarios = (await readdir(derived)).filter((n) => n.endsWith(".json")).map((n) => n.slice(0, -".json".length));

describe("the derivations over the Go golden trees", () => {
  it("covers every scenario the Go side writes an expectation for", () => {
    expect(scenarios.length).toBeGreaterThan(0);
  });

  it.each(scenarios)("%s derives exactly what the Go reader does", async (scenario) => {
    const want = JSON.parse(await readFile(join(derived, `${scenario}.json`), "utf8")) as DerivedScenario;
    const parts = await partitions(join(golden, scenario));

    const branches = [...new Set(parts.flatMap((p) => p.values.map((r) => r.branch)).filter((b) => b))].sort();
    expect(branches).toEqual(Object.keys(want.branches).sort());

    const latest: LedgerRecord[] = [];
    for (const branch of branches) {
      const h = history(parts, branch);
      expect(h.skipped).toBe(want.skipped);
      expect({ breaks: breaks(h), open_findings: openFindings(h), series: series(h) }).toStrictEqual(want.branches[branch]);
      const entries = h.records.filter(({ record }) => record.kind === "entry");
      const last = entries[entries.length - 1];
      if (last !== undefined) {
        latest.push(last.record);
      }
    }

    if (want.measurements === undefined) {
      expect(want.against_base).toBeUndefined();
      return;
    }
    expect(latest).toHaveLength(1);
    expect(againstBase(want.measurements, latest[0] as LedgerRecord)).toStrictEqual(want.against_base);
  });
});
