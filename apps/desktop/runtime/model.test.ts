import {
  chmod,
  lstat,
  mkdir,
  mkdtemp,
  realpath,
  rm,
  stat,
  symlink,
  writeFile,
} from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import type { BrowserWindow } from "electron";
import { afterEach, describe, expect, it, vi } from "vitest";
import { createModelHost, type ModelHostPorts } from "./model";

// The Codex host path helpers over scripted owners. The window is read afresh;
// the dialog and the child-home resolver are fakes that record what they were
// given, and the host directories are real private temporary directories so the
// mode, symlink and ownership checks run on a real file system. No window,
// dialog or Codex process runs.

function fake<T>(value: unknown): T {
  return value as T;
}

const roots: string[] = [];
afterEach(async () => {
  while (roots.length > 0) {
    const root = roots.pop();
    if (root) await rm(root, { recursive: true, force: true });
  }
});

async function privateTemp(): Promise<string> {
  const root = await realpath(
    await mkdtemp(path.join(os.tmpdir(), "model-host-")),
  );
  roots.push(root);
  return root;
}

type Build = Readonly<{
  env?: Record<string, string | undefined>;
  window?: BrowserWindow | null;
  save?: (...args: unknown[]) => Promise<unknown>;
  environment?: ModelHostPorts["buildEnvironment"];
  childHomes?: {
    codexHomePath: string | undefined;
    processHomePath: string;
  };
}>;

function build(options: Build = {}) {
  const env = options.env ?? {};
  const save = vi.fn(
    options.save ?? (async () => ({ canceled: true, filePath: undefined })),
  );
  const getPath = vi.fn((name: string) => `/native/${name}`);
  const homedir = vi.fn(() => "/native/os-home");
  const configPath = vi.fn(
    (environment: string, _identity: unknown, home: string) =>
      `${environment}|${home}|config.toml`,
  );
  const childHomes = vi.fn(
    (
      _environment: string,
      _identity: unknown,
      _home: string,
      _configured: string | undefined,
    ) =>
      options.childHomes ?? {
        codexHomePath: undefined,
        processHomePath: "/unused",
      },
  );
  const state = { window: options.window ?? null };
  const identity = fake<ModelHostPorts["activeDesktopIdentity"]>({
    codexHome: "/unused/codex-home",
    userData: "/unused/user-data",
  });
  const ports: ModelHostPorts = {
    env,
    app: fake({ getPath }),
    dialog: fake({ showSaveDialog: save }),
    os: { homedir },
    window: () => fake<BrowserWindow | null>(state.window),
    buildIdentity: { version: "9.8.7" },
    buildEnvironment: options.environment ?? "dev",
    activeDesktopIdentity: identity,
    desktopCodexConfigPath: fake(configPath),
    desktopCodexChildHomes: fake(childHomes),
  };
  return {
    host: createModelHost(ports),
    state,
    save,
    getPath,
    homedir,
    configPath,
    childHomes,
    identity,
  };
}

describe("selectedSupportExportTarget", () => {
  it("returns the E2E target without a dialog when it is absolute", async () => {
    const run = build({
      env: { FAROL_E2E: "1", FAROL_E2E_SUPPORT_EXPORT: "/tmp/support.json" },
    });
    await expect(run.host.selectedSupportExportTarget()).resolves.toBe(
      "/tmp/support.json",
    );
    expect(run.save).not.toHaveBeenCalled();
    expect(run.getPath).not.toHaveBeenCalled();
  });

  it.each([
    ["missing", undefined],
    ["empty", ""],
    ["relative", "support.json"],
    ["NUL-bearing", "/tmp/support\0.json"],
  ])("refuses a %s E2E target before any dialog", async (_label, target) => {
    const run = build({
      env: { FAROL_E2E: "1", FAROL_E2E_SUPPORT_EXPORT: target },
    });
    await expect(run.host.selectedSupportExportTarget()).rejects.toThrow(
      new Error("SUPPORT_EXPORT_E2E_TARGET_INVALID"),
    );
    expect(run.save).not.toHaveBeenCalled();
  });

  it("ignores the E2E target outside E2E and shows the dialog", async () => {
    const run = build({
      env: { FAROL_E2E_SUPPORT_EXPORT: "/tmp/support.json" },
      save: async () => ({ canceled: false, filePath: "/chosen/report.json" }),
    });
    await expect(run.host.selectedSupportExportTarget()).resolves.toBe(
      "/chosen/report.json",
    );
    expect(run.save).toHaveBeenCalledTimes(1);
  });

  it("builds the options from the documents folder and the build version, without a window", async () => {
    const run = build({
      save: async () => ({ canceled: false, filePath: "/chosen/x.json" }),
    });
    await run.host.selectedSupportExportTarget();
    expect(run.getPath).toHaveBeenCalledWith("documents");
    expect(run.save).toHaveBeenCalledWith({
      title: "Export content-free Farol support report",
      defaultPath: "/native/documents/Farol-Support-9.8.7.json",
      buttonLabel: "Export Support Report",
      filters: [{ name: "JSON", extensions: ["json"] }],
      properties: ["createDirectory", "showOverwriteConfirmation"],
    });
  });

  it("parents the dialog to the window read at call time", async () => {
    const owner = fake<BrowserWindow>({ id: 1 });
    const run = build({
      save: async () => ({ canceled: false, filePath: "/chosen/x.json" }),
    });
    run.state.window = owner;
    await run.host.selectedSupportExportTarget();
    const [first, second] = run.save.mock.calls[0] ?? [];
    expect(first).toBe(owner);
    expect(second).toMatchObject({ buttonLabel: "Export Support Report" });
  });

  it.each([
    ["canceled", { canceled: true, filePath: "/chosen/x.json" }],
    ["without a path", { canceled: false, filePath: undefined }],
    ["with an empty path", { canceled: false, filePath: "" }],
  ])("returns null when the dialog is %s", async (_label, answer) => {
    const run = build({ save: async () => answer });
    await expect(run.host.selectedSupportExportTarget()).resolves.toBeNull();
  });
});

