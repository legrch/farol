import { describe, expect, it } from "vitest";
import {
  ChatHistoryReplySchema,
  ChatHistoryValueSchema,
  sameHistoryContext,
} from "./history";

const context = { profileId: "profile", backendGeneration: "current" };
const entry = (operationId: string, backendGeneration = "old") => ({
  key: { backendGeneration, operationId },
  turnId: "turn",
  turnGeneration: "1",
  resultId: "result",
  conversationId: "conversation",
});
const page = (entries: unknown[], total = entries.length) => ({
  kind: "page",
  offset: 0,
  total,
  entries,
});

describe("stored Chat history replies", () => {
  it("requires exactly the page the total promises, without duplicates", () => {
    expect(ChatHistoryValueSchema.safeParse(page([entry("a")])).success).toBe(
      true,
    );
    for (const value of [
      page([entry("a")], 2),
      page([entry("a"), entry("a")]),
      { ...page([]), offset: 1 },
    ])
      expect(ChatHistoryValueSchema.safeParse(value).success).toBe(false);
  });

  it("bounds a stored text in bytes and refuses a lone surrogate", () => {
    const parse = (text: string) =>
      ChatHistoryValueSchema.safeParse({
        kind: "result",
        entry: entry("a"),
        text,
      }).success;
    expect(parse("я".repeat(4096))).toBe(true);
    expect(parse("я".repeat(4097))).toBe(false);
    expect(parse("\ud800")).toBe(false);
  });

  it("never presents the current generation's work as history", () => {
    const parse = (generation: string) =>
      ChatHistoryReplySchema.safeParse({
        context,
        value: page([entry("a", generation)]),
      }).success;
    expect(parse("old")).toBe(true);
    expect(parse("current")).toBe(false);
  });

  it("matches a context only on both identities", () => {
    expect(sameHistoryContext(context, { ...context })).toBe(true);
    expect(sameHistoryContext(context, { ...context, profileId: "x" })).toBe(
      false,
    );
    expect(
      sameHistoryContext(context, { ...context, backendGeneration: "x" }),
    ).toBe(false);
    expect(sameHistoryContext(null, null)).toBe(false);
  });
});
