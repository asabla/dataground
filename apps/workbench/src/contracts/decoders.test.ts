import { expect, it } from "vitest";
import fixture from "../../../../contracts/fixtures/valid/error-envelope.json";
import { readInvocationApproval } from "../approvals/client";
import { replayInvocationEvents } from "../events/client";
import type { DataGroundClient } from "./client";
import {
  decodeErrorEnvelope,
  isBoundedCodePointString,
  isBoundedUtf8String,
  isNonEmptyUtf8String,
  isNonnegativeInteger,
  isPositiveInteger,
  isRecord,
} from "./decoders";

it("distinguishes byte limits, code-point limits and safe versions", () => {
  expect(isBoundedUtf8String("é", 2)).toBe(true);
  expect(isBoundedUtf8String("é", 1)).toBe(false);
  expect(isBoundedCodePointString("😀", 1)).toBe(true);
  expect(isBoundedUtf8String("😀", 3)).toBe(false);
  expect(isBoundedUtf8String("", 0)).toBe(true);
  expect(isNonEmptyUtf8String("", 0)).toBe(false);
  expect(isBoundedCodePointString("\ud800", 1)).toBe(false);
  expect(isBoundedUtf8String("\ud800", 3)).toBe(false);
  expect(isRecord([])).toBe(false);
  expect(isRecord(null)).toBe(false);
  expect(isPositiveInteger(Number.MAX_SAFE_INTEGER)).toBe(true);
  expect(isPositiveInteger(Number.MAX_SAFE_INTEGER + 1)).toBe(false);
  expect(isPositiveInteger(0)).toBe(false);
  expect(isNonnegativeInteger(0)).toBe(true);
  expect(isNonnegativeInteger("0")).toBe(false);
});

it("validates and projects the checked error contract fixture", () => {
  const { code, message, correlationId, retryable } = fixture.error;
  expect(decodeErrorEnvelope(fixture)).toEqual({ code, message, correlationId, retryable });
  expect(
    decodeErrorEnvelope({ error: { ...fixture.error, message: "é".repeat(256) } }),
  ).toBeDefined();
  expect(
    decodeErrorEnvelope({ error: { ...fixture.error, message: "é".repeat(257) } }),
  ).toBeUndefined();
  for (const error of [
    { ...fixture.error, retryable: "yes" },
    { ...fixture.error, correlationId: "" },
    { ...fixture.error, message: "invalid\0message" },
    { ...fixture.error, code: "invalid" },
    {},
  ])
    expect(decodeErrorEnvelope({ error })).toBeUndefined();
});

it("approval and replay clients use the same verified error projection", async () => {
  const reference = {
    isolationDomainId: "iso_00000000000000000001",
    invocationId: "inv_00000000000000000001",
    approvalId: "apr_00000000000000000001",
  };
  const read = (error: unknown) =>
    ({
      GET: async () => ({ error, response: new Response(null, { status: 403 }) }),
      fetchInvocationEvents: async () => new Response(JSON.stringify(error), { status: 403 }),
    }) as unknown as DataGroundClient;
  for (const error of [fixture, { error: { ...fixture.error, retryable: "not a boolean" } }]) {
    const approval = await readInvocationApproval(read(error), reference);
    const replay = await replayInvocationEvents(read(error), {
      isolationDomainId: reference.isolationDomainId,
      invocationId: reference.invocationId,
    });
    expect(approval.ok).toBe(false);
    expect(replay.ok).toBe(false);
    if (!approval.ok && !replay.ok) {
      const decoded = decodeErrorEnvelope(error);
      expect(approval.error.code).toBe(decoded?.code ?? "WORKBENCH_INVALID_RESPONSE");
      expect(replay.error.code).toBe(approval.error.code);
      expect(replay.error.retryable).toBe(approval.error.retryable);
    }
  }
});
