import { describe, expect, it } from "vitest";
import { createRuntimeStart } from "./start";

function fixture() {
  const log: string[] = [];
  const owner = { leaving: false, stopping: false };
  let settle!: () => void;
  let refuse!: (error: Error) => void;
  const rechecked = new Promise<void>((resolve, reject) => {
    settle = resolve;
    refuse = reject;
  });
  const start = createRuntimeStart({
    desktopAdmission: { leaving: () => owner.leaving },
    runtimeStopping: () => owner.stopping,
    setRuntime: (value) => void log.push(value.identity),
    setRuntimeState: (value) => void log.push(value),
    activeDesktopIdentity: { runtimeIdentity: "farol-dev-runtime" },
    installedUpdates: {
      resources: () => ({
        recheck: () => {
          log.push("recheck");
          return rechecked;
        },
      }),
    },
  });
  return { log, owner, start, settle, refuse };
}

describe("local runtime start", () => {
  it("is ready only once the resources are rechecked", async () => {
    const f = fixture();
    const started = f.start();
    expect(f.log).toEqual(["recheck"]);
    f.settle();
    await started;
    expect(f.log).toEqual(["recheck", "farol-dev-runtime", "ready"]);
  });

  it("rechecks nothing once the app is leaving", async () => {
    const f = fixture();
    f.owner.leaving = true;
    await f.start();
    expect(f.log).toEqual([]);
  });

  it.each(["leaving", "stopping"] as const)(
    "stays starting when %s arrives during the recheck",
    async (flag) => {
      const f = fixture();
      const started = f.start();
      f.owner[flag] = true;
      f.settle();
      await started;
      expect(f.log).toEqual(["recheck"]);
    },
  );

  it("rejects a refused recheck and never says ready", async () => {
    const f = fixture();
    const started = f.start();
    f.refuse(new Error("DESKTOP_RESOURCES_CHANGED"));
    await expect(started).rejects.toThrow("DESKTOP_RESOURCES_CHANGED");
    expect(f.log).toEqual(["recheck"]);
  });
});
