import { describe, expect, it } from "vitest";
import type { WindowSnapshot } from "../../../../../src/ui/renderer/contract";
import { initial } from "../../snapshot";
import { recoveryRetryPatch, withoutForeignRecovery } from "./recovery";

const state = (patch: Partial<WindowSnapshot> = {}): WindowSnapshot => ({
  ...initial,
  ...patch,
});

describe("main's recovery statement", () => {
  const credentialRecovery = { generation: 1, revision: 1, tunnelId: null };
  it("is dropped with a document that is not the one it describes", () => {
    expect(
      withoutForeignRecovery(state({ credentialRecovery }), {
        configuration: null,
      }),
    ).toEqual({ configuration: null, credentialRecovery: null });
    expect(withoutForeignRecovery(state(), { credentialRecovery })).toEqual({
      credentialRecovery: null,
    });
  });
  it("is left alone by a change of neither", () => {
    const change = { back: true };
    expect(withoutForeignRecovery(state({ credentialRecovery }), change)).toBe(
      change,
    );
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
