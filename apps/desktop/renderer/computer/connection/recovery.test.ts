import { describe, expect, it } from "vitest";
import type { WindowSnapshot } from "../../contract/snapshot";
import { initial } from "../../window/snapshot";
import { settings } from "../../../../../tests/renderer/fixture";
import { buildId, published } from "../../../../../tests/fixtures/steps";
import { recoverableKeyFence, recoveryRetryPatch } from "./recovery";

const state = (patch: Partial<WindowSnapshot> = {}): WindowSnapshot => ({
  ...initial,
  ...patch,
});

it("never guesses a recovery from settings or rounds the identity sent to Go", () => {
  const shown = (recovery?: { generation: string; revision: string }) =>
    state({
      configuration: {
        ...published(settings()),
        assessment: {
          buildId,
          runtimeCurrent: false,
          confirmed: false,
          connectorUncertain: true,
          taskReady: false,
          folders: [],
          recovery,
          holds: {
            ordinary: true,
            recovering: false,
            checking: true,
            chat: false,
          },
        },
      },
    });
  expect(recoverableKeyFence(shown())).toBeNull();
  expect(
    recoverableKeyFence(shown({ generation: "0", revision: "5" })),
  ).toBeNull();
  expect(
    recoverableKeyFence(
      shown({ generation: "3", revision: "9007199254740993" }),
    ),
  ).toBeNull();
  expect(
    recoverableKeyFence(shown({ generation: "3", revision: "5" })),
  ).toEqual({
    generation: 3,
    revision: 5,
    tunnelId: null,
  });
});

describe("recovery retry record", () => {
  const recovery = { receiptId: "r1" } as never;
  const command = {
    kind: "connector.save-and-connect",
    recovery,
  } as never;
  it("records the named fence for a dispatched retry", () => {
    expect(recoveryRetryPatch(state(), command, "k")).toEqual({
      recoveryRetries: { k: recovery },
    });
  });
  it("never overwrites an identity already recorded", () => {
    const base = state({
      recoveryRetries: { k: { receiptId: "old" } as never },
    });
    expect(recoveryRetryPatch(base, command, "k")).toBeNull();
  });
  it("records nothing for other commands or without a recovery", () => {
    expect(
      recoveryRetryPatch(state(), { kind: "chatgpt.verify" } as never, "k"),
    ).toBeNull();
    expect(
      recoveryRetryPatch(
        state(),
        { kind: "connector.save-and-connect" } as never,
        "k",
      ),
    ).toBeNull();
  });
});
