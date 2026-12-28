import { expect, it } from "vitest";
import {
  ReadConversationCursorSchema,
  ReadConversationHandleSchema,
  ReadConversationPromptSchema,
} from "./conversation";

it("admits printable handles, exact uint64 cursors and a non-blank prompt", () => {
  expect(ReadConversationHandleSchema.safeParse("a b").success).toBe(false);
  expect(ReadConversationHandleSchema.safeParse("x".repeat(121)).success).toBe(
    false,
  );
  expect(
    ReadConversationCursorSchema.safeParse("18446744073709551615").success,
  ).toBe(true);
  expect(
    ReadConversationCursorSchema.safeParse("18446744073709551616").success,
  ).toBe(false);
  expect(ReadConversationPromptSchema.safeParse("  ").success).toBe(false);
  expect(ReadConversationPromptSchema.safeParse("x".repeat(8193)).success).toBe(
    false,
  );
});
