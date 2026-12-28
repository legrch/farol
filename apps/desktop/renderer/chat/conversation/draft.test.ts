import { expect, it } from "vitest";
import { ConversationDraftStore } from "./draft";

it("clears only the submitted edit and follows its conversation", () => {
  const drafts = new ConversationDraftStore();
  drafts.capture("first", "Submitted", 0, 9);
  const submitted = drafts.read("first").edit;
  drafts.capture("first", "Newer", 1, 2);
  drafts.clearSubmitted("first", submitted);
  drafts.rebind("first", "next");
  expect(drafts.read("first").text).toBe("");
  expect(drafts.read("next")).toMatchObject({
    text: "Newer",
    selectionStart: 1,
    selectionEnd: 2,
  });
  drafts.clearSubmitted("next", drafts.read("next").edit);
  expect(drafts.read("next").text).toBe("");
});

it("keeps nothing once disposed", () => {
  const drafts = new ConversationDraftStore();
  drafts.dispose();
  drafts.capture("first", "Late", 0, 0);
  expect(drafts.read("first").text).toBe("");
});
