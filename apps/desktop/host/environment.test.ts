import { createHash } from "node:crypto";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { afterEach, describe, expect, it, vi } from "vitest";

import { desktopIdentity } from "./settings";
import {
  BuildIdentitySchema,
  canonicalBuildIdentityPayload,
} from "../../../src/pkg/build-info/identity";
import {
  nameDesktopApplication,
  readCompiledDeclarations,
  readDesktopEnvironment,
} from "./environment";
import { desktopStatePaths } from "./paths";

const roots: string[] = [];
afterEach(() => {
  vi.unstubAllGlobals();
  for (const root of roots.splice(0))
    fs.rmSync(root, { recursive: true, force: true });
});

function temporary(prefix: string) {
  const root = fs.realpathSync(fs.mkdtempSync(path.join(os.tmpdir(), prefix)));
  roots.push(root);
  return root;
}

// A disposable bundle directory with the three records main reads beside
// itself. Nothing here is a real build.
function bundle() {
  const directory = temporary("farol-environment-bundle-");
  const unsigned = {
    schema: 1,
    product: "Farol",
    version: "9.8.7",
    bundleId: "io.github.legrch.farol",
    updateChannel: "local-preview-only",
    builtAt: "2026-09-16T10:00:00.000Z",
    sourceCommit: "a".repeat(40),
    sourceTreeDigest: "b".repeat(64),
    sourceDirty: false,
    buildId: "0".repeat(64),
  } as const;
  const build = BuildIdentitySchema.parse({
    ...unsigned,
    buildId: createHash("sha256")
      .update(canonicalBuildIdentityPayload(unsigned))
      .digest("hex"),
  });
  const ledger = "[]\n";
  const write = (name: string, bytes: string) =>
    fs.writeFileSync(path.join(directory, name), bytes);
  write("build-identity.json", JSON.stringify(build));
  write(
    "build-manifest.json",
    JSON.stringify({
      schema: 3,
      buildId: build.buildId,
      sourceCommit: build.sourceCommit,
      sourceTreeDigest: build.sourceTreeDigest,
      dirty: false,
      inputExact: true,
      inputLedgerSha256: createHash("sha256").update(ledger).digest("hex"),
    }),
  );
  write("input-manifest.json", ledger);
  return { directory, build };
}

function start(
  env: NodeJS.ProcessEnv,
  argv: string[] = [],
  directory = bundle().directory,
) {
  const calls: string[] = [];
  const paths: Record<string, string> = {
    appData: temporary("farol-environment-app-data-"),
    userData: "/unselected",
    sessionData: "/unselected",
  };
  const environment = readDesktopEnvironment({
    directory,
    dialog: { showErrorBox: () => undefined },
    app: {
      commandLine: { getSwitchValue: () => "" },
      getPath(name) {
        calls.push(`get:${name}`);
        return paths[name]!;
      },
      setPath(name, value) {
        calls.push(`set:${name}`);
        paths[name] = value;
      },
    },
    process: {
      env,
      argv,
      stderr: { write: (message) => calls.push(`startup:${message}`) },
      exit: (code) => {
        throw new Error(`BOOT_EXIT:${code}`);
      },
    },
  });
  return { environment, calls, paths };
}

describe("compiled Go declarations", () => {
  it("reads as a legacy build when the builder declared nothing", () => {
    expect(readCompiledDeclarations()).toEqual({
      compiledGoCore: null,
      compiledGoResources: null,
      compiledGoShell: undefined,
    });
    vi.stubGlobal("__FAROL_GO_SHELL__", null);
    expect(readCompiledDeclarations().compiledGoShell).toBeUndefined();
  });

  it("passes the builder's declarations through and decodes the watchdog", () => {
    const core = { binary: "core" };
    const resources = { resources: true };
    vi.stubGlobal("__FAROL_GO_CORE__", core);
    vi.stubGlobal("__FAROL_GO_RESOURCES__", resources);
    vi.stubGlobal("__FAROL_GO_SHELL__", {
      support: "support",
      watchdogSourceBase64: Buffer.from("watchdog").toString("base64"),
    });
    const declared = readCompiledDeclarations();
    expect(declared.compiledGoCore).toBe(core);
    expect(declared.compiledGoResources).toBe(resources);
    expect(declared.compiledGoShell).toEqual({
      support: "support",
      watchdogSource: Buffer.from("watchdog"),
    });
  });
});

