import { describe, expect, it, vi } from "vitest";
import { assemblePreviewRuntime, type RuntimeAssemblyPorts } from "./assembly";

// The preview runtime is built on the first start, not when assembled.

describe("preview runtime assembly", () => {
  it("reads nothing until the first start, then refuses a closed desktop", async () => {
    const closed = vi.fn(() => true);
    const setRuntimeState = vi.fn();
    const resources = vi.fn();
    const { startRuntime } = assemblePreviewRuntime({
      desktopAdmission: { closed },
      setRuntimeState,
      installedUpdates: { resources },
    } as unknown as RuntimeAssemblyPorts);
    expect(closed).not.toHaveBeenCalled();
    await expect(startRuntime()).resolves.toBeUndefined();
    expect(closed).toHaveBeenCalled();
    expect(resources).not.toHaveBeenCalled();
    expect(setRuntimeState).not.toHaveBeenCalled();
  });
});
