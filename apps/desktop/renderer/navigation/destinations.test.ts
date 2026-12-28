import { expect, it } from "vitest";
import { validNavigation } from "./destinations";

it("admits only what the window has a page for", () => {
  expect(validNavigation({})).toBe(true);
  expect(validNavigation({ area: "setup", setupStep: "folders" })).toBe(true);
  for (const unknown of [
    { area: "model" },
    { page: "advanced" },
    { setupStep: "finish" },
    { homeView: "tasks" },
  ])
    expect(validNavigation(unknown as never)).toBe(false);
});
