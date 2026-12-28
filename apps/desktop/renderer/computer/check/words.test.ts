import { describe, expect, it } from "vitest";
import type { WindowSnapshot } from "../../../../../src/ui/renderer/contract";
import { busyPingRefusal, pingCause, pingText, deepTestNames } from "./words";

const ready = {
  status: "current",
  runtime: "ready",
  buildId: "build",
  configuration: { status: "ready" },
} as unknown as WindowSnapshot;

describe("what a Ping says", () => {
  it("says nothing before one and names a refusal", () => {
    const state = { code: null, operationId: null };
    expect(pingText({ ...state, phase: "idle" })).toBe("");
    expect(pingText({ ...state, phase: "done" })).toBe(
      "ChatGPT reached this Mac.",
    );
    expect(busyPingRefusal("CONNECTION_CHECK_PENDING")).toBe(true);
    expect(busyPingRefusal(null)).toBe(false);
  });

  it.each([
    [{}, null],
    [{ engine: "stopped" }, null],
    [{ status: "starting" }, "Farol is still starting."],
    [{ buildId: null }, "Farol could not read the current status."],
    [{ configuration: null }, "Farol could not read the current settings."],
  ])("gives what holds it back in %j", (change, cause) => {
    expect(pingCause({ ...ready, ...change } as WindowSnapshot)).toBe(cause);
  });
});

it("calls each Full check action by what was asked", () => {
  expect(deepTestNames).toEqual({
    run: "The Full check",
    status: "Reading the Full check results",
    ack: "Confirming the Full check result",
  });
});
