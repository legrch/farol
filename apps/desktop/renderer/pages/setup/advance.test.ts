import { expect, it, vi } from "vitest";
import type { Intent } from "../../contract/intent";
import type { WindowSnapshot } from "../../contract/snapshot";
import {
  buildId,
  published,
  readySettings,
} from "../../../../../tests/renderer/setup-fixture";
import { advance } from "./advance";
import { createCompletion } from "./completion";

const binding = { documentGeneration: 1, sequence: 1 };
function port(setupStep: string, dismissed = false, change = {}) {
  const settings = readySettings(true);
  settings.setup.journey.dismissed = dismissed;
  const snapshot = {
    status: "current",
    runtime: "ready",
    buildId,
    destination: { area: "setup", setupStep },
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
    configuration: published(settings),
    ...change,
  } as unknown as WindowSnapshot;
  const facade = {
    getSnapshot: () => snapshot,
    navigate: vi.fn(),
    configure: vi.fn(async (_command: unknown, id: string) => {
      settings.setup.journey.dismissed = true;
      return { id, state: "applied", code: null } as Intent;
    }),
  };
  const { finish } = createCompletion({
    snapshot: facade.getSnapshot,
    disposed: () => false,
    local: () => [],
    configure: facade.configure,
  });
  return {
    facade: { ...facade, finishSetup: finish },
    local: () => [],
    inputsChanged: () => false,
    goTo: vi.fn(),
  };
}

it("goes to the next step only from a passing one that is still open", async () => {
  const open = port("connection");
  await advance(open, "connection");
  expect(open.goTo.mock.calls).toEqual([["attachment"]]);
  for (const [held, step] of [
    [port("folders"), "connection"],
    [{ ...port("connection"), inputsChanged: () => true }, "connection"],
    [port("connection", false, { connectionRuntime: "stopped" }), "connection"],
  ] as const) {
    await advance(held, step);
    expect(held.goTo).not.toHaveBeenCalled();
  }
});

it("saves that setup is finished, then opens Home", async () => {
  const last = port("attachment");
  await advance(last, "attachment");
  expect(last.facade.configure.mock.calls).toEqual([
    [
      { kind: "setup.progress", currentStep: "connect", dismissed: true },
      "settings:setup.progress:",
    ],
  ]);
  expect(last.facade.navigate).toHaveBeenCalledWith({
    area: "home",
    homeView: "overview",
    homeSelection: null,
  });
});

it("goes through a finished setup without a check, and back where it came from", async () => {
  const setupReturn = { area: "activity" };
  const back = port("attachment", true, {
    setupReturn,
    connectionRuntime: "stopped",
  });
  await advance(back, "attachment");
  expect(back.facade.navigate.mock.calls).toEqual([[setupReturn]]);
  expect(back.facade.configure).not.toHaveBeenCalled();
});
