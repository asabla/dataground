import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";
import cases from "../../../../contracts/fixtures/semantic-parity.json";
import { parseInvocationEventStream } from "../events/client";
import { replayReference } from "../events/fixtures";
import { matchesQuestion, validQuestionAnswers, validQuestionPrompts } from "../questions/client";
import { questionReference } from "../questions/fixtures";
import { isRecord } from "./decoders";
import { compareTimestamps } from "./timestamps";

function fixture(file: string): unknown {
  return JSON.parse(
    readFileSync(new URL(`../../../../contracts/fixtures/${file}`, import.meta.url), "utf8"),
  );
}

describe("shared contract semantics", () => {
  it.each(cases.events)("interprets $file as an event envelope", ({ file, valid }) => {
    const event = fixture(file);
    if (!isRecord(event) || typeof event.sequence !== "number" || typeof event.type !== "string") {
      throw new Error(`Fixture ${file} cannot be framed as an event`);
    }
    const body = `id: ${event.sequence}\nevent: ${event.type}\ndata: ${JSON.stringify(event)}\n\n`;
    const decoded = parseInvocationEventStream(body, replayReference, event.sequence - 1);
    expect(decoded.ok).toBe(valid);
    if (decoded.ok) {
      expect(decoded.cursor).toBe(event.sequence);
      expect(decoded.events).toStrictEqual([event]);
      const first = decoded.events[0];
      if (!first) throw new Error("Missing decoded event");
      expect(compareTimestamps(first.occurredAt, first.recordedAt)).toBe(-1);
    }
  });

  it("preserves pending state and validates the same answer and title cases", () => {
    const question = fixture(cases.pendingQuestion);
    if (!matchesQuestion(question, questionReference)) throw new Error("Invalid pending fixture");
    expect([question.state, question.version]).toEqual(["pending", 1]);
    expect(Object.hasOwn(question, "answeredAt")).toBe(false);
    expect(Object.hasOwn(question, "closedAt")).toBe(false);
    for (const { file, valid } of cases.questionAnswers) {
      const request = fixture(file);
      if (!isRecord(request)) throw new Error(`Invalid answer fixture ${file}`);
      expect(validQuestionAnswers(question.questions, request.answers), file).toBe(valid);
    }
    for (const { character, count, valid } of cases.questionTitles) {
      const prompts = question.questions.map((prompt, index) =>
        index === 0 ? { ...prompt, title: character.repeat(count) } : prompt,
      );
      expect(validQuestionPrompts(prompts), `${count} copies of ${character}`).toBe(valid);
    }
  });
});