describe("farolModelCodexConfigPath", () => {
  it("uses the absolute E2E override only under E2E", () => {
    const run = build({
      env: {
        FAROL_E2E: "1",
        FAROL_MODEL_E2E_CODEX_CONFIG_PATH: "/e2e/config.toml",
      },
    });
    expect(run.host.farolModelCodexConfigPath()).toBe("/e2e/config.toml");
    expect(run.configPath).not.toHaveBeenCalled();
  });

  it.each([
    ["outside E2E", { FAROL_MODEL_E2E_CODEX_CONFIG_PATH: "/e2e/config.toml" }],
    [
      "relative",
      { FAROL_E2E: "1", FAROL_MODEL_E2E_CODEX_CONFIG_PATH: "config.toml" },
    ],
    [
      "NUL-bearing",
      { FAROL_E2E: "1", FAROL_MODEL_E2E_CODEX_CONFIG_PATH: "/e2e/c\0.toml" },
    ],
    ["empty", { FAROL_E2E: "1", FAROL_MODEL_E2E_CODEX_CONFIG_PATH: "" }],
    ["absent", { FAROL_E2E: "1" }],
  ])("falls back to the desktop path when the override is %s", (_l, env) => {
    const run = build({ env, environment: "dev" });
    expect(run.host.farolModelCodexConfigPath()).toBe(
      "dev|/native/os-home|config.toml",
    );
    expect(run.configPath).toHaveBeenCalledWith(
      "dev",
      run.identity,
      "/native/os-home",
    );
  });

  it("hands the build environment and the OS home, not the Electron home, to the resolver", () => {
    const run = build({ environment: "preview" });
    expect(run.host.farolModelCodexConfigPath()).toBe(
      "preview|/native/os-home|config.toml",
    );
    expect(run.homedir).toHaveBeenCalledTimes(1);
    expect(run.getPath).not.toHaveBeenCalled();
  });
});

async function mode(target: string): Promise<number> {
  return (await stat(target)).mode & 0o777;
}

// A directory the check must not touch: created with the loose mode on purpose.
async function looseDirectory(target: string): Promise<void> {
  await mkdir(target, { mode: 0o755 });
  await chmod(target, 0o755);
}

describe("codexHostProcessHomePath", () => {
  it("returns the native home in Preview without creating anything", async () => {
    const parent = await privateTemp();
    const root = path.join(parent, "native-home");
    const run = build({
      environment: "preview",
      childHomes: { codexHomePath: undefined, processHomePath: root },
    });
    await expect(run.host.codexHostProcessHomePath()).resolves.toBe(root);
    await expect(lstat(root)).rejects.toThrow();
    expect(run.childHomes).toHaveBeenCalledWith(
      "preview",
      run.identity,
      "/native/home",
      undefined,
    );
  });

  it("creates the private process home outside Preview", async () => {
    const parent = await privateTemp();
    const root = path.join(parent, "farol-private", "process-home");
    const run = build({
      environment: "dev",
      env: { CODEX_HOME: "/configured/codex" },
      childHomes: { codexHomePath: undefined, processHomePath: root },
    });
    await expect(run.host.codexHostProcessHomePath()).resolves.toBe(root);
    expect(await mode(root)).toBe(0o700);
    expect(run.childHomes).toHaveBeenCalledWith(
      "dev",
      run.identity,
      "/native/home",
      "/configured/codex",
    );
  });

  it("narrows a loose directory and refuses a symbolic link or a file", async () => {
    const parent = await privateTemp();
    const root = path.join(parent, "process-home");
    const first = build({
      environment: "dev",
      childHomes: { codexHomePath: undefined, processHomePath: root },
    });
    await first.host.codexHostProcessHomePath();
    await chmod(root, 0o777);
    await first.host.codexHostProcessHomePath();
    expect(await mode(root)).toBe(0o700);

    const target = path.join(parent, "elsewhere");
    await looseDirectory(target);
    const link = path.join(parent, "linked");
    await symlink(target, link);
    const linked = build({
      environment: "dev",
      childHomes: { codexHomePath: undefined, processHomePath: link },
    });
    await expect(linked.host.codexHostProcessHomePath()).rejects.toThrow(
      new Error("CODEX_HOST_PROCESS_HOME_UNSAFE"),
    );

    const file = path.join(parent, "a-file");
    await writeFile(file, "x");
    const filed = build({
      environment: "dev",
      childHomes: { codexHomePath: undefined, processHomePath: file },
    });
    await expect(filed.host.codexHostProcessHomePath()).rejects.toThrow();
  });
});
