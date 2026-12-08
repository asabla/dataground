import { expect, it } from "vitest";
import { compareTimestamps, durationAtMostMilliseconds, isTimestamp } from "./timestamps";

it("preserves fractional order across precisions, offsets and the Unix epoch", () => {
  for (const [older, newer] of [
    ["2026-10-29T08:00:00.000001Z", "2026-10-29T08:00:00.000002Z"],
    ["2026-10-29T08:00:00.001Z", "2026-10-29T08:00:00.001000001Z"],
    ["2026-10-29T08:00:00.999999999Z", "2026-10-29T08:00:01Z"],
    ["2026-10-29T09:00:00.000001+01:00", "2026-10-29T08:00:00.000002Z"],
    ["1969-12-31T23:59:59.999999998Z", "1969-12-31T23:59:59.999999999Z"],
  ] as const) {
    expect(compareTimestamps(older, newer)).toBeLessThan(0);
    expect(compareTimestamps(newer, older)).toBeGreaterThan(0);
  }
  for (const [left, right] of [
    ["2026-10-29T08:00:00Z", "2026-10-29T08:00:00.000000000Z"],
    ["2026-10-29T08:00:00.0012Z", "2026-10-29T09:00:00.001200000+01:00"],
  ] as const)
    expect(compareTimestamps(left, right)).toBe(0);
});

it("validates the calendar and bounded wire precision before comparison", () => {
  for (const value of [
    "2000-02-29T12:34:56Z",
    "0000-02-29T00:00:00Z",
    "2026-12-08T23:59:59.123456789+01:00",
    "1969-12-31T23:59:59.999999999Z",
  ])
    expect(isTimestamp(value)).toBe(true);
  for (const value of [
    "1900-02-29T12:34:56Z",
    "2026-02-30T12:00:00Z",
    "2026-04-31T12:00:00Z",
    "2026-01-00T12:00:00Z",
    "2026-13-01T12:00:00Z",
    "2026-01-01T24:00:00Z",
    "2026-01-01T12:00:60Z",
    "2026-01-01T12:00:00+24:00",
    "2026-01-01T12:00:00.1234567890Z",
    "2026-01-01T12:00:00",
    null,
  ])
    expect(isTimestamp(value)).toBe(false);
});

it("enforces exact duration boundaries without rounding fractions", () => {
  const start = "2026-12-08T10:00:00.000000001Z";
  expect(durationAtMostMilliseconds(start, "2026-12-08T11:15:00.000000001+01:00", 900000)).toBe(
    true,
  );
  expect(durationAtMostMilliseconds(start, "2026-12-08T10:15:00.000000002Z", 900000)).toBe(false);
  expect(durationAtMostMilliseconds(start, "2026-12-08T10:00:00Z", 900000)).toBe(false);
});
