import { describe, expect, it } from "vitest";
import { foldersStep } from "../computer/folder/step";
import {
  stepWindow,
  workspaceId,
} from "../../../../tests/renderer/setup-fixture";
import { initial } from "./snapshot";
import type { Intent } from "../contract/intent";
import type { WindowSnapshot } from "../contract/snapshot";
import {
  admissionRefusal,
  bindingUnavailable,
  commandOutcomeUnknown,
  displayable,
  payloadConflict,
  staleAdmissionRefusal,
  fingerprint,
  intentPatch,
  ordersSetupCheck,
  pendingPatch,
  keepsUnconfirmedCancel,
  releasesLatch,
} from "./latch";

const state = (patch: Partial<WindowSnapshot> = {}): WindowSnapshot => ({
  ...initial,
  ...patch,
});
const result = (s: Intent["state"]): Intent => ({
  id: "k",
  state: s,
  code: null,
});

describe("fingerprint", () => {
  it("is a stable lowercase SHA-256 digest of the payload", async () => {
    const a = await fingerprint({ a: 1 });
    expect(a).toMatch(/^[0-9a-f]{64}$/u);
    expect(await fingerprint({ a: 1 })).toBe(a);
    expect(await fingerprint({ a: 2 })).not.toBe(a);
  });
});

describe("a result that only waited for an earlier client", () => {
  it("holds no latch, so that it may be pressed again", () => {
    const waited: Intent = {
      id: "settings:connector.start:",
      state: "unknown",
      code: "CONNECTOR_EARLIER_CLIENT_ENDING",
    };
    expect(releasesLatch(waited, false)).toBe(true);
    expect(releasesLatch(waited, true)).toBe(false);
  });
});

describe("pending latch", () => {
  it("installs a pending in-flight intent and keeps the others", () => {
    const base = state({ intents: { other: result("applied") } });
    const patch = pendingPatch(base, "k", null);
    expect(patch.intents).toEqual({
      other: result("applied"),
      k: { id: "k", state: "pending", code: null, inFlight: true },
    });
    expect(patch.setupCheckOrder).toBeUndefined();
  });
  it("records the check order only for a settings intention", () => {
    expect(ordersSetupCheck("settings:x:")).toBe(true);
    expect(ordersSetupCheck("connection-test:run:1")).toBe(false);
    const base = state({ setupCheckOrder: { a: 1 } });
    expect(pendingPatch(base, "settings:x:", 2).setupCheckOrder).toEqual({
      a: 1,
      "settings:x:": 2,
    });
  });
  it("keeps a refusal for B across a new check of A under the same key", () => {
    const key = "settings:computer.guide-folder:a";
    const failed: Intent = {
      id: key,
      state: "refused",
      code: "WORKSPACE_ROOT_CHANGED",
      guide: {
        operationId: "original",
        workspaceId,
        state: "failed",
        reconnected: false,
        leftStopped: false,
      },
    };
    const base = stepWindow({
      intents: { [key]: failed },
      setupCheckOrder: { [key]: 1 },
    });
    const retry = { ...base, ...pendingPatch(base, key, 2) };
    const checkedA = {
      ...retry,
      ...intentPatch(retry, key, { id: key, state: "applied", code: null }),
    };
    expect(foldersStep(checkedA).state).toBe("refused");
    const b = `settings:computer.guide-folder:${workspaceId}`;
    const check = { ...checkedA, ...pendingPatch(checkedA, b, 3) };
    const checkedB = {
      ...check,
      ...intentPatch(check, b, { id: b, state: "applied", code: null }),
    };
    expect(foldersStep(checkedB).allowed).toBe(true);
  });
  it("publishes one result without touching other intentions", () => {
    const base = state({ intents: { other: result("pending") } });
    expect(intentPatch(base, "k", result("applied")).intents).toEqual({
      other: result("pending"),
      k: result("applied"),
    });
  });
  it("keeps the latch only for an unknown outcome or retained settlement", () => {
    expect(releasesLatch(result("applied"), false)).toBe(true);
    expect(releasesLatch(result("refused"), false)).toBe(true);
    expect(releasesLatch(result("unknown"), false)).toBe(false);
    expect(releasesLatch(result("applied"), true)).toBe(false);
  });
  it("keeps an unconfirmed Cancel unknown through any refusal, and only a refusal", () => {
    const earlier: Intent = {
      id: "cancel:t",
      state: "unknown",
      code: "TASK_CANCEL_FAILED",
    };
    const refused: Intent = {
      id: "cancel:t",
      state: "refused",
      code: "TASK_NOT_RUNNING",
    };
    // Any refusal: it touched nothing, whatever its code.
    for (const code of [
      "WINDOW_OBSERVATION_CLOSED",
      "CURRENT_STATE_REQUIRED",
      "COMMAND_BINDING_UNAVAILABLE",
      "TASK_NOT_RUNNING",
      "TASK_NOT_FOUND",
      "TASK_STATE_UNAVAILABLE",
      null,
    ])
      expect(keepsUnconfirmedCancel(earlier, { ...refused, code })).toEqual(
        earlier,
      );
    for (const state of ["applied", "unknown", "pending"] as const) {
      const next: Intent = { id: "cancel:t", state, code: null };
      expect(keepsUnconfirmedCancel(earlier, next)).toBe(next);
    }
    // No other earlier result is preserved.
    for (const other of [
      undefined,
      { ...earlier, code: "TASK_OUTCOME_UNKNOWN" },
      { ...earlier, state: "refused" as const },
    ])
      expect(keepsUnconfirmedCancel(other, refused)).toBe(refused);
  });
  it("shows the Stop's refusal that only a restart ends over an unconfirmed Stop", () => {
    const earlier: Intent = {
      id: "settings:connector.stop:",
      state: "unknown",
      code: "CONNECTOR_STOP_UNCONFIRMED",
    };
    const refused: Intent = {
      id: earlier.id,
      state: "refused",
      code: "SETTINGS_UNAVAILABLE",
    };
    expect(keepsUnconfirmedCancel(earlier, refused)).toEqual(earlier);
    const told: Intent = { ...refused, code: "AUTHORITY_STOP_UNFINISHED" };
    expect(keepsUnconfirmedCancel(earlier, told)).toBe(told);
  });
  it("releases the latch of an unconfirmed Cancel, and of no other unknown outcome", () => {
    const unknown = (code: string): Intent => ({ ...result("unknown"), code });
    expect(releasesLatch(unknown("TASK_CANCEL_FAILED"), false)).toBe(true);
    expect(releasesLatch(unknown("TASK_CANCEL_FAILED"), true)).toBe(false);
    for (const code of [
      "TASK_OUTCOME_UNKNOWN",
      "COMMAND_OUTCOME_UNKNOWN",
      "TASK_CLOSE_OUTCOME_UNKNOWN",
    ])
      expect(releasesLatch(unknown(code), false)).toBe(false);
  });
});

