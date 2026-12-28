import { expect, it } from "vitest";
import {
  commandDependency,
  conflicts,
  intentDependency,
  isCommand,
} from "./depends";

it.each([
  ["connector.test-connection", "attachment"],
  ["connector.select-chatgpt-app", "attachment"],
  ["connector.start", "computer"],
  ["computer.rename", "computer"],
  ["chatgpt.open-browser", "chat"],
  ["chatgpt.verify", "chat"],
  ["model.rollback", "model"],
  ["general.update", "shared"],
] as const)("a new %s leans on %s", (kind, dependency) => {
  expect(commandDependency(kind)).toBe(dependency);
});

it.each([
  ["settings:connector.verify-app:", "attachment"],
  [`settings:connector.verify-separate-app:${"a".repeat(64)}`, "attachment"],
  ["settings:connector.verify-app:other", "shared"],
  ["settings:connector.check-attachment:", "shared"],
  ["settings:model.rollback:", "model"],
  ["settings:chatgpt.present-browser:", "chat"],
  ["settings:chatgpt.verify:", "shared"],
  ["settings:computer.rename:", "shared"],
  ["settings:no.command:", "shared"],
  ["observe:1", "shared"],
])("the receipt %s holds what leans on %s", (id, dependency) => {
  expect(intentDependency(id)).toBe(dependency);
});

it("lets the shared settings conflict with everything", () => {
  expect(conflicts("shared", "model")).toBe(true);
  expect(conflicts("chat", "shared")).toBe(true);
  expect(conflicts("chat", "chat")).toBe(true);
  expect(conflicts("chat", "model")).toBe(false);
});

it("knows the commands of the contract alone", () => {
  expect(isCommand("computer.rename")).toBe(true);
  expect(isCommand("computer.erase")).toBe(false);
});
