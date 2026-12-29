import { expect, it } from "vitest";
import { runInNewContext } from "node:vm";
import { composerHoldsContentProbe } from "./draft";

it("treats a missing composer as held", () => {
  expect(
    runInNewContext(composerHoldsContentProbe("Farol"), {
      document: { querySelector: () => null, querySelectorAll: () => [] },
      HTMLElement: class {},
    }),
  ).toBe("held");
});
