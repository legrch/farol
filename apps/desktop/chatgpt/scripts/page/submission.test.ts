import { expect, it } from "vitest";
import { runInNewContext } from "node:vm";
import { prepareTaskScript, activateTaskScript } from "./submission";

it("refuses preparation and activation on a different document", () => {
  for (const script of [
    prepareTaskScript("prompt", "first"),
    activateTaskScript("first"),
  ]) {
    expect(runInNewContext(script, { location: { href: "second" } })).toEqual({
      navigated: true,
    });
  }
});
