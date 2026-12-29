import { describe, expect, it } from "vitest";
import type { WindowSnapshot } from "../../contract/snapshot";
import { busyPingRefusal, pingCause, pingText } from "./words";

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
      "Sent. Look at the answer in ChatGPT.",
    );
    expect(pingText({ ...state, phase: "refused" })).toBe(
      "Nothing was sent: Farol is not ready to send.",
    );
    expect(busyPingRefusal("CHATGPT_TASK_IN_PROGRESS")).toBe(true);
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
