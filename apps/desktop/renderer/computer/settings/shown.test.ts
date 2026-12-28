import { expect, it } from "vitest";
import { savedWhole } from "./shown";

it("counts what the settings document holds, and no effect beyond it", () => {
  expect(savedWhole("computer.rename")).toBe(true);
  expect(savedWhole("setup.progress")).toBe(true);
  expect(savedWhole("connector.start")).toBe(false);
  expect(savedWhole("computer.verify-workspace")).toBe(false);
  expect(savedWhole(undefined)).toBe(false);
});
