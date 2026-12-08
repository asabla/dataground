export class ResponseBodyLimitError extends Error {
  constructor() {
    super("Response body limit exceeded");
    this.name = "ResponseBodyLimitError";
  }
}

export async function readBounded(
  response: Response,
  maximum: number,
  signal: AbortSignal,
): Promise<Uint8Array<ArrayBuffer>> {
  const length = response.headers.get("Content-Length");
  if (length !== null && (!/^(0|[1-9][0-9]*)$/u.test(length) || Number(length) > maximum)) {
    await response.body?.cancel().catch(() => {});
    throw new ResponseBodyLimitError();
  }
  if (!response.body) {
    signal.throwIfAborted();
    return new Uint8Array();
  }
  const reader = response.body.getReader();
  const bytes = new Uint8Array(maximum);
  let size = 0;
  let complete = false;
  const abort = () => {
    void reader.cancel().catch(() => {});
  };
  signal.addEventListener("abort", abort, { once: true });
  try {
    for (;;) {
      signal.throwIfAborted();
      const next = await reader.read();
      signal.throwIfAborted();
      if (next.done) break;
      if (size + next.value.byteLength > maximum) throw new ResponseBodyLimitError();
      bytes.set(next.value, size);
      size += next.value.byteLength;
    }
    complete = true;
    return bytes.slice(0, size);
  } finally {
    signal.removeEventListener("abort", abort);
    if (!complete) await reader.cancel().catch(() => {});
    reader.releaseLock();
    bytes.fill(0);
  }
}
