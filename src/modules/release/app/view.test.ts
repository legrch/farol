import { describe, expect, it } from "vitest";
import {
  preparationFailureView,
  readyPreservedByRefusal,
  recoveredView,
} from "./view";

describe("preparation failure", () => {
  it("preserves Ready only for a known refusal", () => {
    expect(readyPreservedByRefusal({ code: "UPDATE_X" }, true)).toBe(true);
    expect(readyPreservedByRefusal({ code: "UPDATE_X" }, false)).toBe(false);
    expect(
      readyPreservedByRefusal(
        { code: "UPDATE_X", recoveryRequired: true },
        true,
      ),
    ).toBe(false);
    expect(
      readyPreservedByRefusal({ code: "UPDATE_STAGE_UNKNOWN" }, true),
    ).toBe(false);
  });

  it("requires recovery after a replacement", () => {
    expect(preparationFailureView({ code: "C" }, true)).toEqual({
      phase: "failed",
      code: "C",
      recoveryRequired: true,
    });
    expect(preparationFailureView({ code: "C" }, false)).toEqual({
      phase: "failed",
      code: "C",
      recoveryRequired: false,
    });
    expect(
      preparationFailureView({ code: "C", recoveryRequired: true }, false),
    ).toEqual({ phase: "failed", code: "C", recoveryRequired: true });
  });
});

describe("recovered view", () => {
  const update = { manifest: { version: "1.0.0" }, notes: "n" };

  it("shows a failure, a ready package or nothing", () => {
    expect(recoveredView({ ok: false, code: "C" })).toEqual({
      phase: "failed",
      code: "C",
      recoveryRequired: true,
    });
    expect(recoveredView({ ok: true, update })).toEqual({
      phase: "ready",
      version: "1.0.0",
      deferred: true,
      blockedBy: null,
      notes: "n",
    });
    expect(recoveredView({ ok: true, update: null })).toBeNull();
  });
});
