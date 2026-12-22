import { describe, expect, it } from "vitest";
import { chatGptRouteDisposal, retainedRoutes, runtimeStop } from "./stop";

describe("runtime stop", () => {
  it("marks stopping first and then asks every owned child", () => {
    const calls: string[] = [];
    const stop = runtimeStop({
      setStopping: (value) => calls.push(`stopping:${value}`),
      stopStreams: () => calls.push("streams"),
      pendingComputer: { clear: () => calls.push("computer") },
      taskSurfaceFailures: { clear: () => calls.push("failures") },
      owned: new Map([
        [{ requestStop: () => calls.push("first") }, "a"],
        [{ requestStop: () => calls.push("second") }, "b"],
      ]),
    });
    expect(calls).toEqual([]);
    stop();
    expect(calls).toEqual([
      "stopping:true",
      "streams",
      "computer",
      "failures",
      "first",
      "second",
    ]);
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

describe("retained routes", () => {
  it("lists the route only once it exists", () => {
    expect(retainedRoutes(null)).toEqual([]);
    expect(retainedRoutes("route")).toEqual(["route"]);
  });
});
