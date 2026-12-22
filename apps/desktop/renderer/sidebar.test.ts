import { expect, it } from "vitest";
import { sidebarWidth } from "./sidebar";

it("keeps compact windows on the rail whatever the label preference", () => {
  expect(sidebarWidth(true, true)).toBe(58);
  expect(sidebarWidth(false, true)).toBe(58);
  expect(sidebarWidth(false, false)).toBe(62);
  expect(sidebarWidth(true, false)).toBe(214);
});
