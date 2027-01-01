import { describe, expect, it } from "vitest";
import { createRuntimeStart } from "./start";

function fixture() {
  const log: string[] = [];
  const owner = { leaving: false, stopping: false };
  const start = createRuntimeStart({
    desktopAdmission: { leaving: () => owner.leaving },
    runtimeStopping: () => owner.stopping,
    setRuntime: (value) => void log.push(value.identity),
    setRuntimeState: (value) => void log.push(value),
    activeDesktopIdentity: { runtimeIdentity: "farol-dev-runtime" },
  });
  return { log, owner, start };
}

describe("local runtime start", () => {
  it("is ready under its declared identity", async () => {
    const f = fixture();
    const started = f.start();
    await started;
    expect(f.log).toEqual(["farol-dev-runtime", "ready"]);
  });

  it.each(["leaving", "stopping"] as const)(
    "stays starting when %s is set",
    async (flag) => {
      const f = fixture();
      f.owner[flag] = true;
      await f.start();
      expect(f.log).toEqual([]);
    },
  );
});
