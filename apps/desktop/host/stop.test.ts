import { describe, expect, it } from "vitest";
import { chatGptRouteDisposal, runtimeStop } from "./stop";

describe("runtime stop", () => {
  it("marks stopping first and then forgets the surface failures", () => {
    const calls: string[] = [];
    const stop = runtimeStop({
      setStopping: (value) => calls.push(`stopping:${value}`),
      taskSurfaceFailures: { clear: () => calls.push("failures") },
    });
    expect(calls).toEqual([]);
    stop();
    expect(calls).toEqual(["stopping:true", "failures"]);
  });
});

describe("ChatGPT route disposal", () => {
  it("disposes a copy of the set and clears both owners", () => {
    const calls: string[] = [];
    const managed = new Set<{ dispose: () => void }>();
    const first = {
      dispose: () => {
        calls.push("first");
        managed.delete(first);
      },
    };
    managed.add(first);
    managed.add({ dispose: () => calls.push("second") });
    chatGptRouteDisposal(managed, { clear: () => calls.push("live") })();
    expect(calls).toEqual(["first", "second", "live"]);
    expect(managed.size).toBe(0);
  });
});
