import { expect, it } from "vitest";
import {
  folderWindow,
  secondFolderId,
} from "../../../../../tests/fixtures/folders";
import { fixtureWorkspaceId } from "../../../../../tests/fixtures/guided-onboarding";
import { sameScope } from "./change";

it("accepts a first folder only over the original connector and next generation", () => {
  const w = folderWindow();
  const added = w.saved().computer.workspaces[0]!;
  w.save((next) => {
    next.computer.workspaces = [];
    next.connectors.secureMcp.runtime = null;
  });
  const before = w.port.snapshot();
  const matches = () =>
    sameScope(before, w.port.snapshot(), {
      kind: "addition",
      workspaceId: fixtureWorkspaceId,
    });
  w.save((next) => {
    next.computer.workspaces.push(added);
  });
  expect(matches()).toBe(false);
  w.save((next) => {
    next.computer.generation++;
  });
  expect(matches()).toBe(true);
  w.save((next) => {
    next.connectors.secureMcp.generation++;
  });
  expect(matches()).toBe(false);
});

it("never counts a changed existing folder as the picked addition", () => {
  const w = folderWindow();
  const before = w.port.snapshot();
  w.save((next) => {
    next.computer.generation++;
    next.computer.workspaces[0]!.accessCheck = null;
  });
  for (const workspaceId of [fixtureWorkspaceId, secondFolderId])
    expect(
      sameScope(before, w.port.snapshot(), { kind: "addition", workspaceId }),
    ).toBe(false);
});

it("ends the picker scope when Go publishes a different app for the same tunnel", () => {
  const w = folderWindow();
  const before = w.port.snapshot();
  const configuration = before.configuration;
  if (configuration?.status !== "ready" || !configuration.assessment)
    throw new Error("Missing assessment");
  w.move({
    configuration: {
      ...configuration,
      assessment: { ...configuration.assessment, selectedApp: "Another" },
    },
  });
  expect(sameScope(before, w.port.snapshot())).toBe(false);
});
