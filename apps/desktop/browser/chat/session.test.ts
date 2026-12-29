import { expect, it } from "vitest";
import { previous } from "./session";

it("rejects a partial previous turn and distinguishes a fresh conversation", () => {
  expect(previous("", "")).toBeNull();
  expect(() => previous("user", "")).toThrow("chat_browser_previous_pair");
  expect(() => previous("", "reply")).toThrow("chat_browser_previous_pair");
  expect(previous("user", "reply")).toEqual({
    userTurnId: "user",
    replyId: "reply",
  });
});