describe("desktop environment", () => {
  it("selects the profile paths before it reads them", () => {
    const { calls, environment, paths } = start({});
    for (const name of ["userData", "sessionData"]) {
      expect(calls.indexOf(`set:${name}`)).toBeGreaterThan(-1);
      expect(calls.indexOf(`set:${name}`)).toBeLessThan(
        calls.indexOf(`get:${name}`),
      );
    }
    expect(paths.userData).toBe(
      path.join(paths.appData!, "io.github.legrch.farol"),
    );
    expect(environment.statePaths()).toEqual(
      desktopStatePaths({ userData: paths.userData!, tmpdir: os.tmpdir() }),
    );
  });

  it("reads the state layout from the profile selected at the call", () => {
    const { environment, paths } = start({});
    paths.userData = "/moved";
    expect(environment.statePaths().state).toBe("/moved/farol-state");
  });

  it("publishes the bundle's identity and the names derived from it", () => {
    const { directory, build } = bundle();
    const { environment } = start({ FAROL_ENVIRONMENT: "dev" }, [], directory);
    expect(environment.buildIdentity).toEqual(build);
    expect(environment.buildEnvironment).toBe("dev");
    expect(environment.signInWindowTitle).toBe(
      "Sign in to ChatGPT — Farol Dev",
    );
    expect(environment.launchIdentity).toMatchObject({
      environment: "dev",
      sourceCommit: build.sourceCommit,
      sourceTreeDigest: build.sourceTreeDigest,
    });
    expect(environment.instanceRequest).toMatchObject({
      schema: "farol.single-instance/2",
      sourceCommit: build.sourceCommit,
    });
    expect(environment.demoMode).toBe(false);
  });

  it("carries the launch arguments into the instance request", () => {
    const { environment } = start({}, [
      "--owner-background-only",
      "--preview-window-mode=hidden",
    ]);
    expect(environment.ownerBackgroundOnly).toBe(true);
    expect(environment.instanceRequest).toMatchObject({
      schema: "farol.single-instance/3",
      backgroundOnly: true,
    });
  });

  it("refuses a bundle without its build record before touching any path", () => {
    const calls: string[] = [];
    expect(() =>
      readDesktopEnvironment({
        directory: temporary("farol-environment-empty-"),
        dialog: { showErrorBox: () => undefined },
        app: {
          commandLine: { getSwitchValue: () => "" },
          getPath: (name) => (calls.push(`get:${name}`), "/unused"),
          setPath: (name) => void calls.push(`set:${name}`),
        },
        process: {
          env: {},
          argv: [],
          stderr: { write: () => true },
          exit: () => {
            throw new Error("BOOT_EXIT");
          },
        },
      }),
    ).toThrow("RUNTIME_BUILD_IDENTITY_INVALID");
    expect(calls).toEqual([]);
  });

  it("ends an invalid profile selection through the process it was given", () => {
    expect(() => start({ FAROL_PROFILE_MODE: "shared" })).toThrow(
      "BOOT_EXIT:1",
    );
  });
});

describe("desktop application naming", () => {
  function name(
    buildEnvironment: "preview" | "dev",
    platform: NodeJS.Platform = "darwin",
    displayEdition = "",
  ) {
    const app = {
      setName: vi.fn(),
      setAppUserModelId: vi.fn(),
      setAboutPanelOptions: vi.fn(),
    };
    const process = { title: "Electron", platform };
    const activeDesktopIdentity = desktopIdentity(
      buildEnvironment,
      "/Users/example/Library/Application Support",
    );
    nameDesktopApplication({
      app,
      process,
      buildEnvironment,
      activeDesktopIdentity,
      displayProductName: activeDesktopIdentity.displayName,
      displayEdition,
      version: "9.8.7",
    });
    return { app, process };
  }

  it("uses the preview visible name for macOS", () => {
    const { app, process } = name("preview");
    expect(app.setName).toHaveBeenCalledExactlyOnceWith("Farol");
    expect(process.title).toBe("Farol");
    expect(app.setAboutPanelOptions).toHaveBeenCalledExactlyOnceWith({
      applicationName: "Farol",
      applicationVersion: "9.8.7",
      version: "",
    });
    expect(app.setAppUserModelId).not.toHaveBeenCalled();
  });

  it("names Dev without erasing its argv through process.title", () => {
    const { app, process } = name("dev", "darwin", "Development");
    expect(app.setName).toHaveBeenCalledExactlyOnceWith("Farol Dev");
    expect(process.title).toBe("Electron");
    expect(app.setAboutPanelOptions).toHaveBeenCalledExactlyOnceWith({
      applicationName: "Farol Dev",
      applicationVersion: "9.8.7 (Development)",
      version: "",
    });
  });

  it("sets the Windows model id and no macOS panel on Windows", () => {
    const { app } = name("preview", "win32");
    expect(app.setAppUserModelId).toHaveBeenCalledExactlyOnceWith(
      "io.github.legrch.farol",
    );
    expect(app.setAboutPanelOptions).not.toHaveBeenCalled();
  });
});
