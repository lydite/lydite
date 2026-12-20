// FIPS 180-4 round constants: the first 32 bits of the fractional parts of the
// cube roots of the first 64 primes.
const K = new Uint32Array([
  0x428a2f98, 0x71374491, 0xb5c0fbcf, 0xe9b5dba5, 0x3956c25b, 0x59f111f1, 0x923f82a4, 0xab1c5ed5, 0xd807aa98,
  0x12835b01, 0x243185be, 0x550c7dc3, 0x72be5d74, 0x80deb1fe, 0x9bdc06a7, 0xc19bf174, 0xe49b69c1, 0xefbe4786,
  0x0fc19dc6, 0x240ca1cc, 0x2de92c6f, 0x4a7484aa, 0x5cb0a9dc, 0x76f988da, 0x983e5152, 0xa831c66d, 0xb00327c8,
  0xbf597fc7, 0xc6e00bf3, 0xd5a79147, 0x06ca6351, 0x14292967, 0x27b70a85, 0x2e1b2138, 0x4d2c6dfc, 0x53380d13,
  0x650a7354, 0x766a0abb, 0x81c2c92e, 0x92722c85, 0xa2bfe8a1, 0xa81a664b, 0xc24b8b70, 0xc76c51a3, 0xd192e819,
  0xd6990624, 0xf40e3585, 0x106aa070, 0x19a4c116, 0x1e376c08, 0x2748774c, 0x34b0bcb5, 0x391c0cb3, 0x4ed8aa4a,
  0x5b9cca4f, 0x682e6ff3, 0x748f82ee, 0x78a5636f, 0x84c87814, 0x8cc70208, 0x90befffa, 0xa4506ceb, 0xbef9a3f7,
  0xc67178f2,
]);

// at reads a word of a block-sized array, whose every index the rounds keep in range.
function at(a: Uint32Array, i: number): number {
  return a[i] as number;
}

function rotr(x: number, n: number): number {
  return (x >>> n) | (x << (32 - n));
}

// expand is message-schedule word t, for t of 16 or more, from the words before it.
function expand(w: Uint32Array, t: number): number {
  const w15 = at(w, t - 15);
  const w2 = at(w, t - 2);
  const s0 = rotr(w15, 7) ^ rotr(w15, 18) ^ (w15 >>> 3);
  const s1 = rotr(w2, 17) ^ rotr(w2, 19) ^ (w2 >>> 10);
  return at(w, t - 16) + s0 + at(w, t - 7) + s1;
}

// sha256Hex answers the SHA-256 of text's UTF-8 bytes as lowercase hex. It is
// synchronous and needs no `crypto.subtle`, which a page outside a secure
// context does not have.
export function sha256Hex(text: string): string {
  const bytes = new TextEncoder().encode(text);
  // The message, a 0x80 byte, zero padding, and the 64-bit bit length, filling whole 64-byte blocks.
  const padded = new Uint8Array(Math.ceil((bytes.length + 9) / 64) * 64);
  padded.set(bytes);
  padded[bytes.length] = 0x80;
  const view = new DataView(padded.buffer);
  view.setBigUint64(padded.length - 8, BigInt(bytes.length) * 8n);

  const h = new Uint32Array([
    0x6a09e667, 0xbb67ae85, 0x3c6ef372, 0xa54ff53a, 0x510e527f, 0x9b05688c, 0x1f83d9ab, 0x5be0cd19,
  ]);
  const w = new Uint32Array(64);
  for (let off = 0; off < padded.length; off += 64) {
    let a = at(h, 0);
    let b = at(h, 1);
    let c = at(h, 2);
    let d = at(h, 3);
    let e = at(h, 4);
    let f = at(h, 5);
    let g = at(h, 6);
    let k = at(h, 7);
    // One round per constant: the first 16 schedule words are the block's own,
    // each later one is expanded from the words before it.
    for (const [t, kt] of K.entries()) {
      w[t] = t < 16 ? view.getUint32(off + t * 4) : expand(w, t);
      const t1 = (k + (rotr(e, 6) ^ rotr(e, 11) ^ rotr(e, 25)) + ((e & f) ^ (~e & g)) + kt + at(w, t)) >>> 0;
      const t2 = ((rotr(a, 2) ^ rotr(a, 13) ^ rotr(a, 22)) + ((a & b) ^ (a & c) ^ (b & c))) >>> 0;
      k = g;
      g = f;
      f = e;
      e = (d + t1) >>> 0;
      d = c;
      c = b;
      b = a;
      a = (t1 + t2) >>> 0;
    }
    h.set([at(h, 0) + a, at(h, 1) + b, at(h, 2) + c, at(h, 3) + d, at(h, 4) + e, at(h, 5) + f, at(h, 6) + g, at(h, 7) + k]);
  }
  return Array.from(h, (x) => x.toString(16).padStart(8, "0")).join("");
}
