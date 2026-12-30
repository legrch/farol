import { describe, expect, it, vi } from "vitest";
import {
  readySettings,
  stepWindow,
} from "../../../../../tests/renderer/setup-fixture";
import { initial } from "../../window/snapshot";
import { commandAllowed } from "../../command/admission/allowed";
import { computerSetup } from "../../computer/connection/ready";
import { setupChecklist } from "./checklist";
import type { Intent } from "../../contract/intent";
import type { WindowSnapshot } from "../../contract/snapshot";
import {
  completesSetupKey,
  createCompletion,
  finishAllowed,
  finishSteps,
  rearmsSetupCompletion,
  setupCompletionKey,
  setupCompletionProof,
} from "./completion";

const intent = (state: Intent["state"], code: string | null): Intent => ({
  id: "k",
  state,
  code,
});

describe("setupCompletionKey", () => {
  it("holds Finish across a missing publication, stale window, refusal and simultaneous Stop", async () => {
    const state = stepWindow();
    const configuration = state.configuration;
    if (configuration?.status !== "ready") throw new Error("Missing settings");
    const stop = "settings:connector.stop:";
    let snapshot = state;
    const configure = vi.fn(async () => intent("unknown", null));
    const { complete } = createCompletion({
      local: () => [],
      snapshot: () => snapshot,
      disposed: () => false,
      configure,
    });
    for (const change of [
      { configuration: { ...configuration, steps: undefined } },
      { status: "stale" },
      { connectionRuntime: "stopped" },
      { connectionStatus: { state: "action_required" } },
      { intents: { [stop]: { id: stop, state: "pending", code: null } } },
      { intents: { [stop]: { id: stop, state: "unknown", code: null } } },
    ]) {
      snapshot = stepWindow(change);
      expect(computerSetup(snapshot).ready).toBe(false);
      expect(setupChecklist(snapshot).ready).toBe(false);
      expect(commandAllowed(snapshot, "setup.progress")).toBe(false);
      complete();
    }
    expect(configure).not.toHaveBeenCalled();
    snapshot = state;
    complete();
    await Promise.resolve();
    complete();
    expect(configure).toHaveBeenCalledTimes(1);
  });

  it("finishes once when this core observes the saved connection running", () => {
    const state = stepWindow();
    const configure = vi.fn(async () => intent("applied", null));
    let snapshot = state;
    const { complete } = createCompletion({
      local: () => [],
      snapshot: () => snapshot,
      disposed: () => false,
      configure,
    });
    for (const connectionRuntime of [
      "stopped",
      "restoring",
      "resuming",
    ] as const) {
      snapshot = { ...state, connectionRuntime };
      complete();
      expect(configure).not.toHaveBeenCalled();
    }
    snapshot = { ...state, connectionRuntime: "running" };
    complete();
    complete();
    expect(configure).toHaveBeenCalledTimes(1);
  });

  it("never completes without ready settings or after disposal", () => {
    expect(setupCompletionKey({ ...initial }, false)).toBeNull();
    const notReady = {
      ...initial,
      configuration: { status: "stale" },
    } as unknown as WindowSnapshot;
    expect(setupCompletionKey(notReady, false)).toBeNull();
    expect(setupCompletionKey(notReady, true)).toBeNull();
  });
});

describe("setupCompletionProof", () => {
  it("names the observed document and sequence, or nothing", () => {
    expect(setupCompletionProof({ ...initial })).toBeNull();
    const observed = {
      ...initial,
      signInObservation: { binding: { documentGeneration: 4, sequence: 9 } },
    } as unknown as WindowSnapshot;
    expect(setupCompletionProof(observed)).toBe("4:9");
  });
});

describe("setup completion rearming", () => {
  it("only pre-transport refusals rearm", () => {
    expect(rearmsSetupCompletion(intent("refused", "SETUP_INCOMPLETE"))).toBe(
      true,
    );
    expect(
      rearmsSetupCompletion(intent("refused", "CURRENT_STATE_REQUIRED")),
    ).toBe(true);
    expect(rearmsSetupCompletion(intent("refused", "OTHER"))).toBe(false);
    expect(rearmsSetupCompletion(intent("unknown", "SETUP_INCOMPLETE"))).toBe(
      false,
    );
  });
});

describe("the command that completes setup", () => {
  it.each([
    ["settings:chatgpt.verify:", true],
    ["settings:chatgpt.verify:x", false],
    ["settings:connector.start:", false],
  ])("completesSetupKey(%s) is %s", (key, expected) =>
    expect(completesSetupKey(key)).toBe(expected),
  );
});