describe("dispatch decisions", () => {
  it("replays an identical payload and conflicts on a different one", () => {
    expect(payloadConflict("k", "a", "a")).toBeNull();
    expect(payloadConflict("k", "a", "b")).toEqual({
      id: "k",
      state: "refused",
      code: "INTENTION_PAYLOAD_CONFLICT",
    });
  });

  it("reports an unavailable binding as refused", () =>
    expect(bindingUnavailable("k")).toEqual({
      id: "k",
      state: "refused",
      code: "COMMAND_BINDING_UNAVAILABLE",
    }));

  it.each([
    ["admitted and live", false, true, null],
    ["not admitted", false, false, "CURRENT_STATE_REQUIRED"],
    ["disposed", true, true, "WINDOW_OBSERVATION_CLOSED"],
    ["disposed and not admitted", true, false, "WINDOW_OBSERVATION_CLOSED"],
  ])("admission when %s", (_label, disposed, admitted, code) =>
    expect(admissionRefusal("k", disposed, admitted)).toEqual(
      code === null ? null : { id: "k", state: "refused", code },
    ),
  );

  it("refuses a command whose state changed before it ran", () =>
    expect(staleAdmissionRefusal("k")).toEqual({
      id: "k",
      state: "refused",
      code: "CURRENT_STATE_REQUIRED",
    }));
  it("keeps the state and null code of a result", () => {
    expect(displayable(result("applied"))).toEqual(result("applied"));
    expect(displayable({ ...result("refused"), code: "bad code" })).toEqual({
      ...result("refused"),
      code: "DIAGNOSTIC_CODE_UNAVAILABLE",
    });
  });
  it("an uncertain command is unknown, never refused", () => {
    expect(commandOutcomeUnknown("k")).toEqual({
      id: "k",
      state: "unknown",
      code: "COMMAND_OUTCOME_UNKNOWN",
    });
  });
});
