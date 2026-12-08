import { expect, it } from "vitest";
import { ResponseBodyLimitError, readBounded } from "./response";

it("reads an ordinary response within the configured byte budget", async () => {
  const result = await readBounded(new Response("hello"), 5, new AbortController().signal);
  expect(new TextDecoder().decode(result)).toBe("hello");
});

it("reports the configured limit", async () => {
  await expect(
    readBounded(new Response("hello"), 4, new AbortController().signal),
  ).rejects.toBeInstanceOf(ResponseBodyLimitError);
});

it("cancels the pending read when its owner aborts", async () => {
  const controller = new AbortController();
  let cancelled = false;
  const response = new Response(
    new ReadableStream({
      cancel() {
        cancelled = true;
      },
    }),
  );
  const reading = readBounded(response, 8, controller.signal);
  controller.abort();
  await expect(reading).rejects.toHaveProperty("name", "AbortError");
  expect(cancelled).toBe(true);
  expect(response.body?.locked).toBe(false);
});
