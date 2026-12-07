// An instant is a record's `at`, read the way Go's encoding/json reads a
// time.Time: an RFC 3339 timestamp with an optional fraction of up to nine
// digits. Two instants are compared by their nanoseconds since the epoch, never
// by their text: "09:00:00.5Z" and "09:00:00.25Z" sort the wrong way round as
// strings, and the same moment written with two offsets is two strings.
export interface Instant {
  // nanos is the instant's nanoseconds since 1970-01-01T00:00:00Z.
  nanos: bigint;
  // text is the instant in the form Go writes a time.Time it parsed in: the
  // offset it was written with ("Z" for a zero one) and the fraction with its
  // trailing zeros dropped, absent when it is zero. A derived `at` carries this
  // text, so it agrees byte for byte with what the Go reader writes.
  text: string;
}

const rfc3339 = /^(\d{4})-(\d{2})-(\d{2})T(\d{2}):(\d{2}):(\d{2})(?:\.(\d+))?(Z|[+-]\d{2}:\d{2})$/;

const nanosPerSecond = 1_000_000_000n;

// zeroInstant is what Go decodes a record with no `at` as: time.Time's zero
// value, which sorts ahead of every recorded instant.
export const zeroInstant: Instant = {
  nanos: daysFromCivil(1, 1, 1) * 86_400n * nanosPerSecond,
  text: "0001-01-01T00:00:00Z",
};

// daysFromCivil is the number of days from 1970-01-01 to the given proleptic
// Gregorian date. Date.UTC is not used because it reads a year below 100 as
// one in the twentieth century.
function daysFromCivil(year: number, month: number, day: number): bigint {
  const y = month <= 2 ? year - 1 : year;
  const era = Math.floor(y / 400);
  const yoe = y - era * 400;
  const mp = (month + 9) % 12;
  const doy = Math.floor((153 * mp + 2) / 5) + day - 1;
  const doe = yoe * 365 + Math.floor(yoe / 4) - Math.floor(yoe / 100) + doy;
  return BigInt(era * 146_097 + doe - 719_468);
}

function daysIn(year: number, month: number): number {
  if (month === 2) {
    const leap = (year % 4 === 0 && year % 100 !== 0) || year % 400 === 0;
    return leap ? 29 : 28;
  }
  return [4, 6, 9, 11].includes(month) ? 30 : 31;
}

// parseInstant reads an RFC 3339 timestamp, and answers undefined for text Go's
// encoding/json would refuse to decode as a time.Time: a field out of range, a
// date that does not exist, or no offset. A fraction longer than nine digits is
// truncated to nanoseconds, as Go truncates it.
export function parseInstant(text: string): Instant | undefined {
  const m = rfc3339.exec(text);
  if (!m) {
    return undefined;
  }
  const [, ys, mos, ds, hs, mis, ss, frac, zone] = m as unknown as [string, string, string, string, string, string, string, string | undefined, string];
  const year = Number(ys);
  const month = Number(mos);
  const day = Number(ds);
  const hour = Number(hs);
  const minute = Number(mis);
  const second = Number(ss);
  if (month < 1 || month > 12 || day < 1 || day > daysIn(year, month) || hour > 23 || minute > 59 || second > 59) {
    return undefined;
  }
  let offsetMinutes = 0;
  if (zone !== "Z") {
    // Go's RFC 3339 parser bounds a numeric offset at 24 hours and 60 minutes.
    const oh = Number(zone.slice(1, 3));
    const om = Number(zone.slice(4, 6));
    if (oh > 24 || om > 60) {
      return undefined;
    }
    offsetMinutes = (zone[0] === "-" ? -1 : 1) * (oh * 60 + om);
  }
  const digits = (frac ?? "").slice(0, 9).padEnd(9, "0");
  const seconds =
    daysFromCivil(year, month, day) * 86_400n + BigInt(hour * 3600 + minute * 60 + second) - BigInt(offsetMinutes * 60);
  const nanos = seconds * nanosPerSecond + BigInt(digits);

  const trimmed = digits.replace(/0+$/, "");
  const offset = offsetMinutes === 0 ? "Z" : zone;
  return { nanos, text: `${ys}-${mos}-${ds}T${hs}:${mis}:${ss}${trimmed === "" ? "" : `.${trimmed}`}${offset}` };
}

// compareInstants orders two instants by the moment they name, whatever offset
// or fraction length each was written with.
export function compareInstants(a: Instant, b: Instant): number {
  return a.nanos < b.nanos ? -1 : a.nanos > b.nanos ? 1 : 0;
}
