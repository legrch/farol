import { expect, it } from "vitest";
import { startUpdatesWindow } from "./entry";

it("refuses a document with no place to draw in", () => {
  document.body.replaceChildren();
  expect(() => startUpdatesWindow()).toThrow("RENDERER_ROOT_MISSING");
});
