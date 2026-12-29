import { beforeEach, describe, expect, it, vi } from "vitest";
import { verifyCoreResources } from "../resources/core.ts";
import { attestShellRuntime } from "../resources/runtime.ts";
import { verifyPackage } from "./qualify.ts";

vi.mock("../resources/core.ts", async (original) => ({
  ...(await original<object>()),
  verifyCoreResources: vi.fn(async () => undefined),
}));
vi.mock("../resources/runtime.ts", () => ({
  attestShellRuntime: vi.fn(async (path: string) => ({ path })),
}));
vi.mock("../resources/artifact.ts", () => ({
  desktopCoreExpectation: () => ({}),
}));
vi.mock("../resources/support.ts", () => ({
  bindShellSupportDeclaration: (support: unknown) => support,
}));

const packaged = {
  compiledArtifact: {},
  compiledResources: {},
  compiledShell: { support: { runtime: "declared" } },
  build: {} as never,
  artifactRoot: () => "/a/Farol.app/Contents/Resources/app",
};

describe("verifyPackage", () => {
  beforeEach(() => vi.clearAllMocks());

  it("checks the resources and the whole Electron runtime", async () => {
    await verifyPackage(packaged);
    expect(verifyCoreResources).toHaveBeenCalledOnce();
    expect(attestShellRuntime).toHaveBeenCalledWith(
      "/a/Farol.app",
      packaged.compiledShell.support,
      expect.any(Number),
      undefined,
    );
  });

  it("refuses a runtime that differs, and one of another app", async () => {
    const refused = new Error("shell_runtime_unqualified");
    vi.mocked(attestShellRuntime).mockRejectedValueOnce(refused);
    await expect(verifyPackage(packaged)).rejects.toBe(refused);
    vi.mocked(attestShellRuntime).mockResolvedValueOnce({
      path: "/b/Farol.app",
    } as never);
    await expect(verifyPackage(packaged)).rejects.toThrow(
      "shell_host_layout_mismatch",
    );
  });

  it.each([undefined, null])(
    "asks nothing of a build that is no package: %s",
    async (compiledResources) => {
      await verifyPackage({ ...packaged, compiledResources });
      expect(verifyCoreResources).not.toHaveBeenCalled();
      expect(attestShellRuntime).not.toHaveBeenCalled();
    },
  );
});
