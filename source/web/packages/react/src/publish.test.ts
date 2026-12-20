// biome-ignore-all lint/correctness/noNodejsModules: the suite runs under Node, builds the package with tsc and reads its output from disk
// @vitest-environment node
import { execFileSync } from "node:child_process";
import { mkdirSync, mkdtempSync, readdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { afterAll, describe, expect, it } from "vitest";

const root = resolve(fileURLToPath(new URL("..", import.meta.url)));
const tsc = join(root, "node_modules", "typescript", "bin", "tsc");
const manifest = JSON.parse(readFileSync(join(root, "package.json"), "utf8"));

const scratch = mkdtempSync(join(tmpdir(), "lydite-react-publish-"));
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
    expect(manifest.files).toEqual(["dist"]);
  });

  it("takes the sdk as a dependency and react and vipengele as peers", () => {
    expect(manifest.dependencies["@lydite/sdk"]).toBe("workspace:*");
    expect(Object.keys(manifest.peerDependencies).sort()).toEqual(["@vipengele/react", "@vipengele/react-charts", "@vipengele/react-ui", "react"]);
  });
});

describe("the built package", () => {
  const dist = join(scratch, "dist");

  // The consumer imports the built declarations, and react and the sdk resolve
  // through this package's own dependencies, so an unresolved specifier inside
  // them collapses a type to any, which the assertions below refuse.
  function consumer(body: string): { ok: boolean; output: string } {
    const dir = join(scratch, "consumer");
    mkdirSync(dir, { recursive: true });
    writeFileSync(join(dir, "main.ts"), `import { LyditeProvider, useParity, type Read } from "${dist}/index.js";\n${body}\n`);
    writeFileSync(
      join(dir, "tsconfig.json"),
      JSON.stringify({
        compilerOptions: {
          target: "ES2022",
          module: "ESNext",
          moduleResolution: "Bundler",
          jsx: "react-jsx",
          strict: true,
          noEmit: true,
          types: [],
          typeRoots: [],
          allowImportingTsExtensions: true,
          skipLibCheck: true,
          paths: {
            react: [join(root, "node_modules", "@types", "react")],
            "react/*": [join(root, "node_modules", "@types", "react", "*")],
            "@lydite/sdk": [join(root, "node_modules", "@lydite", "sdk", "src", "index.ts")],
          },
        },
        include: ["main.ts"],
      }),
    );
    return run(["-p", dir]);
  }

  it("builds without the test helper, and its exported types resolve rather than collapsing to any", () => {
    const built = run(["-p", "tsconfig.build.json", "--outDir", dist]);
    expect(built.output).toBe("");
    expect(built.ok).toBe(true);
    expect(readdirSync(dist)).not.toContain("testing.js");

    // A declarations-only build still type-checks, because the consumer's
    // "index.js" specifier resolves to index.d.ts. The entry is not imported:
    // react and the sdk do not resolve from a directory outside the workspace.
    expect(readdirSync(dist)).toEqual(expect.arrayContaining(["index.js", "index.d.ts"]));
    const entry = readFileSync(join(dist, "index.js"), "utf8");
    expect(entry).toMatch(/export\s*\{[^}]*\bLyditeProvider\b/);
    expect(entry).toMatch(/export\s*\{[^}]*\buseParity\b/);

    const resolved = consumer(`
type IsAny<T> = 0 extends 1 & T ? true : false;
const read: IsAny<ReturnType<typeof useParity>> extends false ? true : never = true;
const provider: IsAny<typeof LyditeProvider> extends false ? true : never = true;
const state: Read<number> = { status: "loading" };
void [read, provider, state];
`);
    expect(resolved.output).toBe("");
    expect(resolved.ok).toBe(true);

    const wrong = consumer(`const n: number = useParity();`);
    expect(wrong.ok).toBe(false);
  }, 60_000);
});
