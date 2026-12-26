import { describe, expect, it } from "vitest";
import {
  installedUpdateStartupDecision,
  restartNotBegun,
  startupHelperState,
  type StartupHelperState,
} from "./decision";
import { Journal } from "./record";

const d = (c: string) => c.repeat(64);
const source = { digest: d("a"), version: "1.2.3", buildId: d("b") };
const target = { digest: d("c"), version: "1.2.4", buildId: d("d") };
const other = { digest: d("e"), version: "9.9.9", buildId: d("f") };
const operation = { operationId: "1".repeat(32), source, target };
const decide = (
  helper: StartupHelperState,
  installed: typeof source,
  running: { version: string; buildId: string },
  phase: Parameters<typeof installedUpdateStartupDecision>[0]["phase"] = null,
) =>
  installedUpdateStartupDecision({
    phase,
    helper,
    installed,
    running,
    operation,
  });

describe("startup helper state", () => {
  it("maps each observation to its startup state", () => {
    expect(startupHelperState("live")).toBe("running");
    expect(startupHelperState("ended")).toBe("exited");
    expect(startupHelperState("unknown")).toBe("unknown");
  });
});

describe("installed update startup decision", () => {
  it("waits while the helper runs, whatever is installed", () => {
    for (const installed of [source, target, other])
      expect(decide("running", installed, target)).toEqual({
        action: "wait",
        mayStart: false,
      });
  });

  it("refuses when the helper outcome is unknown", () => {
    for (const installed of [source, target, other])
      expect(decide("unknown", installed, installed)).toEqual({
        action: "refuse",
        mayStart: false,
      });
  });

  it("refuses an exited helper when neither build is installed", () => {
    expect(decide("exited", other, other)).toEqual({
      action: "refuse",
      mayStart: false,
    });
  });

  it("completes when the target is installed and may start only the target", () => {
    expect(decide("exited", target, target)).toEqual({
      action: "completed",
      mayStart: true,
    });
    expect(decide("exited", target, source)).toEqual({
      action: "completed",
      mayStart: false,
    });
    expect(decide("exited", target, other)).toEqual({
      action: "completed",
      mayStart: false,
    });
  });

  it("rolls back when the source is installed and may start only the source", () => {
    expect(decide("exited", source, source)).toEqual({
      action: "rolled_back",
      mayStart: true,
    });
    expect(decide("exited", source, target)).toEqual({
      action: "rolled_back",
      mayStart: false,
    });
    expect(decide("exited", source, other)).toEqual({
      action: "rolled_back",
      mayStart: false,
    });
  });

  it("needs both the version and the build id to match the running build", () => {
    expect(
      decide("exited", target, { version: target.version, buildId: d("0") })
        .mayStart,
    ).toBe(false);
    expect(
      decide("exited", target, { version: "0.0.0", buildId: target.buildId })
        .mayStart,
    ).toBe(false);
  });

  it("matches the installed build on digest, version and build id together", () => {
    expect(decide("exited", { ...target, digest: d("0") }, target).action).toBe(
      "refuse",
    );
    expect(
      decide("exited", { ...target, version: "0.0.1" }, target).action,
    ).toBe("refuse");
    expect(
      decide("exited", { ...target, buildId: d("0") }, target).action,
    ).toBe("refuse");
  });

  it("gives every journal phase the same rows", () => {
    const phases = [null, ...Journal.shape.phase.options];
    for (const phase of phases) {
      expect(decide("exited", target, target, phase)).toEqual({
        action: "completed",
        mayStart: true,
      });
      expect(decide("exited", source, source, phase)).toEqual({
        action: "rolled_back",
        mayStart: true,
      });
      expect(decide("running", target, target, phase).action).toBe("wait");
      expect(decide("unknown", target, target, phase).action).toBe("refuse");
    }
  });
});

describe("a restart that names no helper", () => {
  const minute = 60_000;
  const facts = {
    phase: null,
    helperNamed: false,
    restorePending: false,
    installed: source,
    running: source,
    operation,
    entries: ["slot-binding.json", "staged.app"],
    bindingFile: "slot-binding.json",
    writtenAt: minute,
    bootedAt: 11 * minute + 1,
  } satisfies Parameters<typeof restartNotBegun>[0];

  it("did not begin if it is older than the last boot", () => {
    expect(restartNotBegun(facts)).toBe(true);
    expect(restartNotBegun({ ...facts, entries: ["slot-binding.json"] })).toBe(
      true,
    );
  });

  it.each([
    ["the same boot", { bootedAt: 0 }],
    ["a boot within the step of a clock", { bootedAt: 11 * minute }],
    ["a time nobody knows", { bootedAt: Number.NaN }],
    ["a journal", { phase: "prepared" }],
    ["a helper", { helperNamed: true }],
    ["a way back", { restorePending: true }],
    ["the target in the slot", { installed: target }],
    ["another build in the slot", { installed: other }],
    ["the target running", { running: target }],
    ["a log", { entries: [...facts.entries, "helper.log.jsonl"] }],
    ["something else in its folder", { entries: [...facts.entries, "x"] }],
    ["no binding", { entries: ["staged.app"] }],
  ] as const)("may have begun with %s", (_name, change) => {
    expect(restartNotBegun({ ...facts, ...change })).toBe(false);
  });
});
