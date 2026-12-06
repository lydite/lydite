// biome-ignore-all lint/correctness/noNodejsModules: the suite runs under Node and reads the Go side's golden trees from disk
import { readdir, readFile } from "node:fs/promises";
import { dirname, join, relative, resolve, sep } from "node:path";
import { fileURLToPath } from "node:url";
import Ajv2020 from "ajv/dist/2020";
import addFormats from "ajv-formats";
import { describe, expect, it } from "vitest";
import { parseRecords, parseRollups, parseSnapshot } from "./parse.ts";

const here = dirname(fileURLToPath(import.meta.url));
const cli = resolve(here, "../../../../../cli");
const schemaPath = join(cli, "schema/v0/lydite.schema.json");
const testdata = join(cli, "internal/ledger/testdata");
const golden = join(testdata, "golden");

// The schema is one aggregate document whose definitions live under $defs;
// it is registered under a key of its own so each definition is addressable
// as `<key>#/$defs/<Name>` with every $ref inside it resolving against it.
const schemaKey = "lydite";

async function validators() {
  const ajv = new Ajv2020({ allErrors: true });
  addFormats(ajv);
  ajv.addSchema(JSON.parse(await readFile(schemaPath, "utf8")), schemaKey);
  const of = (name: string) => {
    const validate = ajv.getSchema(`${schemaKey}#/$defs/${name}`);
    if (!validate) {
      throw new Error(`the schema defines no ${name}`);
    }
    return validate;
  };
  return { record: of("Record"), rollup: of("Rollup"), snapshot: of("OpenDocument") };
}

async function filesUnder(dir: string): Promise<string[]> {
  const entries = await readdir(dir, { recursive: true, withFileTypes: true });
  return entries
    .filter((e) => e.isFile())
    .map((e) => join(e.parentPath, e.name))
    .sort();
}

// A golden file's kind follows from its path in the ledger's layout: a daily
// projection under history/v1/daily/, a monthly partition directly under
// history/v1/, and a snapshot part under snapshot/v1/.
type Kind = "record" | "rollup" | "snapshot";

function kindOf(path: string): Kind {
  const parts = path.split(sep);
  if (parts[0] === "snapshot") {
    return "snapshot";
  }
  if (parts[0] === "history" && parts[2] === "daily") {
    return "rollup";
  }
  if (parts[0] === "history" && parts.length === 3) {
    return "record";
  }
  throw new Error(`${path} is in no place the ledger's layout names`);
}

const scenarios = (await readdir(golden, { withFileTypes: true }))
  .filter((e) => e.isDirectory())
  .map((e) => e.name)
  .sort();

describe("golden ledger data", () => {
  it("names at least one scenario", () => {
    expect(scenarios.length).toBeGreaterThan(0);
  });

  describe.each(scenarios)("%s", (scenario) => {
    it("parses, and validates every record, rollup and snapshot part against the schema", async () => {
      const v = await validators();
      const root = join(golden, scenario);
      const files = await filesUnder(root);
      expect(files.length).toBeGreaterThan(0);
      let skipped = 0;
      for (const file of files) {
        const path = relative(root, file);
        const text = await readFile(file, "utf8");
        const kind = kindOf(path);
        if (kind === "snapshot") {
          const doc = parseSnapshot(text);
          expect(doc, path).toBeDefined();
          expect(v.snapshot(doc), `${path}: ${JSON.stringify(v.snapshot.errors)}`).toBe(true);
          continue;
        }
        const parsed = kind === "record" ? parseRecords(text) : parseRollups(text);
        expect(parsed.values.length, path).toBeGreaterThan(0);
        const validate = kind === "record" ? v.record : v.rollup;
        for (const [i, value] of parsed.values.entries()) {
          expect(validate(value), `${path} value ${i}: ${JSON.stringify(validate.errors)}`).toBe(true);
        }
        if (kind === "record") {
          skipped += parsed.skipped;
        } else {
          expect(parsed.skipped, path).toBe(0);
        }
      }
      // The Go side's derived document for the scenario records how many
      // partition lines it skipped; reading the same trees here skips the same.
      const derived = JSON.parse(await readFile(join(testdata, "derived", `${scenario}.json`), "utf8"));
      expect(skipped).toBe(derived.skipped ?? 0);
    });
  });
});

describe("a corrupted copy of golden data", () => {
  async function firstRecord() {
    const text = await readFile(join(golden, "snapshot-complete/history/v1/2026-09.ndjson"), "utf8");
    const record = parseRecords(text).values[0];
    if (!record) {
      throw new Error("the snapshot-complete scenario holds no record");
    }
    return structuredClone(record) as unknown as { [key: string]: unknown };
  }

  async function snapshot() {
    const text = await readFile(join(golden, "snapshot-complete/snapshot/v1/main/findings.json"), "utf8");
    const doc = parseSnapshot(text);
    if (!doc) {
      throw new Error("the snapshot-complete scenario holds no snapshot");
    }
    return structuredClone(doc) as unknown as { [key: string]: unknown };
  }

  it("validates before it is corrupted", async () => {
    const v = await validators();
    expect(v.record(await firstRecord())).toBe(true);
    expect(v.snapshot(await snapshot())).toBe(true);
  });

  it("fails validation when a required field is missing", async () => {
    const v = await validators();
    const record = await firstRecord();
    delete record.kind;
    expect(v.record(record)).toBe(false);
  });

  it("fails validation when a field holds the wrong type", async () => {
    const v = await validators();
    const record = await firstRecord();
    record.commit = 42;
    expect(v.record(record)).toBe(false);
  });

  it("fails validation when an enum field holds a value outside it", async () => {
    const v = await validators();
    const record = await firstRecord();
    record.kind = "rumour";
    expect(v.record(record)).toBe(false);
  });

  it("fails validation when a date-time field is not one", async () => {
    const v = await validators();
    const record = await firstRecord();
    record.at = "yesterday";
    expect(v.record(record)).toBe(false);
  });

  it("fails validation when a snapshot finding loses its fingerprint", async () => {
    const v = await validators();
    const doc = await snapshot();
    const findings = doc.findings as { [key: string]: unknown }[];
    expect(findings.length).toBeGreaterThan(0);
    delete findings[0]?.fingerprint;
    expect(v.snapshot(doc)).toBe(false);
  });
});
