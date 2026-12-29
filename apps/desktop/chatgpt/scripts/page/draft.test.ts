import { expect, it } from "vitest";
import { runInNewContext } from "node:vm";
import { composerHoldsContentProbe } from "./draft";

it("finds nothing to lose on a page without a composer", () => {
  expect(
    runInNewContext(composerHoldsContentProbe("Farol"), {
      document: { querySelector: () => null, querySelectorAll: () => [] },
      HTMLElement: class {},
    }),
  ).toBe("clean");
});
