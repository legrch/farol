import { expect, it } from "vitest";
import type { ProductConfigurationCommand } from "../../../../../src/pkg/product-settings/contract";
import { takesAway } from "./withdraw";

const workspaceId = "00000000-0000-4000-8000-000000000001";

it.each<[ProductConfigurationCommand, boolean]>([
  [{ kind: "computer.remove-workspace", workspaceId }, true],
  [{ kind: "computer.update-access", workspaceId, access: "read" }, true],
  [{ kind: "computer.update-access", workspaceId, access: "write" }, false],
  [{ kind: "computer.update-commands", commands: "none" }, true],
  [{ kind: "computer.update-commands", commands: "workspace" }, false],
  [{ kind: "connector.stop" }, false],
])("tells what only takes access away: %o", (command, away) => {
  expect(takesAway(command)).toBe(away);
});
