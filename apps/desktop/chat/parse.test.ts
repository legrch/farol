import { describe, expect, it } from "vitest";
import { parseSummaryOutput } from "./parse";

describe("summary output parsing", () => {
  it("parses one JSON value", () => {
    expect(parseSummaryOutput('{"goal":"one"}')).toEqual({
      ok: true,
      candidate: { goal: "one" },
    });
    expect(parseSummaryOutput("null")).toEqual({ ok: true, candidate: null });
  });

  it("refuses text that is not JSON", () => {
    for (const text of [
      "",
      "goal",
      "{",
      '```json\n{"goal":"one"}\n```',
      '{"a":1} tail',
    ]) {
      expect(parseSummaryOutput(text)).toEqual({ ok: false });
    }
  });

  it("treats a missing output as the empty string", () => {
    expect(parseSummaryOutput(undefined)).toEqual({ ok: false });
    expect(parseSummaryOutput(null)).toEqual({ ok: false });
  });
});
