import { published } from "../../../../../tests/fixtures/steps";
import { expect, it } from "vitest";
import type { Intent } from "../../contract/intent";
import type { WindowSnapshot } from "../../contract/snapshot";
import {
  buildId,
  readySettings,
  workspaceId,
} from "../../../../../tests/renderer/setup-fixture";
import { foldersStep } from "./step";

const binding = { documentGeneration: 1, sequence: 1 };
const snapshot = (change = {}, value = readySettings(true)) =>
  ({
    status: "current",
    runtime: "ready",
    buildId,
    activity: [],

    intents: {},
    connectionRuntime: "running",
    signInObservation: {
      buildId,
      state: "authenticated",
      pending: false,
      binding,
    },
    setupSignInCheck: { buildId, binding },
    configuration: published(value),
    ...change,
  }) as unknown as WindowSnapshot;
const refused = (id: string, code: string): Intent => ({
  id,
  state: "refused",
  code,
});

it("is done when every folder passed its check", () => {
  expect(foldersStep(snapshot()).allowed).toBe(true);
  const unchecked = readySettings(true);
  unchecked.setup.computer.verified = null;
  expect(foldersStep(snapshot({}, unchecked)).state).toBe("stale");
  delete unchecked.computer.workspaces[0]!.accessCheck;
  expect(foldersStep(snapshot({}, unchecked)).state).toBe("missing");
});

it("is held by a folder that changed under its check", () => {
  const result = foldersStep(snapshot(), false, [
    refused(
      `settings:computer.guide-folder:${workspaceId}`,
      "WORKSPACE_ROOT_CHANGED",
    ),
  ]);
  expect(result.state).toBe("refused");
  expect(result.action?.label).toBe("Review workspace approval");
});

it("ends a root refusal when the failing folder leaves the saved list", () => {
  const id = `settings:computer.guide-folder:${workspaceId}`;
  const result = foldersStep(snapshot(), false, [
    {
      ...refused(id, "WORKSPACE_ROOT_CHANGED"),
      guide: {
        operationId: "guide-a",
        workspaceId: "removed-b",
        state: "failed",
        step: "verify",
        reconnected: false,
        leftStopped: false,
      },
    },
  ]);
  expect(result.allowed).toBe(true);
  expect(result.actionError).toBeNull();
});

it("tells a refused change under the step that stays done", () => {
  const result = foldersStep(snapshot(), false, [
    refused(
      `settings:computer.remove-workspace:${workspaceId}`,
      "AUTHORITY_CHANGE_IN_PROGRESS",
    ),
  ]);
  expect(result.allowed).toBe(true);
  expect(result.actionError?.cause).toContain("another change in Farol");
});

it("never treats a passing saved check as proof of the requested guide changes", () => {
  const id = `settings:computer.guide-folder:${workspaceId}`;
  expect(
    foldersStep(snapshot(), false, [
      { id, state: "unknown", code: null, guideCheckOnly: false },
    ]).state,
  ).toBe("unknown");
});
