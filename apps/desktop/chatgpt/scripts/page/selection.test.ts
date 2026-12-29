import { expect, it } from "vitest";
import { runInNewContext } from "node:vm";
import { appSelectionPrelude } from "./selection";

it("preserves punctuation in an app name", () => {
  const name = 'A "quoted" app';
  expect(
    runInNewContext(appSelectionPrelude(name) + "\nrequiredAppName", {}),
  ).toBe(name);
});
