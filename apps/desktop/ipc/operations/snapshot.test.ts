import { expect, it } from "vitest";
import { rebuiltRows } from "./snapshot";

it("rebuilds rows from kept stretches and new rows", () => {
  expect(rebuiltRows(["a", "b", "c"], [[1, 2], "d"])).toEqual(["b", "c", "d"]);
});
