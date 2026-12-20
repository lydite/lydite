import { describe, expect, it } from "vitest";
import { rate } from "./severity.ts";

describe("rate", () => {
  it("rates a gate that is an Object.prototype member unrated, keeping the word", () => {
    expect(rate("constructor", "prototype")).toEqual({ severity: "unrated", word: "prototype" });
  });

  it("rates gosec's own words", () => {
    expect(rate("gosec", "high").severity).toBe("high");
    expect(rate("gosec", "medium").severity).toBe("medium");
    expect(rate("gosec", "low").severity).toBe("low");
  });

  it("rates semgrep's lowercased words", () => {
    expect(rate("semgrep", "error").severity).toBe("high");
    expect(rate("semgrep", "warning").severity).toBe("medium");
    expect(rate("semgrep", "info").severity).toBe("info");
  });

  it("rates shellcheck's lowercased levels", () => {
    expect(rate("shellcheck", "error").severity).toBe("high");
    expect(rate("shellcheck", "warning").severity).toBe("medium");
    expect(rate("shellcheck", "info").severity).toBe("low");
    expect(rate("shellcheck", "style").severity).toBe("info");
  });

  it("rates biome's diagnostic severities", () => {
    expect(rate("biome", "fatal").severity).toBe("critical");
    expect(rate("biome", "error").severity).toBe("high");
    expect(rate("biome", "warning").severity).toBe("medium");
    expect(rate("biome", "information").severity).toBe("info");
  });

  it("rates clippy's and cargo-deny's levels", () => {
    expect(rate("cargo clippy", "error").severity).toBe("high");
    expect(rate("cargo clippy", "warning").severity).toBe("medium");
    expect(rate("cargo-deny", "error").severity).toBe("high");
    expect(rate("cargo-deny", "note").severity).toBe("info");
  });

  it("rates cargo-audit's warning kinds and leaves a vulnerability unrated", () => {
    expect(rate("cargo-audit", "unsound").severity).toBe("medium");
    expect(rate("cargo-audit", "unmaintained").severity).toBe("low");
    expect(rate("cargo-audit", "vulnerability")).toEqual({ severity: "unrated", word: "vulnerability" });
  });

  it("leaves govulncheck's vulnerability word unrated", () => {
    expect(rate("govulncheck", "vulnerability")).toEqual({ severity: "unrated", word: "vulnerability" });
  });

  it("leaves gates without a severity unrated", () => {
    expect(rate("gitleaks")).toEqual({ severity: "unrated" });
    expect(rate("licence", "licence")).toEqual({ severity: "unrated", word: "licence" });
    for (const gate of ["crap", "mutation", "patch"]) {
      expect(rate(gate)).toEqual({ severity: "unrated" });
    }
  });

  it("rates an absent, empty or unknown word unrated, keeping the word", () => {
    expect(rate("gosec")).toEqual({ severity: "unrated" });
    expect(rate("gosec", "")).toEqual({ severity: "unrated" });
    expect(rate("gosec", "catastrophic")).toEqual({ severity: "unrated", word: "catastrophic" });
    expect(rate("gosec", "constructor")).toEqual({ severity: "unrated", word: "constructor" });
    expect(rate("no-such-gate", "high")).toEqual({ severity: "unrated", word: "high" });
  });
});
