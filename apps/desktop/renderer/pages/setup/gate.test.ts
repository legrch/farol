import { expect, it } from "vitest";
import type { Intent } from "../../contract/intent";
import type { WindowSnapshot } from "../../contract/snapshot";
import {
  buildId,
  readySettings,
  workspaceId,
} from "../../../../../tests/renderer/setup-fixture";
import { setupProves, stepInputsChanged } from "./gate";

const snapshot = (connectionRuntime: string) =>
  ({
    status: "current",
    runtime: "ready",
    buildId,
    activity: [],
    update: { phase: "idle" },
    intents: {},
    connectionRuntime,
    configuration: { status: "ready", settings: readySettings(true) },
  }) as unknown as WindowSnapshot;
const intent = (id: string): Intent => ({ id, state: "refused", code: null });

it("proves an action by the step it belongs to, while that one passes", () => {
  const start = intent("settings:connector.start:");
  const folder = {
    ...intent(`settings:computer.guide-folder:${workspaceId}`),
    guideCheckOnly: true,
  };
  expect(setupProves(start, snapshot("running"))).toBe(true);
  expect(setupProves(start, snapshot("stopped"))).toBe(false);
  expect(setupProves(folder, snapshot("stopped"))).toBe(true);
  expect(
    setupProves({ ...folder, guideCheckOnly: false }, snapshot("stopped")),
  ).toBe(false);
});

it("proves no change the owner asked for", () => {
  for (const id of [
    `settings:computer.guide-folder:${workspaceId}`,
    "settings:connector.save-and-connect:",
    "settings:connector.select-chatgpt-app:",
  ])
    expect(setupProves(intent(id), snapshot("running")), id).toBe(false);
});

it("asks for unsaved inputs only of the steps that have them", () => {
  expect(stepInputsChanged("connection", true)).toBe(true);
  expect(stepInputsChanged("attachment", true)).toBe(true);
  expect(stepInputsChanged("folders", true)).toBe(false);
  expect(stepInputsChanged("connection", false)).toBe(false);
});
