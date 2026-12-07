import type { History } from "./index.ts";

// Break is a point in the history where records are missing.
export interface Break {
  // at and commit are the record the break lies before.
  at: string;
  commit: string;
  // previous is the entry ordered before the break, absent when none is.
  previous?: string;
  // recorded says a gap record names this break.
  recorded: boolean;
  // mismatch says the entry at commit names a parent that is not previous.
  mismatch: boolean;
  // reason is the gap record's own explanation, absent when none was recorded.
  reason?: string;
}

// breaks is every break in the history, in order.
//
// A break is a gap record, or an entry whose parent is not the previous entry's
// commit. The first record is never one: there is nothing before it to be
// missing. A gap and the entry beside it, naming one commit at one instant, are
// one break that is both recorded and a mismatch when both hold; a gap with no
// entry beside it, and an entry whose parent the history never recorded, are a
// break each.
export function breaks(h: History): Break[] {
  const out: Break[] = [];
  let previous: string | undefined;
  h.records.forEach(({ record, at }, i) => {
    if (i === 0) {
      if (record.kind === "entry") {
        previous = record.commit;
      }
      return;
    }
    const last = out[out.length - 1];
    const joins = last !== undefined && last.commit === record.commit && last.at === at.text;
    if (record.kind === "gap") {
      out.push(breakAt(at.text, record.commit, previous, true, false, record.gap?.reason));
    } else if (record.kind === "entry") {
      if (previous !== undefined && (record.parent ?? "") !== previous) {
        if (joins) {
          last.mismatch = true;
        } else {
          out.push(breakAt(at.text, record.commit, previous, false, true, undefined));
        }
      }
      previous = record.commit;
    }
  });
  return out;
}

// breakAt builds a Break holding only the optional fields that carry text, so
// it deep-equals what Go writes with those fields omitted when empty.
function breakAt(
  at: string,
  commit: string,
  previous: string | undefined,
  recorded: boolean,
  mismatch: boolean,
  reason: string | undefined,
): Break {
  const b: Break = { at, commit, recorded, mismatch };
  if (previous) {
    b.previous = previous;
  }
  if (reason) {
    b.reason = reason;
  }
  return b;
}
