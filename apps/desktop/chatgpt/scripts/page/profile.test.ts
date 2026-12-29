import { expect, it } from "vitest";
import { instantModelLabelPattern } from "./profile";

it("accepts a selected Instant model only as a whole label", () => {
  expect(instantModelLabelPattern.test("GPT-5 Instant")).toBe(true);
  expect(instantModelLabelPattern.test("GPT-5 Instant Pro")).toBe(false);
});
