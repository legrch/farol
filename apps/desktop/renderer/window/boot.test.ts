import { describe, expect, it } from "vitest";
import type { WindowSnapshot } from "../../../../src/ui/renderer/contract";
import { initial } from "../snapshot";
import { bootstrapPatch, startupStatus } from "./boot";

const snap = (patch: Partial<WindowSnapshot> = {}): WindowSnapshot => ({
  ...initial,
  ...patch,
});

describe("bootstrapPatch", () => {
  const data = {
    environment: "preview",
    independentSession: true,
    browserHistoryState: { taskId: "t" },
    browserRouteState: { state: "loaded" },
    build: {
      buildId: "b",
      version: "1.0.0",
      builtAt: "now",
      sourceCommit: "c",
      sourceDirty: false,
    },
    runtimeState: "ready",
    windowState: { focused: true },
  } as never;
  const input = {
    data,
    state: snap({ runtime: "starting" }),
    browserHistoryMoved: false,
    browserRouteMoved: false,
    windowAtStart: initial.window,
  };
  it("adopts bootstrap values nothing newer has superseded", () => {
    const patch = bootstrapPatch(input);
    expect(patch.runtime).toBe("ready");
    expect(patch.route).toBe("loaded");
    expect(patch.browserHistory).toEqual({ taskId: "t" });
    expect(patch.buildId).toBe("b");
    expect(patch.installedVersion?.buildVersion).toBeNull();
  });
  it("keeps what a newer event already moved", () => {
    const patch = bootstrapPatch({
      ...input,
      browserHistoryMoved: true,
      browserRouteMoved: true,
      state: snap({ window: { ...initial.window } }),
    });
    expect(patch).not.toHaveProperty("route");
    expect(patch).not.toHaveProperty("browserHistory");
    expect(patch.window).not.toBe(initial.window);
  });
});

describe("startupStatus", () => {
  it("is current only when settings and runtime are ready and nothing overflowed", () => {
    const ready = snap({
      configuration: { status: "ready" } as never,
      runtime: "ready",
    });
    expect(startupStatus(ready, false)).toBe("current");
    expect(startupStatus(ready, true)).toBe("stale");
    expect(startupStatus({ ...ready, runtime: "starting" }, false)).toBe(
      "stale",
    );
    expect(startupStatus(snap({ runtime: "ready" }), false)).toBe("stale");
  });
  it.each([
    ["running", "current"],
    ["restarting", "stale"],
    ["restarted", "current"],
    ["stopped", "stale"],
  ] as const)("of an engine that is %s is %s", (engine, status) => {
    const ready = snap({
      configuration: { status: "ready" } as never,
      runtime: "ready",
      engine,
    });
    expect(startupStatus(ready, false)).toBe(status);
  });
});
