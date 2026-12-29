import path from "node:path";
import {
  DEV_DATA_DIRECTORY_NAME,
  LEGACY_DEV_DATA_DIRECTORY_NAME,
  type DevDataDirectoryName,
} from "../profile.ts";
import { ownerPreviewIdentity } from "./preview.ts";

export const DEV_DISPLAY_NAME = "Farol Dev";

export type DesktopEnvironment = "preview" | "dev" | "owner-preview";

export type DesktopIdentity = Readonly<{
  environment: DesktopEnvironment;
  displayName: string;
  displayEdition: string;
  applicationId: string;
  applicationName: string;
  userData: string;
  sessionData: string;
  runtimePartition: string;
  chatGptPartition:
    | "persist:farol-app-chatgpt"
    | "persist:farol-dev-chatgpt"
    | "persist:farol-owner-preview-chatgpt";
  runtimeIdentity:
    "farol-runtime" | "farol-dev-runtime" | "farol-owner-preview-runtime";
  runtimeServiceName:
    "Farol Runtime" | "Farol Dev Runtime" | "Farol Preview Runtime";
  codexHome: string;
}>;

/**
 * App-owned launchers select only fixed, independent channel identities.
 * An absent marker retains the historical installed identity. Unknown markers
 * fail before any profile access; package verification is independent.
 */
export function desktopEnvironment(
  marker: string | undefined,
): DesktopEnvironment {
  if (marker === undefined || marker === "") return "preview";
  if (marker === "dev") return "dev";
  if (marker === "owner-preview") return "owner-preview";
  throw new Error("DESKTOP_ENVIRONMENT_INVALID");
}

// Production and ordinary Dev own separate state. The retired shared marker
// fails before profile access; build admission remains independently enforced.
export function desktopProfileEnvironment(
  buildEnvironment: DesktopEnvironment,
  marker: string | undefined,
  _acceptanceProfile: string | undefined,
): DesktopEnvironment {
  if (marker !== undefined) {
    throw new Error("DESKTOP_PROFILE_SELECTION_INVALID");
  }
  return buildEnvironment;
}

export function desktopIdentity(
  environment: DesktopEnvironment,
  appData: string,
  devDataDirectoryName: DevDataDirectoryName = DEV_DATA_DIRECTORY_NAME,
): DesktopIdentity {
  if (!path.isAbsolute(appData) || appData.includes("\0")) {
    throw new Error("DESKTOP_APP_DATA_INVALID");
  }
  if (environment === "owner-preview") return ownerPreviewIdentity(appData);
  const dev = environment === "dev";
  if (
    dev &&
    devDataDirectoryName !== DEV_DATA_DIRECTORY_NAME &&
    devDataDirectoryName !== LEGACY_DEV_DATA_DIRECTORY_NAME
  ) {
    throw new Error("DEV_PROFILE_DIRECTORY_INVALID");
  }
  const userData = path.join(
    appData,
    dev ? devDataDirectoryName : "io.github.legrch.farol",
  );
  return {
    environment,
    displayName: dev ? DEV_DISPLAY_NAME : "Farol",
    displayEdition: dev ? "Development" : "",
    applicationId: dev ? "local.farol.dev" : "io.github.legrch.farol",
    applicationName: dev ? DEV_DISPLAY_NAME : "Farol",
    userData,
    sessionData: userData,
    runtimePartition: dev
      ? "persist:farol-dev-runtime"
      : "persist:farol-runtime",
    chatGptPartition: dev
      ? "persist:farol-dev-chatgpt"
      : "persist:farol-app-chatgpt",
    runtimeIdentity: dev ? "farol-dev-runtime" : "farol-runtime",
    runtimeServiceName: dev ? "Farol Dev Runtime" : "Farol Runtime",
    codexHome: path.join(userData, "farol-private", "codex-home"),
  };
}
