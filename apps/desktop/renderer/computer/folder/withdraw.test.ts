import { expect, it } from "vitest";
import {
  ProductConfigurationCommandSchema,
  type ProductConfigurationCommand,
} from "../../../ipc/configuration/contract";
import { takesAway } from "./withdraw";

const workspaceId = "00000000-0000-4000-8000-000000000001";

const guide = {
  kind: "computer.guide-folder",
  operationId: "00000000-0000-4000-8000-000000000002",
  workspaceId,
  buildId: "a".repeat(64),
  generation: 1,
  connectorGeneration: 1,
  credential: "missing",
  folderIds: [workspaceId] as string[],
} as const;

it.each<[ProductConfigurationCommand, boolean]>([
  [
    {
      kind: "claude",
      revision: 1,
      choice: { enabled: false, folders: [], commands: "none" },
    },
    true,
  ],
  [
    {
      kind: "claude",
      revision: 1,
      choice: { enabled: true, folders: [], commands: "none" },
    },
    false,
  ],
  [{ kind: "computer.remove-workspace", workspaceId }, true],
  [{ kind: "computer.update-commands", commands: "none" }, true],
  [{ ...guide, access: "read" }, true],
  [{ ...guide, access: "write" }, false],
  [{ ...guide, gitHistoryApproved: false }, true],
  [{ ...guide, access: "read", continues: "addition" }, false],
  [{ ...guide, commands: "none" }, true],
  [
    {
      ...guide,
      commands: "workspace",
      previousCommands: "none",
      commandGeneration: 0,
    },
    false,
  ],
  [
    {
      ...guide,
      access: "read",
      commands: "workspace",
      previousCommands: "none",
      commandGeneration: 0,
    },
    false,
  ],
  [{ ...guide, commands: "none", access: "write" }, false],
  [{ ...guide, access: "read", gitHistoryApproved: true }, false],
  [{ kind: "connector.stop" }, false],
])("tells what only takes access away: %o", (command, away) => {
  expect(ProductConfigurationCommandSchema.safeParse(command).success).toBe(
    true,
  );
  expect(takesAway(command)).toBe(away);
});
