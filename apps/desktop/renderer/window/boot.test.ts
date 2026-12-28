import { describe, expect, it, vi } from "vitest";
import type { WindowSnapshot } from "../../../../src/ui/renderer/contract";
import { initial } from "../snapshot";
import {
  bootstrapPatch,
  createBoot,
  startupStatus,
  type BootPorts,
} from "./boot";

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

describe("the start of the window", () => {
  function owner(bootstrap: Promise<unknown> = Promise.resolve("nothing")) {
    const done: string[] = [];
    // Every call is written down; what a test needs back is named here.
    const answers: Record<string, unknown> = {
      bootstrap,
      get installedUpdate() {
        return Promise.reject(new Error("lost"));
      },
      settlePendingCheck: Promise.resolve(),
      revision: 0,
      snapshot: initial,
      disposed: false,
    };
    const heard = (name: string) =>
      vi.fn((...given: unknown[]) => {
        if (!["snapshot", "disposed", "revision"].includes(name))
          done.push(name === "patch" ? JSON.stringify(given[0]) : name);
        return name.startsWith("on")
          ? () => done.push(`off ${name.slice(2)}`)
          : answers[name];
      });
    const part = (missing: string[] = []) =>
      new Proxy({} as Record<string, unknown>, {
        get: (made, name: string) =>
          missing.includes(name) ? undefined : (made[name] ??= heard(name)),
      });
    const ports = {
      ...{ api: part(["operations"]), order: part(), connection: part() },
      ...{ session: part(), readback: part(), signin: part() },
      ...{ layout: part(), browser: part(), visits: part(), host: part() },
      ...{ update: part(), snapshot: heard("snapshot"), patch: heard("patch") },
      ...{ disposed: heard("disposed"), record: vi.fn(), refresh: vi.fn() },
      settlePendingCheck: heard("settlePendingCheck"),
    };
    return { done, boot: createBoot(ports as unknown as BootPorts) };
  }
  it("subscribes in one order, then reads, and settles what waited", async () => {
    const { done, boot } = owner();
    const started = boot.start();
    expect(boot.start()).toBe(started);
    expect(boot.booting()).toBe(true);
    await started;
    expect(boot.booting()).toBe(false);
    const subscribed = [
      "ConfigurationChanged",
      "TasksState",
      "RuntimeEvent",
      "ConnectionStatus",
      "InstalledUpdateState",
      "BrowserHistoryState",
      "BrowserRouteState",
      "TaskSurfaceState",
      "PageNotice",
      "Layout",
      "ShellAction",
      "WindowState",
    ];
    const told = done.filter((name) => !name.endsWith("Revision"));
    expect(told).toEqual([
      ...subscribed.map((name) => `on${name}`),
      "readNotice",
      "begin",
      "beginRead",
      "bootstrap",
      '{"status":"incompatible"}',
      "discardBuffered",
      "settleSection",
    ]);
    done.length = 0;
    boot.unsubscribe();
    expect(done).toEqual(subscribed.map((name) => `off ${name}`));
  });
  it("goes on to the update after a first read that was lost", async () => {
    const { done, boot } = owner(Promise.reject(new Error("lost")));
    await boot.start();
    expect(done.slice(done.indexOf("bootstrap") + 1)).toEqual([
      '{"status":"unavailable"}',
      "discardBuffered",
      "settleSection",
      "scheduleReads",
      "installedUpdate",
      "unread",
      "settlePendingCheck",
    ]);
  });
});
