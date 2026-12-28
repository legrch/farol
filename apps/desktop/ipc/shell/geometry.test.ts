import { expect, it } from "vitest";
import { clampPageListWidth, isCompactShell, shellRailWidth } from "./geometry";

it("includes the 850px boundary in the compact layout", () => {
  expect(isCompactShell(850)).toBe(true);
  expect(isCompactShell(851)).toBe(false);
  expect(shellRailWidth(850)).toBe(58);
  expect(shellRailWidth(851)).toBe(62);
});

it("clamps a page list width and falls back on a non-number", () => {
  expect(clampPageListWidth(10)).toBe(152);
  expect(clampPageListWidth(1000)).toBe(288);
  expect(clampPageListWidth(200.6)).toBe(201);
  expect(clampPageListWidth(Number.NaN)).toBe(232);
  expect(clampPageListWidth(Number.POSITIVE_INFINITY)).toBe(232);
});
