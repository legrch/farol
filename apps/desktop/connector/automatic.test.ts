import { describe, expect, it, vi } from "vitest";
import type { ProductConfigurationSnapshot } from "../../../src/pkg/product-settings/contract";
import { createAutomaticResume } from "./automatic";
import type { MarkStep } from "./resumption";

const snapshot: ProductConfigurationSnapshot = {
  status: "error",
  error: "SETTINGS_READ_FAILED",
};

function build(step: () => Promise<MarkStep> = async () => "skipped") {
  const checkMark = vi.fn(step);
  const cancelConnectorStart = vi.fn();
  // The settings here cannot be read, so Go is never asked.
  const rules = async () => ({ status: "refused" as const, code: "UNASKED" });
  const automatic = createAutomaticResume({
    rules,
    snapshot: () => snapshot,
    closed: () => false,
    verifyWorkspace: async () => ({ ok: true }),
    startConnector: async () => ({ ok: true }),
    cancelConnectorStart,
    checkMark,
  });
  const launch = () =>
    automatic.resume(
      {
        environment: "preview",
        buildEnvironment: "preview",
        previousRunClean: true,
        buildId: "a".repeat(64),
        snapshot,
      },
      {
        rules,
        current: () => snapshot,
        mayContinue: () => true,
        verifyWorkspace: async () => ({ ok: true }),
        start: async () => ({ ok: true }),
      },
    );
  return { automatic, checkMark, cancelConnectorStart, launch };
}

const flush = () => new Promise((resolve) => setImmediate(resolve));

describe("the resume Farol runs by itself", () => {
  it("looks at nothing before the launch resume has", async () => {
    const f = build();
    await f.automatic.again();
    expect(f.checkMark).not.toHaveBeenCalled();
  });

  it("runs one resume at a time", async () => {
    let finish!: () => void;
    const f = build(
      () => new Promise((resolve) => (finish = () => resolve("waiting"))),
    );
    const first = f.launch();
    const second = f.automatic.again();
    await flush();
    expect(f.checkMark).toHaveBeenCalledTimes(1);
    finish();
    expect(await first).toBe("waiting");
    await flush();
    finish();
    await second;
    expect(f.checkMark).toHaveBeenCalledTimes(2);
  });

  it("makes a Stop at once when it has no connector part under way", () => {
    const f = build();
    const run = vi.fn(async () => undefined);
    void f.automatic.around({ kind: "connector.stop" }, run);
    expect(run).toHaveBeenCalledTimes(1);
    expect(f.cancelConnectorStart).not.toHaveBeenCalled();
  });

  it("holds a Stop behind its connector part, cancelling it", async () => {
    const f = build();
    let finish!: () => void;
    const part = f.automatic.connector(
      () => new Promise<void>((resolve) => (finish = resolve)),
    );
    const run = vi.fn(async () => undefined);
    const stopped = f.automatic.around({ kind: "connector.stop" }, run);
    expect(f.cancelConnectorStart).toHaveBeenCalledTimes(1);
    expect(f.automatic.stopping()).toBe(true);
    expect(run).not.toHaveBeenCalled();
    finish();
    await part;
    await stopped;
    expect(run).toHaveBeenCalledTimes(1);
    expect(f.automatic.stopping()).toBe(false);
  });
});
