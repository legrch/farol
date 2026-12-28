import { describe, expect, it } from "vitest";
import type { ReleaseUpdateState } from "../../bridge/wire.ts";
import {
  automaticChoice,
  phaseView,
  quiet,
  quitChoice,
  stateOf,
} from "./view.ts";

const state = (view: ReleaseUpdateState["view"]): ReleaseUpdateState => ({
  initializing: false,
  view,
  quit: { status: "idle" },
  handoffSafe: true,
  pending: 0,
  lost: false,
});

describe("the engine's state as the window is shown it", () => {
  it("reads a state only in its own shape", () => {
    const given = state({ phase: "idle" });
    expect(stateOf(given)).toBe(given);
    expect(stateOf({ ...given, view: { phase: "other" } })).toBeNull();
    expect(stateOf(undefined)).toBeNull();
  });

  it("gives counts and times as numbers", () => {
    expect(phaseView({ phase: "idle", checkedAt: "5" })).toStrictEqual({
      phase: "idle",
      checkedAt: 5,
    });
    expect(
      phaseView({
        phase: "downloading",
        progress: {
          stage: "transferring",
          receivedBytes: "3",
          totalBytes: "10",
        },
      }),
    ).toStrictEqual({
      phase: "downloading",
      progress: { stage: "transferring", receivedBytes: 3, totalBytes: 10 },
    });
  });

  it("names a failure without a code, and asks for no recovery unsaid", () => {
    expect(phaseView({ phase: "failed" })).toStrictEqual({
      phase: "failed",
      code: "UPDATE_UNCLASSIFIED",
      recoveryRequired: false,
    });
  });

  it("holds no choice that was refused, and none that is not confirmed on", () => {
    for (const choice of [automaticChoice, quitChoice]) {
      expect(choice(undefined)).toBeNull();
      expect(choice({ status: "refused", enabled: true })).toBeNull();
      expect(
        choice({ status: "unknown", enabled: true, code: "UPDATE_X" }),
      ).toStrictEqual({ status: "unknown", enabled: false, code: "UPDATE_X" });
    }
  });

  it("is at rest where the engine neither checks, transfers nor writes", () => {
    expect(quiet(state({ phase: "idle" }))).toBe(true);
    expect(quiet(state({ phase: "checking" }))).toBe(false);
    expect(quiet(state({ phase: "downloading" }))).toBe(false);
    expect(
      quiet({
        ...state({ phase: "idle" }),
        heldInstallOnQuitPreference: {
          status: "blocked",
          enabled: false,
          code: "UPDATE_QUIT_PREFERENCE_WRITING",
        },
      }),
    ).toBe(false);
  });
});
