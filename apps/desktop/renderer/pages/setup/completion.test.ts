import { describe, expect, it, vi } from "vitest";
import { stepWindow } from "../../../../../tests/renderer/setup-fixture";
import { initial } from "../../window/snapshot";
import type { Intent } from "../../contract/intent";
import type { WindowSnapshot } from "../../contract/snapshot";
import {
  completesSetupKey,
  createCompletion,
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
  it("finishes once when this core observes the saved connection running", () => {
    const state = stepWindow();
    const configure = vi.fn(async () => intent("applied", null));
    let snapshot = state;
    const complete = createCompletion({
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
    configure,
  })();
  expect(configure).not.toHaveBeenCalled();
});
