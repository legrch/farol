import { chmod, lstat, mkdir } from "node:fs/promises";
import path from "node:path";
import type { App, BrowserWindow, Dialog, SaveDialogOptions } from "electron";
import type {
  desktopCodexChildHomes,
  desktopCodexConfigPath,
  DesktopEnvironment,
  DesktopIdentity,
} from "../host/settings";

// The Codex host path helpers and the target of a support report. Main keeps
// every owner: the window is a late getter here, the identity is shared by
// reference and the pure path functions are ports. Nothing in this module holds
// state or starts a process.

export type ModelHostPorts = Readonly<{
  env: Readonly<Record<string, string | undefined>>;
  app: Pick<App, "getPath">;
  dialog: Pick<Dialog, "showSaveDialog">;
  os: Readonly<{ homedir: () => string }>;
  window: () => BrowserWindow | null;
  buildIdentity: Readonly<{ version: string }>;
  buildEnvironment: DesktopEnvironment;
  activeDesktopIdentity: DesktopIdentity;
  desktopCodexConfigPath: typeof desktopCodexConfigPath;
  desktopCodexChildHomes: typeof desktopCodexChildHomes;
}>;

export function createModelHost(ports: ModelHostPorts) {
  const {
    env,
    app,
    dialog,
    os,
    window,
    buildIdentity,
    buildEnvironment,
    activeDesktopIdentity,
    desktopCodexConfigPath,
    desktopCodexChildHomes,
  } = ports;

  async function selectedSupportExportTarget(): Promise<string | null> {
    if (env.FAROL_E2E === "1") {
      const target = env.FAROL_E2E_SUPPORT_EXPORT;
      if (!target || !path.isAbsolute(target) || target.includes("\0")) {
        throw new Error("SUPPORT_EXPORT_E2E_TARGET_INVALID");
      }
      return target;
    }
    const options: SaveDialogOptions = {
      title: "Export content-free Farol support report",
      defaultPath: path.join(
        app.getPath("documents"),
        `Farol-Support-${buildIdentity.version}.json`,
      ),
      buttonLabel: "Export Support Report",
      filters: [{ name: "JSON", extensions: ["json"] }],
      properties: ["createDirectory", "showOverwriteConfirmation"],
    };
    const owner = window();
    const selected = owner
      ? await dialog.showSaveDialog(owner, options)
      : await dialog.showSaveDialog(options);
    return selected.canceled || !selected.filePath ? null : selected.filePath;
  }

  // DEV manages only the config inside its app-owned Codex home. It never
  // reads, writes or falls back to the owner's ~/.codex. Packaged Preview keeps
  // its existing explicitly owner-operated configuration behavior.
  function farolModelCodexConfigPath(): string {
    const override =
      env.FAROL_E2E === "1" ? env.FAROL_MODEL_E2E_CODEX_CONFIG_PATH : undefined;
    if (override && path.isAbsolute(override) && !override.includes("\0")) {
      return override;
    }
    return desktopCodexConfigPath(
      buildEnvironment,
      activeDesktopIdentity,
      os.homedir(),
    );
  }

  async function codexHostProcessHomePath(): Promise<string> {
    const { processHomePath: root } = desktopCodexChildHomes(
      buildEnvironment,
      activeDesktopIdentity,
      app.getPath("home"),
      env.CODEX_HOME,
    );
    if (buildEnvironment === "preview") return root;
    await mkdir(root, { recursive: true, mode: 0o700 });
    const info = await lstat(root);
    const effectiveUser = process.geteuid?.();
    if (
      !info.isDirectory() ||
      info.isSymbolicLink() ||
      (effectiveUser !== undefined && info.uid !== effectiveUser)
    ) {
      throw new Error("CODEX_HOST_PROCESS_HOME_UNSAFE");
    }
    if ((info.mode & 0o077) !== 0) await chmod(root, 0o700);
    return root;
  }

  return {
    selectedSupportExportTarget,
    farolModelCodexConfigPath,
    codexHostProcessHomePath,
  };
}
