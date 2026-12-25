import os from "node:os";
import { describe, expect, it, vi } from "vitest";
import {
  desktopCodexChildHomes,
  desktopCodexConfigPath,
} from "../host/settings";
import { assembleModelHost, type ModelAssemblyPorts } from "./assembly";

// The assembly over fake owners: the pure readers it binds reach the model
// host's answers.

function fixture() {
  const identity = { codexHome: "/farol/codex-home" } as never;
  const ports: ModelAssemblyPorts = {
    env: {},
    app: { getPath: () => "/farol/home" },
    dialog: { showSaveDialog: vi.fn() },
    os,
    window: () => null,
    buildIdentity: { version: "1.2.3" },
    buildEnvironment: "preview",
    activeDesktopIdentity: identity,
  };
  return {
    host: assembleModelHost(ports),
    identity,
  };
}

describe("model host assembly", () => {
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
