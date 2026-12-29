import { expect, it } from "vitest";
import { actionNames } from "../command/controls/names";
import { stepOf } from "./control";

it.each([
  ["connector.verify-app", "attachment"],
  ["connector.select-chatgpt-app", "attachment"],
  ["computer.rename", "folders"],
  ["connector.stop", "connection"],
  ["chatgpt.verify", "signin"],
  ["chatgpt.open-sign-in", "signin"],
  ["chatgpt.open-browser", undefined],
  ["support.export", undefined],
])("sends the action %s to the Setup step that holds it", (kind, step) => {
  expect(actionNames[kind]).toBeTruthy();
  expect(stepOf(kind)).toBe(step);
});
