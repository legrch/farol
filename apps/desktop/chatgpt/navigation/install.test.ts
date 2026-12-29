import { expect, it } from "vitest";
import { installWait } from "./install";

it("only the latest install can claim a pending load once", () => {
  const wait = installWait();
  const initial = wait.begin(true);
  const replacement = wait.begin(false);
  expect(wait.claim(initial)).toBe(false);
  expect(wait.claim(replacement)).toBe(true);
  expect(wait.claim(replacement)).toBe(false);
  const abandoned = wait.begin(true);
  wait.end();
  expect(wait.claim(abandoned)).toBe(false);
});
