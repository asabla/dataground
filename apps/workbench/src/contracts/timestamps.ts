// The API is emitted by Go and PostgreSQL, which retain up to nine fractional
// digits. Validate the calendar before converting; Date.parse normalizes some
// impossible dates and discards sub-millisecond information.
const timestampPattern =
  /^(\d{4})-(\d{2})-(\d{2})T(?:[01]\d|2[0-3]):[0-5]\d:[0-5]\d(?:\.(\d{1,9}))?(?:Z|[+-](?:[01]\d|2[0-3]):[0-5]\d)$/u;

function leapYear(year: number): boolean {
  return year % 4 === 0 && (year % 100 !== 0 || year % 400 === 0);
}

function epochNanoseconds(value: string): bigint | undefined {
  const parts = timestampPattern.exec(value);
  if (!parts) return undefined;
  const year = Number(parts[1]);
  const month = Number(parts[2]);
  const day = Number(parts[3]);
  const monthDays = [31, leapYear(year) ? 29 : 28, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31];
  if (day < 1 || day > (monthDays[month - 1] ?? 0)) return undefined;
  const milliseconds = Date.parse(value);
  if (!Number.isFinite(milliseconds)) return undefined;
  // floor rather than truncate to retain the correct second before the epoch.
  const seconds = BigInt(Math.floor(milliseconds / 1000));
  const fraction = BigInt((parts[4] ?? "").padEnd(9, "0"));
  return seconds * 1_000_000_000n + fraction;
}

export function isTimestamp(value: unknown): value is string {
  return typeof value === "string" && epochNanoseconds(value) !== undefined;
}

function requireTimestamp(value: string): bigint {
  const instant = epochNanoseconds(value);
  if (instant === undefined) throw new RangeError("Invalid API timestamp");
  return instant;
}

// Callers validate timestamps at the contract boundary before comparing them.
export function compareTimestamps(left: string, right: string): number {
  const a = requireTimestamp(left);
  const b = requireTimestamp(right);
  return a < b ? -1 : a > b ? 1 : 0;
}

export function durationAtMostMilliseconds(start: string, end: string, limit: number): boolean {
  const duration = requireTimestamp(end) - requireTimestamp(start);
  return duration >= 0n && duration <= BigInt(limit) * 1_000_000n;
}
