import { expect, it } from "vitest";
import { limitEndTime } from "./limit";

it("names the first whole minute at which the limit is over", () => {
  const minute = Date.UTC(2026, 9, 22, 10, 30);
  expect(limitEndTime(minute - 59_999)).toBe(limitEndTime(minute));
  expect(limitEndTime(minute + 1)).toBe(limitEndTime(minute + 60_000));
  expect(limitEndTime(minute + 1)).not.toBe(limitEndTime(minute));
});