it("writes nothing while setup is not confirmed", () => {
  const configure = vi.fn(async () => intent("applied", null));
  createCompletion({
    snapshot: () => initial,
    disposed: () => false,
    local: () => [],
    configure,
  }).complete();
  expect(configure).not.toHaveBeenCalled();
});

describe("the one rule for Finish", () => {
  function refusedRoot() {
    const value = readySettings(true);
    const state = stepWindow({}, value);
    const id = `settings:computer.guide-folder:${value.computer.workspaces[0]!.workspaceId}`;
    return {
      ...state,
      intents: {
        [id]: { id, state: "refused", code: "WORKSPACE_ROOT_CHANGED" },
      },
    } as WindowSnapshot;
  }

  it.each([
    ["a current step is refused", refusedRoot()],
    ["something typed is not saved", stepWindow({ setupInputsChanged: true })],
  ])("finishes nothing while %s", async (_name, state) => {
    const configure = vi.fn(async () => intent("applied", null));
    const completion = createCompletion({
      snapshot: () => state,
      disposed: () => false,
      local: () => [],
      configure,
    });
    expect(finishAllowed(state)).toBe(false);
    completion.complete();
    expect(await completion.finish()).toBeNull();
    expect(configure).not.toHaveBeenCalled();
  });

  it("reads the receipts a page still holds", () => {
    const lost = {
      id: "settings:computer.add-workspace:",
      state: "unknown",
      code: null,
    } as const;
    expect(finishAllowed(stepWindow())).toBe(true);
    expect(finishAllowed(stepWindow(), [lost])).toBe(false);
  });

  it("is read again before sending, without this Finish's own receipt", () => {
    const own = {
      id: "settings:setup.progress:",
      state: "pending",
      code: null,
    } as const;
    const prepare = finishSteps(() => [own])(
      { kind: "setup.progress", currentStep: "connect", dismissed: true },
      own.id,
      stepWindow(),
    ).prepare!;
    expect(prepare(stepWindow({ intents: { [own.id]: own } }))).toBeNull();
    expect(
      prepare(
        stepWindow({
          intents: { [own.id]: own },
          connectionStatus: { state: "action_required" },
        }),
      )?.ends,
    ).toMatchObject({ state: "refused", code: "CURRENT_STATE_REQUIRED" });
  });
});

describe("one Finish for the owner and the window", () => {
  function scene(result: Intent) {
    let snapshot = stepWindow();
    const configure = vi.fn(async () => result);
    const change = (value: object) => {
      snapshot = stepWindow(value);
    };
    const completion = createCompletion({
      snapshot: () => snapshot,
      disposed: () => false,
      local: () => [],
      configure,
    });
    return {
      configure,
      completion,
      change,
      observe: (sequence: number) => {
        const binding = { documentGeneration: 1, sequence };
        snapshot = stepWindow({
          signInObservation: {
            ...snapshot.signInObservation!,
            binding,
          },
        });
      },
    };
  }

  it("shares the running request", async () => {
    const { completion, configure } = scene(intent("applied", null));
    const owner = completion.finish();
    completion.complete();
    expect(completion.finish()).toBe(owner);
    await owner;
    completion.complete();
    expect(configure).toHaveBeenCalledTimes(1);
  });

  it("sends a refused one again for the owner, not by itself", async () => {
    const { completion, configure, observe } = scene(
      intent("refused", "SETUP_INCOMPLETE"),
    );
    await completion.finish();
    completion.complete();
    completion.complete();
    expect(configure).toHaveBeenCalledTimes(1);
    await completion.finish();
    expect(configure).toHaveBeenCalledTimes(2);
    observe(2);
    completion.complete();
    expect(configure).toHaveBeenCalledTimes(3);
  });

  it("holds nothing back once what stopped it before sending changes", async () => {
    const { completion, configure, change } = scene(
      intent("refused", "CURRENT_STATE_REQUIRED"),
    );
    const stopped = completion.finish();
    change({ setupInputsChanged: true });
    await stopped;
    expect(configure).toHaveBeenCalledTimes(1);
    change({});
    completion.complete();
    expect(configure).toHaveBeenCalledTimes(2);
  });

  it("never repeats an unknown one, whoever asks", async () => {
    const { completion, configure, observe } = scene(intent("unknown", null));
    await completion.finish();
    observe(2);
    completion.complete();
    await completion.finish();
    expect(configure).toHaveBeenCalledTimes(1);
  });
});
