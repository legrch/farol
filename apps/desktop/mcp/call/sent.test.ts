import { expect, it } from "vitest";
import { sentEffects } from "./sent.ts";

it("forgets an ID only once every call under it was refused", () => {
  const effects = sentEffects();
  const first = effects.mark("write one");
  const second = effects.mark("write one");
  expect([first.resent, second.resent]).toEqual([false, true]);
  effects.settle("write one", first.mark, "refused");
  expect(effects.has("write one")).toBe(true);
  effects.settle("write one", second.mark, "unavailable");
  expect(effects.has("write one")).toBe(false);
});

it.each(["ok", "unknown", undefined])("keeps the ID after %s", (status) => {
  const effects = sentEffects();
  effects.settle("write one", effects.mark("write one").mark, status);
  expect(effects.has("write one")).toBe(true);
});

it("holds 1024 IDs and evicts the oldest", () => {
  const effects = sentEffects();
  for (let n = 0; n < 1025; n++) effects.mark(`write ${n}`);
  expect(effects.has("write 0")).toBe(false);
  expect(effects.has("write 1")).toBe(true);
});
