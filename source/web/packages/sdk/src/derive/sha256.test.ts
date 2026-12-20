import { describe, expect, it } from "vitest";
import { sha256Hex } from "./sha256.ts";

// The FIPS 180-4 two-block input: every four-letter window of the alphabet, a to q.
const letters = Array.from({ length: 17 }, (_, i) => String.fromCharCode(97 + i));
const twoBlockVector = Array.from({ length: 14 }, (_, i) => letters.slice(i, i + 4).join("")).join("");

const webcrypto = async (text: string) => {
  const digest = await globalThis.crypto.subtle.digest("SHA-256", new TextEncoder().encode(text));
  return Array.from(new Uint8Array(digest), (b) => b.toString(16).padStart(2, "0")).join("");
};

describe("sha256Hex", () => {
  it("matches the FIPS 180-4 vector inputs", async () => {
    for (const text of ["", "abc", twoBlockVector]) {
      expect(sha256Hex(text)).toBe(await webcrypto(text));
    }
  });

  it("pads every length across the one- and two-block boundaries", async () => {
    for (const n of [54, 55, 56, 57, 63, 64, 65, 119, 120, 128, 200]) {
      const text = "a".repeat(n);
      expect(sha256Hex(text)).toBe(await webcrypto(text));
    }
  });

  it("hashes the UTF-8 bytes of non-ASCII text", async () => {
    const text = "ünïcödé — 指纹 🔑\u0000path";
    expect(sha256Hex(text)).toBe(await webcrypto(text));
  });
});
