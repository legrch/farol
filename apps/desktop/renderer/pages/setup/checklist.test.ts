import { expect, it } from "vitest";
import type { WindowSnapshot } from "../../../../../src/ui/renderer/contract";
import {
  buildId,
  readySettings,
} from "../../../../../tests/renderer/setup-fixture";
import { setupChecklist } from "./checklist";

const binding = { documentGeneration: 1, sequence: 1 };
const snapshot = (dismissed: boolean, connectionRuntime = "running") => {
  const settings = readySettings(true);
  settings.setup.journey.dismissed = dismissed;
  return {
    status: "current",
    runtime: "ready",
    buildId,
    activity: [],
    update: { phase: "idle" },
    intents: {},
    connectionRuntime,
    signInObservation: {
      buildId,
      state: "authenticated",
      pending: false,
      binding,
    },
    setupSignInCheck: { buildId, binding },
    configuration: { status: "ready", settings },
  } as unknown as WindowSnapshot;
};

it("is ready when every step passes", () => {
  const checklist = setupChecklist(snapshot(false));
  expect(checklist).toMatchObject({ completed: false, ready: true });
  expect(checklist.entries.map(({ step, state }) => [step, state])).toEqual([
    ["signin", "verified"],
    ["folders", "verified"],
    ["connection", "verified"],
    ["attachment", "verified"],
  ]);
});

it("keeps a finished setup finished over a connection that stopped", () => {
  const { completed, ready, entries } = setupChecklist(
    snapshot(true, "stopped"),
  );
  expect({ completed, ready }).toEqual({ completed: true, ready: false });
  expect(entries[2]).toMatchObject({ state: "verified", liveState: "needed" });
});
