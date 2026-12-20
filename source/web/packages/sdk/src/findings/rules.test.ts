import { describe, expect, it } from "vitest";
import { ruleUrl } from "./rules.ts";

describe("ruleUrl", () => {
  it("links a RUSTSEC advisory under cargo-audit and cargo-deny", () => {
    expect(ruleUrl("cargo-audit", "RUSTSEC-2020-0071")).toBe(
      "https://rustsec.org/advisories/RUSTSEC-2020-0071.html",
    );
    expect(ruleUrl("cargo-deny", "RUSTSEC-2020-0071")).toBe(
      "https://rustsec.org/advisories/RUSTSEC-2020-0071.html",
    );
  });

  it("links a GHSA advisory and leaves cargo-deny's own codes as text", () => {
    expect(ruleUrl("cargo-deny", "GHSA-fpgq-6md3-mhhg")).toBe(
      "https://github.com/advisories/GHSA-fpgq-6md3-mhhg",
    );
    expect(ruleUrl("cargo-deny", "unmaintained")).toBeUndefined();
  });

  it("links a Go vulnerability id", () => {
    expect(ruleUrl("govulncheck", "GO-2022-0969")).toBe("https://pkg.go.dev/vuln/GO-2022-0969");
    expect(ruleUrl("govulncheck", "GO-2022-0969/../x")).toBeUndefined();
  });

  it("links a clippy lint and not a rustc lint", () => {
    expect(ruleUrl("cargo clippy", "clippy::ptr_arg")).toBe(
      "https://rust-lang.github.io/rust-clippy/master/index.html#ptr_arg",
    );
    expect(ruleUrl("cargo clippy", "unused_variables")).toBeUndefined();
    expect(ruleUrl("cargo clippy", "clippy::a#b")).toBeUndefined();
  });

  it("links a shellcheck code", () => {
    expect(ruleUrl("shellcheck", "SC2086")).toBe("https://www.shellcheck.net/wiki/SC2086");
    expect(ruleUrl("shellcheck", "SC20")).toBeUndefined();
  });

  it("links a gosec rule", () => {
    expect(ruleUrl("gosec", "G101")).toBe("https://securego.io/docs/rules/g101.html");
    expect(ruleUrl("gosec", "G1")).toBeUndefined();
  });

  it("links a semgrep rule and refuses one with URL syntax", () => {
    expect(ruleUrl("semgrep", "yaml.github-actions.security.run-shell-injection")).toBe(
      "https://semgrep.dev/r/yaml.github-actions.security.run-shell-injection",
    );
    expect(ruleUrl("semgrep", "a/b?c=d")).toBeUndefined();
  });

  it("links a biome lint rule by its kebab-case name", () => {
    expect(ruleUrl("biome", "lint/suspicious/noDoubleEquals")).toBe(
      "https://biomejs.dev/linter/rules/no-double-equals/",
    );
    expect(ruleUrl("biome", "format")).toBeUndefined();
  });

  it("has no link for a gate without rule pages or an empty rule", () => {
    expect(ruleUrl("crap", "anything")).toBeUndefined();
    expect(ruleUrl("constructor", "x")).toBeUndefined();
    expect(ruleUrl("gosec")).toBeUndefined();
    expect(ruleUrl("gosec", "")).toBeUndefined();
  });
});
