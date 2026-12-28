import { expect, it } from "vitest";
import { signInOpenSaid } from "./words";

it("sends the owner back to Setup only while it is not done", () => {
  expect(signInOpenSaid(false)).toBe(
    "Sign-in is already open in ChatGPT. Finish there, then check it in Setup.",
  );
  expect(signInOpenSaid(true)).toBe(
    "Sign-in is already open in ChatGPT. Finish there.",
  );
});
