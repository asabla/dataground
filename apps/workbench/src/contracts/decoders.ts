import type { components } from "./openapi.gen";

export function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

// Go resource limits count UTF-8 bytes. Search text has a separate Unicode
// code-point contract; neither is the JavaScript UTF-16 string length.
export function isBoundedUtf8String(value: unknown, maximumBytes: number): value is string {
  return (
    typeof value === "string" &&
    value.isWellFormed() &&
    new TextEncoder().encode(value).byteLength <= maximumBytes
  );
}

export function isNonEmptyUtf8String(
  value: unknown,
  maximumBytes: number,
  pattern?: RegExp,
): value is string {
  return (
    isBoundedUtf8String(value, maximumBytes) &&
    value.length > 0 &&
    (pattern === undefined || pattern.test(value))
  );
}

export function isBoundedCodePointString(
  value: unknown,
  maximumCodePoints: number,
): value is string {
  return (
    typeof value === "string" &&
    value.isWellFormed() &&
    Array.from(value).length <= maximumCodePoints
  );
}

export function isPositiveInteger(value: unknown): value is number {
  return typeof value === "number" && Number.isSafeInteger(value) && value >= 1;
}

export function isNonnegativeInteger(value: unknown): value is number {
  return typeof value === "number" && Number.isSafeInteger(value) && value >= 0;
}

type SafeError = Pick<
  components["schemas"]["Error"],
  "code" | "message" | "correlationId" | "retryable"
>;

const errorCodePattern = /^[A-Z][A-Z0-9_]{2,63}$/u;

// Project only the fields the UI can display. Generated types describe the
// contract but do not establish that a received JSON value implements it.
export function decodeSafeError(value: unknown): SafeError | undefined {
  if (
    !isRecord(value) ||
    !isNonEmptyUtf8String(value.code, 64, errorCodePattern) ||
    !isNonEmptyUtf8String(value.message, 512) ||
    value.message.includes("\0") ||
    !isNonEmptyUtf8String(value.correlationId, 128) ||
    value.correlationId.includes("\0") ||
    typeof value.retryable !== "boolean"
  )
    return undefined;
  return {
    code: value.code,
    message: value.message,
    correlationId: value.correlationId,
    retryable: value.retryable,
  };
}

export function decodeErrorEnvelope(value: unknown): SafeError | undefined {
  return isRecord(value) ? decodeSafeError(value.error) : undefined;
}
