import { expect, it } from "vitest";
import type { Intent, WindowSnapshot } from "../../../src/ui/renderer/contract";
import { buildId, readySettings } from "../../../tests/renderer/setup-fixture";
import { unknownOwner } from "./checkpoint";
import { foldersStep } from "./computer/folder/step";

const binding = { documentGeneration: 1, sequence: 1 };
const snapshot = (change = {}, value = readySettings(true)) =>
  ({
    status: "current",
    runtime: "ready",
    buildId,
    activity: [],
    update: { phase: "idle" },
    intents: {},
    connectionRuntime: "running",
    signInObservation: {
      buildId,
      state: "authenticated",
      pending: false,
      binding,
    },
    setupSignInCheck: { buildId, binding },
    configuration: { status: "ready", settings: value },
    ...change,
  }) as unknown as WindowSnapshot;
const refused = (id: string, code: string): Intent => ({
  id,
  state: "refused",
  code,
});
const unknown = (id: string): Intent => ({ id, state: "unknown", code: null });

it("names the one step that owns what nobody confirmed", () => {
  const signIn = unknown("settings:chatgpt.verify:");
  const folder = unknown("settings:computer.update-access:one");
  const start = unknown("settings:connector.start:");
  expect(unknownOwner(snapshot())).toBeNull();
  expect(unknownOwner(snapshot(), [signIn])).toBe("signin");
  expect(unknownOwner(snapshot(), [signIn, folder])).toBe("folders");
  expect(unknownOwner(snapshot(), [signIn, folder, start])).toBe("connection");
});

it("sends every other step to that one", () => {
  const result = foldersStep(snapshot(), false, [
    unknown("settings:connector.start:"),
  ]);
  expect(result).toMatchObject({
    state: "unknown",
    cause:
      "A connection action could not be confirmed. Open Connect this Mac and refresh its status; do not repeat it.",
    action: { kind: "refresh", label: "Refresh status" },
  });
  expect(result.failures).toEqual(["settings:connector.start:#0"]);
});

it("lets the newest refusal speak, and an earlier one end with a later check", () => {
  const change = refused("settings:computer.update-access:one", "OTHER");
  const add = refused(
    "settings:computer.choose-workspace:",
    "WORKSPACE_LIMIT_REACHED",
  );
  const verified: Intent = {
    id: "settings:computer.verify-workspace:one",
    state: "applied",
    code: null,
  };
  const at = (setupCheckOrder: object) =>
    foldersStep(snapshot({ setupCheckOrder }), false, [change, add, verified]);
  expect(
    at({ [change.id]: 2, [add.id]: 3, [verified.id]: 1 }).actionError?.cause,
  ).toBe("Farol can hold 32 folders. Remove one first.");
  expect(
    at({ [change.id]: 1, [add.id]: 2, [verified.id]: 3 }).actionError,
  ).toBeNull();
});

it("offers to keep the saved settings while Go withholds access for a change", () => {
  const held = snapshot();
  Object.assign(held.configuration!, {
    accessHeld: "SETTINGS_CHANGE_NOT_SAVED",
  });
  expect(foldersStep(held).actionError?.action).toEqual({
    kind: "keep",
    label: "Use these settings",
  });
});
