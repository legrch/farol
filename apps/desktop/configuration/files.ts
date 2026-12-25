import path from "node:path";
import type { BrowserWindow, OpenDialogOptions } from "electron";
import {
  type ApprovedProductWorkspace,
  type ProductConfigurationResult,
} from "../../../src/pkg/product-settings/contract";

// The owner-workspace commands the Settings configuration factories reach
// through ports: the file the owner picks, and the mapping of every read and
// command failure to its product result code. Main keeps every owner; each
// `let` there is a late getter here, so a value is read at the moment it is
// needed, never at the moment this is built. Nothing here constructs an authority grant: the
// verification action that does stays in main.

export type WorkspaceCommandPorts = Readonly<{
  configurationFailure: (
    error: Extract<ProductConfigurationResult, { ok: false }>["error"],
  ) => ProductConfigurationResult;
  window: () => BrowserWindow | null;
  showOpenDialog: (
    window: BrowserWindow,
    options: OpenDialogOptions,
  ) => Promise<Readonly<{ canceled: boolean; filePaths: string[] }>>;
  env: Readonly<Record<string, string | undefined>>;
}>;

export function createWorkspaceCommands(ports: WorkspaceCommandPorts) {
  const { configurationFailure, window, showOpenDialog, env } = ports;

  // The file the owner picks inside a folder, as the absolute path chosen.
  async function pickedWorkspaceFile(
    root: string,
    labels: Readonly<{ title: string; buttonLabel: string }>,
  ): Promise<Readonly<{ path: string }> | "cancelled" | "invalid"> {
    let selected: string | undefined;
    const testFile =
      env.FAROL_E2E === "1" ? env.FAROL_E2E_WORKSPACE_FILE : undefined;
    if (testFile) {
      selected = testFile;
    } else {
      const owner = window();
      if (!owner) return "invalid";
      const result = await showOpenDialog(owner, {
        title: labels.title,
        buttonLabel: labels.buttonLabel,
        defaultPath: root,
        properties: ["openFile"],
        securityScopedBookmarks: false,
      });
      if (result.canceled || result.filePaths.length !== 1) return "cancelled";
      selected = result.filePaths[0];
    }
    if (!selected || !path.isAbsolute(selected)) return "invalid";
    return { path: path.resolve(selected) };
  }

  async function selectedWorkspaceFile(
    workspace: ApprovedProductWorkspace,
    labels: Readonly<{ title: string; buttonLabel: string }>,
  ): Promise<string | "cancelled" | "invalid"> {
    const file = await pickedWorkspaceFile(workspace.root, labels);
    if (typeof file === "string") return file;
    const relative = path.relative(workspace.root, file.path);
    if (
      relative === "" ||
      relative === ".." ||
      relative.startsWith(`..${path.sep}`) ||
      path.isAbsolute(relative)
    ) {
      return "invalid";
    }
    return relative.split(path.sep).join("/");
  }

  function workspaceReadFailure(code: string): ProductConfigurationResult {
    switch (code) {
      case "WORKSPACE_PATH_REFUSED":
      case "WORKSPACE_PATH_EXCLUDED":
      case "WORKSPACE_ROOT_CHANGED":
      case "WORKSPACE_NOT_FOUND":
      case "WORKSPACE_NOT_A_FILE":
      case "WORKSPACE_FILE_TOO_LARGE":
      case "WORKSPACE_NOT_TEXT":
      case "WORKSPACE_SEARCH_TIMEOUT":
        return configurationFailure(code);
      // The approval refused, so the file was not looked at (Go's folder.Reads).
      case "COMPUTER_AUTHORITY_STORE_UNAVAILABLE":
      case "COMPUTER_APPROVAL_STORE_UNAVAILABLE":
      case "COMPUTER_APPROVAL_NOT_FOUND":
      case "COMPUTER_APPROVAL_INVALID":
      case "AUTHORITY_OWNER_MISMATCH":
      case "AUTHORITY_COMPUTER_MISMATCH":
      case "AUTHORITY_EXPIRED":
      case "AUTHORITY_CAPABILITY_DENIED":
      case "AUTHORITY_PATH_DENIED":
        return configurationFailure("SETTINGS_UNAVAILABLE");
      default:
        return configurationFailure("WORKSPACE_READ_FAILED");
    }
  }

  return {
    pickedWorkspaceFile,
    selectedWorkspaceFile,
    workspaceReadFailure,
  };
}
