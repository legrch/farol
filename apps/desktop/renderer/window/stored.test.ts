import { afterEach, expect, it, vi } from "vitest";
import { defaultNavigationShortcuts } from "../../ipc/shell/shortcuts";
import type { Appearance } from "../contract/snapshot";
import {
  keepAppearance,
  keepShortcuts,
  restoreAppearance,
  restoreShortcuts,
} from "./stored";

const storage = () => localStorage;
const denied = (): Storage => {
  throw new Error("DENIED");
};
const APPEARANCE = "farol.appearance.v1";
const SHORTCUTS = "farol.navigation-shortcuts.v1";
const appearance: Appearance = {
  theme: "light",
  accent: "iris",
  font: "geist",
};

afterEach(() => localStorage.clear());

it("keeps each preference under its own key", () => {
  keepAppearance(storage, appearance);
  keepShortcuts(storage, defaultNavigationShortcuts);
  expect(JSON.parse(localStorage.getItem(APPEARANCE)!)).toEqual(appearance);
  expect(JSON.parse(localStorage.getItem(SHORTCUTS)!)).toEqual(
    defaultNavigationShortcuts,
  );
});

it("goes on where storage cannot be reached", async () => {
  const apply = vi.fn(async () => {});
  expect(() => keepAppearance(denied, appearance)).not.toThrow();
  expect(() => keepShortcuts(denied, defaultNavigationShortcuts)).not.toThrow();
  restoreAppearance(denied, apply);
  await restoreShortcuts(denied, apply);
  expect(apply).not.toHaveBeenCalled();
});

it.each([
  [appearance, appearance],
  [
    { theme: "graphite", accent: "cobalt", font: "system", more: 1 },
    { theme: "graphite", accent: "cobalt", font: "system" },
  ],
  [
    { theme: "system", accent: "amber", font: "system" },
    { theme: "system", accent: "amber", font: "system" },
  ],
  [{ ...appearance, theme: "dark" }, null],
  [{ ...appearance, accent: "red" }, null],
  [{ ...appearance, font: "serif" }, null],
  [{ ...appearance, theme: ["light"] }, null],
  [{ ...appearance, accent: ["iris"] }, null],
  [{ ...appearance, font: ["geist"] }, null],
  [{ accent: "iris", font: "geist" }, null],
  [{ theme: "light", font: "geist" }, null],
  [{ theme: "light", accent: "iris" }, null],
  ["light", null],
  [null, null],
])("restores only a whole appearance: %j", (stored, applied) => {
  localStorage.setItem(APPEARANCE, JSON.stringify(stored));
  const apply = vi.fn();
  restoreAppearance(storage, apply);
  expect(apply.mock.calls).toEqual(applied ? [[applied]] : []);
});

it("restores no appearance from nothing or from broken text", () => {
  const apply = vi.fn();
  restoreAppearance(storage, apply);
  localStorage.setItem(APPEARANCE, "{");
  restoreAppearance(storage, apply);
  expect(apply).not.toHaveBeenCalled();
});

it.each([
  [JSON.stringify(defaultNavigationShortcuts), 1],
  [JSON.stringify({ home: 9 }), 0],
  ["{", 0],
  [null, 0],
])("restores shortcuts from %s %i times", async (stored, times) => {
  if (stored !== null) localStorage.setItem(SHORTCUTS, stored);
  const apply = vi.fn(async () => {});
  await restoreShortcuts(storage, apply);
  expect(apply).toHaveBeenCalledTimes(times);
});

it("swallows what applying a preference throws", async () => {
  localStorage.setItem(APPEARANCE, JSON.stringify(appearance));
  localStorage.setItem(SHORTCUTS, JSON.stringify(defaultNavigationShortcuts));
  expect(() =>
    restoreAppearance(storage, () => {
      throw new Error("REFUSED");
    }),
  ).not.toThrow();
  await expect(
    restoreShortcuts(storage, async () => {
      throw new Error("REFUSED");
    }),
  ).resolves.toBeUndefined();
});
