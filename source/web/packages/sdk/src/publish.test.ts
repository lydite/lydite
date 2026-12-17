// biome-ignore-all lint/correctness/noNodejsModules: the suite runs under Node, builds the package with tsc and reads its output from disk
import { execFileSync } from "node:child_process";
import { mkdirSync, mkdtempSync, readdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";
import { afterAll, describe, expect, it } from "vitest";

const root = resolve(fileURLToPath(new URL("..", import.meta.url)));
const tsc = join(root, "node_modules", "typescript", "bin", "tsc");
const manifest = JSON.parse(readFileSync(join(root, "package.json"), "utf8"));

const scratch = mkdtempSync(join(tmpdir(), "lydite-sdk-publish-"));
afterAll(() => rmSync(scratch, { recursive: true, force: true }));

function run(args: string[]): { ok: boolean; output: string } {
  try {
    return { ok: true, output: execFileSync("node", [tsc, ...args], { cwd: root, encoding: "utf8", stdio: "pipe" }) };
  } catch (err) {
    const e = err as { stdout?: string; stderr?: string };
    return { ok: false, output: `${e.stdout ?? ""}${e.stderr ?? ""}` };
  }
}

describe("the package manifest", () => {
  it("is public, resolves to source in the workspace and to dist once published", () => {
    expect(manifest.private).toBeUndefined();
    expect(manifest.types).toBe("src/index.ts");
    expect(manifest.exports["."].default).toBe("./src/index.ts");
    expect(manifest.publishConfig.types).toBe("dist/index.d.ts");
    expect(manifest.publishConfig.exports["."].default).toBe("./dist/index.js");
  });
});

describe("the built package", () => {
  const dist = join(scratch, "dist");

  // The consumer imports the built declarations with skipLibCheck off, so an
  // unresolved specifier inside them is an error rather than a silent any.
  function consumer(body: string): { ok: boolean; output: string } {
    const dir = join(scratch, "consumer");
    mkdirSync(dir, { recursive: true });
    writeFileSync(join(dir, "main.ts"), `import { fakeSource, type Failure, type Result } from "${dist}/index.js";\n${body}\n`);
    writeFileSync(
      join(dir, "tsconfig.json"),
      JSON.stringify({
        compilerOptions: { target: "ES2022", module: "ESNext", moduleResolution: "Bundler", strict: true, noEmit: true, types: [], typeRoots: [] },
        include: ["main.ts"],
      }),
    );
    return run(["-p", dir]);
  }

  it("builds, and its exported types resolve rather than collapsing to any", async () => {
    const built = run(["-p", "tsconfig.build.json", "--outDir", dist]);
    expect(built.output).toBe("");
    expect(built.ok).toBe(true);
    expect(readdirSync(dist)).toEqual(expect.arrayContaining(["index.js", "index.d.ts"]));

    // A declarations-only build still type-checks, because the consumer's
    // "index.js" specifier resolves to index.d.ts; only importing the entry
    // proves there is a runtime to ship.
    const runtime = await import(pathToFileURL(join(dist, "index.js")).href);
    expect(runtime.fakeSource).toBeTypeOf("function");
    expect(runtime.inlineSource).toBeTypeOf("function");

    const resolved = consumer(`
type IsAny<T> = 0 extends 1 & T ? true : false;
const failure: IsAny<Failure> extends false ? Failure : never = { kind: "no-history" };
const result: IsAny<Result<number>> extends false ? Result<number> : never = { ok: true, data: 1, asOf: "" };
const source: IsAny<ReturnType<typeof fakeSource>> extends false ? true : never = true;
void [failure, result, source];
`);
    expect(resolved.output).toBe("");
    expect(resolved.ok).toBe(true);

    const wrong = consumer(`const n: number = fakeSource({ asOf: "" });`);
    expect(wrong.ok).toBe(false);
  }, 60_000);
});
