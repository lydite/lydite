// biome-ignore-all lint/correctness/noNodejsModules: the suite runs under Node and reads the Go side's declarations from disk
import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { describe, expect, it } from "vitest";
import { commands } from "./commands.ts";

const cli = resolve(dirname(fileURLToPath(import.meta.url)), "../../../../../cli");

describe("commands", () => {
  it("names a command on the published run document", () => {
    const schema = JSON.parse(readFileSync(resolve(cli, "schema/v0/lydite.schema.json"), "utf8"));
    const run = schema.$defs.RunDocument;
    expect(run.properties.command.type).toBe("string");
    expect(run.required).toContain("command");
  });

  // The schema types a command as a free string, so the set lydite writes a
  // document for is the list the publish stage declares.
  it("equals the commands the publish stage declares, in its order", () => {
    const source = readFileSync(resolve(cli, "internal/stages/publish/build.go"), "utf8");
    const block = /var concerns = \[\]struct \{[^}]*\}\{([^}]*(?:\}[^}]*)*?)\n\}/.exec(source)?.[1] ?? "";
    const declared = [...block.matchAll(/\{"([a-z-]+)",/g)].map((m) => m[1]);
    expect(declared.length).toBeGreaterThan(0);
    expect([...commands]).toEqual(declared);
  });
});
