import { describe, expect, it } from "vitest";
import {
  PrimaryStartup,
  devReopenPrimaryRefused,
  emitStartupStage,
  primaryStartupReady,
  previewStartupDelay,
} from "./single";

describe("primary startup coordination", () => {
  it("emits only fixed E2E startup stages and stays silent in normal launches", () => {
    const lines: string[] = [];
    emitStartupStage("before-ready", false, (line) => lines.push(line));
    expect(lines).toEqual([]);
    emitStartupStage("lock-primary", true, (line) => lines.push(line));
    emitStartupStage("run-marker", true, (line) => lines.push(line));
    expect(lines).toEqual([
      "FAROL_STARTUP_STAGE:lock-primary\n",
      "FAROL_STARTUP_STAGE:run-marker\n",
    ]);
  });

  it("does not admit a second-instance reopen before initialization completes", async () => {
    const startup = new PrimaryStartup();
    let finish: (() => void) | undefined;
    const initializing = new Promise<void>((resolve) => {
      finish = resolve;
    });
    startup.begin(initializing);

    let admitted = false;
    const waiting = startup.whenReady().then(() => {
      admitted = true;
    });
    await Promise.resolve();
    expect(admitted).toBe(false);

    finish?.();
    await waiting;
    expect(admitted).toBe(true);
  });

  it("fails closed before startup begins or when initialization fails", async () => {
    const startup = new PrimaryStartup();
    await expect(startup.whenReady()).rejects.toThrow(
      "PRIMARY_STARTUP_UNAVAILABLE",
    );
    const failure = Promise.reject(new Error("synthetic startup failure"));
    startup.begin(failure);
    await expect(startup.whenReady()).rejects.toThrow("PRIMARY_STARTUP_FAILED");
  });

  it("says startup succeeded only once it has", async () => {
    for (const fails of [false, true]) {
      const startup = new PrimaryStartup();
      let settle!: () => void;
      startup.begin(
        new Promise<void>((resolve, reject) => {
          settle = () => (fails ? reject(new Error("FAILED")) : resolve());
        }),
      );
      expect(startup.succeeded).toBe(false);
      settle();
      await startup.whenReady().catch(() => undefined);
      expect(startup.succeeded).toBe(!fails);
    }
  });

  it("requires a ready runtime, window, and every task view", () => {
    expect(
      primaryStartupReady({
        runtimeState: "ready",
        windowReady: true,
        taskViewCount: 0,
        expectedTaskViewCount: 0,
      }),
    ).toBe(true);
    expect(
      primaryStartupReady({
        runtimeState: "ready",
        windowReady: true,
        taskViewCount: 2,
        expectedTaskViewCount: 2,
      }),
    ).toBe(true);
    expect(
      primaryStartupReady({
        runtimeState: "starting",
        windowReady: true,
        taskViewCount: 0,
        expectedTaskViewCount: 2,
      }),
    ).toBe(false);
    expect(
      primaryStartupReady({
        runtimeState: "ready",
        windowReady: true,
        taskViewCount: 1,
        expectedTaskViewCount: 2,
      }),
    ).toBe(false);
  });

  it("admits only a bounded explicit E2E startup delay", () => {
    expect(previewStartupDelay(["--preview-startup-delay-ms=1500"], true)).toBe(
      1500,
    );
    expect(
      previewStartupDelay(["--preview-startup-delay-ms=1500"], false),
    ).toBe(0);
    expect(previewStartupDelay(["--preview-startup-delay-ms=9000"], true)).toBe(
      0,
    );
    expect(
      previewStartupDelay(
        ["--preview-startup-delay-ms=1", "--preview-startup-delay-ms=2"],
        true,
      ),
    ).toBe(0);
  });

  it("F3-P2 is never ready while the primary is quitting or stopping", () => {
    const ready = {
      runtimeState: "ready" as const,
      windowReady: true,
      taskViewCount: 0,
      expectedTaskViewCount: 0,
    };
    expect(primaryStartupReady(ready)).toBe(true);
    expect(primaryStartupReady({ ...ready, stopping: true })).toBe(false);
    expect(primaryStartupReady({ ...ready, stopping: false })).toBe(true);
  });
});

it("refuses writable primary acquisition by a secondary-only Dev opener", () => {
  const args = ["--farol-dev-reopen-only"];
  expect(devReopenPrimaryRefused("dev", args, true)).toBe(true);
  expect(devReopenPrimaryRefused("dev", args, false)).toBe(false);
  expect(devReopenPrimaryRefused("dev", [], true)).toBe(false);
  expect(devReopenPrimaryRefused("preview", args, true)).toBe(false);
});
