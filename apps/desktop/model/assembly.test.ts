import os from "node:os";
import { describe, expect, it, vi } from "vitest";
import {
  desktopCodexChildHomes,
  desktopCodexConfigPath,
} from "../../../src/apps/desktop/desktop-environment";
import { FAROL_MODEL_ENABLED } from "../../../src/apps/desktop/foundation-feature-gates";
import { assembleModelHost, type ModelAssemblyPorts } from "./assembly";

// The assembly over fake owners: the route gate and pure readers it binds
// reach the model host's answers, and main's owners are read at the call.

function fixture() {
  let lifecycle: unknown = null;
  const identity = { codexHome: "/farol/codex-home" } as never;
  const ports: ModelAssemblyPorts = {
    env: {},
    app: { getPath: () => "/farol/home" },
    dialog: { showSaveDialog: vi.fn() },
    os,
    window: () => null,
    configuration: () => null,
    modelLifecycle: () => lifecycle as never,
    statePaths: () => ({ codexHostRuntime: "/farol/runtime" }),
    buildIdentity: { version: "1.2.3" },
    buildEnvironment: "preview",
    activeDesktopIdentity: identity,
  };
  return {
    host: assembleModelHost(ports),
    identity,
    start: () => {
      lifecycle = {
        status: () => ({ state: "idle", port: 4321 }),
        runtimeState: { currentToken: async () => "token" },
      };
    },
  };
}

describe("model host assembly", () => {
  it("binds the closed route gate: no provider spec from a running endpoint", async () => {
    const { host, start } = fixture();
    start();
    expect(FAROL_MODEL_ENABLED).toBe(false);
    expect(await host.farolModelProviderSpec()).toBeNull();
  });

  it("resolves the Codex paths with the desktop readers", async () => {
    const { host, identity } = fixture();
    expect(host.farolModelCodexConfigPath()).toBe(
      desktopCodexConfigPath("preview", identity, os.homedir()),
    );
    expect(await host.codexHostProcessHomePath()).toBe(
      desktopCodexChildHomes("preview", identity, "/farol/home", undefined)
        .processHomePath,
    );
  });
});
