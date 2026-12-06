// biome-ignore-all lint/correctness/noNodejsModules: a generator script Node runs, never part of a browser bundle
// Generates src/generated/types.ts from the JSON Schema lydite's Go side
// publishes at source/cli/schema/v0/lydite.schema.json. The schema is itself
// generated from internal/contract's Contract and guarded by a Go test, so a
// contract field changed without regenerating both files fails that test on
// the Go side and generated.test.ts here.
//
// `node scripts/generate-types.mjs` writes the file; generateTypes() returns
// the same text without writing, which is what the test compares the committed
// file against byte for byte.
import { readFile, writeFile } from "node:fs/promises";
import { dirname, resolve } from "node:path";
import { argv } from "node:process";
import { fileURLToPath } from "node:url";
import { compile } from "json-schema-to-typescript";

const here = dirname(fileURLToPath(import.meta.url));

export const schemaPath = resolve(here, "../../../../cli/schema/v0/lydite.schema.json");
export const outputPath = resolve(here, "../src/generated/types.ts");

// The banner's first line is a file-wide Biome suppression: lydite lints every
// TypeScript file under a component with its own embedded Biome config, and a
// finding in generated text is one nobody can fix in place.
const bannerComment = `// biome-ignore-all lint: generated from source/cli/schema/v0/lydite.schema.json by json-schema-to-typescript
/*
 * The TypeScript types of the documents lydite publishes. Do not edit this
 * file by hand: regenerate it from source/web with
 *
 *   pnpm --filter @lydite/sdk generate
 */`;

export async function readSchema() {
  return JSON.parse(await readFile(schemaPath, "utf8"));
}

export async function generateTypes(schema) {
  return compile(schema ?? (await readSchema()), "Contract", {
    bannerComment,
    // The schema leaves additionalProperties unset on every object it does not
    // mean as a map, and json-schema-to-typescript would otherwise read that as
    // open and add a `[k: string]: unknown` index signature to each, letting a
    // misspelt field typecheck.
    additionalProperties: false,
  });
}

if (argv[1] && resolve(argv[1]) === fileURLToPath(import.meta.url)) {
  await writeFile(outputPath, await generateTypes());
}
