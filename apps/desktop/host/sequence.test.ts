import { describe, expect, it } from "vitest";
import { runDesktopStartupBoundary } from "../../../src/apps/desktop/desktop-startup-failure";
import { createSequence } from "./sequence";

function deferred() {
  let resolve!: () => void;
  let reject!: (error: unknown) => void;
  const promise = new Promise<void>((yes, no) => {
    resolve = yes;
    reject = no;
  });
  return { promise, resolve, reject };
}

function build() {
  const state = { quitting: false };
  return { state, startup: createSequence(() => state.quitting) };
}

describe("startup sequence", () => {
  it("lets every step through while no Quit has begun", async () => {
    const { startup } = build();
    const log: string[] = [];
    await startup.run(async () => {
      startup.proceed();
      log.push("first");
      startup.proceed();
      log.push("second");
    });
    expect(log).toEqual(["first", "second"]);
    expect(startup.running()).toBe(false);
    expect(startup.confirmed()).toBe(true);
  });

  it("is not confirmed until the step in flight settles", async () => {
    const { startup } = build();
    const step = deferred();
    expect(startup.running()).toBe(false);
    expect(startup.confirmed()).toBe(true);
    const run = startup.run(() => step.promise);
    let settled = false;
    void startup.settled().then(() => {
      settled = true;
    });
    await Promise.resolve();
    expect(startup.running()).toBe(true);
    expect(startup.confirmed()).toBe(false);
    expect(settled).toBe(false);
    step.resolve();
    await run;
    await startup.settled();
    expect(settled).toBe(true);
    expect(startup.confirmed()).toBe(true);
  });

  it("ends quietly at the next step once Quit has begun", async () => {
    const { startup, state } = build();
    const step = deferred();
    const log: string[] = [];
    const run = startup.run(async () => {
      await step.promise;
      startup.proceed();
      log.push("opened");
    });
    state.quitting = true;
    step.resolve();
    await expect(run).resolves.toBeUndefined();
    expect(log).toEqual([]);
    expect(startup.running()).toBe(false);
    expect(startup.confirmed()).toBe(true);
  });

  it("recognizes its stop when a startup boundary wrapped it", async () => {
    const { startup, state } = build();
    state.quitting = true;
    await expect(
      startup.run(() =>
        runDesktopStartupBoundary("context", async () => startup.proceed()),
      ),
    ).resolves.toBeUndefined();
    expect(startup.confirmed()).toBe(true);
  });

  it.each([false, true])(
    "rethrows a failed step and never confirms it (quitting: %s)",
    async (quitting) => {
      const { startup, state } = build();
      const step = deferred();
      const failure = new Error("step failed");
      const run = startup.run(() => step.promise);
      state.quitting = quitting;
      step.reject(failure);
      await expect(run).rejects.toBe(failure);
      await expect(startup.settled()).resolves.toBeUndefined();
      expect(startup.running()).toBe(false);
      expect(startup.confirmed()).toBe(false);
    },
  );

  it.each([
    { failed: true, quitting: true, confirmed: false },
    { failed: true, quitting: false, confirmed: true },
    { failed: false, quitting: true, confirmed: true },
  ])(
    "judges a handled failure by whether Quit had begun (failed: $failed, quitting: $quitting)",
    async ({ failed, quitting, confirmed }) => {
      const { startup, state } = build();
      await startup.run(async () => {
        state.quitting = quitting;
        startup.handled(failed);
      });
      // A Quit that begins afterwards does not change the judgement.
      state.quitting = true;
      expect(startup.confirmed()).toBe(confirmed);
    },
  );
});
