import { expect, it } from "vitest";
import { ProductConfigurationSnapshotSchema } from "../configuration/contract";
import { folderAssessment } from "./access";
import {
  fixtureBuildId,
  guidedSettingsFixture,
} from "../../../../tests/fixtures/guided-onboarding";

function twoFolders() {
  const settings = guidedSettingsFixture();
  const first = settings.computer.workspaces[0]!;
  const second = {
    ...structuredClone(first),
    workspaceId: "00000000-0000-4000-8000-000000000099",
    root: "/tmp/another-project",
    label: "Internal test fixture",
  };
  settings.computer.workspaces.push(second);
  return settings;
}

it("shows only the assessed folders of the running build across a schema round trip", () => {
  const settings = twoFolders();
  const [first, second] = settings.computer.workspaces;
  settings.computer.workspaces[1]!.accessCheck = null;
  const ready = { status: "ready" as const, settings };
  const reply = ProductConfigurationSnapshotSchema.parse({
    ...ready,
    sequence: "1",
    engineGeneration: 1,
    assessment: {
      buildId: fixtureBuildId,
      runtimeCurrent: false,
      confirmed: false,
      connectorUncertain: false,
      taskReady: false,
      holds: {
        ordinary: false,
        recovering: false,
        checking: false,
        chat: false,
      },
      folders: [
        {
          workspaceId: first!.workspaceId,
          checked: false,
          readCandidate: false,
        },
        {
          workspaceId: second!.workspaceId,
          checked: true,
          readCandidate: false,
        },
      ],
    },
  });
  if (reply.status !== "ready") throw new Error("Missing folder assessment");
  expect(
    reply.settings.computer.workspaces.map((folder) => folder.accessCheck),
  ).toEqual(settings.computer.workspaces.map((folder) => folder.accessCheck));
  const row = (id: string) => folderAssessment(reply, id, fixtureBuildId);
  expect(row(first!.workspaceId)?.checked).toBe(false);
  expect(row(second!.workspaceId)?.checked).toBe(true);
  expect(row("other")).toBeUndefined();
  expect(
    folderAssessment(ready, first!.workspaceId, fixtureBuildId),
  ).toBeUndefined();
  expect(folderAssessment(reply, second!.workspaceId, "other")).toBeUndefined();
});
