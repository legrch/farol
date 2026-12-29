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

it.each([
  ["a text in a composer that is not shown", { value: "mine" }, {}, "held"],
  ["a staged file", {}, { files: [1] }, "held"],
  [
    "an empty composer that is not shown",
    { value: "" },
    { files: [] },
    "clean",
  ],
])("answers for %s", (_name, composer, input, answer) => {
  expect(
    runInNewContext(composerHoldsContentProbe("Farol"), {
      document: {
        querySelectorAll: (selector: string) =>
          selector.includes("file") ? [input] : [composer],
      },
      HTMLElement: class {},
    }),
  ).toBe(answer);
});
