import { expect, it } from "vitest";
import { concernsApp, readsAppTest } from "./kinds";

it("knows the commands about the app, and those that only look again", () => {
  const seen = (
    [
      "connector.select-chatgpt-app",
      "connector.verify-app",
      "connector.verify-separate-app",
      "connector.check-attachment",
      "connector.test-connection",
    ] as const
  ).map((kind) => [concernsApp(kind), readsAppTest(kind)]);
  expect(seen).toEqual([
    [true, false],
    [true, false],
    [true, true],
    [true, true],
    [false, false],
  ]);
});
