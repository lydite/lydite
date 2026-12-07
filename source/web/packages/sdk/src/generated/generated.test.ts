// biome-ignore lint/correctness/noNodejsModules: the suite runs under Node and reads the committed file from disk
import { readFile } from "node:fs/promises";
import { describe, expect, it } from "vitest";
import { generateTypes, outputPath, readSchema } from "../../scripts/generate-types.mjs";

describe("generated contract types", () => {
  it("match what the committed schema generates, byte for byte", async () => {
    const committed = await readFile(outputPath, "utf8");
    const regenerated = await generateTypes();
    // A failure here means source/cli/schema/v0/lydite.schema.json moved and
    // types.ts was not regenerated: run `pnpm --filter @lydite/sdk generate`.
    expect(regenerated).toBe(committed);
  });

  it("reflect a contract field in the generated text", async () => {
    const schema = await readSchema();
    const before = await generateTypes(schema);
    schema.$defs.Identity.properties.probe_field = { type: "string" };
    const after = await generateTypes(schema);
    expect(after).not.toBe(before);
    expect(after).toContain("probe_field?: string;");
  });

  it("declare no open index signature on a closed object", async () => {
    const committed = await readFile(outputPath, "utf8");
    expect(committed).not.toContain("[k: string]: unknown");
  });

  it("carry the header that keeps lydite's Biome config off the file", async () => {
    const committed = await readFile(outputPath, "utf8");
    expect(committed.startsWith("// biome-ignore-all lint:")).toBe(true);
  });
});
