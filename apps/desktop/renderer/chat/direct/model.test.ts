import { expect, it } from "vitest";
import { directFixture } from "../../../../../tests/renderer/direct-fixture";
import { currentPreview, fenced } from "./model";

const of = (over: object = {}) => directFixture(over).facade.getSnapshot();

it("fences a window that already holds a conversation or a file preview", () => {
  expect(fenced(of())).toBe(false);
  for (const over of [
    { status: "stale" },
    { buildId: "" },
    { readPreview: {} },
    { readConversation: {} },
    { intents: { other: { id: "other", state: "unknown" } } },
  ])
    expect(fenced(of(over))).toBe(true);
});

it("keeps the account check only for its build and configuration", () => {
  expect(currentPreview(of())).not.toBeNull();
  expect(currentPreview(of({ buildId: "other" }))).toBeNull();
  expect(currentPreview(of({ intents: {} }))).toBeNull();
});
